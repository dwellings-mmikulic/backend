package agent

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/dwellingtw/backend/internal/account"
	"github.com/dwellingtw/backend/internal/account/accounttest"
	"github.com/dwellingtw/backend/internal/property"
)

// memStore is an in-memory Store.
type memStore struct {
	listings map[int64][]int64  // account → property ids
	clients  map[string][]int64 // email → accounts
}

func newMemStore() *memStore {
	return &memStore{listings: map[int64][]int64{}, clients: map[string][]int64{}}
}

func (m *memStore) AddListing(_ context.Context, accountID, propertyID int64) error {
	if !slices.Contains(m.listings[accountID], propertyID) {
		m.listings[accountID] = append(m.listings[accountID], propertyID)
	}
	return nil
}

func (m *memStore) RemoveListing(_ context.Context, accountID int64, zpid string) error {
	m.listings[accountID] = slices.DeleteFunc(m.listings[accountID], func(propertyID int64) bool {
		return catalogue[propertyID].ZPID == zpid
	})
	return nil
}

func (m *memStore) ListingIDs(_ context.Context, accountID int64) ([]int64, error) {
	return m.listings[accountID], nil
}

func (m *memStore) AddClient(_ context.Context, accountID int64, email string) error {
	m.clients[email] = append(m.clients[email], accountID)
	return nil
}

func (m *memStore) FavoriteIDs(_ context.Context, email string) ([]int64, error) {
	var ids []int64
	for _, accountID := range m.clients[email] {
		ids = append(ids, m.listings[accountID]...)
	}
	return ids, nil
}

// catalogue is the published listings the fake Listings knows, by id. Two
// listings share a street address in different ZIP codes.
var catalogue = map[int64]property.Property{
	1: {ID: 1, ZPID: "Z1", Address: "123 Main St", City: "Katy", State: "TX", Zip: "77494", SalePrice: 450000, ImageURLs: []string{"https://cdn/1.jpg"}},
	2: {ID: 2, ZPID: "Z2", Address: "123 Main St", City: "Dallas", State: "TX", Zip: "75252"},
	3: {ID: 3, ZPID: "Z3", Address: "9 Oak Ave", City: "Austin", State: "TX", Zip: "78746"},
}

type fakeListings struct {
	gotStreet, gotZip string
}

func (f *fakeListings) matching(matches func(property.Property) bool, zip string) []property.Property {
	var found []property.Property
	for _, id := range []int64{1, 2, 3} {
		candidate := catalogue[id]
		if matches(candidate) && (zip == "" || candidate.Zip == zip) {
			found = append(found, candidate)
		}
	}
	return found
}

func (f *fakeListings) SearchByAddress(_ context.Context, street, zip string, _ int) ([]property.Property, error) {
	f.gotStreet, f.gotZip = street, zip
	return f.matching(func(candidate property.Property) bool {
		return strings.HasPrefix(strings.ToLower(candidate.Address), strings.ToLower(street))
	}, zip), nil
}

func (f *fakeListings) FindByAddress(_ context.Context, street, zip string, _ int) ([]property.Property, error) {
	return f.matching(func(candidate property.Property) bool {
		return strings.EqualFold(candidate.Address, street)
	}, zip), nil
}

func (f *fakeListings) ListByIDs(_ context.Context, ids []int64) ([]property.Property, error) {
	var found []property.Property
	for _, id := range ids {
		found = append(found, catalogue[id])
	}
	return found, nil
}

func (f *fakeListings) GetPublishedByZPID(_ context.Context, zpid string) (*property.Property, error) {
	for _, candidate := range catalogue {
		if candidate.ZPID == zpid {
			return &candidate, nil
		}
	}
	return nil, property.ErrNotFound
}

// portal is the agent portal with one agent logged in.
type portal struct {
	mux      *http.ServeMux
	store    *memStore
	listings *fakeListings
	cookie   *http.Cookie
	key      string
}

func newPortal(t *testing.T) *portal {
	t.Helper()
	accounts := account.NewService(accounttest.NewStore())
	ctx := context.Background()
	created, err := accounts.SignUp(ctx, account.KindAgent, "ann@example.com", "Ann Agent", "a long password")
	if err != nil {
		t.Fatal(err)
	}
	_, token, err := accounts.LogIn(ctx, account.KindAgent, "ann@example.com", "a long password")
	if err != nil {
		t.Fatal(err)
	}
	built := &portal{
		mux: http.NewServeMux(), store: newMemStore(), listings: &fakeListings{},
		cookie: &http.Cookie{Name: "dwellings_session", Value: token}, key: created.PublicKey,
	}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	NewHandler(accounts, built.store, built.listings, "https://dwellings.example", logger).Register(built.mux)
	return built
}

// do sends a request as the logged-in agent, or anonymously.
func (p *portal) do(method, target string, body io.Reader, contentType string, loggedIn bool) *httptest.ResponseRecorder {
	request := httptest.NewRequest(method, target, body)
	if contentType != "" {
		request.Header.Set("Content-Type", contentType)
	}
	if loggedIn {
		request.AddCookie(p.cookie)
	}
	recorder := httptest.NewRecorder()
	p.mux.ServeHTTP(recorder, request)
	return recorder
}

func (p *portal) zpids(t *testing.T, target string) []string {
	t.Helper()
	recorder := p.do(http.MethodGet, target, nil, "", true)
	if recorder.Code != http.StatusOK {
		t.Fatalf("GET %s = %d: %s", target, recorder.Code, recorder.Body.String())
	}
	var body listingsResponse
	if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	var zpids []string
	for _, found := range body.Results {
		zpids = append(zpids, found.ZPID)
	}
	return zpids
}

func TestPortal_NeedsALogin(t *testing.T) {
	built := newPortal(t)
	for _, route := range [][2]string{
		{http.MethodGet, "/agents/api/search?address=123 Main"},
		{http.MethodGet, "/agents/api/listings"},
		{http.MethodPost, "/agents/api/listings"},
		{http.MethodDelete, "/agents/api/listings/Z1"},
		{http.MethodPost, "/agents/api/import"},
		{http.MethodGet, "/agents/api/qr.png"},
	} {
		if recorder := built.do(route[0], strings.ReplaceAll(route[1], " ", "%20"), nil, "", false); recorder.Code != http.StatusUnauthorized {
			t.Errorf("%s %s without a login = %d, want 401", route[0], route[1], recorder.Code)
		}
	}
}

func TestSearch_MatchesTheStreetAndNarrowsByZip(t *testing.T) {
	built := newPortal(t)
	if got := built.zpids(t, "/agents/api/search?address=123%20main"); !slices.Equal(got, []string{"Z1", "Z2"}) {
		t.Errorf("street only = %v, want both listings on 123 Main St", got)
	}
	if got := built.zpids(t, "/agents/api/search?address=123%20Main%20St,%20Katy,%20TX%2077494"); !slices.Equal(got, []string{"Z1"}) {
		t.Errorf("full address = %v, want Z1", got)
	}
	if built.listings.gotStreet != "123 Main St" || built.listings.gotZip != "77494" {
		t.Errorf("searched street %q zip %q", built.listings.gotStreet, built.listings.gotZip)
	}
	if recorder := built.do(http.MethodGet, "/agents/api/search?address=12", nil, "", true); recorder.Code != http.StatusBadRequest {
		t.Errorf("two characters = %d, want 400", recorder.Code)
	}
}

func TestListings_AddListRemove(t *testing.T) {
	built := newPortal(t)
	add := func(zpid string) int {
		return built.do(http.MethodPost, "/agents/api/listings", strings.NewReader(`{"zpid":"`+zpid+`"}`), "application/json", true).Code
	}
	if code := add("Z3"); code != http.StatusNoContent {
		t.Fatalf("add = %d", code)
	}
	if code := add("Z3"); code != http.StatusNoContent {
		t.Errorf("adding twice = %d, want 204", code)
	}
	if code := add("unknown"); code != http.StatusNotFound {
		t.Errorf("unknown zpid = %d, want 404", code)
	}
	if got := built.zpids(t, "/agents/api/listings"); !slices.Equal(got, []string{"Z3"}) {
		t.Errorf("listings = %v, want Z3 once", got)
	}
	if recorder := built.do(http.MethodDelete, "/agents/api/listings/Z3", nil, "", true); recorder.Code != http.StatusNoContent {
		t.Errorf("remove = %d", recorder.Code)
	}
	if got := built.zpids(t, "/agents/api/listings"); len(got) != 0 {
		t.Errorf("listings after remove = %v", got)
	}
}

// workbook builds a minimal .xlsx whose first sheet holds rows; each row is
// its cells, stored as shared strings.
func workbook(t *testing.T, rows ...[]string) []byte {
	t.Helper()
	var shared, sheetRows strings.Builder
	index := 0
	for rowNumber, cells := range rows {
		sheetRows.WriteString("<row>")
		for column, value := range cells {
			reference := string(rune('A'+column)) + string(rune('1'+rowNumber))
			sheetRows.WriteString(`<c r="` + reference + `" t="s"><v>` + string(rune('0'+index)) + `</v></c>`)
			shared.WriteString("<si><t>" + value + "</t></si>")
			index++
		}
		sheetRows.WriteString("</row>")
	}
	var buffer bytes.Buffer
	archive := zip.NewWriter(&buffer)
	parts := map[string]string{
		"xl/sharedStrings.xml":     `<sst xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main">` + shared.String() + `</sst>`,
		"xl/worksheets/sheet1.xml": `<worksheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main"><sheetData>` + sheetRows.String() + `</sheetData></worksheet>`,
	}
	for name, content := range parts {
		part, err := archive.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := part.Write([]byte(content)); err != nil {
			t.Fatal(err)
		}
	}
	if err := archive.Close(); err != nil {
		t.Fatal(err)
	}
	return buffer.Bytes()
}

func (p *portal) upload(t *testing.T, file []byte) *httptest.ResponseRecorder {
	t.Helper()
	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	part, err := form.CreateFormFile("file", "listings.xlsx")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := part.Write(file); err != nil {
		t.Fatal(err)
	}
	if err := form.Close(); err != nil {
		t.Fatal(err)
	}
	return p.do(http.MethodPost, "/agents/api/import", &body, form.FormDataContentType(), true)
}

func TestImport_AddsExactMatchesAndReportsTheRest(t *testing.T) {
	built := newPortal(t)
	recorder := built.upload(t, workbook(t,
		[]string{"Address", "Notes"},
		[]string{"9 oak ave, Austin, TX 78746", "second column is ignored"},
		[]string{"123 Main St"},
		[]string{"123 Main St, Dallas, TX 75252"},
		[]string{"1 Nowhere Rd"},
	))
	if recorder.Code != http.StatusOK {
		t.Fatalf("import = %d: %s", recorder.Code, recorder.Body.String())
	}
	var body importResponse
	if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body.Added != 2 {
		t.Errorf("added = %d, want 2 (Oak Ave and the Dallas Main St)", body.Added)
	}
	wantUnmatched := []unmatched{
		{Address: "123 Main St", Reason: reasonAmbiguous},
		{Address: "1 Nowhere Rd", Reason: reasonNotFound},
	}
	if !slices.Equal(body.Unmatched, wantUnmatched) {
		t.Errorf("unmatched = %+v, want %+v", body.Unmatched, wantUnmatched)
	}
	if got := built.zpids(t, "/agents/api/listings"); !slices.Equal(got, []string{"Z3", "Z2"}) {
		t.Errorf("listings = %v, want Z3 and Z2", got)
	}

	if notASheet := built.upload(t, []byte("address\n123 Main St")); notASheet.Code != http.StatusBadRequest {
		t.Errorf("a text file = %d, want 400", notASheet.Code)
	}
}

func TestCustomer_ScanTiesTheEmailToTheAgentsListings(t *testing.T) {
	built := newPortal(t)
	built.do(http.MethodPost, "/agents/api/listings", strings.NewReader(`{"zpid":"Z1"}`), "application/json", true)

	if page := built.do(http.MethodGet, "/a/"+built.key, nil, "", false); page.Code != http.StatusOK || !strings.Contains(page.Body.String(), `const BASE = "/a/"`) {
		t.Errorf("customer page = %d", page.Code)
	}
	agent := built.do(http.MethodGet, "/a/"+built.key+"/agent", nil, "", false)
	if agent.Code != http.StatusOK || !strings.Contains(agent.Body.String(), "Ann Agent") || strings.Contains(agent.Body.String(), "ann@example.com") {
		t.Errorf("agent = %d %s, want the name and not the email", agent.Code, agent.Body.String())
	}
	if unknown := built.do(http.MethodGet, "/a/nope/agent", nil, "", false); unknown.Code != http.StatusNotFound {
		t.Errorf("unknown QR = %d, want 404", unknown.Code)
	}

	signUp := func(email string) int {
		return built.do(http.MethodPost, "/a/"+built.key+"/clients", strings.NewReader(`{"email":"`+email+`"}`), "application/json", false).Code
	}
	if code := signUp("not an email"); code != http.StatusBadRequest {
		t.Errorf("bad email = %d, want 400", code)
	}
	if code := signUp(" Buyer@Example.com "); code != http.StatusNoContent {
		t.Fatalf("customer signup = %d", code)
	}
	favorites, _ := built.store.FavoriteIDs(context.Background(), "buyer@example.com")
	if !slices.Equal(favorites, []int64{1}) {
		t.Errorf("favorites = %v, want the agent's listing 1", favorites)
	}
}

func TestQR_IsAPNG(t *testing.T) {
	built := newPortal(t)
	recorder := built.do(http.MethodGet, "/agents/api/qr.png", nil, "", true)
	pngSignature := []byte{0x89, 'P', 'N', 'G'}
	if recorder.Code != http.StatusOK || !bytes.HasPrefix(recorder.Body.Bytes(), pngSignature) {
		t.Errorf("qr = %d, %d bytes", recorder.Code, recorder.Body.Len())
	}
}

func TestSplitAddress(t *testing.T) {
	for address, want := range map[string][2]string{
		"123 Main St":                    {"123 Main St", ""},
		" 123 Main St , Katy, TX 77494 ": {"123 Main St", "77494"},
		"12345 Main St":                  {"12345 Main St", ""},
		"12345 Main St, Katy TX":         {"12345 Main St", ""},
	} {
		if street, zip := splitAddress(address); street != want[0] || zip != want[1] {
			t.Errorf("splitAddress(%q) = %q, %q, want %q, %q", address, street, zip, want[0], want[1])
		}
	}
}
