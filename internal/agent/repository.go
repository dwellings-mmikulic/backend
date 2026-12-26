package agent

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Repository is the PostgreSQL Store.
type Repository struct {
	pool *pgxpool.Pool
}

// NewRepository creates a Repository.
func NewRepository(pool *pgxpool.Pool) *Repository {
	return &Repository{pool: pool}
}

// AddListing implements Store.
func (r *Repository) AddListing(ctx context.Context, accountID, propertyID int64) error {
	const q = `INSERT INTO agent_listings (account_id, property_id) VALUES ($1, $2) ON CONFLICT DO NOTHING`
	if _, err := r.pool.Exec(ctx, q, accountID, propertyID); err != nil {
		return fmt.Errorf("add agent listing: %w", err)
	}
	return nil
}

// RemoveListing implements Store.
func (r *Repository) RemoveListing(ctx context.Context, accountID int64, zpid string) error {
	const q = `
DELETE FROM agent_listings
 WHERE account_id = $1 AND property_id = (SELECT id FROM properties WHERE zpid = $2)`
	if _, err := r.pool.Exec(ctx, q, accountID, zpid); err != nil {
		return fmt.Errorf("remove agent listing: %w", err)
	}
	return nil
}

// ListingIDs implements Store.
func (r *Repository) ListingIDs(ctx context.Context, accountID int64) ([]int64, error) {
	const q = `SELECT property_id FROM agent_listings WHERE account_id = $1`
	return r.ids(ctx, q, accountID)
}

// AddClient implements Store.
func (r *Repository) AddClient(ctx context.Context, accountID int64, email string) error {
	const q = `INSERT INTO agent_clients (email, account_id) VALUES ($1, $2) ON CONFLICT DO NOTHING`
	if _, err := r.pool.Exec(ctx, q, email, accountID); err != nil {
		return fmt.Errorf("add agent client: %w", err)
	}
	return nil
}

// FavoriteIDs implements Store.
func (r *Repository) FavoriteIDs(ctx context.Context, email string) ([]int64, error) {
	const q = `
SELECT DISTINCT l.property_id
  FROM agent_clients c JOIN agent_listings l ON l.account_id = c.account_id
 WHERE c.email = $1`
	return r.ids(ctx, q, email)
}

func (r *Repository) ids(ctx context.Context, query string, arg any) ([]int64, error) {
	rows, err := r.pool.Query(ctx, query, arg)
	if err != nil {
		return nil, fmt.Errorf("agent listing ids: %w", err)
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[int64])
	if err != nil {
		return nil, fmt.Errorf("agent listing ids: %w", err)
	}
	return ids, nil
}
