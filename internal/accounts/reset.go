package accounts

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"errors"
	"fmt"
	"time"

	"github.com/shoui000/ruboxd/internal/auth"
	"github.com/shoui000/ruboxd/internal/db/dbq"
)

// PasswordResetTTL is how long a password reset link works (SPEC §2).
const PasswordResetTTL = 24 * time.Hour

// Password reset errors. The web layer maps them to messages in Portuguese.
var (
	ErrResetInvalid = errors.New("password reset link does not exist")
	ErrResetExpired = errors.New("password reset link expired")
	ErrResetUsed    = errors.New("password reset link was already used")
	ErrResetAdmin   = errors.New("an admin's reset link comes only from the command line")
)

// PasswordReset is a checked reset link.
type PasswordReset struct {
	ID       int64
	UserID   int64
	Username string
}

// CreatePasswordReset makes a single-use link for userID to choose a new
// password (/redefinir?token=<token>), valid for PasswordResetTTL. Only
// admins create them, never for a banned user nor for another admin: whoever
// sees the link can sign in as that person (#112), so an admin's link comes
// only from the server's command line (OperatorPasswordReset). Only the
// token's SHA-256 is stored (ADR 0001), so the link is shown once; the
// action goes to the audit log.
func (s *Store) CreatePasswordReset(ctx context.Context, actor dbq.User, userID int64) (token string, expires time.Time, err error) {
	return s.createReset(ctx, func(q *dbq.Queries) (dbq.User, int64, error) {
		actor, err := currentUser(ctx, q, actor.ID)
		if err != nil {
			return dbq.User{}, 0, err
		}
		if actor.Role != RoleAdmin || actor.BannedAt.Valid {
			return dbq.User{}, 0, ErrForbidden
		}
		target, err := q.GetUserByID(ctx, userID)
		if errors.Is(err, sql.ErrNoRows) {
			return dbq.User{}, 0, ErrUserNotFound
		}
		if err != nil {
			return dbq.User{}, 0, fmt.Errorf("user %d: %w", userID, err)
		}
		if target.Role == RoleAdmin && target.ID != actor.ID {
			return dbq.User{}, 0, ErrResetAdmin
		}
		return target, actor.ID, nil
	}, "web")
}

// OperatorPasswordReset makes the same link for username on behalf of
// whoever runs the server (the "resetlink" command), admins included. The
// audit log records the user as their own actor, with "via": "cli".
func (s *Store) OperatorPasswordReset(ctx context.Context, username string) (token string, expires time.Time, err error) {
	return s.createReset(ctx, func(q *dbq.Queries) (dbq.User, int64, error) {
		target, err := q.GetUserByUsername(ctx, auth.NormalizeUsername(username))
		if errors.Is(err, sql.ErrNoRows) {
			return dbq.User{}, 0, ErrUserNotFound
		}
		if err != nil {
			return dbq.User{}, 0, fmt.Errorf("user %q: %w", username, err)
		}
		return target, target.ID, nil
	}, "cli")
}

// createReset stores a new reset link for the user that who returns, made
// by the actor it returns, inside one transaction with the audit entry.
func (s *Store) createReset(ctx context.Context, who func(*dbq.Queries) (target dbq.User, actorID int64, err error), via string) (string, time.Time, error) {
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", time.Time{}, fmt.Errorf("new reset token: %w", err)
	}
	hash := sha256.Sum256(raw)

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return "", time.Time{}, fmt.Errorf("create password reset: %w", err)
	}
	defer tx.Rollback()
	q := dbq.New(tx)
	target, actorID, err := who(q)
	if err != nil {
		return "", time.Time{}, fmt.Errorf("create password reset: %w", err)
	}
	if target.BannedAt.Valid {
		return "", time.Time{}, ErrBanned
	}
	now := s.clock.Now().UTC()
	expires := now.Add(PasswordResetTTL)
	id, err := q.CreatePasswordReset(ctx, dbq.CreatePasswordResetParams{
		TokenHash: hash[:], UserID: target.ID, CreatedBy: actorID, CreatedAt: now, ExpiresAt: expires,
	})
	if err != nil {
		return "", time.Time{}, fmt.Errorf("create password reset for %d: %w", target.ID, err)
	}
	err = q.InsertAuditLog(ctx, dbq.InsertAuditLogParams{
		ActorID: actorID, Action: "user.password_reset", TargetType: "user",
		TargetID: sql.NullInt64{Int64: target.ID, Valid: true}, Data: fmt.Sprintf(`{"reset_id":%d,"via":%q}`, id, via), CreatedAt: now,
	})
	if err != nil {
		return "", time.Time{}, fmt.Errorf("create password reset for %d: audit: %w", target.ID, err)
	}
	if err := tx.Commit(); err != nil {
		return "", time.Time{}, fmt.Errorf("create password reset for %d: commit: %w", target.ID, err)
	}
	return base64.RawURLEncoding.EncodeToString(raw), expires, nil
}

// CheckPasswordReset says whether token can set a new password now. The
// reset page calls it before showing the form.
func (s *Store) CheckPasswordReset(ctx context.Context, token string) (PasswordReset, error) {
	return checkReset(ctx, dbq.New(s.db), token, s.clock.Now())
}

func checkReset(ctx context.Context, q *dbq.Queries, token string, now time.Time) (PasswordReset, error) {
	raw, err := base64.RawURLEncoding.DecodeString(token)
	if err != nil || len(raw) != 32 {
		return PasswordReset{}, ErrResetInvalid
	}
	hash := sha256.Sum256(raw)
	row, err := q.GetPasswordResetByHash(ctx, hash[:])
	if errors.Is(err, sql.ErrNoRows) {
		return PasswordReset{}, ErrResetInvalid
	}
	if err != nil {
		return PasswordReset{}, fmt.Errorf("get password reset: %w", err)
	}
	r := PasswordReset{ID: row.ID, UserID: row.UserID, Username: row.Username}
	switch {
	case row.UsedAt.Valid:
		return r, ErrResetUsed
	case !now.Before(row.ExpiresAt):
		return r, ErrResetExpired
	}
	return r, nil
}

// ResetPassword sets the password of the link's user and uses the link,
// closing the user's other open links. A user banned after the link was
// made gets ErrBanned. The caller ends the user's open sessions.
func (s *Store) ResetPassword(ctx context.Context, token, password string) (PasswordReset, error) {
	if _, err := s.CheckPasswordReset(ctx, token); err != nil {
		return PasswordReset{}, err
	}
	// bcrypt takes a while: hash before taking the write lock.
	hash, err := s.hasher.Hash(password)
	if err != nil {
		return PasswordReset{}, fmt.Errorf("reset password: %w", err)
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return PasswordReset{}, fmt.Errorf("reset password: %w", err)
	}
	defer tx.Rollback()
	q := dbq.New(tx)
	now := s.clock.Now().UTC()
	r, err := checkReset(ctx, q, token, now)
	if err != nil {
		return PasswordReset{}, err
	}
	user, err := currentUser(ctx, q, r.UserID)
	if err != nil {
		return PasswordReset{}, fmt.Errorf("reset password: %w", err)
	}
	if user.BannedAt.Valid {
		return PasswordReset{}, ErrBanned
	}
	if err := q.UpdateUserPasswordHash(ctx, dbq.UpdateUserPasswordHashParams{PasswordHash: hash, ID: user.ID}); err != nil {
		return PasswordReset{}, fmt.Errorf("reset password of %d: %w", user.ID, err)
	}
	used := sql.NullTime{Time: now, Valid: true}
	n, err := q.UsePasswordReset(ctx, dbq.UsePasswordResetParams{UsedAt: used, ID: r.ID})
	if err != nil {
		return PasswordReset{}, fmt.Errorf("reset password of %d: %w", user.ID, err)
	}
	if n != 1 {
		// Unreachable while writers are serialized; kept as a guard.
		return PasswordReset{}, ErrResetUsed
	}
	if err := q.CloseOpenPasswordResets(ctx, dbq.CloseOpenPasswordResetsParams{Now: used, UserID: user.ID}); err != nil {
		return PasswordReset{}, fmt.Errorf("reset password of %d: %w", user.ID, err)
	}
	if err := tx.Commit(); err != nil {
		return PasswordReset{}, fmt.Errorf("reset password of %d: commit: %w", user.ID, err)
	}
	return r, nil
}
