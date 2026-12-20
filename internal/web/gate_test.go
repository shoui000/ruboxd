package web

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/shoui000/ruboxd/internal/auth"
)

const leoPassword = "senha-do-leo-123"

// addUser inserts a regular user leo_ec.
func (f loginFixture) addUser(t *testing.T) {
	t.Helper()
	hash, err := (auth.Hasher{Cost: 4}).Hash(leoPassword)
	if err != nil {
		t.Fatal(err)
	}
	f.exec(`INSERT INTO users (username, password_hash, role, created_at) VALUES ('leo_ec', ?, 'user', '2026-12-01 12:00:00+00:00')`, hash)
}

// signIn logs in and returns the new session cookie.
func (f loginFixture) signIn(t *testing.T, username, password string) *http.Cookie {
	t.Helper()
	cookie, tok := f.openLogin(t)
	rec := f.post(t, cookie, url.Values{"csrf_token": {tok}, "username": {username}, "password": {password}})
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("sign in %s = %d", username, rec.Code)
	}
	return rec.Result().Cookies()[0]
}

func (f loginFixture) get(t *testing.T, cookie *http.Cookie, path string, header ...string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, path, nil)
	if cookie != nil {
		req.AddCookie(cookie)
	}
	for i := 0; i+1 < len(header); i += 2 {
		req.Header.Set(header[i], header[i+1])
	}
	rec := httptest.NewRecorder()
	f.srv.ServeHTTP(rec, req)
	return rec
}

func TestGate(t *testing.T) {
	f := newLoginFixture(t)
	f.addUser(t)
	admin := f.signIn(t, "ana.l", anaPassword)
	user := f.signIn(t, "leo_ec", leoPassword)

	tests := []struct {
		name     string
		cookie   *http.Cookie
		path     string
		header   []string
		wantCode int
		wantLoc  string
	}{
		{"home without session goes to login", nil, "/", nil, http.StatusSeeOther, "/login"},
		{"unknown path without session also goes to login (deny by default)", nil, "/qualquer", nil, http.StatusSeeOther, "/login"},
		{"htmx without session gets 401 and HX-Redirect", nil, "/", []string{"HX-Request", "true"}, http.StatusUnauthorized, ""},
		{"sign-up is public", nil, "/cadastro", nil, http.StatusNotFound, ""},
		{"a path that only looks public is not", nil, "/convites", nil, http.StatusSeeOther, "/login"},
		{"a path that starts like sign-up is not public", nil, "/cadastros-antigos", nil, http.StatusSeeOther, "/login"},
		{"login is public", nil, "/login", nil, http.StatusOK, ""},
		{"static needs no session", nil, "/static/app.css", nil, http.StatusOK, ""},
		{"user sees the home page", user, "/", nil, http.StatusOK, ""},
		{"user cannot open admin", user, "/admin", nil, http.StatusForbidden, ""},
		{"user cannot open an admin subpage", user, "/admin/usuarios", nil, http.StatusForbidden, ""},
		{"admin passes the gate", admin, "/admin", nil, http.StatusSeeOther, "/admin/pendentes"},
		{"admin opens the user list", admin, "/admin/usuarios", nil, http.StatusOK, ""},
		{"user cannot open the ban page", user, "/admin/usuarios/1/banir", nil, http.StatusForbidden, ""},
		{"a path that only starts with admin is not admin", user, "/administracao", nil, http.StatusNotFound, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := f.get(t, tt.cookie, tt.path, tt.header...)
			if rec.Code != tt.wantCode {
				t.Fatalf("GET %s = %d, want %d", tt.path, rec.Code, tt.wantCode)
			}
			if tt.wantLoc != "" && rec.Header().Get("Location") != tt.wantLoc {
				t.Errorf("Location = %q, want %q", rec.Header().Get("Location"), tt.wantLoc)
			}
			if len(tt.header) > 0 && rec.Header().Get("HX-Redirect") != "/login" {
				t.Errorf("HX-Redirect = %q, want /login", rec.Header().Get("HX-Redirect"))
			}
		})
	}

	home := f.get(t, user, "/").Body.String()
	if !strings.Contains(home, `aria-label="Perfil de leo_ec"`) {
		t.Error("home page does not show the signed-in user")
	}
	if profile := f.get(t, user, "/perfil").Body.String(); !strings.Contains(profile, `action="/sair"`) || !strings.Contains(profile, `name="csrf_token"`) {
		t.Error("profile page lacks the logout form with its CSRF token")
	}
	if !strings.Contains(f.get(t, user, "/admin").Body.String(), "Acesso negado") {
		t.Error("forbidden page not rendered")
	}
}

func TestGateEndsBannedSession(t *testing.T) {
	f := newLoginFixture(t)
	f.addUser(t)
	user := f.signIn(t, "leo_ec", leoPassword)
	if rec := f.get(t, user, "/"); rec.Code != http.StatusOK {
		t.Fatalf("before the ban: %d", rec.Code)
	}

	f.exec(`UPDATE users SET banned_at = '2026-12-01 13:00:00+00:00' WHERE username = 'leo_ec'`)
	rec := f.get(t, user, "/")
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/login" {
		t.Fatalf("banned user's next request = %d → %q, want 303 → /login", rec.Code, rec.Header().Get("Location"))
	}
	// The session is gone for good, even if the ban is lifted.
	f.exec(`UPDATE users SET banned_at = NULL WHERE username = 'leo_ec'`)
	if rec := f.get(t, user, "/"); rec.Code != http.StatusSeeOther {
		t.Errorf("old session works again after unbanning: %d", rec.Code)
	}
}

func TestLogout(t *testing.T) {
	f := newLoginFixture(t)
	cookie := f.signIn(t, "ana.l", anaPassword)
	page := f.get(t, cookie, "/perfil").Body.String()
	tok := page[strings.Index(page, `name="csrf_token" value="`)+len(`name="csrf_token" value="`):]
	tok = tok[:strings.Index(tok, `"`)]

	post := func(form url.Values) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/sair", strings.NewReader(form.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.AddCookie(cookie)
		rec := httptest.NewRecorder()
		f.srv.ServeHTTP(rec, req)
		return rec
	}
	if rec := post(url.Values{}); rec.Code != http.StatusForbidden {
		t.Errorf("logout without CSRF = %d, want 403", rec.Code)
	}
	if rec := f.get(t, cookie, "/sair"); rec.Code == http.StatusSeeOther && rec.Header().Get("Location") == "/login" {
		t.Error("GET /sair logged out: logout must be a POST")
	}
	rec := post(url.Values{"csrf_token": {tok}})
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/login" {
		t.Fatalf("logout = %d → %q", rec.Code, rec.Header().Get("Location"))
	}
	if rec := f.get(t, cookie, "/"); rec.Code != http.StatusSeeOther {
		t.Errorf("the session still works after logout: %d", rec.Code)
	}
}
