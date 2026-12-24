// Package account holds the logins of the two portals: real-estate agents,
// who sign up themselves, and syndication partners, whom we create with
// cmd/create-partner. An account logs in with an email and a password and is
// then recognised by a session cookie.
package account

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/mail"
	"strings"
	"time"
)

// Kind says which portal an account belongs to.
type Kind string

const (
	KindAgent   Kind = "agent"
	KindPartner Kind = "partner"
)

const (
	// MinPasswordLength is the shortest password an account may have.
	MinPasswordLength = 8
	// SessionLifetime is how long a login lasts.
	SessionLifetime = 30 * 24 * time.Hour

	sessionTokenBytes = 32
	publicKeyBytes    = 16
)

var (
	// ErrEmailTaken means an account with that email already exists.
	ErrEmailTaken = errors.New("an account with that email already exists")
	// ErrNotFound means no such account or session.
	ErrNotFound = errors.New("account not found")
	// ErrBadCredentials means the email or the password is wrong.
	ErrBadCredentials = errors.New("wrong email or password")
	// ErrInvalid wraps a signup field that was rejected; its text is the
	// public message.
	ErrInvalid = errors.New("invalid account")
)

// Account is one accounts row.
type Account struct {
	ID    int64
	Kind  Kind
	Email string
	Name  string
	// PublicKey is the random string that names the account in URLs handed
	// to others: a partner's feed key, an agent's QR code.
	PublicKey    string
	PasswordHash string
	CreatedAt    time.Time
}

// Store persists accounts and sessions.
type Store interface {
	// Create inserts the account and fills in its ID; ErrEmailTaken when the
	// email is in use.
	Create(ctx context.Context, account *Account) error
	// ByEmail returns the account with that email, or ErrNotFound.
	ByEmail(ctx context.Context, email string) (*Account, error)
	// ByPublicKey returns the account of that kind with that key, or ErrNotFound.
	ByPublicKey(ctx context.Context, kind Kind, publicKey string) (*Account, error)
	// CreateSession stores a session under the hash of its token.
	CreateSession(ctx context.Context, tokenHash []byte, accountID int64, expiresAt time.Time) error
	// BySession returns the account of an unexpired session, or ErrNotFound.
	BySession(ctx context.Context, tokenHash []byte, now time.Time) (*Account, error)
	// DeleteSession removes a session; a missing one is not an error.
	DeleteSession(ctx context.Context, tokenHash []byte) error
}

// Service creates accounts and logs them in.
type Service struct {
	store Store
	now   func() time.Time
}

// NewService creates a Service.
func NewService(store Store) *Service {
	return &Service{store: store, now: time.Now}
}

// SignUp creates an account. The email is stored trimmed and lower-cased.
func (s *Service) SignUp(ctx context.Context, kind Kind, email, name, password string) (*Account, error) {
	email = NormalizeEmail(email)
	name = strings.TrimSpace(name)
	if _, err := mail.ParseAddress(email); err != nil || strings.ContainsAny(email, " <>") {
		return nil, fmt.Errorf("%w: enter a valid email address", ErrInvalid)
	}
	if name == "" {
		return nil, fmt.Errorf("%w: enter a name", ErrInvalid)
	}
	if len(password) < MinPasswordLength {
		return nil, fmt.Errorf("%w: the password must have at least %d characters", ErrInvalid, MinPasswordLength)
	}
	passwordHash, err := HashPassword(password)
	if err != nil {
		return nil, err
	}
	publicKey, err := randomHex(publicKeyBytes)
	if err != nil {
		return nil, err
	}
	created := &Account{Kind: kind, Email: email, Name: name, PublicKey: publicKey, PasswordHash: passwordHash}
	if err := s.store.Create(ctx, created); err != nil {
		return nil, err
	}
	return created, nil
}

// LogIn checks the password of the account of that kind and opens a session.
// It returns the session token for the cookie. An unknown email, an account
// of the other kind and a wrong password all give ErrBadCredentials.
func (s *Service) LogIn(ctx context.Context, kind Kind, email, password string) (*Account, string, error) {
	found, err := s.store.ByEmail(ctx, NormalizeEmail(email))
	if errors.Is(err, ErrNotFound) {
		return nil, "", ErrBadCredentials
	}
	if err != nil {
		return nil, "", err
	}
	if found.Kind != kind || !VerifyPassword(password, found.PasswordHash) {
		return nil, "", ErrBadCredentials
	}
	token, err := randomHex(sessionTokenBytes)
	if err != nil {
		return nil, "", err
	}
	expiresAt := s.now().Add(SessionLifetime)
	if err := s.store.CreateSession(ctx, hashToken(token), found.ID, expiresAt); err != nil {
		return nil, "", err
	}
	return found, token, nil
}

// LogOut ends the session with that token.
func (s *Service) LogOut(ctx context.Context, token string) error {
	return s.store.DeleteSession(ctx, hashToken(token))
}

// BySession returns the account of that kind logged in with token, or
// ErrNotFound.
func (s *Service) BySession(ctx context.Context, kind Kind, token string) (*Account, error) {
	if token == "" {
		return nil, ErrNotFound
	}
	found, err := s.store.BySession(ctx, hashToken(token), s.now())
	if err != nil {
		return nil, err
	}
	if found.Kind != kind {
		return nil, ErrNotFound
	}
	return found, nil
}

// ByPublicKey returns the account of that kind with that public key, or
// ErrNotFound.
func (s *Service) ByPublicKey(ctx context.Context, kind Kind, publicKey string) (*Account, error) {
	if publicKey == "" {
		return nil, ErrNotFound
	}
	return s.store.ByPublicKey(ctx, kind, publicKey)
}

// NormalizeEmail trims and lower-cases an email address, the form every
// email is stored and looked up in.
func NormalizeEmail(email string) string {
	return strings.ToLower(strings.TrimSpace(email))
}

// hashToken is what is stored for a session token, so a leaked table holds
// no usable cookie.
func hashToken(token string) []byte {
	sum := sha256.Sum256([]byte(token))
	return sum[:]
}

func randomHex(byteCount int) (string, error) {
	raw := make([]byte, byteCount)
	if _, err := rand.Read(raw); err != nil {
		return "", fmt.Errorf("random bytes: %w", err)
	}
	return hex.EncodeToString(raw), nil
}
