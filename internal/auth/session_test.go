package auth

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"
	"time"

	"github.com/shoui000/ruboxd/internal/clock"
	"github.com/shoui000/ruboxd/internal/db"
)

var sessT0 = time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)

func newSessionStore(t *testing.T) (*SessionStore, *clock.Fake, *sql.DB) {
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
	fc := clock.NewFake(sessT0)
	return NewSessionStore(conn, fc), fc, conn
}

func TestSessionStore(t *testing.T) {
	ctx := context.Background()
	s, fc, _ := newSessionStore(t)

	if _, found, err := s.FindCtx(ctx, "tok-a"); err != nil || found {
		t.Fatalf("Find of a missing token = %v, %v; want not found", found, err)
	}
	if err := s.CommitCtx(ctx, "tok-a", []byte("v1"), sessT0.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if err := s.CommitCtx(ctx, "tok-a", []byte("v2"), sessT0.Add(2*time.Hour)); err != nil {
		t.Fatal(err) // commit replaces
	}
	if err := s.Commit("tok-b", []byte("b"), sessT0.Add(30*time.Minute)); err != nil {
		t.Fatal(err)
	}
	b, found, err := s.Find("tok-a")
	if err != nil || !found || string(b) != "v2" {
		t.Errorf("Find = %q, %v, %v; want v2", b, found, err)
	}

	// 45 min later tok-b has expired: not found, not listed, then deleted.
	fc.Advance(45 * time.Minute)
	if _, found, _ := s.FindCtx(ctx, "tok-b"); found {
		t.Error("expired session found")
	}
	all, err := s.AllCtx(ctx)
	if err != nil || len(all) != 1 || string(all["tok-a"]) != "v2" {
		t.Errorf("AllCtx = %v, %v; want only tok-a", all, err)
	}
	if n, err := s.DeleteExpired(ctx); err != nil || n != 1 {
		t.Errorf("DeleteExpired = %d, %v; want 1", n, err)
	}

	// Exactly at expiry the session is gone.
	fc.Set(sessT0.Add(2 * time.Hour))
	if _, found, _ := s.FindCtx(ctx, "tok-a"); found {
		t.Error("session found at its expiry instant")
	}

	if err := s.Delete("tok-a"); err != nil {
		t.Fatal(err)
	}
	if n, _ := s.DeleteExpired(ctx); n != 0 {
		t.Errorf("deleted session still in the table (%d rows expired)", n)
	}
}

func TestSessionManagerCookie(t *testing.T) {
	s, _, _ := newSessionStore(t)
	for _, secure := range []bool{true, false} {
		sm := NewSessionManager(s, secure)
		c := sm.Cookie
		if c.Name != "ruboxd_session" || !c.HttpOnly || c.SameSite != 2 /* Lax */ || c.Secure != secure || c.Path != "/" {
			t.Errorf("secure=%v: cookie = %+v", secure, c)
		}
		if sm.Lifetime != SessionLifetime {
			t.Errorf("Lifetime = %v", sm.Lifetime)
		}
	}
}

func TestCSRFToken(t *testing.T) {
	s, _, _ := newSessionStore(t)
	sm := NewSessionManager(s, true)
	ctx, err := sm.Load(context.Background(), "")
	if err != nil {
		t.Fatal(err)
	}
	if ValidCSRF(ctx, sm, "") {
		t.Error("an empty token validated against a session without one")
	}
	tok, err := CSRFToken(ctx, sm)
	if err != nil {
		t.Fatal(err)
	}
	if len(tok) != 43 { // 32 bytes in unpadded base64url
		t.Errorf("token %q has %d characters, want 43", tok, len(tok))
	}
	again, _ := CSRFToken(ctx, sm)
	if again != tok {
		t.Error("the token changed within one session")
	}
	if !ValidCSRF(ctx, sm, tok) {
		t.Error("the session's own token did not validate")
	}
	for _, bad := range []string{"", tok[:42], tok + "x", "A" + tok[1:]} {
		if ValidCSRF(ctx, sm, bad) {
			t.Errorf("token %q validated", bad)
		}
	}

	other, _ := sm.Load(context.Background(), "")
	if ValidCSRF(other, sm, tok) {
		t.Error("a token validated in another session")
	}
}
