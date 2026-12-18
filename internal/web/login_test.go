package web

import (
	"bytes"
	"context"
	"database/sql"
	"html"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/shoui000/ruboxd/internal/accounts"
	"github.com/shoui000/ruboxd/internal/auth"
	"github.com/shoui000/ruboxd/internal/clock"
	"github.com/shoui000/ruboxd/internal/db"
	"github.com/shoui000/ruboxd/internal/meals"
	"github.com/shoui000/ruboxd/internal/menus"
	"github.com/shoui000/ruboxd/internal/profile"
	"github.com/shoui000/ruboxd/internal/reviews"
	"github.com/shoui000/ruboxd/internal/stats"
	"github.com/shoui000/ruboxd/internal/storage"
	"github.com/shoui000/ruboxd/internal/today"
)

// fakeLimiter records calls; keys in block are blocked.
type fakeLimiter struct {
	mu     sync.Mutex
	block  map[string]bool
	fails  []string
	resets []string
}

func (f *fakeLimiter) Blocked(key string) (bool, time.Duration) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.block[key], time.Minute
}
func (f *fakeLimiter) Fail(key string) { f.mu.Lock(); f.fails = append(f.fails, key); f.mu.Unlock() }
func (f *fakeLimiter) Reset(key string) {
	f.mu.Lock()
	f.resets = append(f.resets, key)
	f.mu.Unlock()
}

type loginFixture struct {
	srv          *Server
	byIP, byUser *fakeLimiter
	bySignup     *fakeLimiter
	logs         *bytes.Buffer
	exec         func(q string, args ...any)
	users        *accounts.Store
	reviews      *reviews.Store
	clock        *clock.Fake
	db           *sql.DB
	photos       string // root of the photo storage
}

const (
	anaPassword = "senha-bem-longa"
	testIP      = "192.0.2.10" // documentation range (RFC 5737)
)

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
	fc := clock.NewFake(time.Date(2026, 12, 1, 15, 0, 0, 0, time.UTC))
	users := accounts.NewStore(conn, fc, auth.Hasher{Cost: 4})
	if _, err := users.CreateAdmin(ctx, "ana.l", anaPassword); err != nil {
		t.Fatal(err)
	}
	logs := &bytes.Buffer{}
	f := loginFixture{byIP: &fakeLimiter{block: map[string]bool{}}, byUser: &fakeLimiter{block: map[string]bool{}}, logs: logs, users: users, clock: fc, bySignup: &fakeLimiter{block: map[string]bool{}}}
	f.photos = t.TempDir()
	files, err := storage.NewDisk(f.photos)
	if err != nil {
		t.Fatal(err)
	}
	f.reviews = reviews.NewStore(conn, fc, meals.DefaultSchedule(), files)
	f.db = conn
	f.srv, err = NewServer(slog.New(slog.NewTextHandler(logs, nil)), Options{
		SourceURL:        testSourceURL,
		Sessions:         auth.NewSessionManager(auth.NewSessionStore(conn, clock.Real{}), true),
		Accounts:         users,
		LoginPerIP:       f.byIP,
		LoginPerUsername: f.byUser,
		SignupPerIP:      f.bySignup,
		Clock:            fc,
		Today:            today.NewReader(conn, meals.DefaultSchedule()),
		Reviews:          f.reviews,
		Profiles:         profile.NewReader(conn),
		Stats:            stats.NewReader(conn),
		Menus:            menus.NewStore(conn, fc),
		Photos:           files,
	})
	if err != nil {
		t.Fatal(err)
	}
	f.exec = func(q string, args ...any) {
		t.Helper()
		if _, err := conn.Exec(q, args...); err != nil {
			t.Fatal(err)
		}
	}
	return f
}

// openLogin GETs /login and returns the session cookie and the form's token.
func (f loginFixture) openLogin(t *testing.T) (*http.Cookie, string) {
	t.Helper()
	rec := httptest.NewRecorder()
	f.srv.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/login", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /login = %d", rec.Code)
	}
	m := regexp.MustCompile(`name="csrf_token" value="([^"]+)"`).FindStringSubmatch(rec.Body.String())
	if m == nil {
		t.Fatal("login form has no csrf_token")
	}
	return rec.Result().Cookies()[0], html.UnescapeString(m[1])
}

func (f loginFixture) post(t *testing.T, cookie *http.Cookie, form url.Values) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/login", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.RemoteAddr = testIP + ":51234"
	if cookie != nil {
		req.AddCookie(cookie)
	}
	rec := httptest.NewRecorder()
	f.srv.ServeHTTP(rec, req)
	return rec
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

func TestLogin(t *testing.T) {
	f := newLoginFixture(t)
	cookie, tok := f.openLogin(t)

	rec := f.post(t, cookie, url.Values{"csrf_token": {tok}, "username": {" Ana.L "}, "password": {anaPassword}})
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/" {
		t.Fatalf("right login = %d → %q, want 303 → /", rec.Code, rec.Header().Get("Location"))
	}
	// Session fixation: the token changes at sign-in.
	renewed := rec.Result().Cookies()
	if len(renewed) != 1 || renewed[0].Value == cookie.Value {
		t.Fatal("session token was not renewed at sign-in")
	}
	if got := f.byUser.resets; len(got) != 1 || got[0] != "user:ana.l" {
		t.Errorf("username limiter resets = %v, want [user:ana.l]", got)
	}
	if len(f.byIP.fails)+len(f.byUser.fails) != 0 {
		t.Error("a right login counted as a failure")
	}

	// Signed in: /login now sends to the home page; the old token is dead.
	again := httptest.NewRequest(http.MethodGet, "/login", nil)
	again.AddCookie(renewed[0])
	rec = httptest.NewRecorder()
	f.srv.ServeHTTP(rec, again)
	if rec.Code != http.StatusSeeOther {
		t.Errorf("GET /login signed in = %d, want 303", rec.Code)
	}
	old := httptest.NewRequest(http.MethodGet, "/login", nil)
	old.AddCookie(cookie)
	rec = httptest.NewRecorder()
	f.srv.ServeHTTP(rec, old)
	if rec.Code != http.StatusOK {
		t.Errorf("the pre-login token still has the session (%d)", rec.Code)
	}

	if strings.Contains(f.logs.String(), anaPassword) || strings.Contains(f.logs.String(), cookie.Value) {
		t.Error("the password or the session cookie was logged")
	}
}

func TestLoginFailures(t *testing.T) {
	tests := []struct {
		name      string
		username  string
		password  string
		setup     func(f loginFixture)
		wantCode  int
		wantMsg   string
		wantFails bool
	}{
		{"wrong password", "ana.l", "senha-errada-123", nil, http.StatusUnauthorized, msgBadCredentials, true},
		{"unknown user, same message", "ninguem", anaPassword, nil, http.StatusUnauthorized, msgBadCredentials, true},
		{"banned", "ana.l", anaPassword, func(f loginFixture) {
			f.exec(`UPDATE users SET banned_at = '2026-12-01 12:00:00+00:00' WHERE username = 'ana.l'`)
		}, http.StatusForbidden, msgBanned, false},
		{"IP blocked: not even the right password", "ana.l", anaPassword, func(f loginFixture) {
			f.byIP.block["ip:"+testIP] = true
		}, http.StatusTooManyRequests, msgTooMany, false},
		{"username blocked", "ANA.L", anaPassword, func(f loginFixture) {
			f.byUser.block["user:ana.l"] = true
		}, http.StatusTooManyRequests, msgTooMany, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newLoginFixture(t)
			if tt.setup != nil {
				tt.setup(f)
			}
			cookie, tok := f.openLogin(t)
			rec := f.post(t, cookie, url.Values{"csrf_token": {tok}, "username": {tt.username}, "password": {tt.password}})
			if rec.Code != tt.wantCode {
				t.Fatalf("status = %d, want %d", rec.Code, tt.wantCode)
			}
			body := html.UnescapeString(rec.Body.String())
			if !strings.Contains(body, `role="alert"`) || !strings.Contains(body, tt.wantMsg) {
				t.Errorf("page lacks the alert %q", tt.wantMsg)
			}
			if !strings.Contains(body, `value="`+tt.username+`"`) {
				t.Error("the username was not kept in the form")
			}
			if strings.Contains(body, tt.password) {
				t.Error("the password was echoed back")
			}
			if len(rec.Result().Cookies()) != 0 && rec.Result().Cookies()[0].Value != cookie.Value {
				t.Error("a failed login renewed the session")
			}
			gotFails := len(f.byIP.fails) == 1 && len(f.byUser.fails) == 1
			if gotFails != tt.wantFails {
				t.Errorf("failures counted = ip %v user %v, want counted %v", f.byIP.fails, f.byUser.fails, tt.wantFails)
			}
			if tt.wantFails && (f.byIP.fails[0] != "ip:"+testIP || f.byUser.fails[0] != "user:"+strings.ToLower(tt.username)) {
				t.Errorf("failure keys = %v %v", f.byIP.fails, f.byUser.fails)
			}
		})
	}
}

func TestLoginNeedsCSRF(t *testing.T) {
	f := newLoginFixture(t)
	cookie, _ := f.openLogin(t)
	rec := f.post(t, cookie, url.Values{"username": {"ana.l"}, "password": {anaPassword}})
	if rec.Code != http.StatusForbidden {
		t.Errorf("login without CSRF = %d, want 403", rec.Code)
	}
	if len(f.byIP.fails)+len(f.byUser.fails)+len(f.byUser.resets) != 0 {
		t.Error("the login handler ran without a CSRF token")
	}
}

func TestLoginWithoutLimiters(t *testing.T) {
	// Until the rate limit is wired (#28), nil limiters must not crash.
	f := newLoginFixture(t)
	f.srv.loginPerIP, f.srv.loginPerUser = nil, nil
	cookie, tok := f.openLogin(t)
	if rec := f.post(t, cookie, url.Values{"csrf_token": {tok}, "username": {"ana.l"}, "password": {"errada-123456"}}); rec.Code != http.StatusUnauthorized {
		t.Errorf("wrong password without limiters = %d", rec.Code)
	}
	if rec := f.post(t, cookie, url.Values{"csrf_token": {tok}, "username": {"ana.l"}, "password": {anaPassword}}); rec.Code != http.StatusSeeOther {
		t.Errorf("right password without limiters = %d", rec.Code)
	}
}

func TestLoginLimiterKeysAreBounded(t *testing.T) {
	// A made-up huge username must not become a limiter key: the map would
	// keep it in memory (up to maxFormBody per form). Malformed usernames cannot
	// exist, so only the IP counts.
	f := newLoginFixture(t)
	cookie, tok := f.openLogin(t)
	huge := strings.Repeat("a", maxFormBody/2)
	if rec := f.post(t, cookie, url.Values{"csrf_token": {tok}, "username": {huge}, "password": {"qualquer-coisa"}}); rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", rec.Code)
	}
	if len(f.byUser.fails) != 0 {
		t.Errorf("a malformed username was counted (key of %d bytes)", len(f.byUser.fails[0]))
	}
	if len(f.byIP.fails) != 1 {
		t.Errorf("IP failures = %d, want 1", len(f.byIP.fails))
	}
	// The page does not echo a megabyte back either.
	if rec := f.post(t, cookie, url.Values{"csrf_token": {tok}, "username": {huge}, "password": {"x"}}); rec.Body.Len() > 64<<10 {
		t.Errorf("error page is %d bytes: it echoed the huge username", rec.Body.Len())
	}
}
