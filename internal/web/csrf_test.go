package web

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"

	"github.com/shoui000/ruboxd/internal/auth"
	"github.com/shoui000/ruboxd/internal/clock"
	"github.com/shoui000/ruboxd/internal/db"
)

// sessionServer returns a Server with real sessions on a temporary database,
// plus two test routes: GET /token prints the CSRF token, POST /acao says ok.
func sessionServer(t *testing.T) *Server {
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
	sm := auth.NewSessionManager(auth.NewSessionStore(conn, clock.Real{}), true)
	s, err := NewServer(slog.New(slog.NewTextHandler(io.Discard, nil)), Options{SourceURL: testSourceURL, Sessions: sm})
	if err != nil {
		t.Fatal(err)
	}
	s.mux.HandleFunc("GET /token", func(w http.ResponseWriter, r *http.Request) {
		tok, err := s.csrfToken(r)
		if err != nil {
			t.Error(err)
		}
		_, _ = io.WriteString(w, tok)
	})
	s.mux.HandleFunc("POST /acao", func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "ok")
	})
	return s
}

// getToken opens a session and returns its cookie and CSRF token.
func getToken(t *testing.T, s *Server) (*http.Cookie, string) {
	t.Helper()
	rec := httptest.NewRecorder()
	s.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/token", nil))
	cookies := rec.Result().Cookies()
	if len(cookies) != 1 {
		t.Fatalf("GET /token set %d cookies, want 1", len(cookies))
	}
	return cookies[0], rec.Body.String()
}

func TestCSRF(t *testing.T) {
	s := sessionServer(t)
	cookie, token := getToken(t, s)
	otherCookie, _ := getToken(t, s)

	form := func(tok string) io.Reader { return strings.NewReader(url.Values{csrfField: {tok}}.Encode()) }
	tests := []struct {
		name   string
		cookie *http.Cookie
		body   io.Reader
		header string
		want   int
	}{
		{"form token", cookie, form(token), "", http.StatusOK},
		{"HTMX header token", cookie, nil, token, http.StatusOK},
		{"no token", cookie, form(""), "", http.StatusForbidden},
		{"wrong token", cookie, form(token[:42] + "x"), "", http.StatusForbidden},
		{"wrong header wins over a right form", cookie, form(token), "errado", http.StatusForbidden},
		{"token of another session", otherCookie, form(token), "", http.StatusForbidden},
		{"no session at all", nil, form(token), "", http.StatusForbidden},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, "/acao", tt.body)
			if tt.body != nil {
				req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			}
			if tt.header != "" {
				req.Header.Set("X-CSRF-Token", tt.header)
			}
			if tt.cookie != nil {
				req.AddCookie(tt.cookie)
			}
			rec := httptest.NewRecorder()
			s.ServeHTTP(rec, req)
			if rec.Code != tt.want {
				t.Errorf("status = %d, want %d (body %q)", rec.Code, tt.want, rec.Body.String())
			}
		})
	}
}

// TestCSRFBodyLimit checks that every POST has a bounded body, whether the
// token comes in the form or in the header.
func TestCSRFBodyLimit(t *testing.T) {
	s := sessionServer(t)
	// POST /ler reads the whole body, as a handler parsing a form does.
	s.mux.HandleFunc("POST /ler", func(w http.ResponseWriter, r *http.Request) {
		if _, err := io.ReadAll(r.Body); err != nil {
			http.Error(w, err.Error(), http.StatusRequestEntityTooLarge)
			return
		}
		_, _ = io.WriteString(w, "ok")
	})
	cookie, token := getToken(t, s)

	formOf := func(n int) string {
		return url.Values{csrfField: {token}, "texto": {strings.Repeat("a", n)}}.Encode()
	}
	tests := []struct {
		name   string
		body   string
		header string
		want   int
	}{
		{"small form", formOf(100), "", http.StatusOK},
		{"form over the limit", formOf(maxFormBody), "", http.StatusRequestEntityTooLarge},
		{"small body, token in the header", strings.Repeat("a", 100), token, http.StatusOK},
		{"body over the limit, token in the header", strings.Repeat("a", maxFormBody+1), token, http.StatusRequestEntityTooLarge},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, "/ler", strings.NewReader(tt.body))
			req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			if tt.header != "" {
				req.Header.Set("X-CSRF-Token", tt.header)
			}
			req.AddCookie(cookie)
			rec := httptest.NewRecorder()
			s.ServeHTTP(rec, req)
			if rec.Code != tt.want {
				t.Errorf("status = %d, want %d (body %q)", rec.Code, tt.want, rec.Body.String())
			}
		})
	}
}

func TestSessionCookie(t *testing.T) {
	s := sessionServer(t)
	c, _ := getToken(t, s)
	if c.Name != "ruboxd_session" || !c.HttpOnly || !c.Secure || c.SameSite != http.SameSiteLaxMode {
		t.Errorf("cookie = %+v, want ruboxd_session HttpOnly Secure SameSite=Lax", c)
	}

	// Health checks and static files never open a session.
	for _, path := range []string{"/healthz", "/static/app.css"} {
		rec := httptest.NewRecorder()
		s.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		if len(rec.Result().Cookies()) != 0 || rec.Header().Get("Vary") == "Cookie" {
			t.Errorf("%s went through the session middleware", path)
		}
	}
}
