package db

import (
	"context"
	"database/sql"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// newTestDB returns a migrated database in a temporary file.
func newTestDB(t *testing.T) *sql.DB {
	t.Helper()
	ctx := context.Background()
	conn, err := Open(ctx, filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	if _, err := Migrate(ctx, conn); err != nil {
		t.Fatal(err)
	}
	return conn
}

func mustExec(t *testing.T, conn *sql.DB, query string, args ...any) {
	t.Helper()
	if _, err := conn.Exec(query, args...); err != nil {
		t.Fatalf("exec %q: %v", query, err)
	}
}

var now = time.Date(2026, 11, 30, 13, 0, 0, 0, time.UTC)

func hash(b byte) []byte { return []byte(strings.Repeat(string(rune(b)), 32)) }

// seedUsers inserts an admin (id 1) and a regular user (id 2).
func seedUsers(t *testing.T, conn *sql.DB) {
	t.Helper()
	mustExec(t, conn, `INSERT INTO users (id, username, password_hash, role, created_at) VALUES (1, 'ana.l', 'x', 'admin', ?), (2, 'leo_ec', 'x', 'user', ?)`, now, now)
}

func TestOpenSettings(t *testing.T) {
	conn := newTestDB(t)
	for _, tt := range []struct{ pragma, want string }{
		{"journal_mode", "wal"},
		{"foreign_keys", "1"},
		{"busy_timeout", "5000"},
	} {
		var got string
		if err := conn.QueryRow("PRAGMA " + tt.pragma).Scan(&got); err != nil {
			t.Fatal(err)
		}
		if got != tt.want {
			t.Errorf("PRAGMA %s = %q, want %q", tt.pragma, got, tt.want)
		}
	}
}

func TestMigrateIsIdempotent(t *testing.T) {
	conn := newTestDB(t)
	n, err := Migrate(context.Background(), conn)
	if err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Errorf("second Migrate applied %d migrations, want 0", n)
	}
}

func TestMigrationsRoundTrip(t *testing.T) {
	ctx := context.Background()
	conn := newTestDB(t)
	p, err := provider(conn)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.DownTo(ctx, 0); err != nil {
		t.Fatalf("down to 0: %v", err)
	}
	var tables int
	if err := conn.QueryRow(`SELECT count(*) FROM sqlite_master WHERE type = 'table' AND name NOT LIKE 'goose_%' AND name NOT LIKE 'sqlite_%'`).Scan(&tables); err != nil {
		t.Fatal(err)
	}
	if tables != 0 {
		t.Errorf("%d tables left after migrating down", tables)
	}
	if _, err := Migrate(ctx, conn); err != nil {
		t.Fatalf("up again: %v", err)
	}
}

func TestAccountConstraints(t *testing.T) {
	tests := []struct {
		name    string
		query   string
		args    []any
		wantErr string
	}{
		{"username is unique ignoring case", `INSERT INTO users (username, password_hash, created_at) VALUES ('ANA.L', 'x', ?)`, []any{now}, "UNIQUE"},
		{"username too short", `INSERT INTO users (username, password_hash, created_at) VALUES ('ab', 'x', ?)`, []any{now}, "CHECK"},
		{"unknown role", `INSERT INTO users (username, password_hash, role, created_at) VALUES ('bia.s', 'x', 'root', ?)`, []any{now}, "CHECK"},
		{"inviter must exist", `INSERT INTO users (username, password_hash, invited_by, created_at) VALUES ('bia.s', 'x', 99, ?)`, []any{now}, "FOREIGN KEY"},
		{"invite token must be a SHA-256", `INSERT INTO invites (token_hash, created_by, created_at, expires_at) VALUES (x'00', 1, ?, ?)`, []any{now, now}, "CHECK"},
		{"invite used_by and used_at go together", `INSERT INTO invites (token_hash, created_by, created_at, expires_at, used_by) VALUES (?, 1, ?, ?, 2)`, []any{hash('i'), now, now}, "CHECK"},
		{"reset token must be a SHA-256", `INSERT INTO password_resets (token_hash, user_id, created_by, created_at, expires_at) VALUES (x'01', 2, 1, ?, ?)`, []any{now, now}, "CHECK"},
		{"audit data must be JSON", `INSERT INTO audit_log (actor_id, action, target_type, created_at, data) VALUES (1, 'ban', 'user', ?, 'not json')`, []any{now}, "CHECK"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			conn := newTestDB(t)
			seedUsers(t, conn)
			_, err := conn.Exec(tt.query, tt.args...)
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("err = %v, want a %s constraint error", err, tt.wantErr)
			}
		})
	}
}

func TestInviteCanBeUsedOnlyOnce(t *testing.T) {
	conn := newTestDB(t)
	seedUsers(t, conn)
	mustExec(t, conn, `INSERT INTO invites (token_hash, created_by, created_at, expires_at, used_by, used_at) VALUES (?, 1, ?, ?, 2, ?)`, hash('i'), now, now, now)
	_, err := conn.Exec(`INSERT INTO invites (token_hash, created_by, created_at, expires_at, used_by, used_at) VALUES (?, 1, ?, ?, 2, ?)`, hash('j'), now, now, now)
	if err == nil || !strings.Contains(err.Error(), "UNIQUE") {
		t.Errorf("a user registered through two invites: err = %v", err)
	}
}

func TestIsUniqueViolation(t *testing.T) {
	conn := newTestDB(t)
	insert := func(username string) error {
		_, err := conn.Exec(`INSERT INTO users (username, password_hash, created_at) VALUES (?, 'x', '2026-12-01')`, username)
		return err
	}
	if err := insert("ana.l"); err != nil {
		t.Fatal(err)
	}
	dup := insert("ANA.L") // the column is COLLATE NOCASE
	if !IsUniqueViolation(dup) {
		t.Errorf("duplicate username: IsUniqueViolation(%v) = false, want true", dup)
	}
	check := insert("ab") // violates the length CHECK, not UNIQUE
	if check == nil || IsUniqueViolation(check) {
		t.Errorf("CHECK failure: IsUniqueViolation(%v) = true or nil error, want false", check)
	}
	if IsUniqueViolation(nil) || IsUniqueViolation(sql.ErrNoRows) {
		t.Error("IsUniqueViolation is true for a non-sqlite error")
	}
}
