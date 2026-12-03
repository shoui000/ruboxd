package accounts

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"testing"
	"time"

	"github.com/shoui000/ruboxd/internal/auth"
	"github.com/shoui000/ruboxd/internal/db/dbq"
)

const newPassword = "nova-senha-do-leo"

func TestPasswordReset(t *testing.T) {
	ctx := context.Background()
	f := newInviteFixture(t)
	tok, expires, err := f.s.CreatePasswordReset(ctx, f.admin, f.user.ID)
	if err != nil {
		t.Fatalf("CreatePasswordReset: %v", err)
	}
	if !expires.Equal(t0.Add(PasswordResetTTL)) {
		t.Errorf("expires = %v, want 24h after now", expires)
	}
	other, _, err := f.s.CreatePasswordReset(ctx, f.admin, f.user.ID)
	if err != nil {
		t.Fatal(err)
	}

	// Only the hash is stored (ADR 0001).
	raw, err := base64.RawURLEncoding.DecodeString(tok)
	if err != nil || len(raw) != 32 {
		t.Fatalf("token %q is not 32 bytes of base64url", tok)
	}
	var stored []byte
	if err := f.s.db.QueryRow(`SELECT token_hash FROM password_resets ORDER BY id LIMIT 1`).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	if bytes.Equal(stored, raw) {
		t.Error("the token itself is stored")
	}
	var audits int
	if err := f.s.db.QueryRow(`SELECT COUNT(*) FROM audit_log WHERE action = 'user.password_reset' AND actor_id = ? AND target_id = ?`, f.admin.ID, f.user.ID).Scan(&audits); err != nil || audits != 2 {
		t.Errorf("audit rows = %d (%v), want 2", audits, err)
	}

	r, err := f.s.CheckPasswordReset(ctx, tok)
	if err != nil || r.UserID != f.user.ID || r.Username != "leo_ec" {
		t.Fatalf("CheckPasswordReset = %+v, %v", r, err)
	}
	f.clock.Advance(time.Hour)
	if _, err := f.s.ResetPassword(ctx, tok, newPassword); err != nil {
		t.Fatalf("ResetPassword: %v", err)
	}
	if _, err := f.s.Authenticate(ctx, "leo_ec", newPassword); err != nil {
		t.Errorf("sign in with the new password: %v", err)
	}
	// The page asks before showing the form: a used link says so.
	if _, err := f.s.CheckPasswordReset(ctx, tok); !errors.Is(err, ErrResetUsed) {
		t.Errorf("CheckPasswordReset of a used link: %v, want ErrResetUsed", err)
	}
	for name, token := range map[string]string{"the same link": tok, "another open link": other} {
		if _, err := f.s.ResetPassword(ctx, token, "mais-uma-senha-nova"); !errors.Is(err, ErrResetUsed) {
			t.Errorf("%s after a reset: %v, want ErrResetUsed", name, err)
		}
	}
	if _, err := f.s.Authenticate(ctx, "leo_ec", newPassword); err != nil {
		t.Errorf("a refused reset changed the password: %v", err)
	}
}

func TestPasswordResetExpires(t *testing.T) {
	ctx := context.Background()
	f := newInviteFixture(t)
	tok, _, err := f.s.CreatePasswordReset(ctx, f.admin, f.user.ID)
	if err != nil {
		t.Fatal(err)
	}
	f.clock.Advance(PasswordResetTTL - time.Nanosecond)
	if _, err := f.s.CheckPasswordReset(ctx, tok); err != nil {
		t.Errorf("just before expiring: %v", err)
	}
	f.clock.Advance(time.Nanosecond)
	if _, err := f.s.CheckPasswordReset(ctx, tok); !errors.Is(err, ErrResetExpired) {
		t.Errorf("at expiry: %v, want ErrResetExpired", err)
	}
	if _, err := f.s.ResetPassword(ctx, tok, newPassword); !errors.Is(err, ErrResetExpired) {
		t.Errorf("ResetPassword at expiry: %v, want ErrResetExpired", err)
	}
}

func TestCreatePasswordResetRejects(t *testing.T) {
	ctx := context.Background()
	tests := []struct {
		name   string
		actor  func(f inviteFixture) dbq.User
		target func(f inviteFixture) int64
		want   error
	}{
		{"regular user", func(f inviteFixture) dbq.User { return f.user }, func(f inviteFixture) int64 { return f.admin.ID }, ErrForbidden},
		{"missing user", func(f inviteFixture) dbq.User { return f.admin }, func(inviteFixture) int64 { return 999 }, ErrUserNotFound},
		{"banned user", func(f inviteFixture) dbq.User {
			if _, err := f.s.db.Exec(`UPDATE users SET banned_at = ? WHERE id = ?`, t0, f.user.ID); err != nil {
				t.Fatal(err)
			}
			return f.admin
		}, func(f inviteFixture) int64 { return f.user.ID }, ErrBanned},
		{"admin banned meanwhile", func(f inviteFixture) dbq.User {
			if _, err := f.s.db.Exec(`UPDATE users SET banned_at = ? WHERE id = ?`, t0, f.admin.ID); err != nil {
				t.Fatal(err)
			}
			return f.admin
		}, func(f inviteFixture) int64 { return f.user.ID }, ErrForbidden},
		// Whoever sees the link can sign in as the other admin (#112).
		{"another admin", func(f inviteFixture) dbq.User { return f.admin }, func(f inviteFixture) int64 {
			other, err := f.s.CreateAdmin(context.Background(), "caio.adm", "outra-senha-longa")
			if err != nil {
				t.Fatal(err)
			}
			return other.ID
		}, ErrResetAdmin},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newInviteFixture(t)
			if _, _, err := f.s.CreatePasswordReset(ctx, tt.actor(f), tt.target(f)); !errors.Is(err, tt.want) {
				t.Fatalf("CreatePasswordReset = %v, want %v", err, tt.want)
			}
			var n int
			if err := f.s.db.QueryRow(`SELECT (SELECT COUNT(*) FROM password_resets) + (SELECT COUNT(*) FROM audit_log)`).Scan(&n); err != nil || n != 0 {
				t.Errorf("a refused reset left %d rows (%v)", n, err)
			}
		})
	}
}

func TestResetPasswordRejects(t *testing.T) {
	ctx := context.Background()
	for _, tok := range []string{"", "abc", "!!!", base64.RawURLEncoding.EncodeToString(make([]byte, 31)), base64.RawURLEncoding.EncodeToString(make([]byte, 32))} {
		f := newInviteFixture(t)
		if _, err := f.s.ResetPassword(ctx, tok, newPassword); !errors.Is(err, ErrResetInvalid) {
			t.Errorf("token %q: %v, want ErrResetInvalid", tok, err)
		}
	}

	t.Run("short password keeps the link", func(t *testing.T) {
		f := newInviteFixture(t)
		tok, _, err := f.s.CreatePasswordReset(ctx, f.admin, f.user.ID)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.s.ResetPassword(ctx, tok, "curta"); !errors.Is(err, auth.ErrPasswordShort) {
			t.Fatalf("short password: %v", err)
		}
		if _, err := f.s.CheckPasswordReset(ctx, tok); err != nil {
			t.Errorf("the link was spent by a refused password: %v", err)
		}
	})

	t.Run("banned after the link was made", func(t *testing.T) {
		f := newInviteFixture(t)
		tok, _, err := f.s.CreatePasswordReset(ctx, f.admin, f.user.ID)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.s.Ban(ctx, f.admin, f.user.ID, "spam"); err != nil {
			t.Fatal(err)
		}
		if _, err := f.s.ResetPassword(ctx, tok, newPassword); !errors.Is(err, ErrBanned) {
			t.Fatalf("reset of a banned user: %v, want ErrBanned", err)
		}
		var hash string
		if err := f.s.db.QueryRow(`SELECT password_hash FROM users WHERE id = ?`, f.user.ID).Scan(&hash); err != nil || hash != "x" {
			t.Errorf("password of a banned user changed (%q, %v)", hash, err)
		}
	})
}

func TestAdminResetsOwnPassword(t *testing.T) {
	f := newInviteFixture(t)
	if _, _, err := f.s.CreatePasswordReset(context.Background(), f.admin, f.admin.ID); err != nil {
		t.Errorf("an admin's own link: %v", err)
	}
}

func TestOperatorPasswordReset(t *testing.T) {
	ctx := context.Background()
	f := newInviteFixture(t)
	tok, expires, err := f.s.OperatorPasswordReset(ctx, "  ANA.L ")
	if err != nil {
		t.Fatalf("OperatorPasswordReset: %v", err)
	}
	if !expires.Equal(t0.Add(PasswordResetTTL)) {
		t.Errorf("expires = %v, want 24h after now", expires)
	}
	if r, err := f.s.CheckPasswordReset(ctx, tok); err != nil || r.UserID != f.admin.ID {
		t.Errorf("CheckPasswordReset = %+v, %v; want ana.l's link", r, err)
	}
	var n int
	if err := f.s.db.QueryRow(`SELECT COUNT(*) FROM audit_log WHERE action = 'user.password_reset' AND actor_id = ?1 AND target_id = ?1
		AND json_extract(data, '$.via') = 'cli'`, f.admin.ID).Scan(&n); err != nil || n != 1 {
		t.Errorf("audit rows = %d (%v), want 1 with via cli", n, err)
	}
	if err := f.s.db.QueryRow(`SELECT COUNT(*) FROM password_resets WHERE user_id = ?1 AND created_by = ?1`, f.admin.ID).Scan(&n); err != nil || n != 1 {
		t.Errorf("reset rows = %d (%v), want 1 created by the user", n, err)
	}

	// A regular user's link from the command line: they are its actor too.
	if _, _, err := f.s.OperatorPasswordReset(ctx, "leo_ec"); err != nil {
		t.Fatal(err)
	}
	if err := f.s.db.QueryRow(`SELECT COUNT(*) FROM password_resets WHERE user_id = ?1 AND created_by = ?1`, f.user.ID).Scan(&n); err != nil || n != 1 {
		t.Errorf("leo_ec's reset rows = %d (%v), want 1 created by leo_ec", n, err)
	}
	if _, _, err := f.s.OperatorPasswordReset(ctx, "ninguem"); !errors.Is(err, ErrUserNotFound) {
		t.Errorf("unknown user: err = %v, want ErrUserNotFound", err)
	}
	if _, err := f.s.db.Exec(`UPDATE users SET banned_at = ? WHERE id = ?`, t0, f.user.ID); err != nil {
		t.Fatal(err)
	}
	if _, _, err := f.s.OperatorPasswordReset(ctx, "leo_ec"); !errors.Is(err, ErrBanned) {
		t.Errorf("banned user: err = %v, want ErrBanned", err)
	}
}
