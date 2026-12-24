// Command create-partner creates a syndication partner's account for the
// partner portal (/partners/). Partners cannot sign up themselves. It prints
// the generated password once, and the feed key the partner's MRSS URLs
// carry. Reads DATABASE_URL from the environment.
//
//	-email E   the partner's login email (required)
//	-name N    the partner's name, e.g. "Local Now" (required)
package main

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"flag"
	"fmt"
	"log"
	"os"

	"github.com/dwellingtw/backend/internal/account"
	"github.com/dwellingtw/backend/internal/db"
)

const (
	// toolMaxConns keeps the tool small next to the fleet's pools.
	toolMaxConns = 2
	// passwordBytes of randomness give a 24-character password.
	passwordBytes = 18
)

func main() {
	email := flag.String("email", "", "the partner's login email")
	name := flag.String("name", "", "the partner's name")
	flag.Parse()
	if *email == "" || *name == "" {
		flag.Usage()
		os.Exit(2)
	}
	if err := run(context.Background(), *email, *name); err != nil {
		log.Fatal(err)
	}
}

func run(ctx context.Context, email, name string) error {
	databaseURL := os.Getenv("DATABASE_URL")
	if databaseURL == "" {
		return fmt.Errorf("DATABASE_URL is not set")
	}
	pool, err := db.Connect(ctx, databaseURL, toolMaxConns)
	if err != nil {
		return fmt.Errorf("connect: %w", err)
	}
	defer pool.Close()
	if err := db.Migrate(ctx, pool); err != nil {
		return fmt.Errorf("migrate: %w", err)
	}

	raw := make([]byte, passwordBytes)
	if _, err := rand.Read(raw); err != nil {
		return fmt.Errorf("generate password: %w", err)
	}
	password := base64.RawURLEncoding.EncodeToString(raw)

	accounts := account.NewService(account.NewRepository(pool))
	created, err := accounts.SignUp(ctx, account.KindPartner, email, name, password)
	if err != nil {
		return err
	}
	fmt.Printf("partner:  %s\nemail:    %s\npassword: %s\nfeed key: %s\n", created.Name, created.Email, password, created.PublicKey)
	return nil
}
