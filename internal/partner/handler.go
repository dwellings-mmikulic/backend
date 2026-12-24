// Package partner is the syndication portal: a partner (a platform that
// wants our listing videos, e.g. for local news segments) logs in, picks
// filters and gets the URL of an MRSS feed of the matching listings. The
// feed URL carries the partner's key, so their system fetches it without
// logging in.
package partner

import (
	_ "embed"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strings"

	"context"

	"github.com/dwellingtw/backend/internal/account"
	"github.com/dwellingtw/backend/internal/api"
	"github.com/dwellingtw/backend/internal/property"
)

const (
	// Prefix is where the portal is mounted.
	Prefix = "/partners"

	// defaultFeedItems is how many listings a feed carries when the URL has
	// no limit; a limit in the URL follows the public API's range.
	defaultFeedItems = 100

	feedContentType  = "application/rss+xml; charset=utf-8"
	feedCacheControl = "public, max-age=300"
	apiBaseMarker    = "__API_BASE__"
)

//go:embed portal.html
var portalHTML string

// Listings reads the listings a feed carries (property.Repository).
type Listings interface {
	ListSyndication(ctx context.Context, f property.Filter) ([]property.Property, error)
}

// Handler serves the partner portal and its feeds.
type Handler struct {
	accounts      *account.Service
	login         *account.HTTP
	listings      Listings
	publicBaseURL string
	siteURL       string
	log           *slog.Logger
}

// NewHandler creates a Handler. publicBaseURL is this server's public origin,
// which the portal page builds feed URLs on; siteURL is the feed's channel link.
func NewHandler(accounts *account.Service, listings Listings, publicBaseURL, siteURL string, log *slog.Logger) *Handler {
	return &Handler{
		accounts:      accounts,
		login:         account.NewHTTP(accounts, account.KindPartner, Prefix, false, log),
		listings:      listings,
		publicBaseURL: publicBaseURL,
		siteURL:       siteURL,
		log:           log,
	}
}

// Register mounts the routes on mux (server.Mounter).
func (h *Handler) Register(mux *http.ServeMux) {
	h.login.Register(mux)
	mux.HandleFunc("GET "+Prefix+"/{$}", h.page)
	mux.HandleFunc("GET "+Prefix+"/feed.mrss", h.feed)
}

func (h *Handler) page(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = io.WriteString(w, strings.ReplaceAll(portalHTML, apiBaseMarker, h.publicBaseURL))
}

// feed serves a partner's MRSS feed: the newest published listings matching
// the filters in the URL.
//
//	GET /partners/feed.mrss?key=…&city=Dallas&state=TX&min_price=300000&min_beds=3
func (h *Handler) feed(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	_, err := h.accounts.ByPublicKey(r.Context(), account.KindPartner, query.Get("key"))
	if errors.Is(err, account.ErrNotFound) {
		http.Error(w, "unknown feed key", http.StatusUnauthorized)
		return
	}
	if err != nil {
		h.log.Error("partner feed key lookup failed", "error", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	filter, err := api.ParseListParams(query)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if query.Get("limit") == "" {
		filter.Limit = defaultFeedItems
	}
	listings, err := h.listings.ListSyndication(r.Context(), filter)
	if err != nil {
		h.log.Error("partner feed query failed", "error", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	body, err := buildFeed(listings, h.siteURL)
	if err != nil {
		h.log.Error("partner feed encode failed", "error", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", feedContentType)
	w.Header().Set("Cache-Control", feedCacheControl)
	_, _ = w.Write(body)
}
