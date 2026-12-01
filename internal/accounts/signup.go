package accounts

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/shoui000/ruboxd/internal/auth"
	"github.com/shoui000/ruboxd/internal/db"
	"github.com/shoui000/ruboxd/internal/db/dbq"
)

// ErrForbidden means the actor's role does not allow the action.
var ErrForbidden = errors.New("not allowed")

// SignUp creates a regular account with the invite in token and marks the
// invite used, in one transaction (SPEC §2). The invite is checked again
// inside the transaction, so two people with the same link cannot both
// sign up. Errors: the invite errors of CheckInvite, the auth validation
// errors and ErrUsernameTaken.
func (s *Store) SignUp(ctx context.Context, token, username, password string) (dbq.User, error) {
	if _, err := s.CheckInvite(ctx, token); err != nil {
		return dbq.User{}, err
	}
	u := auth.NormalizeUsername(username)
	if err := auth.ValidateUsername(u); err != nil {
		return dbq.User{}, fmt.Errorf("sign up: %w", err)
	}
	// bcrypt takes a while: hash before taking the write lock.
	hash, err := s.hasher.Hash(password)
	if err != nil {
		return dbq.User{}, fmt.Errorf("sign up %s: %w", u, err)
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return dbq.User{}, fmt.Errorf("sign up %s: %w", u, err)
	}
	defer tx.Rollback()
	q := dbq.New(tx)
	now := s.clock.Now().UTC()
	inv, err := checkInvite(ctx, q, token, now)
	if err != nil {
		return dbq.User{}, err
	}
	id, err := q.CreateUser(ctx, dbq.CreateUserParams{
		Username:     u,
		PasswordHash: hash,
		Role:         RoleUser,
		InvitedBy:    sql.NullInt64{Int64: inv.InviterID, Valid: true},
		CreatedAt:    now,
	})
	if db.IsUniqueViolation(err) {
		return dbq.User{}, fmt.Errorf("sign up %s: %w", u, ErrUsernameTaken)
	}
	if err != nil {
		return dbq.User{}, fmt.Errorf("sign up %s: %w", u, err)
	}
	n, err := q.UseInvite(ctx, dbq.UseInviteParams{
		UsedBy: sql.NullInt64{Int64: id, Valid: true},
		UsedAt: sql.NullTime{Time: now, Valid: true},
		ID:     inv.ID,
	})
	if err != nil {
		return dbq.User{}, fmt.Errorf("sign up %s: use invite: %w", u, err)
	}
	if n != 1 {
		// Unreachable while writers are serialized; kept as a guard.
		return dbq.User{}, ErrInviteUsed
	}
	user, err := q.GetUserByUsername(ctx, u)
	if err != nil {
		return dbq.User{}, fmt.Errorf("sign up %s: %w", u, err)
	}
	if err := tx.Commit(); err != nil {
		return dbq.User{}, fmt.Errorf("sign up %s: commit: %w", u, err)
	}
	return user, nil
}

// RevokeInvite revokes a pending invite. Only admins revoke (SPEC §2); the
// quota is not given back. Revoking twice is not an error; revoking a used
// invite is ErrInviteUsed. The action goes to the audit log.
func (s *Store) RevokeInvite(ctx context.Context, actor dbq.User, inviteID int64) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("revoke invite %d: %w", inviteID, err)
	}
	defer tx.Rollback()
	q := dbq.New(tx)
	now := s.clock.Now().UTC()
	actor, err = currentUser(ctx, q, actor.ID)
	if err != nil {
		return fmt.Errorf("revoke invite %d: %w", inviteID, err)
	}
	if actor.Role != RoleAdmin || actor.BannedAt.Valid {
		return ErrForbidden
	}

	inv, err := q.GetInvite(ctx, inviteID)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrInviteInvalid
	}
	if err != nil {
		return fmt.Errorf("revoke invite %d: %w", inviteID, err)
	}
	switch {
	case inv.UsedBy.Valid:
		return ErrInviteUsed
	case inv.RevokedAt.Valid:
		return nil
	}
	if _, err := q.RevokeInvite(ctx, dbq.RevokeInviteParams{RevokedAt: sql.NullTime{Time: now, Valid: true}, ID: inviteID}); err != nil {
		return fmt.Errorf("revoke invite %d: %w", inviteID, err)
	}
	err = q.InsertAuditLog(ctx, dbq.InsertAuditLogParams{
		ActorID: actor.ID, Action: "invite.revoke", TargetType: "invite",
		TargetID: sql.NullInt64{Int64: inviteID, Valid: true}, Data: "{}", CreatedAt: now,
	})
	if err != nil {
		return fmt.Errorf("revoke invite %d: audit: %w", inviteID, err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("revoke invite %d: commit: %w", inviteID, err)
	}
	return nil
}

// currentUser reads a user inside a transaction, so role and ban are the ones
// in force now, not those of a copy read earlier in the request.
func currentUser(ctx context.Context, q *dbq.Queries, id int64) (dbq.User, error) {
	u, err := q.GetUserByID(ctx, id)
	if err != nil {
		return dbq.User{}, fmt.Errorf("user %d: %w", id, err)
	}
	return u, nil
}
