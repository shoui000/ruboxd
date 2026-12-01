package accounts

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/shoui000/ruboxd/internal/auth"
	"github.com/shoui000/ruboxd/internal/clock"
	"github.com/shoui000/ruboxd/internal/db"
)

var t0 = time.Date(2026, 12, 1, 15, 0, 0, 0, time.UTC)

// fastHasher keeps the tests quick; the cost does not change the rules.
var fastHasher = auth.Hasher{Cost: 4}

func newStore(t *testing.T) *Store {
	t.Helper()
	ctx := context.Background()
	conn, err := db.Open(ctx, filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	if _, err := db.Migrate(ctx, conn); err != nil {
		t.Fatal(err)
	}
	return NewStore(conn, clock.NewFake(t0), fastHasher)
}

func TestCreateAdmin(t *testing.T) {
	ctx := context.Background()
	s := newStore(t)

	u, err := s.CreateAdmin(ctx, "  Ana.L ", "senha-bem-longa")
	if err != nil {
		t.Fatalf("CreateAdmin: %v", err)
	}
	if u.Username != "ana.l" || u.Role != RoleAdmin || u.InvitedBy.Valid || u.BannedAt.Valid {
		t.Errorf("created %+v, want admin ana.l with no inviter and not banned", u)
	}
	if !u.CreatedAt.Equal(t0) {
		t.Errorf("CreatedAt = %v, want %v", u.CreatedAt, t0)
	}
	if ok, err := fastHasher.Check(u.PasswordHash, "senha-bem-longa"); err != nil || !ok {
		t.Errorf("stored hash does not match the password: %v, %v", ok, err)
	}
	if u.PasswordHash == "senha-bem-longa" {
		t.Error("password stored in plain text")
	}

	got, err := s.ByUsername(ctx, "ANA.L")
	if err != nil {
		t.Fatalf("ByUsername: %v", err)
	}
	if got.ID != u.ID {
		t.Errorf("ByUsername returned id %d, want %d", got.ID, u.ID)
	}
}

func TestCreateAdminRejects(t *testing.T) {
	tests := []struct {
		name     string
		username string
		password string
		want     error
	}{
		{"taken username, other case", "ANA.L", "outra-senha-longa", ErrUsernameTaken},
		{"short username", "an", "senha-bem-longa", auth.ErrUsernameLength},
		{"username with invalid characters", "ana-l", "senha-bem-longa", auth.ErrUsernameChars},
		{"short password", "leo_ec", "curta", auth.ErrPasswordShort},
		{"password over 72 bytes", "leo_ec", string(make([]byte, 73)), auth.ErrPasswordLong},
	}
	ctx := context.Background()
	s := newStore(t)
	if _, err := s.CreateAdmin(ctx, "ana.l", "senha-bem-longa"); err != nil {
		t.Fatal(err)
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := s.CreateAdmin(ctx, tt.username, tt.password)
			if !errors.Is(err, tt.want) {
				t.Errorf("CreateAdmin(%q) error = %v, want %v", tt.username, err, tt.want)
			}
		})
	}
	if _, err := s.ByUsername(ctx, "leo_ec"); !errors.Is(err, sql.ErrNoRows) {
		t.Errorf("a rejected account was stored: ByUsername error = %v", err)
	}
}

func TestByUsernameMissing(t *testing.T) {
	_, err := newStore(t).ByUsername(context.Background(), "ninguem")
	if !errors.Is(err, sql.ErrNoRows) {
		t.Errorf("ByUsername error = %v, want sql.ErrNoRows", err)
	}
}
