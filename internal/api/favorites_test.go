package api

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/dwellingtw/backend/internal/property"
)

type fakeFavorites struct {
	ids      []int64
	gotEmail string
	gotIDs   []int64
	listings []property.Property
}

func (f *fakeFavorites) FavoriteIDs(_ context.Context, email string) ([]int64, error) {
	f.gotEmail = email
	return f.ids, nil
}

func (f *fakeFavorites) ListByIDs(_ context.Context, ids []int64) ([]property.Property, error) {
	f.gotIDs = ids
	return f.listings, nil
}

func serveFavorites(favorites *fakeFavorites, target string) *httptest.ResponseRecorder {
	publicAPI := New(&fakeRepo{}, nil, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if favorites != nil {
		publicAPI.SetFavorites(favorites, favorites)
	}
	mux := http.NewServeMux()
	publicAPI.Register(mux)
	recorder := httptest.NewRecorder()
	mux.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, target, nil))
	return recorder
}

func TestFavorites_ListsTheAgentsListingsForAnEmail(t *testing.T) {
	favorites := &fakeFavorites{ids: []int64{7}, listings: []property.Property{sampleProp("Z7", 7)}}
	recorder := serveFavorites(favorites, "/api/v1/favorites?email=%20Buyer@Example.com")
	if recorder.Code != http.StatusOK {
		t.Fatalf("status %d: %s", recorder.Code, recorder.Body.String())
	}
	if favorites.gotEmail != "buyer@example.com" || len(favorites.gotIDs) != 1 || favorites.gotIDs[0] != 7 {
		t.Errorf("looked up %q, ids %v", favorites.gotEmail, favorites.gotIDs)
	}
	var body listResponse
	if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body.Total != 1 || len(body.Results) != 1 || body.Results[0].ZPID != "Z7" {
		t.Errorf("body = %s", recorder.Body.String())
	}
	if recorder.Header().Get("Cache-Control") != "no-store" {
		t.Errorf("Cache-Control = %q", recorder.Header().Get("Cache-Control"))
	}
}

func TestFavorites_EmptyAndMissingEmail(t *testing.T) {
	// An email tied to no agent gets an empty list, not null.
	recorder := serveFavorites(&fakeFavorites{}, "/api/v1/favorites?email=nobody@example.com")
	var body map[string]json.RawMessage
	_ = json.Unmarshal(recorder.Body.Bytes(), &body)
	if recorder.Code != http.StatusOK || string(body["results"]) != "[]" {
		t.Errorf("status %d body %s", recorder.Code, recorder.Body.String())
	}
	if missing := serveFavorites(&fakeFavorites{}, "/api/v1/favorites"); missing.Code != http.StatusBadRequest {
		t.Errorf("no email = %d, want 400", missing.Code)
	}
	if unmounted := serveFavorites(nil, "/api/v1/favorites?email=a@b.co"); unmounted.Code != http.StatusNotFound {
		t.Errorf("without a favorites source = %d, want 404", unmounted.Code)
	}
}
