package accounts

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"

	"github.com/shoui000/ruboxd/internal/db/dbq"
)

// banFixture: ana.l (admin) invited leo_ec; leo_ec has one usable invite,
// one expired, one used by bia_m and one already revoked.
func newBanFixture(t *testing.T) inviteFixture {
	t.Helper()
	f := newInviteFixture(t)
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := f.s.db.Exec(q, args...); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	exec(`INSERT INTO users (id, username, password_hash, role, invited_by, created_at) VALUES (50, 'bia_m', 'x', 'user', ?, ?)`, f.user.ID, t0)
	h := func(b byte) []byte { x := make([]byte, 32); x[0] = b; return x }
	exec(`INSERT INTO invites (id, token_hash, created_by, created_at, expires_at, used_by, used_at, revoked_at) VALUES
		(1, ?, ?2, ?3, ?4, NULL, NULL, NULL),
		(2, ?5, ?2, ?3, ?6, NULL, NULL, NULL),
		(3, ?7, ?2, ?3, ?4, 50, ?3, NULL),
		(4, ?8, ?2, ?3, ?4, NULL, NULL, ?3)`,
		h(1), f.user.ID, t0, t0.Add(48*time.Hour), h(2), t0.Add(-time.Hour), h(3), h(4))
	return f
}

type inviteRevocation struct {
	ID      int64
	Revoked bool
}

func revocations(t *testing.T, conn *sql.DB) []inviteRevocation {
	t.Helper()
	rows, err := conn.Query(`SELECT id, revoked_at IS NOT NULL FROM invites ORDER BY id`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []inviteRevocation
	for rows.Next() {
		var r inviteRevocation
		if err := rows.Scan(&r.ID, &r.Revoked); err != nil {
			t.Fatal(err)
		}
		out = append(out, r)
	}
	return out
}

func TestBan(t *testing.T) {
	ctx := context.Background()
	f := newBanFixture(t)
	res, err := f.s.Ban(ctx, f.admin, f.user.ID, "  spam nos comentários  ")
	if err != nil {
		t.Fatalf("Ban: %v", err)
	}
	if res != (BanResult{InvitesRevoked: 1}) {
		t.Errorf("result = %+v, want 1 invite revoked", res)
	}
	leo, err := f.s.ByID(ctx, f.user.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !leo.BannedAt.Valid || !leo.BannedAt.Time.Equal(t0) {
		t.Errorf("banned_at = %v, want %v", leo.BannedAt, t0)
	}
	// Only the usable invite is revoked: the expired, used and already
	// revoked ones keep what they were.
	want := []inviteRevocation{{1, true}, {2, false}, {3, false}, {4, true}}
	if diff := cmp.Diff(want, revocations(t, f.s.db)); diff != "" {
		t.Errorf("invites (-want +got):\n%s", diff)
	}
	// People leo_ec invited are not touched.
	if bia, err := f.s.ByID(ctx, 50); err != nil || bia.BannedAt.Valid {
		t.Errorf("bia_m after banning her inviter: %+v, %v", bia.BannedAt, err)
	}

	var actor int64
	var action, target, data string
	var targetID int64
	if err := f.s.db.QueryRow(`SELECT actor_id, action, target_type, target_id, data FROM audit_log`).Scan(&actor, &action, &target, &targetID, &data); err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	if err := json.Unmarshal([]byte(data), &got); err != nil {
		t.Fatal(err)
	}
	if actor != f.admin.ID || action != "user.ban" || target != "user" || targetID != f.user.ID ||
		got["reason"] != "spam nos comentários" || got["invites_revoked"] != float64(1) {
		t.Errorf("audit = %d %s %s %d %s", actor, action, target, targetID, data)
	}

	// Banning again changes nothing and logs nothing.
	f.clock.Advance(time.Hour)
	if res, err := f.s.Ban(ctx, f.admin, f.user.ID, "de novo"); err != nil || !res.AlreadyBanned {
		t.Errorf("second ban = %+v, %v; want AlreadyBanned", res, err)
	}
	var n int
	if err := f.s.db.QueryRow(`SELECT COUNT(*) FROM audit_log`).Scan(&n); err != nil || n != 1 {
		t.Errorf("audit rows = %d (%v), want 1", n, err)
	}
	if leo, _ := f.s.ByID(ctx, f.user.ID); !leo.BannedAt.Time.Equal(t0) {
		t.Errorf("second ban moved banned_at to %v", leo.BannedAt.Time)
	}
}

func TestBanRejects(t *testing.T) {
	ctx := context.Background()
	tests := []struct {
		name   string
		actor  func(f inviteFixture) dbq.User
		target func(f inviteFixture) int64
		reason string
		want   error
	}{
		{"regular user", func(f inviteFixture) dbq.User { return f.user }, func(inviteFixture) int64 { return 50 }, "x", ErrForbidden},
		{"themselves", func(f inviteFixture) dbq.User { return f.admin }, func(f inviteFixture) int64 { return f.admin.ID }, "x", ErrBanSelf},
		{"another admin", func(f inviteFixture) dbq.User { return f.admin }, func(inviteFixture) int64 { return 60 }, "x", ErrBanAdmin},
		{"missing user", func(f inviteFixture) dbq.User { return f.admin }, func(inviteFixture) int64 { return 999 }, "x", ErrUserNotFound},
		{"blank reason", func(f inviteFixture) dbq.User { return f.admin }, func(f inviteFixture) int64 { return f.user.ID }, " \n ", ErrBanReason},
		{"reason too long", func(f inviteFixture) dbq.User { return f.admin }, func(f inviteFixture) int64 { return f.user.ID }, strings.Repeat("é", MaxBanReason+1), ErrBanReason},
		{"admin banned meanwhile", func(f inviteFixture) dbq.User {
			if _, err := f.s.db.Exec(`UPDATE users SET banned_at = ? WHERE id = ?`, t0, f.admin.ID); err != nil {
				t.Fatal(err)
			}
			return f.admin // the stale copy still says not banned
		}, func(f inviteFixture) int64 { return f.user.ID }, "x", ErrForbidden},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newBanFixture(t)
			if _, err := f.s.db.Exec(`INSERT INTO users (id, username, password_hash, role, created_at) VALUES (60, 'caio.adm', 'x', 'admin', ?)`, t0); err != nil {
				t.Fatal(err)
			}
			_, err := f.s.Ban(ctx, tt.actor(f), tt.target(f), tt.reason)
			if !errors.Is(err, tt.want) {
				t.Fatalf("Ban = %v, want %v", err, tt.want)
			}
			var banned, audits int
			if err := f.s.db.QueryRow(`SELECT (SELECT COUNT(*) FROM users WHERE banned_at IS NOT NULL AND id <> ?), (SELECT COUNT(*) FROM audit_log)`, f.admin.ID).Scan(&banned, &audits); err != nil {
				t.Fatal(err)
			}
			if banned != 0 || audits != 0 {
				t.Errorf("a refused ban changed something: %d banned, %d audit rows", banned, audits)
			}
		})
	}
	// Exactly MaxBanReason characters is fine.
	f := newBanFixture(t)
	if _, err := f.s.Ban(ctx, f.admin, f.user.ID, strings.Repeat("é", MaxBanReason)); err != nil {
		t.Errorf("reason of %d characters: %v", MaxBanReason, err)
	}
}

func TestUsersIsTheInviteTree(t *testing.T) {
	ctx := context.Background()
	f := newBanFixture(t) // ana.l -> leo_ec -> bia_m
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := f.s.db.Exec(q, args...); err != nil {
			t.Fatal(err)
		}
	}
	// caio (invited by ana.l) signs up after bia_m; dani by caio; zeca was
	// invited by a user id that does not exist (treated as a root).
	exec(`INSERT INTO users (id, username, password_hash, role, invited_by, created_at) VALUES
		(70, 'caio', 'x', 'user', ?1, ?2), (71, 'dani', 'x', 'user', 70, ?3), (72, 'zeca', 'x', 'user', NULL, ?3)`,
		f.admin.ID, t0.Add(time.Hour), t0.Add(2*time.Hour))
	exec(`UPDATE users SET banned_at = ? WHERE id = 70`, t0)
	exec(`INSERT INTO meals (id, date, kind) VALUES (1, '2026-12-01', 'almoco'), (2, '2026-12-02', 'almoco')`)
	exec(`INSERT INTO menu_versions (id, meal_id, version_no, content_hash, source, created_at, last_seen_at, is_current)
		SELECT id, id, 1, randomblob(32), 'rss', ?1, ?1, 1 FROM meals`, t0)
	exec(`INSERT INTO reviews (user_id, meal_id, menu_version_id, rating_x2, created_at, updated_at) VALUES (?1, 1, 1, 6, ?2, ?2), (?1, 2, 2, 6, ?2, ?2)`, f.user.ID, t0)

	got, err := f.s.Users(ctx)
	if err != nil {
		t.Fatal(err)
	}
	type row struct {
		Name            string
		Depth           int
		Admin, Banned   bool
		Reviews, Invite int64
	}
	var rows []row
	for _, u := range got {
		rows = append(rows, row{u.Username, u.Depth, u.Admin, u.Banned, u.ReviewCount, u.InviteCount})
	}
	want := []row{
		{"ana.l", 0, true, false, 0, 0},
		{"leo_ec", 1, false, false, 2, 4},
		{"bia_m", 2, false, false, 0, 0},
		{"caio", 1, false, true, 0, 0},
		{"dani", 2, false, false, 0, 0},
		{"zeca", 0, false, false, 0, 0},
	}
	if diff := cmp.Diff(want, rows, cmpopts.EquateEmpty()); diff != "" {
		t.Errorf("users (-want +got):\n%s", diff)
	}
}
