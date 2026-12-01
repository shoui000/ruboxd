package web

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/shoui000/ruboxd/internal/accounts"
	"github.com/shoui000/ruboxd/internal/auth"
	"github.com/shoui000/ruboxd/internal/clock"
	"github.com/shoui000/ruboxd/internal/db"
)

type loginFixture struct {
	srv *Server
}

func newLoginFixture(t *testing.T) loginFixture {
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
	srv, err := NewServer(slog.New(slog.NewTextHandler(io.Discard, nil)), Options{
		SourceURL: testSourceURL,
		Sessions:  auth.NewSessionManager(auth.NewSessionStore(conn, clock.Real{}), true),
		Accounts:  accounts.NewStore(conn, clock.Real{}, auth.Hasher{Cost: 4}),
	})
	if err != nil {
		t.Fatal(err)
	}
	return loginFixture{srv: srv}
}

func TestLoginPage(t *testing.T) {
	f := newLoginFixture(t)
	rec := httptest.NewRecorder()
	f.srv.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/login", nil))
	body := rec.Body.String()
	for _, want := range []string{
		`<form class="card form" method="post" action="/login">`,
		`name="username" autocomplete="username"`,
		`name="password" type="password" autocomplete="current-password"`,
		`<body class="plain" hx-headers=`, // CSRF for HTMX too
		"Ainda não tem conta?",
		`<a href="` + testSourceURL + `">Código-fonte</a>`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("login page lacks %q", want)
		}
	}
	if strings.Contains(body, `role="alert"`) {
		t.Error("fresh login page shows an error")
	}
}

func TestLoginPageSignedIn(t *testing.T) {
	f := newLoginFixture(t)
	rec := httptest.NewRecorder()
	f.srv.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/login", nil))
	cookie := rec.Result().Cookies()[0]
	// Simulate a signed-in session by putting the user id in it.
	req := httptest.NewRequest(http.MethodGet, "/login", nil)
	req.AddCookie(cookie)
	ctx, err := f.srv.sessions.Load(req.Context(), cookie.Value)
	if err != nil {
		t.Fatal(err)
	}
	f.srv.sessions.Put(ctx, sessionUserKey, int64(1))
	if _, _, err := f.srv.sessions.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	rec = httptest.NewRecorder()
	f.srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/" {
		t.Errorf("GET /login signed in = %d → %q, want 303 → /", rec.Code, rec.Header().Get("Location"))
	}
}
