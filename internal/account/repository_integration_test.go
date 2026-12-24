package account_test

import (
	"context"
	"errors"
	"os"
	"strconv"
	"testing"
	"time"

	"github.com/dwellingtw/backend/internal/account"
	"github.com/dwellingtw/backend/internal/db"
)

// Skipped unless TEST_DATABASE_URL points at a database it may write to.
func TestRepository_Integration(t *testing.T) {
	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		t.Skip("set TEST_DATABASE_URL to run the account repository integration test")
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
	email := "it-" + strconv.FormatInt(time.Now().UnixNano(), 36) + "@example.com"
	t.Cleanup(func() { pool.Exec(ctx, `DELETE FROM accounts WHERE email = $1`, email) })

	service := account.NewService(account.NewRepository(pool))
	created, err := service.SignUp(ctx, account.KindPartner, email, "Partner", "a long password")
	if err != nil {
		t.Fatal(err)
	}
	if created.ID == 0 || created.CreatedAt.IsZero() {
		t.Errorf("created = %+v", created)
	}
	if _, err := service.SignUp(ctx, account.KindAgent, email, "Again", "a long password"); !errors.Is(err, account.ErrEmailTaken) {
		t.Errorf("duplicate email: err = %v, want ErrEmailTaken", err)
	}

	if found, err := service.ByPublicKey(ctx, account.KindPartner, created.PublicKey); err != nil || found.ID != created.ID {
		t.Errorf("by public key = %+v %v", found, err)
	}
	if _, err := service.ByPublicKey(ctx, account.KindAgent, created.PublicKey); !errors.Is(err, account.ErrNotFound) {
		t.Errorf("a partner's key as an agent's: err = %v", err)
	}

	_, token, err := service.LogIn(ctx, account.KindPartner, email, "a long password")
	if err != nil {
		t.Fatal(err)
	}
	if found, err := service.BySession(ctx, account.KindPartner, token); err != nil || found.Email != email {
		t.Errorf("by session = %+v %v", found, err)
	}
	// An expired session is no login.
	if _, err := pool.Exec(ctx, `UPDATE account_sessions SET expires_at = now() - interval '1 minute' WHERE account_id = $1`, created.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := service.BySession(ctx, account.KindPartner, token); !errors.Is(err, account.ErrNotFound) {
		t.Errorf("expired session: err = %v", err)
	}
	if err := service.LogOut(ctx, token); err != nil {
		t.Errorf("logout: %v", err)
	}
}
