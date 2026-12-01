package accounts

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"strings"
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
	first := f.invite(t, f.user)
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
	if _, err := f.s.CheckInvite(ctx, first); !errors.Is(err, ErrInviteRevoked) {
		t.Errorf("revoked invite check = %v", err)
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
	if _, _, err := f.s.CreateInvite(context.Background(), f.user); !errors.Is(err, ErrBanned) {
		t.Errorf("banned user's invite: error = %v, want ErrBanned", err)
	}
}

func TestCheckInvite(t *testing.T) {
	ctx := context.Background()
	f := newInviteFixture(t)
	tok := f.invite(t, f.user)

	got, err := f.s.CheckInvite(ctx, tok)
	if err != nil {
		t.Fatal(err)
	}
	if got.Inviter != "leo_ec" || got.InviterID != f.user.ID || !got.ExpiresAt.Equal(t0.Add(DefaultInviteTTL)) {
		t.Errorf("check = %+v", got)
	}

	// Expires at ExpiresAt exactly.
	f.clock.Set(t0.Add(DefaultInviteTTL - time.Nanosecond))
	if _, err := f.s.CheckInvite(ctx, tok); err != nil {
		t.Errorf("1 ns before expiry: %v", err)
	}
	f.clock.Set(t0.Add(DefaultInviteTTL))
	if _, err := f.s.CheckInvite(ctx, tok); !errors.Is(err, ErrInviteExpired) {
		t.Errorf("at expiry: error = %v, want ErrInviteExpired", err)
	}

	wrong := strings.Repeat("A", 43) // valid shape, no such invite
	for _, bad := range []string{"", "nao-e-base64!", tok[:20], tok + "AA", wrong} {
		if _, err := f.s.CheckInvite(ctx, bad); !errors.Is(err, ErrInviteInvalid) {
			t.Errorf("CheckInvite(%q) = %v, want ErrInviteInvalid", bad, err)
		}
	}
}

func TestInviteState(t *testing.T) {
	exp := t0.Add(time.Hour)
	tests := []struct {
		name          string
		used, revoked bool
		now           time.Time
		want          InviteState
	}{
		{"pending", false, false, t0, InvitePending},
		{"expired at the instant", false, false, exp, InviteExpired},
		{"revoked beats expired", false, true, exp.Add(time.Hour), InviteRevoked},
		{"used beats everything", true, true, exp.Add(time.Hour), InviteUsed},
	}
	for _, tt := range tests {
		if got := state(tt.used, tt.revoked, exp, tt.now); got != tt.want {
			t.Errorf("%s: state = %s, want %s", tt.name, got, tt.want)
		}
	}
}

func TestListInvites(t *testing.T) {
	ctx := context.Background()
	f := newInviteFixture(t)
	f.invite(t, f.admin) // 1: will expire
	f.clock.Advance(time.Hour)
	f.invite(t, f.admin) // 2: will be used by leo_ec
	f.clock.Advance(time.Hour)
	f.invite(t, f.admin) // 3: will be revoked
	f.clock.Advance(time.Hour)
	f.invite(t, f.admin) // 4: pending
	f.invite(t, f.user)  // someone else's

	if _, err := f.s.db.Exec(`UPDATE invites SET used_by = ?, used_at = ? WHERE id = 2`, f.user.ID, t0.Add(4*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if _, err := f.s.db.Exec(`UPDATE invites SET revoked_at = ? WHERE id = 3`, t0.Add(4*time.Hour)); err != nil {
		t.Fatal(err)
	}
	f.clock.Set(t0.Add(DefaultInviteTTL + 30*time.Minute)) // invite 1 expired; 4 still pending

	got, err := f.s.ListInvites(ctx, f.admin.ID)
	if err != nil {
		t.Fatal(err)
	}
	var summary []string
	for _, inv := range got {
		summary = append(summary, string(inv.State)+":"+inv.UsedBy)
	}
	want := []string{"pendente:", "revogado:", "usado:leo_ec", "expirado:"} // newest first
	if diff := cmp.Diff(want, summary); diff != "" {
		t.Errorf("ListInvites (-want +got):\n%s", diff)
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

func TestCreateInviteOnce(t *testing.T) {
	ctx := context.Background()
	f := newInviteFixture(t)
	if _, _, err := f.s.CreateInviteOnce(ctx, f.admin, "form-1"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := f.s.CreateInviteOnce(ctx, f.admin, "form-1"); !errors.Is(err, ErrDuplicateRequest) {
		t.Errorf("same key again: error = %v, want ErrDuplicateRequest", err)
	}
	if _, _, err := f.s.CreateInviteOnce(ctx, f.admin, "form-2"); err != nil {
		t.Errorf("another key: %v", err)
	}
	// No key: never a duplicate.
	for range 2 {
		if _, _, err := f.s.CreateInviteOnce(ctx, f.admin, ""); err != nil {
			t.Errorf("empty key: %v", err)
		}
	}
	q, _ := f.s.InviteQuota(ctx, f.admin)
	if q.Used != 4 {
		t.Errorf("invites = %d, want 4", q.Used)
	}
}
