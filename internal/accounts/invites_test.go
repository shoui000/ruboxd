package accounts

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/shoui000/ruboxd/internal/clock"
	"github.com/shoui000/ruboxd/internal/db/dbq"
)

// inviteFixture has an admin (ana.l) and a regular user (leo_ec).
type inviteFixture struct {
	s     *Store
	clock *clock.Fake
	admin dbq.User
	user  dbq.User
}

func newInviteFixture(t *testing.T) inviteFixture {
	t.Helper()
	ctx := context.Background()
	s := newStore(t)
	admin, err := s.CreateAdmin(ctx, "ana.l", "senha-bem-longa")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`INSERT INTO users (username, password_hash, role, invited_by, created_at) VALUES ('leo_ec', 'x', 'user', ?, ?)`, admin.ID, t0); err != nil {
		t.Fatal(err)
	}
	user, err := s.ByUsername(ctx, "leo_ec")
	if err != nil {
		t.Fatal(err)
	}
	return inviteFixture{s: s, clock: s.clock.(*clock.Fake), admin: admin, user: user}
}

func (f inviteFixture) invite(t *testing.T, creator dbq.User) string {
	t.Helper()
	tok, _, err := f.s.CreateInvite(context.Background(), creator)
	if err != nil {
		t.Fatalf("CreateInvite by %s: %v", creator.Username, err)
	}
	return tok
}

func TestCreateInvite(t *testing.T) {
	ctx := context.Background()
	f := newInviteFixture(t)
	tok, inv, err := f.s.CreateInvite(ctx, f.user)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := base64.RawURLEncoding.DecodeString(tok)
	if err != nil || len(raw) != 32 {
		t.Fatalf("token %q is not 32 bytes of base64url: %v", tok, err)
	}
	if inv.State != InvitePending || !inv.CreatedAt.Equal(t0) || !inv.ExpiresAt.Equal(t0.Add(14*24*time.Hour)) {
		t.Errorf("invite = %+v, want pending, created now, expiring in 14 days", inv)
	}

	// ADR 0001: only the SHA-256 of the raw token is stored.
	var stored []byte
	if err := f.s.db.QueryRow(`SELECT token_hash FROM invites WHERE id = ?`, inv.ID).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	want := sha256.Sum256(raw)
	if !cmp.Equal(stored, want[:]) {
		t.Error("stored hash is not the SHA-256 of the token")
	}
	var n int
	if err := f.s.db.QueryRow(`SELECT count(*) FROM invites WHERE instr(token_hash, ?) > 0 OR instr(token_hash, ?) > 0`, raw, tok).Scan(&n); err != nil || n != 0 {
		t.Errorf("the token itself is in the database (%d rows, %v)", n, err)
	}

	other := f.invite(t, f.user)
	if other == tok {
		t.Error("two invites got the same token")
	}
}

func TestInviteTTLIsConfigurable(t *testing.T) {
	f := newInviteFixture(t)
	f.s.InviteTTL = 48 * time.Hour
	_, inv, err := f.s.CreateInvite(context.Background(), f.admin)
	if err != nil {
		t.Fatal(err)
	}
	if !inv.ExpiresAt.Equal(t0.Add(48 * time.Hour)) {
		t.Errorf("ExpiresAt = %v, want 48 h after creation", inv.ExpiresAt)
	}
}

func TestInviteQuota(t *testing.T) {
	ctx := context.Background()
	f := newInviteFixture(t)

	q, err := f.s.InviteQuota(ctx, f.user)
	if err != nil || q != (Quota{Used: 0, Limit: 2}) || q.Left() != 2 {
		t.Fatalf("fresh user quota = %+v (left %d), %v", q, q.Left(), err)
	}
	f.invite(t, f.user)
	f.invite(t, f.user)
	if _, _, err := f.s.CreateInvite(ctx, f.user); !errors.Is(err, ErrQuotaExhausted) {
		t.Errorf("third invite: error = %v, want ErrQuotaExhausted", err)
	}

	// Revoking does not give the quota back (SPEC §2).
	if _, err := f.s.db.Exec(`UPDATE invites SET revoked_at = ? WHERE created_by = ?`, t0, f.user.ID); err != nil {
		t.Fatal(err)
	}
	if _, _, err := f.s.CreateInvite(ctx, f.user); !errors.Is(err, ErrQuotaExhausted) {
		t.Errorf("after revoking: error = %v, want ErrQuotaExhausted", err)
	}
	q, _ = f.s.InviteQuota(ctx, f.user)
	if q.Used != 2 || q.Left() != 0 {
		t.Errorf("quota after two = %+v, left %d", q, q.Left())
	}

	// Admins have no limit.
	for range 5 {
		f.invite(t, f.admin)
	}
	q, _ = f.s.InviteQuota(ctx, f.admin)
	if !q.Unlimited || q.Used != 5 || q.Left() != -1 {
		t.Errorf("admin quota = %+v", q)
	}
}

func TestBannedUserCannotInvite(t *testing.T) {
	f := newInviteFixture(t)
	if _, err := f.s.db.Exec(`UPDATE users SET banned_at = ? WHERE id = ?`, t0, f.user.ID); err != nil {
		t.Fatal(err)
	}
	f.user.BannedAt.Valid, f.user.BannedAt.Time = true, t0
	if _, _, err := f.s.CreateInvite(context.Background(), f.user); !errors.Is(err, ErrBanned) {
		t.Errorf("banned user's invite: error = %v, want ErrBanned", err)
	}
}

func TestInviteQuotaUnderConcurrency(t *testing.T) {
	// Ten clicks at once: the quota is checked inside the write transaction,
	// so exactly two invites are created.
	f := newInviteFixture(t)
	errs := make(chan error, 10)
	var wg sync.WaitGroup
	for range 10 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, _, err := f.s.CreateInvite(context.Background(), f.user)
			errs <- err
		}()
	}
	wg.Wait()
	close(errs)
	ok := 0
	for err := range errs {
		switch {
		case err == nil:
			ok++
		case !errors.Is(err, ErrQuotaExhausted):
			t.Errorf("unexpected error: %v", err)
		}
	}
	if ok != UserInviteQuota {
		t.Errorf("%d invites created concurrently, want %d", ok, UserInviteQuota)
	}
}

func TestCreateInviteReadsBanAndRoleFromDatabase(t *testing.T) {
	// The caller's dbq.User may be stale: loaded before a ban committed, or
	// before an admin lost the role. Banning revokes the unused invites
	// (SPEC §2), so an invite created after it would survive the ban.
	ctx := context.Background()
	f := newInviteFixture(t)
	if _, err := f.s.db.Exec(`UPDATE users SET banned_at = ? WHERE id = ?`, t0, f.user.ID); err != nil {
		t.Fatal(err)
	}
	if _, _, err := f.s.CreateInvite(ctx, f.user); !errors.Is(err, ErrBanned) {
		t.Errorf("stale unbanned user: error = %v, want ErrBanned", err)
	}

	if _, err := f.s.db.Exec(`UPDATE users SET role = 'user' WHERE id = ?`, f.admin.ID); err != nil {
		t.Fatal(err)
	}
	for range UserInviteQuota {
		f.invite(t, f.admin)
	}
	if _, _, err := f.s.CreateInvite(ctx, f.admin); !errors.Is(err, ErrQuotaExhausted) {
		t.Errorf("stale admin struct of a demoted user: error = %v, want ErrQuotaExhausted", err)
	}
}
