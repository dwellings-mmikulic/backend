// Package agent is the real-estate agent portal. An agent signs up, puts
// listings on their profile (found by address, or from a spreadsheet of
// addresses) and gets a QR code. A customer who scans it lands on a mobile
// page and gives their email; from then on the agent's listings are that
// email's favorites (GET /api/v1/favorites, read by the TV app after login).
package agent

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/mail"
	"regexp"
	"strings"

	"github.com/dwellingtw/backend/internal/account"
	"github.com/dwellingtw/backend/internal/property"
	"github.com/dwellingtw/backend/internal/qrcode"
)

const (
	// Prefix is where the portal is mounted.
	Prefix = "/agents"
	// ClientPrefix is where the customer page behind the QR code is mounted.
	ClientPrefix = "/a"

	searchLimit      = 20
	minSearchLength  = 3
	maxImportRows    = 1000
	maxUploadBytes   = 5 << 20
	maxBodyBytes     = 16 << 10
	uploadField      = "file"
	exactMatchProbe  = 2
	qrSizePixels     = 512
	addressSeparator = ","
	headerAddress    = "address"
	headerAddresses  = "addresses"
	mobileBaseMarker = "__MOBILE_BASE__"

	reasonNotFound  = "no listing with a video at that address"
	reasonAmbiguous = "more than one listing has that address; add the ZIP code"
)

//go:embed portal.html
var portalHTML string

//go:embed client.html
var clientHTML string

// zipPattern finds a ZIP code in the part of an address after the street.
var zipPattern = regexp.MustCompile(`\b\d{5}\b`)

// Store persists what agents and their customers add.
type Store interface {
	// AddListing puts a listing on the agent's profile; adding it twice is fine.
	AddListing(ctx context.Context, accountID, propertyID int64) error
	// RemoveListing takes the listing with that zpid off the agent's profile.
	RemoveListing(ctx context.Context, accountID int64, zpid string) error
	// ListingIDs lists the properties on the agent's profile.
	ListingIDs(ctx context.Context, accountID int64) ([]int64, error)
	// AddClient ties a customer's email to the agent; twice is fine.
	AddClient(ctx context.Context, accountID int64, email string) error
	// FavoriteIDs lists the properties of every agent the email is tied to.
	FavoriteIDs(ctx context.Context, email string) ([]int64, error)
}

// Listings reads listings (property.Repository).
type Listings interface {
	SearchByAddress(ctx context.Context, street, zip string, limit int) ([]property.Property, error)
	FindByAddress(ctx context.Context, street, zip string, limit int) ([]property.Property, error)
	ListByIDs(ctx context.Context, ids []int64) ([]property.Property, error)
	GetPublishedByZPID(ctx context.Context, zpid string) (*property.Property, error)
}

// Handler serves the agent portal and the customer page.
type Handler struct {
	accounts      *account.Service
	login         *account.HTTP
	store         Store
	listings      Listings
	mobileBaseURL string
	log           *slog.Logger
}

// NewHandler creates a Handler. The pages call the host that served them;
// mobileBaseURL is the origin the QR code points at.
func NewHandler(accounts *account.Service, store Store, listings Listings, mobileBaseURL string, log *slog.Logger) *Handler {
	return &Handler{
		accounts:      accounts,
		login:         account.NewHTTP(accounts, account.KindAgent, Prefix, true, log),
		store:         store,
		listings:      listings,
		mobileBaseURL: mobileBaseURL,
		log:           log,
	}
}

// Register mounts the routes on mux (server.Mounter).
func (h *Handler) Register(mux *http.ServeMux) {
	h.login.Register(mux)
	mux.HandleFunc("GET "+Prefix+"/{$}", h.page(portalHTML))
	mux.HandleFunc("GET "+Prefix+"/api/search", h.search)
	mux.HandleFunc("GET "+Prefix+"/api/listings", h.list)
	mux.HandleFunc("POST "+Prefix+"/api/listings", h.add)
	mux.HandleFunc("DELETE "+Prefix+"/api/listings/{zpid}", h.remove)
	mux.HandleFunc("POST "+Prefix+"/api/import", h.importSpreadsheet)
	mux.HandleFunc("GET "+Prefix+"/api/qr.png", h.qr)
	mux.HandleFunc("GET "+ClientPrefix+"/{key}", h.page(clientHTML))
	mux.HandleFunc("GET "+ClientPrefix+"/{key}/agent", h.clientAgent)
	mux.HandleFunc("POST "+ClientPrefix+"/{key}/clients", h.clientSignUp)
}

func (h *Handler) page(html string) http.HandlerFunc {
	body := strings.ReplaceAll(html, mobileBaseMarker, h.mobileBaseURL)
	return func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		_, _ = io.WriteString(w, body)
	}
}

// listing is one listing as the portal shows it.
type listing struct {
	ZPID     string  `json:"zpid"`
	Address  string  `json:"address"`
	City     string  `json:"city"`
	State    string  `json:"state"`
	Zip      string  `json:"zip"`
	Price    int64   `json:"price"`
	ImageURL *string `json:"image_url"`
}

type listingsResponse struct {
	Results []listing `json:"results"`
}

func toListings(found []property.Property) listingsResponse {
	response := listingsResponse{Results: make([]listing, 0, len(found))}
	for index := range found {
		one := &found[index]
		entry := listing{
			ZPID: one.ZPID, Address: one.Address, City: one.City, State: one.State,
			Zip: one.Zip, Price: one.SalePrice,
		}
		if len(one.ImageURLs) > 0 {
			entry.ImageURL = &one.ImageURLs[0]
		}
		response.Results = append(response.Results, entry)
	}
	return response
}

// search finds listings whose street address starts with what was typed.
//
//	GET /agents/api/search?address=123 Main St, Katy, TX 77494
func (h *Handler) search(w http.ResponseWriter, r *http.Request) {
	if h.login.Require(w, r) == nil {
		return
	}
	street, zip := splitAddress(r.URL.Query().Get("address"))
	if len(street) < minSearchLength {
		account.WriteError(w, http.StatusBadRequest, "type at least 3 characters of the street address")
		return
	}
	found, err := h.listings.SearchByAddress(r.Context(), street, zip, searchLimit)
	if err != nil {
		h.fail(w, "address search failed", err)
		return
	}
	account.WriteJSON(w, http.StatusOK, toListings(found))
}

func (h *Handler) list(w http.ResponseWriter, r *http.Request) {
	current := h.login.Require(w, r)
	if current == nil {
		return
	}
	ids, err := h.store.ListingIDs(r.Context(), current.ID)
	if err != nil {
		h.fail(w, "agent listing ids failed", err)
		return
	}
	found, err := h.listings.ListByIDs(r.Context(), ids)
	if err != nil {
		h.fail(w, "agent listings failed", err)
		return
	}
	account.WriteJSON(w, http.StatusOK, toListings(found))
}

func (h *Handler) add(w http.ResponseWriter, r *http.Request) {
	current := h.login.Require(w, r)
	if current == nil {
		return
	}
	var body struct {
		ZPID string `json:"zpid"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBodyBytes)).Decode(&body); err != nil {
		account.WriteError(w, http.StatusBadRequest, "the request body must be a JSON object")
		return
	}
	found, err := h.listings.GetPublishedByZPID(r.Context(), body.ZPID)
	if errors.Is(err, property.ErrNotFound) {
		account.WriteError(w, http.StatusNotFound, "no such listing")
		return
	}
	if err != nil {
		h.fail(w, "listing lookup failed", err)
		return
	}
	if err := h.store.AddListing(r.Context(), current.ID, found.ID); err != nil {
		h.fail(w, "add agent listing failed", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) remove(w http.ResponseWriter, r *http.Request) {
	current := h.login.Require(w, r)
	if current == nil {
		return
	}
	if err := h.store.RemoveListing(r.Context(), current.ID, r.PathValue("zpid")); err != nil {
		h.fail(w, "remove agent listing failed", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// unmatched is one spreadsheet address that was not added, and why.
type unmatched struct {
	Address string `json:"address"`
	Reason  string `json:"reason"`
}

type importResponse struct {
	Added     int         `json:"added"`
	Unmatched []unmatched `json:"unmatched"`
}

// importSpreadsheet adds the listings named in column A of an uploaded .xlsx
// file, one address per row. An address is added when exactly one listing
// has that street address (in that ZIP code, when the row has one).
func (h *Handler) importSpreadsheet(w http.ResponseWriter, r *http.Request) {
	current := h.login.Require(w, r)
	if current == nil {
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxUploadBytes)
	upload, _, err := r.FormFile(uploadField)
	if err != nil {
		account.WriteError(w, http.StatusBadRequest, "upload an .xlsx file of at most 5 MB")
		return
	}
	defer upload.Close()
	workbook, err := io.ReadAll(upload)
	if err != nil {
		account.WriteError(w, http.StatusBadRequest, "upload an .xlsx file of at most 5 MB")
		return
	}
	addresses, err := firstColumnValues(workbook)
	if err != nil {
		account.WriteError(w, http.StatusBadRequest, err.Error())
		return
	}
	if len(addresses) > 0 && isHeader(addresses[0]) {
		addresses = addresses[1:]
	}
	if len(addresses) > maxImportRows {
		account.WriteError(w, http.StatusBadRequest, "a spreadsheet may hold at most 1000 addresses")
		return
	}
	response := importResponse{Unmatched: []unmatched{}}
	for _, address := range addresses {
		reason, err := h.importAddress(r.Context(), current.ID, address)
		if err != nil {
			h.fail(w, "spreadsheet import failed", err)
			return
		}
		if reason != "" {
			response.Unmatched = append(response.Unmatched, unmatched{Address: address, Reason: reason})
			continue
		}
		response.Added++
	}
	account.WriteJSON(w, http.StatusOK, response)
}

// importAddress adds the one listing at address, or says why it was not added.
func (h *Handler) importAddress(ctx context.Context, accountID int64, address string) (string, error) {
	street, zip := splitAddress(address)
	found, err := h.listings.FindByAddress(ctx, street, zip, exactMatchProbe)
	if err != nil {
		return "", err
	}
	switch len(found) {
	case 0:
		return reasonNotFound, nil
	case 1:
		return "", h.store.AddListing(ctx, accountID, found[0].ID)
	default:
		return reasonAmbiguous, nil
	}
}

// qr is the agent's QR code: it opens the customer page for this agent.
func (h *Handler) qr(w http.ResponseWriter, r *http.Request) {
	current := h.login.Require(w, r)
	if current == nil {
		return
	}
	png, err := qrcode.PNG(h.clientURL(current), qrSizePixels)
	if err != nil {
		h.fail(w, "agent qr failed", err)
		return
	}
	w.Header().Set("Content-Type", "image/png")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(png)
}

func (h *Handler) clientURL(agent *account.Account) string {
	return h.mobileBaseURL + ClientPrefix + "/" + agent.PublicKey
}

// clientAgent tells the customer page whose QR code was scanned.
func (h *Handler) clientAgent(w http.ResponseWriter, r *http.Request) {
	found := h.agentByKey(w, r)
	if found == nil {
		return
	}
	account.WriteJSON(w, http.StatusOK, map[string]string{"name": found.Name})
}

// clientSignUp ties the customer's email to the agent whose QR was scanned.
func (h *Handler) clientSignUp(w http.ResponseWriter, r *http.Request) {
	found := h.agentByKey(w, r)
	if found == nil {
		return
	}
	var body struct {
		Email string `json:"email"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBodyBytes)).Decode(&body); err != nil {
		account.WriteError(w, http.StatusBadRequest, "the request body must be a JSON object")
		return
	}
	email := account.NormalizeEmail(body.Email)
	if _, err := mail.ParseAddress(email); err != nil || strings.ContainsAny(email, " <>") {
		account.WriteError(w, http.StatusBadRequest, "enter a valid email address")
		return
	}
	if err := h.store.AddClient(r.Context(), found.ID, email); err != nil {
		h.fail(w, "add agent client failed", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) agentByKey(w http.ResponseWriter, r *http.Request) *account.Account {
	found, err := h.accounts.ByPublicKey(r.Context(), account.KindAgent, r.PathValue("key"))
	if errors.Is(err, account.ErrNotFound) {
		account.WriteError(w, http.StatusNotFound, "this QR code is not valid")
		return nil
	}
	if err != nil {
		h.fail(w, "agent lookup failed", err)
		return nil
	}
	return found
}

func (h *Handler) fail(w http.ResponseWriter, message string, err error) {
	h.log.Error(message, "error", err)
	account.WriteError(w, http.StatusInternalServerError, "internal error")
}

// splitAddress takes "123 Main St, Katy, TX 77494" apart into the street
// ("123 Main St"), which is what a listing's address column holds, and the
// ZIP code ("77494", empty when the text has none after the street).
func splitAddress(address string) (street, zip string) {
	street, rest, _ := strings.Cut(address, addressSeparator)
	return strings.TrimSpace(street), zipPattern.FindString(rest)
}

// isHeader reports whether a spreadsheet's first value is a column title.
func isHeader(value string) bool {
	title := strings.ToLower(strings.TrimSpace(value))
	return title == headerAddress || title == headerAddresses
}
