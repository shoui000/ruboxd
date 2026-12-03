package web

import (
	"context"
	"html"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"testing"
)

var resetLinkRe = regexp.MustCompile(`value="https?://[^"]+/redefinir\?token=([A-Za-z0-9_-]+)"`)

// postAdminReset asks for leo_ec's reset link through the admin menu.
func (f loginFixture) postAdminReset(t *testing.T, cookie *http.Cookie, id string, withCSRF bool) *httptest.ResponseRecorder {
	t.Helper()
	form := url.Values{}
	if withCSRF {
		m := regexp.MustCompile(`name="csrf_token" value="([^"]+)"`).FindStringSubmatch(f.get(t, cookie, "/perfil").Body.String())
		if m == nil {
			t.Fatal("no csrf_token")
		}
		form.Set("csrf_token", html.UnescapeString(m[1]))
	}
	req := httptest.NewRequest(http.MethodPost, "/admin/usuarios/"+id+"/senha", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Host = "ruboxd.example.org"
	req.AddCookie(cookie)
	rec := httptest.NewRecorder()
	f.srv.ServeHTTP(rec, req)
	return rec
}

// postReset sends the public reset form, with the CSRF token of its page.
func (f loginFixture) postReset(t *testing.T, tok, password, confirm string) *httptest.ResponseRecorder {
	t.Helper()
	return f.postResetFrom(t, testIP+":40000", tok, password, confirm)
}

// postResetFrom is postReset from the client address addr.
func (f loginFixture) postResetFrom(t *testing.T, addr, tok, password, confirm string) *httptest.ResponseRecorder {
	t.Helper()
	rec := f.get(t, nil, "/redefinir?token="+tok)
	cookies := rec.Result().Cookies()
	m := regexp.MustCompile(`name="csrf_token" value="([^"]+)"`).FindStringSubmatch(rec.Body.String())
	if m == nil || len(cookies) == 0 {
		t.Fatalf("reset page has no form (status %d)", rec.Code)
	}
	form := url.Values{"csrf_token": {html.UnescapeString(m[1])}, "token": {tok}, "password": {password}, "password_confirm": {confirm}}
	req := httptest.NewRequest(http.MethodPost, "/redefinir", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.RemoteAddr = addr
	req.AddCookie(cookies[0])
	out := httptest.NewRecorder()
	f.srv.ServeHTTP(out, req)
	return out
}

func TestPasswordResetFlow(t *testing.T) {
	f, ana, leo, leoID := adminSetup(t)

	if rec := f.postAdminReset(t, ana, leoID, false); rec.Code != http.StatusForbidden {
		t.Errorf("without CSRF = %d, want 403", rec.Code)
	}
	if rec := f.postAdminReset(t, leo, leoID, true); rec.Code != http.StatusForbidden {
		t.Errorf("regular user = %d, want 403", rec.Code)
	}
	if rec := f.postAdminReset(t, ana, "999", true); rec.Code != http.StatusNotFound {
		t.Errorf("missing user = %d, want 404", rec.Code)
	}
	rec := f.postAdminReset(t, ana, leoID, true)
	m := resetLinkRe.FindStringSubmatch(rec.Body.String())
	if rec.Code != http.StatusOK || m == nil {
		t.Fatalf("admin reset = %d, link found = %v", rec.Code, m != nil)
	}
	tok := m[1]
	if !strings.Contains(rec.Body.String(), `value="http://ruboxd.example.org/redefinir?token=`) {
		t.Error("the link does not use the request's address")
	}
	if strings.Contains(f.logs.String(), tok) {
		t.Error("the reset token went to the log")
	}

	// The public page needs no session.
	page := html.UnescapeString(f.get(t, nil, "/redefinir?token="+tok).Body.String())
	if !strings.Contains(page, `conta <span class="username">leo_ec</span>`) || !strings.Contains(page, `name="password"`) {
		t.Error("reset page lacks the account or the form")
	}

	if rec := f.postReset(t, tok, "nova-senha-do-leo", "outra-senha-do-leo"); rec.Code != http.StatusUnprocessableEntity || !strings.Contains(html.UnescapeString(rec.Body.String()), msgConfirmMismatch) {
		t.Errorf("mismatch = %d", rec.Code)
	}
	if rec := f.postReset(t, tok, "curta", "curta"); rec.Code != http.StatusUnprocessableEntity || !strings.Contains(html.UnescapeString(rec.Body.String()), msgPasswordShort) {
		t.Errorf("short = %d", rec.Code)
	}

	f.bySignup.block["ip:"+testIP] = true
	if rec := f.postReset(t, tok, "nova-senha-do-leo", "nova-senha-do-leo"); rec.Code != http.StatusTooManyRequests {
		t.Errorf("blocked IP = %d, want 429", rec.Code)
	}
	delete(f.bySignup.block, "ip:"+testIP)

	rec = f.postReset(t, tok, "nova-senha-do-leo", "nova-senha-do-leo")
	if !slices.Contains(f.bySignup.fails, "ip:"+testIP) {
		t.Error("reset attempts do not count in the per-IP limit")
	}
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "Senha trocada") {
		t.Fatalf("reset = %d", rec.Code)
	}
	// leo_ec's open session ends; ana.l's does not.
	if rec := f.get(t, leo, "/"); rec.Code != http.StatusSeeOther || !strings.HasPrefix(rec.Header().Get("Location"), "/login") {
		t.Errorf("leo_ec's old session: GET / = %d to %q, want /login", rec.Code, rec.Header().Get("Location"))
	}
	if code := f.get(t, ana, "/").Code; code != http.StatusOK {
		t.Errorf("ana.l's session ended too (GET / = %d)", code)
	}
	if !strings.Contains(f.logs.String(), "sessions_ended=1") {
		t.Errorf("log lacks the ended sessions:\n%s", f.logs)
	}
	if _, err := f.users.Authenticate(context.Background(), "leo_ec", "nova-senha-do-leo"); err != nil {
		t.Errorf("sign in with the new password: %v", err)
	}
	if rec := f.get(t, nil, "/redefinir?token="+tok); rec.Code != http.StatusGone || !strings.Contains(html.UnescapeString(rec.Body.String()), "Este link já foi usado") {
		t.Errorf("used link = %d", rec.Code)
	}
}

func TestResetCountsAnIPv6ClientByItsSlash64(t *testing.T) {
	f, ana, _, leoID := adminSetup(t)
	m := resetLinkRe.FindStringSubmatch(f.postAdminReset(t, ana, leoID, true).Body.String())
	if m == nil {
		t.Fatal("no reset link")
	}
	f.postResetFrom(t, "[2001:db8:1:2::1]:443", m[1], "curta", "curta")
	if !slices.Contains(f.bySignup.fails, "ip:2001:db8:1:2::/64") {
		t.Errorf("IP failures = %v, want the /64 of the client (SPEC §7)", f.bySignup.fails)
	}
}

func TestResetPageProblems(t *testing.T) {
	f, ana, _, leoID := adminSetup(t)
	if rec := f.get(t, nil, "/redefinir?token=nada"); rec.Code != http.StatusNotFound || !strings.Contains(html.UnescapeString(rec.Body.String()), "Este link não existe") {
		t.Errorf("invalid link = %d", rec.Code)
	}
	tok := resetLinkRe.FindStringSubmatch(f.postAdminReset(t, ana, leoID, true).Body.String())[1]
	f.clock.Advance(24 * 60 * 60 * 1e9)
	if rec := f.get(t, nil, "/redefinir?token="+tok); rec.Code != http.StatusGone || !strings.Contains(html.UnescapeString(rec.Body.String()), "Este link expirou") {
		t.Errorf("expired link = %d", rec.Code)
	}
}

func TestResetOfBannedUser(t *testing.T) {
	f, ana, _, leoID := adminSetup(t)
	tok := resetLinkRe.FindStringSubmatch(f.postAdminReset(t, ana, leoID, true).Body.String())[1]
	// Banned after the link was made: the link no longer changes anything.
	if rec := f.postBan(t, ana, leoID, "spam", true); rec.Code != http.StatusSeeOther {
		t.Fatalf("ban = %d", rec.Code)
	}
	rec := f.postReset(t, tok, "nova-senha-do-leo", "nova-senha-do-leo")
	if rec.Code != http.StatusForbidden || !strings.Contains(html.UnescapeString(rec.Body.String()), "Esta conta está bloqueada") {
		t.Errorf("reset of a banned user = %d", rec.Code)
	}
	// And the admin cannot make a new link for them.
	if rec := f.postAdminReset(t, ana, leoID, true); rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/admin/usuarios" {
		t.Errorf("link for a banned user = %d to %q, want 303 to the list", rec.Code, rec.Header().Get("Location"))
	}
}

// Another admin's reset link comes only from the command line (#112).
func TestAdminResetOfAnotherAdmin(t *testing.T) {
	f, ana, _, leoID := adminSetup(t)
	caio, err := f.users.CreateAdmin(context.Background(), "caio.adm", "outra-senha-longa")
	if err != nil {
		t.Fatal(err)
	}
	anaUser, err := f.users.ByUsername(context.Background(), "ana.l")
	if err != nil {
		t.Fatal(err)
	}
	caioID := strconvID(caio.ID)
	list := f.get(t, ana, "/admin/usuarios").Body.String()
	for id, want := range map[string]bool{caioID: false, strconvID(anaUser.ID): true, leoID: true} {
		if got := strings.Contains(list, `action="/admin/usuarios/`+id+`/senha"`); got != want {
			t.Errorf("reset form for user %s shown = %v, want %v", id, got, want)
		}
	}
	if rec := f.postAdminReset(t, ana, caioID, true); rec.Code != http.StatusForbidden {
		t.Errorf("reset of another admin = %d, want 403", rec.Code)
	}
	var n int
	if err := f.db.QueryRow(`SELECT COUNT(*) FROM password_resets`).Scan(&n); err != nil || n != 0 {
		t.Errorf("%d reset links (%v), want none", n, err)
	}
}
