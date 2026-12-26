package agent

import (
	"context"
	"os"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/dwellingtw/backend/internal/account"
	"github.com/dwellingtw/backend/internal/db"
	"github.com/dwellingtw/backend/internal/property"
)

// Skipped unless TEST_DATABASE_URL points at a database it may write to.
func TestRepository_Integration(t *testing.T) {
	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		t.Skip("set TEST_DATABASE_URL to run the agent repository integration test")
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
	zpidPrefix := "it-agent-" + unique + "-"
	emailSuffix := "-" + unique + "@example.com"
	t.Cleanup(func() {
		pool.Exec(ctx, `DELETE FROM accounts WHERE email LIKE $1`, "%"+emailSuffix)
		pool.Exec(ctx, `DELETE FROM properties WHERE zpid LIKE $1`, zpidPrefix+"%")
	})

	accounts := account.NewService(account.NewRepository(pool))
	signUp := func(name string) int64 {
		t.Helper()
		created, err := accounts.SignUp(ctx, account.KindAgent, name+emailSuffix, name, "a long password")
		if err != nil {
			t.Fatal(err)
		}
		return created.ID
	}
	properties := property.NewRepository(pool)
	addProperty := func(name string) int64 {
		t.Helper()
		if err := properties.Upsert(ctx, &property.Property{ZPID: zpidPrefix + name, Address: name, ImageURLs: []string{"https://cdn/x.jpg"}}); err != nil {
			t.Fatal(err)
		}
		var id int64
		if err := pool.QueryRow(ctx, `SELECT id FROM properties WHERE zpid = $1`, zpidPrefix+name).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	ann, bob := signUp("ann"), signUp("bob")
	first, second, third := addProperty("first"), addProperty("second"), addProperty("third")

	repo := NewRepository(pool)
	for _, added := range [][2]int64{{ann, first}, {ann, second}, {ann, first}, {bob, second}, {bob, third}} {
		if err := repo.AddListing(ctx, added[0], added[1]); err != nil {
			t.Fatal(err)
		}
	}
	sorted := func(ids []int64, err error) []int64 {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		slices.Sort(ids)
		return ids
	}
	if got := sorted(repo.ListingIDs(ctx, ann)); !slices.Equal(got, []int64{first, second}) {
		t.Errorf("ann's listings = %v, want %v", got, []int64{first, second})
	}

	buyer := "buyer" + emailSuffix
	if got := sorted(repo.FavoriteIDs(ctx, buyer)); len(got) != 0 {
		t.Errorf("favorites before any scan = %v", got)
	}
	for _, agentID := range []int64{ann, ann, bob} {
		if err := repo.AddClient(ctx, agentID, buyer); err != nil {
			t.Fatal(err)
		}
	}
	// Both agents list "second": it is one favorite.
	if got := sorted(repo.FavoriteIDs(ctx, buyer)); !slices.Equal(got, []int64{first, second, third}) {
		t.Errorf("favorites = %v, want %v", got, []int64{first, second, third})
	}

	if err := repo.RemoveListing(ctx, ann, zpidPrefix+"first"); err != nil {
		t.Fatal(err)
	}
	if got := sorted(repo.ListingIDs(ctx, ann)); !slices.Equal(got, []int64{second}) {
		t.Errorf("ann's listings after remove = %v", got)
	}
	// Removing from ann leaves bob's copy of "second" alone.
	if err := repo.RemoveListing(ctx, ann, zpidPrefix+"second"); err != nil {
		t.Fatal(err)
	}
	if got := sorted(repo.ListingIDs(ctx, bob)); !slices.Equal(got, []int64{second, third}) {
		t.Errorf("bob's listings = %v", got)
	}
}
