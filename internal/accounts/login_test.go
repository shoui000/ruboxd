package accounts

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/shoui000/ruboxd/internal/auth"
)

func TestAuthenticate(t *testing.T) {
	ctx := context.Background()
	f := newInviteFixture(t) // ana.l (admin, "senha-bem-longa") and leo_ec
	tests := []struct {
		name, username, password string
		want                     error
	}{
		{"right password", "ana.l", "senha-bem-longa", nil},
		{"username in other case and with spaces", " ANA.L ", "senha-bem-longa", nil},
		{"wrong password", "ana.l", "senha-errada-123", ErrBadCredentials},
		{"password in other case", "ana.l", "SENHA-BEM-LONGA", ErrBadCredentials},
		{"unknown user", "ninguem", "senha-bem-longa", ErrBadCredentials},
		{"malformed username", "a", "senha-bem-longa", ErrBadCredentials},
		{"empty password", "ana.l", "", ErrBadCredentials},
		// Issue #39: bcrypt compares only 72 bytes, and a longer password can
		// never be valid, so it is simply wrong, not an internal error.
		{"password over 72 bytes", "ana.l", strings.Repeat("a", 80), ErrBadCredentials},
		{"right password plus extra bytes past 72", "ana.l", "senha-bem-longa" + strings.Repeat("x", 70), ErrBadCredentials},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			u, err := f.s.Authenticate(ctx, tt.username, tt.password)
			if !errors.Is(err, tt.want) {
				t.Fatalf("Authenticate error = %v, want %v", err, tt.want)
			}
			if err == nil && u.ID != f.admin.ID {
				t.Errorf("signed in as %d, want %d", u.ID, f.admin.ID)
			}
		})
	}
}

func TestAuthenticateBanned(t *testing.T) {
	ctx := context.Background()
	f := newInviteFixture(t)
	if _, err := f.s.db.Exec(`UPDATE users SET banned_at = ? WHERE id = ?`, t0, f.admin.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := f.s.Authenticate(ctx, "ana.l", "senha-bem-longa"); !errors.Is(err, ErrBanned) {
		t.Errorf("banned with the right password: error = %v, want ErrBanned", err)
	}
	// Without the password, the ban is not revealed.
	if _, err := f.s.Authenticate(ctx, "ana.l", "senha-errada-123"); !errors.Is(err, ErrBadCredentials) {
		t.Errorf("banned with a wrong password: error = %v, want ErrBadCredentials", err)
	}
}

func TestAuthenticateRehashes(t *testing.T) {
	ctx := context.Background()
	f := newInviteFixture(t) // hashes made at cost 4
	f.s.hasher = auth.Hasher{Cost: 5}
	u, err := f.s.Authenticate(ctx, "ana.l", "senha-bem-longa")
	if err != nil {
		t.Fatal(err)
	}
	var stored string
	if err := f.s.db.QueryRow(`SELECT password_hash FROM users WHERE id = ?`, u.ID).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	if f.s.hasher.NeedsRehash(stored) || stored != u.PasswordHash {
		t.Errorf("hash was not upgraded to cost 5")
	}
	if _, err := f.s.Authenticate(ctx, "ana.l", "senha-bem-longa"); err != nil {
		t.Errorf("sign-in after the rehash: %v", err)
	}
}
