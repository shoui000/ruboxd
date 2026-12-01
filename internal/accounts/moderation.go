package accounts

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/shoui000/ruboxd/internal/db/dbq"
)

// MaxBanReason is the longest reason a ban accepts, in characters.
const MaxBanReason = 500

// Ban errors. The web layer maps them to messages in Portuguese.
var (
	ErrUserNotFound = errors.New("user does not exist")
	ErrBanSelf      = errors.New("admins cannot ban themselves")
	ErrBanAdmin     = errors.New("admins cannot be banned")
	ErrBanReason    = errors.New("ban needs a reason of 1 to 500 characters")
)

// BanResult tells what a ban did.
type BanResult struct {
	AlreadyBanned  bool  // nothing changed
	InvitesRevoked int64 // unused invites of the banned user
}

// Ban bans targetID (SPEC §2): they cannot sign in anymore (the session
// gate re-reads the user on every request, so open sessions end at once)
// and their invites that could still be used are revoked. People they
// invited and their reviews stay. Only admins ban, nobody bans an admin
// or themselves, and the reason goes to the audit log.
func (s *Store) Ban(ctx context.Context, actor dbq.User, targetID int64, reason string) (BanResult, error) {
	reason = strings.TrimSpace(reason)
	if reason == "" || utf8.RuneCountInString(reason) > MaxBanReason {
		return BanResult{}, ErrBanReason
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return BanResult{}, fmt.Errorf("ban user %d: %w", targetID, err)
	}
	defer tx.Rollback()
	q := dbq.New(tx)
	now := s.clock.Now().UTC()

	actor, err = currentUser(ctx, q, actor.ID)
	if err != nil {
		return BanResult{}, fmt.Errorf("ban user %d: %w", targetID, err)
	}
	if actor.Role != RoleAdmin || actor.BannedAt.Valid {
		return BanResult{}, ErrForbidden
	}
	if actor.ID == targetID {
		return BanResult{}, ErrBanSelf
	}
	target, err := q.GetUserByID(ctx, targetID)
	if errors.Is(err, sql.ErrNoRows) {
		return BanResult{}, ErrUserNotFound
	}
	if err != nil {
		return BanResult{}, fmt.Errorf("ban user %d: %w", targetID, err)
	}
	if target.Role == RoleAdmin {
		return BanResult{}, ErrBanAdmin
	}
	if target.BannedAt.Valid {
		return BanResult{AlreadyBanned: true}, nil
	}

	if _, err := q.BanUser(ctx, dbq.BanUserParams{BannedAt: sql.NullTime{Time: now, Valid: true}, ID: targetID}); err != nil {
		return BanResult{}, fmt.Errorf("ban user %d: %w", targetID, err)
	}
	revoked, err := q.RevokeUsableInvitesOf(ctx, dbq.RevokeUsableInvitesOfParams{Now: sql.NullTime{Time: now, Valid: true}, UserID: targetID})
	if err != nil {
		return BanResult{}, fmt.Errorf("ban user %d: revoke invites: %w", targetID, err)
	}
	data, err := json.Marshal(struct {
		Reason         string `json:"reason"`
		InvitesRevoked int64  `json:"invites_revoked"`
	}{reason, revoked})
	if err != nil {
		return BanResult{}, fmt.Errorf("ban user %d: %w", targetID, err)
	}
	err = q.InsertAuditLog(ctx, dbq.InsertAuditLogParams{
		ActorID: actor.ID, Action: "user.ban", TargetType: "user",
		TargetID: sql.NullInt64{Int64: targetID, Valid: true}, Data: string(data), CreatedAt: now,
	})
	if err != nil {
		return BanResult{}, fmt.Errorf("ban user %d: audit: %w", targetID, err)
	}
	if err := tx.Commit(); err != nil {
		return BanResult{}, fmt.Errorf("ban user %d: commit: %w", targetID, err)
	}
	return BanResult{InvitesRevoked: revoked}, nil
}
