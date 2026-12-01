// Package accounts creates and looks up user accounts in the database,
// applying the rules of package auth (docs/SPEC.md §2).
package accounts

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/shoui000/ruboxd/internal/auth"
	"github.com/shoui000/ruboxd/internal/clock"
	"github.com/shoui000/ruboxd/internal/db"
	"github.com/shoui000/ruboxd/internal/db/dbq"
)

// Roles (users.role).
const (
	RoleAdmin = "admin"
	RoleUser  = "user"
)

// ErrUsernameTaken means another account already has the username,
// ignoring case.
var ErrUsernameTaken = errors.New("username is already taken")

// Store creates and reads accounts.
type Store struct {
	db     *sql.DB
	clock  clock.Clock
	hasher auth.Hasher

	// InviteTTL is how long new invites last; zero means DefaultInviteTTL.
	InviteTTL time.Duration
}

// NewStore returns a Store that hashes passwords with h.
func NewStore(conn *sql.DB, clk clock.Clock, h auth.Hasher) *Store {
	return &Store{db: conn, clock: clk, hasher: h}
}

// CreateAdmin creates an admin account, as `ruboxd createadmin` does. The
// username is normalized and both fields are validated (auth errors are
// returned as is, wrapped); a taken username returns ErrUsernameTaken.
func (s *Store) CreateAdmin(ctx context.Context, username, password string) (dbq.User, error) {
	u := auth.NormalizeUsername(username)
	if err := auth.ValidateUsername(u); err != nil {
		return dbq.User{}, fmt.Errorf("create admin: %w", err)
	}
	hash, err := s.hasher.Hash(password)
	if err != nil {
		return dbq.User{}, fmt.Errorf("create admin %s: %w", u, err)
	}
	q := dbq.New(s.db)
	_, err = q.CreateUser(ctx, dbq.CreateUserParams{
		Username:     u,
		PasswordHash: hash,
		Role:         RoleAdmin,
		CreatedAt:    s.clock.Now().UTC(),
	})
	if db.IsUniqueViolation(err) {
		return dbq.User{}, fmt.Errorf("create admin %s: %w", u, ErrUsernameTaken)
	}
	if err != nil {
		return dbq.User{}, fmt.Errorf("create admin %s: %w", u, err)
	}
	return s.ByUsername(ctx, u)
}

// ByUsername returns the account with username (normalized first), or an
// error wrapping sql.ErrNoRows if there is none.
func (s *Store) ByUsername(ctx context.Context, username string) (dbq.User, error) {
	u := auth.NormalizeUsername(username)
	user, err := dbq.New(s.db).GetUserByUsername(ctx, u)
	if err != nil {
		return dbq.User{}, fmt.Errorf("get user %s: %w", u, err)
	}
	return user, nil
}

// ByID returns the account with id, or an error wrapping sql.ErrNoRows.
func (s *Store) ByID(ctx context.Context, id int64) (dbq.User, error) {
	user, err := dbq.New(s.db).GetUserByID(ctx, id)
	if err != nil {
		return dbq.User{}, fmt.Errorf("get user %d: %w", id, err)
	}
	return user, nil
}
