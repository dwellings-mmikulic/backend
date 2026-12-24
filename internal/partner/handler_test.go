package partner

import (
	"context"
	"encoding/xml"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/dwellingtw/backend/internal/account"
	"github.com/dwellingtw/backend/internal/account/accounttest"
	"github.com/dwellingtw/backend/internal/property"
)

type fakeListings struct {
	listings  []property.Property
	gotFilter property.Filter
	calls     int
}

func (f *fakeListings) ListSyndication(_ context.Context, filter property.Filter) ([]property.Property, error) {
	f.calls++
	f.gotFilter = filter
	return f.listings, nil
}

func text(value string) *string { return &value }

// newPortal returns the portal's mux and the feed key of its one partner.
func newPortal(t *testing.T, listings Listings) (*http.ServeMux, string) {
	t.Helper()
	accounts := account.NewService(accounttest.NewStore())
	created, err := accounts.SignUp(context.Background(), account.KindPartner, "feeds@partner.example", "Partner", "a long password")
	if err != nil {
		t.Fatal(err)
	}
	handler := NewHandler(accounts, listings, "https://api.example.test", "https://dwellings.example", slog.New(slog.NewTextHandler(io.Discard, nil)))
	mux := http.NewServeMux()
	handler.Register(mux)
	return mux, created.PublicKey
}

func get(mux *http.ServeMux, target string) *httptest.ResponseRecorder {
	recorder := httptest.NewRecorder()
	mux.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, target, nil))
	return recorder
}

func TestFeed_IsMRSSOfTheFilteredListings(t *testing.T) {
	rendered := time.Date(2026, 11, 18, 21, 35, 0, 0, time.UTC)
	listings := &fakeListings{listings: []property.Property{{
		ZPID: "Z1", SalePrice: 1250000, Address: "5938 Example Trl", City: "Dallas", State: "TX", Zip: "75252",
		Bedrooms: 4, Bathrooms: 2.5, HomeSizeSqft: 3100,
		DetailURL: "https://www.zillow.com/homedetails/Z1", ImageURLs: []string{"https://cdn/z1.jpg"},
		VideoURL: "https://cdn/videos/z1.mp4", VideoDurationSecs: 42, VideoRenderedAt: &rendered,
		Details: property.Details{PropertyType: text("SINGLE_FAMILY"), Description: text("A & B <kitchen>")},
	}}}
	mux, key := newPortal(t, listings)
	recorder := get(mux, "/partners/feed.mrss?key="+key+"&city=Dallas&state=TX&zip=75252&property_type=SINGLE_FAMILY&min_price=300000&max_price=2000000&min_beds=3&min_baths=2")
	if recorder.Code != http.StatusOK {
		t.Fatalf("status %d: %s", recorder.Code, recorder.Body.String())
	}
	if contentType := recorder.Header().Get("Content-Type"); !strings.HasPrefix(contentType, "application/rss+xml") {
		t.Errorf("Content-Type = %q", contentType)
	}
	filter := listings.gotFilter
	if filter.City != "Dallas" || filter.State != "TX" || filter.Zip != "75252" || filter.PropertyType != "SINGLE_FAMILY" ||
		filter.MinPrice != 300000 || filter.MaxPrice != 2000000 || filter.MinBeds != 3 || filter.MinBaths != 2 {
		t.Errorf("filter = %+v", filter)
	}
	if filter.Limit != defaultFeedItems {
		t.Errorf("limit = %d, want the default %d", filter.Limit, defaultFeedItems)
	}

	var feed rss
	if err := xml.Unmarshal(recorder.Body.Bytes(), &feed); err != nil {
		t.Fatalf("the feed is not XML: %v\n%s", err, recorder.Body.String())
	}
	body := recorder.Body.String()
	for _, want := range []string{
		`<rss version="2.0" xmlns:media="http://search.yahoo.com/mrss/">`,
		`<guid isPermaLink="false">Z1</guid>`,
		`<title>5938 Example Trl, Dallas, TX 75252</title>`,
		`<link>https://www.zillow.com/homedetails/Z1</link>`,
		`$1,250,000 · 4 bd · 2.5 ba · 3,100 sqft`,
		`A &amp; B &lt;kitchen&gt;`,
		`<pubDate>Wed, 18 Nov 2026 21:35:00 +0000</pubDate>`,
		`<media:content url="https://cdn/videos/z1.mp4" type="video/mp4" medium="video" duration="42"></media:content>`,
		`<media:thumbnail url="https://cdn/z1.jpg"></media:thumbnail>`,
		`<media:category>SINGLE_FAMILY</media:category>`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("the feed lacks %s\n%s", want, body)
		}
	}
}

func TestFeed_NeedsAPartnersKeyAndValidFilters(t *testing.T) {
	listings := &fakeListings{}
	mux, key := newPortal(t, listings)
	for _, target := range []string{"/partners/feed.mrss", "/partners/feed.mrss?key=nope"} {
		if recorder := get(mux, target); recorder.Code != http.StatusUnauthorized {
			t.Errorf("GET %s = %d, want 401", target, recorder.Code)
		}
	}
	if listings.calls != 0 {
		t.Errorf("listings were read %d times without a valid key", listings.calls)
	}
	if recorder := get(mux, "/partners/feed.mrss?key="+key+"&min_price=cheap"); recorder.Code != http.StatusBadRequest {
		t.Errorf("bad filter = %d, want 400", recorder.Code)
	}
	if recorder := get(mux, "/partners/feed.mrss?key="+key+"&limit=5"); recorder.Code != http.StatusOK || listings.gotFilter.Limit != 5 {
		t.Errorf("limit=5: status %d, limit %d", recorder.Code, listings.gotFilter.Limit)
	}
	// No listing matches: still a valid, empty feed.
	if empty := get(mux, "/partners/feed.mrss?key="+key); !strings.Contains(empty.Body.String(), "<channel>") || strings.Contains(empty.Body.String(), "<item>") {
		t.Errorf("empty feed = %s", empty.Body.String())
	}
}

func TestPage_CallsThisServer(t *testing.T) {
	mux, _ := newPortal(t, &fakeListings{})
	recorder := get(mux, "/partners/")
	if recorder.Code != http.StatusOK || !strings.Contains(recorder.Body.String(), `const API_BASE = "https://api.example.test";`) {
		t.Errorf("page = %d, API base not filled in", recorder.Code)
	}
}

func TestGroupThousands(t *testing.T) {
	for number, want := range map[int64]string{0: "0", 999: "999", 1000: "1,000", 1250000: "1,250,000"} {
		if got := groupThousands(number); got != want {
			t.Errorf("groupThousands(%d) = %q, want %q", number, got, want)
		}
	}
}
