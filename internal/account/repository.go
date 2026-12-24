package account

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

// uniqueViolation is the PostgreSQL error code for a broken UNIQUE constraint.
const uniqueViolation = "23505"

const accountColumns = `a.id, a.kind, a.email, a.name, a.public_key, a.password_hash, a.created_at`

// Repository is the PostgreSQL Store.
type Repository struct {
	pool *pgxpool.Pool
}

// NewRepository creates a Repository.
func NewRepository(pool *pgxpool.Pool) *Repository {
	return &Repository{pool: pool}
}

// Create implements Store.
func (r *Repository) Create(ctx context.Context, account *Account) error {
	const q = `
INSERT INTO accounts (kind, email, name, public_key, password_hash)
VALUES ($1, $2, $3, $4, $5)
RETURNING id, created_at`
	row := r.pool.QueryRow(ctx, q, account.Kind, account.Email, account.Name, account.PublicKey, account.PasswordHash)
	err := row.Scan(&account.ID, &account.CreatedAt)
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == uniqueViolation {
		return ErrEmailTaken
	}
	if err != nil {
		return fmt.Errorf("create account: %w", err)
	}
	return nil
}

// ByEmail implements Store.
func (r *Repository) ByEmail(ctx context.Context, email string) (*Account, error) {
	return r.one(ctx, `SELECT `+accountColumns+` FROM accounts a WHERE a.email = $1`, email)
}

// ByPublicKey implements Store.
func (r *Repository) ByPublicKey(ctx context.Context, kind Kind, publicKey string) (*Account, error) {
	return r.one(ctx, `SELECT `+accountColumns+` FROM accounts a WHERE a.kind = $1 AND a.public_key = $2`, kind, publicKey)
}

// CreateSession implements Store.
func (r *Repository) CreateSession(ctx context.Context, tokenHash []byte, accountID int64, expiresAt time.Time) error {
	const q = `INSERT INTO account_sessions (token_hash, account_id, expires_at) VALUES ($1, $2, $3)`
	if _, err := r.pool.Exec(ctx, q, tokenHash, accountID, expiresAt); err != nil {
		return fmt.Errorf("create session: %w", err)
	}
	return nil
}

// BySession implements Store.
func (r *Repository) BySession(ctx context.Context, tokenHash []byte, now time.Time) (*Account, error) {
	const q = `SELECT ` + accountColumns + `
  FROM account_sessions s JOIN accounts a ON a.id = s.account_id
 WHERE s.token_hash = $1 AND s.expires_at > $2`
	return r.one(ctx, q, tokenHash, now)
}

// DeleteSession implements Store.
func (r *Repository) DeleteSession(ctx context.Context, tokenHash []byte) error {
	if _, err := r.pool.Exec(ctx, `DELETE FROM account_sessions WHERE token_hash = $1`, tokenHash); err != nil {
		return fmt.Errorf("delete session: %w", err)
	}
	return nil
}

func (r *Repository) one(ctx context.Context, query string, args ...any) (*Account, error) {
	var found Account
	err := r.pool.QueryRow(ctx, query, args...).Scan(
		&found.ID, &found.Kind, &found.Email, &found.Name, &found.PublicKey, &found.PasswordHash, &found.CreatedAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("read account: %w", err)
	}
	return &found, nil
}
