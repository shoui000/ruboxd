package accounts

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/shoui000/ruboxd/internal/auth"
	"github.com/shoui000/ruboxd/internal/db/dbq"
)

// ErrBadCredentials is the only answer to a wrong username or password: the
// page never says which of the two was wrong (SPEC §2).
var ErrBadCredentials = errors.New("wrong username or password")

// Authenticate checks a sign-in. A missing or malformed username spends the
// same bcrypt time as a real check, so timing does not reveal which
// usernames exist. A banned user gets ErrBanned, but only after the right
// password, so the ban is not revealed to anyone else. A hash made with an
// older cost is replaced with one at the current cost.
func (s *Store) Authenticate(ctx context.Context, username, password string) (dbq.User, error) {
	u := auth.NormalizeUsername(username)
	if auth.ValidateUsername(u) != nil {
		s.hasher.CheckMissing(password)
		return dbq.User{}, ErrBadCredentials
	}
	q := dbq.New(s.db)
	user, err := q.GetUserByUsername(ctx, u)
	if errors.Is(err, sql.ErrNoRows) {
		s.hasher.CheckMissing(password)
		return dbq.User{}, ErrBadCredentials
	}
	if err != nil {
		return dbq.User{}, fmt.Errorf("authenticate %s: %w", u, err)
	}
	ok, err := s.hasher.Check(user.PasswordHash, password)
	if err != nil {
		return dbq.User{}, fmt.Errorf("authenticate %s: %w", u, err)
	}
	if !ok {
		return dbq.User{}, ErrBadCredentials
	}
	if user.BannedAt.Valid {
		return dbq.User{}, ErrBanned
	}
	if s.hasher.NeedsRehash(user.PasswordHash) {
		// A password that fails today's rules keeps its old hash; the
		// sign-in still works.
		if hash, err := s.hasher.Hash(password); err == nil {
			if err := q.UpdateUserPasswordHash(ctx, dbq.UpdateUserPasswordHashParams{PasswordHash: hash, ID: user.ID}); err != nil {
				return dbq.User{}, fmt.Errorf("authenticate %s: rehash: %w", u, err)
			}
			user.PasswordHash = hash
		}
	}
	return user, nil
}
