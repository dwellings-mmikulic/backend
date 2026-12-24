// Package accounttest holds an in-memory account.Store for tests.
package accounttest

import (
	"context"
	"sync"
	"time"

	"github.com/dwellingtw/backend/internal/account"
)

type session struct {
	accountID int64
	expiresAt time.Time
}

// Store is an in-memory account.Store.
type Store struct {
	mu       sync.Mutex
	accounts []*account.Account
	sessions map[string]session
}

// NewStore creates an empty Store.
func NewStore() *Store {
	return &Store{sessions: map[string]session{}}
}

// Create implements account.Store.
func (s *Store) Create(_ context.Context, created *account.Account) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, existing := range s.accounts {
		if existing.Email == created.Email {
			return account.ErrEmailTaken
		}
	}
	created.ID = int64(len(s.accounts) + 1)
	stored := *created
	s.accounts = append(s.accounts, &stored)
	return nil
}

// ByEmail implements account.Store.
func (s *Store) ByEmail(_ context.Context, email string) (*account.Account, error) {
	return s.find(func(candidate *account.Account) bool { return candidate.Email == email })
}

// ByPublicKey implements account.Store.
func (s *Store) ByPublicKey(_ context.Context, kind account.Kind, publicKey string) (*account.Account, error) {
	return s.find(func(candidate *account.Account) bool {
		return candidate.Kind == kind && candidate.PublicKey == publicKey
	})
}

// CreateSession implements account.Store.
func (s *Store) CreateSession(_ context.Context, tokenHash []byte, accountID int64, expiresAt time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sessions[string(tokenHash)] = session{accountID: accountID, expiresAt: expiresAt}
	return nil
}

// BySession implements account.Store.
func (s *Store) BySession(_ context.Context, tokenHash []byte, now time.Time) (*account.Account, error) {
	s.mu.Lock()
	open, ok := s.sessions[string(tokenHash)]
	s.mu.Unlock()
	if !ok || !open.expiresAt.After(now) {
		return nil, account.ErrNotFound
	}
	return s.find(func(candidate *account.Account) bool { return candidate.ID == open.accountID })
}

// DeleteSession implements account.Store.
func (s *Store) DeleteSession(_ context.Context, tokenHash []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.sessions, string(tokenHash))
	return nil
}

func (s *Store) find(matches func(*account.Account) bool) (*account.Account, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, candidate := range s.accounts {
		if matches(candidate) {
			found := *candidate
			return &found, nil
		}
	}
	return nil, account.ErrNotFound
}
