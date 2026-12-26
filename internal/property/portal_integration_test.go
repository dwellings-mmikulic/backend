package property

import (
	"context"
	"os"
	"strconv"
	"testing"
	"time"

	"github.com/dwellingtw/backend/internal/db"
)

// Skipped unless TEST_DATABASE_URL points at a database it may write to.
func TestPortalQueries_Integration(t *testing.T) {
	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		t.Skip("set TEST_DATABASE_URL to run the portal queries integration test")
	}
	ctx := context.Background()
	pool, err := db.Connect(ctx, url, 4)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	t.Cleanup(pool.Close)
	if err := db.Migrate(ctx, pool); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	unique := strconv.FormatInt(time.Now().UnixNano(), 36)
	prefix := zpidPrefix + "portal-" + unique + "-"
	t.Cleanup(func() { pool.Exec(ctx, `DELETE FROM properties WHERE zpid LIKE $1`, prefix+"%") })
	repo := NewRepository(pool)

	// The street carries the run's unique text so other rows never match.
	street := unique + " Main_St"
	add := func(name, address, zip, status string, price int64) int64 {
		t.Helper()
		listing := &Property{
			ZPID: prefix + name, Address: address, City: "Katy", State: "TX", Zip: zip,
			SalePrice: price, Bedrooms: 3, Bathrooms: 2, DetailURL: "https://zillow.example/" + name,
			ImageURLs: []string{"https://cdn/" + name + ".jpg"},
		}
		if err := repo.Upsert(ctx, listing); err != nil {
			t.Fatal(err)
		}
		const ready = `
UPDATE properties SET video_status = $2, video_url = 'https://cdn/v.mp4', video_rendered_at = now(),
       video_duration_secs = 40, description = 'Nice'
 WHERE zpid = $1 RETURNING id`
		var id int64
		if err := pool.QueryRow(ctx, ready, prefix+name, status).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	katy := add("katy", street, "77494", "ready", 450000)
	dallas := add("dallas", street, "75252", "ready", 900000)
	add("pending", street, "77494", "pending", 450000)
	// "_" in the search text is literal: this row must not match "Main_St".
	add("other", unique+" MainXSt", "77494", "ready", 450000)

	names := func(found []Property) []string {
		var out []string
		for _, listing := range found {
			out = append(out, listing.ZPID[len(prefix):])
		}
		return out
	}
	equal := func(what string, got []Property, want ...string) {
		t.Helper()
		gotNames := names(got)
		if len(gotNames) != len(want) {
			t.Fatalf("%s = %v, want %v", what, gotNames, want)
		}
		for index := range want {
			if gotNames[index] != want[index] {
				t.Fatalf("%s = %v, want %v", what, gotNames, want)
			}
		}
	}

	found, err := repo.SearchByAddress(ctx, unique+" main_", "", 10)
	if err != nil {
		t.Fatal(err)
	}
	equal("prefix search, any case, published only", found, "katy", "dallas")

	found, err = repo.SearchByAddress(ctx, unique+" main", "75252", 10)
	if err != nil {
		t.Fatal(err)
	}
	equal("prefix search in one ZIP", found, "dallas")

	found, err = repo.FindByAddress(ctx, unique+" MAIN_ST", "", 10)
	if err != nil {
		t.Fatal(err)
	}
	equal("exact address", found, "katy", "dallas")

	if found, err = repo.FindByAddress(ctx, unique+" main", "", 10); err != nil || len(found) != 0 {
		t.Fatalf("exact match of a prefix = %v %v, want nothing", names(found), err)
	}

	found, err = repo.ListByIDs(ctx, []int64{katy, dallas})
	if err != nil {
		t.Fatal(err)
	}
	if len(found) != 2 || found[0].ImageURLs[0] == "" {
		t.Fatalf("by ids = %+v", found)
	}
	if found, err = repo.ListByIDs(ctx, nil); err != nil || found != nil {
		t.Fatalf("no ids = %v %v", found, err)
	}

	feed, err := repo.ListSyndication(ctx, Filter{Zip: "75252", MinPrice: 800000, Limit: 5})
	if err != nil {
		t.Fatal(err)
	}
	var ours []Property
	for _, listing := range feed {
		if len(listing.ZPID) > len(prefix) && listing.ZPID[:len(prefix)] == prefix {
			ours = append(ours, listing)
		}
	}
	equal("syndication filter", ours, "dallas")
	one := ours[0]
	if one.DetailURL == "" || one.VideoURL == "" || one.VideoDurationSecs != 40 || one.VideoRenderedAt == nil ||
		one.Description == nil || *one.Description != "Nice" {
		t.Errorf("syndication row lacks feed fields: %+v", one)
	}
}
