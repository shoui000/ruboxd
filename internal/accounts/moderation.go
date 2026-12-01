package accounts

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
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

// UserRow is one line of the admin's user list.
type UserRow struct {
	ID          int64
	Username    string
	Admin       bool
	Banned      bool
	InvitedBy   int64 // 0 when nobody invited them
	Depth       int   // 0 for people nobody invited, 1 for those they invited...
	CreatedAt   time.Time
	ReviewCount int64
	InviteCount int64
}

// Users lists every user as the invite tree, depth first: each person is
// followed by the people they invited, oldest first (SPEC §2, "Usuários").
func (s *Store) Users(ctx context.Context) ([]UserRow, error) {
	rows, err := dbq.New(s.db).ListUsersForAdmin(ctx)
	if err != nil {
		return nil, fmt.Errorf("list users: %w", err)
	}
	children := map[int64][]UserRow{}
	var roots []UserRow
	known := map[int64]bool{}
	for _, r := range rows {
		known[r.ID] = true
	}
	for _, r := range rows {
		u := UserRow{
			ID: r.ID, Username: r.Username, Admin: r.Role == RoleAdmin, Banned: r.BannedAt.Valid,
			InvitedBy: r.InvitedBy.Int64, CreatedAt: r.CreatedAt, ReviewCount: r.ReviewCount, InviteCount: r.InviteCount,
		}
		if r.InvitedBy.Valid && known[r.InvitedBy.Int64] && r.InvitedBy.Int64 != r.ID {
			children[r.InvitedBy.Int64] = append(children[r.InvitedBy.Int64], u)
		} else {
			roots = append(roots, u)
		}
	}
	out := make([]UserRow, 0, len(rows))
	seen := map[int64]bool{}
	var walk func(u UserRow, depth int)
	walk = func(u UserRow, depth int) {
		if seen[u.ID] { // a cycle cannot come from sign-up, but never loop
			return
		}
		seen[u.ID] = true
		u.Depth = depth
		out = append(out, u)
		for _, c := range children[u.ID] {
			walk(c, depth+1)
		}
	}
	for _, r := range roots {
		walk(r, 0)
	}
	return out, nil
}
