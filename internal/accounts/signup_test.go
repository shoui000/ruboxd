package accounts

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/shoui000/ruboxd/internal/auth"
)

func TestSignUp(t *testing.T) {
	ctx := context.Background()
	f := newInviteFixture(t)
	tok := f.invite(t, f.user)
	f.clock.Advance(time.Hour)

	u, err := f.s.SignUp(ctx, tok, " Bia_M ", "senha-da-bia-123")
	if err != nil {
		t.Fatalf("SignUp: %v", err)
	}
	if u.Username != "bia_m" || u.Role != RoleUser || !u.InvitedBy.Valid || u.InvitedBy.Int64 != f.user.ID {
		t.Errorf("user = %+v, want regular bia_m invited by leo_ec", u)
	}
	if ok, err := fastHasher.Check(u.PasswordHash, "senha-da-bia-123"); err != nil || !ok {
		t.Errorf("password hash does not match: %v, %v", ok, err)
	}

	// The invite is now used, by bia_m, at sign-up time.
	invs, err := f.s.ListInvites(ctx, f.user.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(invs) != 1 || invs[0].State != InviteUsed || invs[0].UsedBy != "bia_m" || !invs[0].UsedAt.Equal(t0.Add(time.Hour)) {
		t.Errorf("invite after sign-up = %+v", invs)
	}
	if _, err := f.s.SignUp(ctx, tok, "caio", "senha-do-caio-1"); !errors.Is(err, ErrInviteUsed) {
		t.Errorf("second sign-up with the same link: error = %v, want ErrInviteUsed", err)
	}
}

func TestSignUpRejects(t *testing.T) {
	ctx := context.Background()
	f := newInviteFixture(t)
	valid := f.invite(t, f.admin)
	expired := f.invite(t, f.admin)
	revoked := f.invite(t, f.admin)
	if err := f.s.RevokeInvite(ctx, f.admin, 3); err != nil {
		t.Fatal(err)
	}
	if _, err := f.s.db.Exec(`UPDATE invites SET expires_at = ? WHERE id = 2`, t0); err != nil {
		t.Fatal(err)
	}

	tests := []struct {
		name, token, username, password string
		want                            error
	}{
		{"expired invite", expired, "caio", "senha-do-caio-1", ErrInviteExpired},
		{"revoked invite", revoked, "caio", "senha-do-caio-1", ErrInviteRevoked},
		{"made-up invite", "AAAA", "caio", "senha-do-caio-1", ErrInviteInvalid},
		{"username taken, other case", valid, "LEO_EC", "senha-do-caio-1", ErrUsernameTaken},
		{"invalid username", valid, "c", "senha-do-caio-1", auth.ErrUsernameLength},
		{"short password", valid, "caio", "curta", auth.ErrPasswordShort},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := f.s.SignUp(ctx, tt.token, tt.username, tt.password); !errors.Is(err, tt.want) {
				t.Errorf("SignUp error = %v, want %v", err, tt.want)
			}
		})
	}
	// None of the failures consumed the valid invite.
	if _, err := f.s.CheckInvite(ctx, valid); err != nil {
		t.Errorf("valid invite after failed sign-ups: %v", err)
	}
	var users int
	if err := f.s.db.QueryRow(`SELECT count(*) FROM users`).Scan(&users); err != nil || users != 2 {
		t.Errorf("users = %d, %v; want only the two of the fixture", users, err)
	}
}

func TestSignUpOneInviteTwoPeople(t *testing.T) {
	// Two people open the same link and submit at the same time: one wins.
	ctx := context.Background()
	f := newInviteFixture(t)
	tok := f.invite(t, f.user)
	var wg sync.WaitGroup
	errs := make([]error, 2)
	for i, name := range []string{"bia_m", "caio"} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, errs[i] = f.s.SignUp(ctx, tok, name, "senha-bem-longa")
		}()
	}
	wg.Wait()
	ok, used := 0, 0
	for _, err := range errs {
		switch {
		case err == nil:
			ok++
		case errors.Is(err, ErrInviteUsed):
			used++
		default:
			t.Errorf("unexpected error: %v", err)
		}
	}
	if ok != 1 || used != 1 {
		t.Errorf("%d sign-ups succeeded and %d saw a used invite, want 1 and 1", ok, used)
	}
}

func TestRevokeInvite(t *testing.T) {
	ctx := context.Background()
	f := newInviteFixture(t)
	tok := f.invite(t, f.user) // id 1
	used := f.invite(t, f.admin)
	if _, err := f.s.SignUp(ctx, used, "bia_m", "senha-bem-longa"); err != nil { // id 2 used
		t.Fatal(err)
	}

	if err := f.s.RevokeInvite(ctx, f.user, 1); !errors.Is(err, ErrForbidden) {
		t.Errorf("regular user revoking: error = %v, want ErrForbidden", err)
	}
	if _, err := f.s.db.Exec(`UPDATE users SET banned_at = ? WHERE id = ?`, t0, f.admin.ID); err != nil {
		t.Fatal(err)
	}
	if err := f.s.RevokeInvite(ctx, f.admin, 1); !errors.Is(err, ErrForbidden) {
		t.Errorf("banned admin revoking: error = %v, want ErrForbidden", err)
	}
	if _, err := f.s.db.Exec(`UPDATE users SET banned_at = NULL WHERE id = ?`, f.admin.ID); err != nil {
		t.Fatal(err)
	}

	if err := f.s.RevokeInvite(ctx, f.admin, 1); err != nil {
		t.Fatalf("admin revoking: %v", err)
	}
	if _, err := f.s.CheckInvite(ctx, tok); !errors.Is(err, ErrInviteRevoked) {
		t.Errorf("revoked invite check = %v", err)
	}
	if err := f.s.RevokeInvite(ctx, f.admin, 1); err != nil {
		t.Errorf("revoking twice: %v, want nil", err)
	}
	if err := f.s.RevokeInvite(ctx, f.admin, 2); !errors.Is(err, ErrInviteUsed) {
		t.Errorf("revoking a used invite: error = %v, want ErrInviteUsed", err)
	}
	if err := f.s.RevokeInvite(ctx, f.admin, 99); !errors.Is(err, ErrInviteInvalid) {
		t.Errorf("revoking a missing invite: error = %v, want ErrInviteInvalid", err)
	}

	// Exactly one audit entry: the real revocation.
	var n int
	var action, target string
	var actor, id int64
	if err := f.s.db.QueryRow(`SELECT count(*), max(action), max(target_type), max(actor_id), max(target_id) FROM audit_log`).Scan(&n, &action, &target, &actor, &id); err != nil {
		t.Fatal(err)
	}
	if n != 1 || action != "invite.revoke" || target != "invite" || actor != f.admin.ID || id != 1 {
		t.Errorf("audit log = %d rows, %s %s by %d on %d", n, action, target, actor, id)
	}
}

func TestInviteRulesReadTheCurrentUser(t *testing.T) {
	// The caller's dbq.User may be stale (read before a ban or a role
	// change): the rules must use what the database says now.
	ctx := context.Background()
	f := newInviteFixture(t)

	staleAdmin := f.user
	staleAdmin.Role = RoleAdmin // leo_ec is a regular user in the database
	f.invite(t, staleAdmin)
	f.invite(t, staleAdmin)
	if _, _, err := f.s.CreateInvite(ctx, staleAdmin); !errors.Is(err, ErrQuotaExhausted) {
		t.Errorf("a stale admin role skipped the quota: error = %v", err)
	}
	if err := f.s.RevokeInvite(ctx, staleAdmin, 1); !errors.Is(err, ErrForbidden) {
		t.Errorf("a stale admin role revoked: error = %v", err)
	}

	if _, err := f.s.db.Exec(`UPDATE users SET banned_at = ? WHERE id = ?`, t0, f.admin.ID); err != nil {
		t.Fatal(err)
	}
	if _, _, err := f.s.CreateInvite(ctx, f.admin); !errors.Is(err, ErrBanned) {
		t.Errorf("banned after the struct was read, still invited: error = %v", err)
	}
	if err := f.s.RevokeInvite(ctx, f.admin, 1); !errors.Is(err, ErrForbidden) {
		t.Errorf("banned after the struct was read, still revoked: error = %v", err)
	}
}
