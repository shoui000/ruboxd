package web

import (
	"context"
	"html"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"
)

// newInvite creates an invite by ana.l (the fixture's admin) and returns the token.
func (f loginFixture) newInvite(t *testing.T) string {
	t.Helper()
	admin, err := f.users.ByUsername(context.Background(), "ana.l")
	if err != nil {
		t.Fatal(err)
	}
	tok, _, err := f.users.CreateInvite(context.Background(), admin)
	if err != nil {
		t.Fatal(err)
	}
	return tok
}

func TestSignupPageValidInvite(t *testing.T) {
	f := newLoginFixture(t)
	tok := f.newInvite(t)
	f.clock.Advance(2*24*time.Hour + time.Hour) // 14 days minus 2 days and 1 hour left

	rec := f.get(t, nil, "/cadastro?convite="+tok)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	body := html.UnescapeString(rec.Body.String())
	for _, want := range []string{
		"convite de <span class=\"username\">ana.l</span>",
		"Crie sua conta",
		"expira em 12 dias",
		`<input type="hidden" name="convite" value="` + tok + `">`,
		`name="password_confirm" type="password" autocomplete="new-password"`,
		`<form class="card form" method="post" action="/cadastro">`,
		`name="csrf_token"`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("sign-up page lacks %q", want)
		}
	}
}

func TestSignupPageBadInvites(t *testing.T) {
	f := newLoginFixture(t)
	used, expired, revoked := f.newInvite(t), f.newInvite(t), f.newInvite(t)
	if _, err := f.users.SignUp(context.Background(), used, "bia_m", "senha-da-bia-123"); err != nil {
		t.Fatal(err)
	}
	admin, _ := f.users.ByUsername(context.Background(), "ana.l")
	if err := f.users.RevokeInvite(context.Background(), admin, 3); err != nil {
		t.Fatal(err)
	}
	f.exec(`UPDATE invites SET expires_at = '2026-11-30 00:00:00+00:00' WHERE id = 2`)
	_ = expired

	tests := []struct {
		name, query string
		want        inviteProblem
	}{
		{"no invite in the link", "", problemInvalid},
		{"made-up invite", "?convite=AAAA", problemInvalid},
		{"used", "?convite=" + used, problemUsed},
		{"expired", "?convite=" + expired, problemExpired},
		{"revoked", "?convite=" + revoked, problemRevoked},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := f.get(t, nil, "/cadastro"+tt.query)
			if rec.Code != tt.want.Status {
				t.Errorf("status = %d, want %d", rec.Code, tt.want.Status)
			}
			body := html.UnescapeString(rec.Body.String())
			if !strings.Contains(body, tt.want.Title) || !strings.Contains(body, `role="alert"`) {
				t.Errorf("page lacks %q", tt.want.Title)
			}
			if strings.Contains(body, "<form") {
				t.Error("a bad invite still shows the form (SPEC §2)")
			}
		})
	}
}

func TestSignupPageSignedIn(t *testing.T) {
	f := newLoginFixture(t)
	cookie := f.signIn(t, "ana.l", anaPassword)
	if rec := f.get(t, cookie, "/cadastro?convite="+f.newInvite(t)); rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/" {
		t.Errorf("signed in: %d → %q, want 303 → /", rec.Code, rec.Header().Get("Location"))
	}
}

func TestExpiresIn(t *testing.T) {
	day := 24 * time.Hour
	for d, want := range map[time.Duration]string{
		14*day - time.Second: "em 14 dias",
		12*day + time.Hour:   "em 12 dias",
		day + 2*time.Hour:    "em 1 dia",
		13 * time.Hour:       "em 1 dia",
		11 * time.Hour:       "em menos de um dia",
	} {
		if got := expiresIn(d); got != want {
			t.Errorf("expiresIn(%v) = %q, want %q", d, got, want)
		}
	}
}

// postSignup opens the sign-up page for tok and submits the form.
func (f loginFixture) postSignup(t *testing.T, tok string, form url.Values) *httptest.ResponseRecorder {
	t.Helper()
	rec := f.get(t, nil, "/cadastro?convite="+tok)
	cookie := rec.Result().Cookies()[0]
	body := rec.Body.String()
	m := regexp.MustCompile(`name="csrf_token" value="([^"]+)"`).FindStringSubmatch(body)
	if m == nil {
		t.Fatal("sign-up page has no csrf_token")
	}
	form.Set("csrf_token", html.UnescapeString(m[1]))
	if !form.Has("convite") {
		form.Set("convite", tok)
	}
	req := httptest.NewRequest(http.MethodPost, "/cadastro", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.RemoteAddr = testIP + ":40000"
	req.AddCookie(cookie)
	out := httptest.NewRecorder()
	f.srv.ServeHTTP(out, req)
	return out
}

func signupForm(username, password, confirm string) url.Values {
	return url.Values{"username": {username}, "password": {password}, "password_confirm": {confirm}}
}

func TestSignup(t *testing.T) {
	ctx := context.Background()
	f := newLoginFixture(t)
	tok := f.newInvite(t)

	rec := f.postSignup(t, tok, signupForm(" Bia_M ", "senha-da-bia-123", "senha-da-bia-123"))
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/" {
		t.Fatalf("sign-up = %d → %q, want 303 → /", rec.Code, rec.Header().Get("Location"))
	}
	u, err := f.users.ByUsername(ctx, "bia_m")
	if err != nil {
		t.Fatalf("account not created: %v", err)
	}
	if !u.InvitedBy.Valid || u.Role != "user" {
		t.Errorf("account = %+v, want a regular user with an inviter", u)
	}
	// Signed in right away.
	home := f.get(t, rec.Result().Cookies()[0], "/")
	if home.Code != http.StatusOK || !strings.Contains(home.Body.String(), `aria-label="Perfil de bia_m"`) {
		t.Errorf("after sign-up, home = %d", home.Code)
	}
	// The invite is spent: the same link now shows the "used" page.
	if rec := f.get(t, nil, "/cadastro?convite="+tok); rec.Code != problemUsed.Status {
		t.Errorf("used invite page = %d", rec.Code)
	}
	if len(f.bySignup.fails) != 1 || f.bySignup.fails[0] != "ip:"+testIP {
		t.Errorf("signup attempts counted = %v, want one for the IP", f.bySignup.fails)
	}
	if strings.Contains(f.logs.String(), "senha-da-bia-123") || strings.Contains(f.logs.String(), tok) {
		t.Error("the password or the invite token was logged")
	}
}

func TestSignupFieldErrors(t *testing.T) {
	tests := []struct {
		name                         string
		form                         url.Values
		wantUser, wantPass, wantConf string
	}{
		{"passwords differ", signupForm("caio", "senha-do-caio-1", "senha-do-caio-2"), "", "", msgConfirmMismatch},
		{"username taken", signupForm("ANA.L", "senha-do-caio-1", "senha-do-caio-1"), msgUsernameTaken, "", ""},
		{"username too short", signupForm("c", "senha-do-caio-1", "senha-do-caio-1"), msgUsernameLength, "", ""},
		{"username with invalid characters", signupForm("caio-s", "senha-do-caio-1", "senha-do-caio-1"), msgUsernameChars, "", ""},
		{"password too short", signupForm("caio", "curta", "curta"), "", msgPasswordShort, ""},
		{"password over 72 bytes", signupForm("caio", strings.Repeat("ã", 40), strings.Repeat("ã", 40)), "", msgPasswordLong, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newLoginFixture(t)
			tok := f.newInvite(t)
			rec := f.postSignup(t, tok, tt.form)
			if rec.Code != http.StatusUnprocessableEntity {
				t.Fatalf("status = %d, want 422", rec.Code)
			}
			body := html.UnescapeString(rec.Body.String())
			for _, msg := range []string{tt.wantUser, tt.wantPass, tt.wantConf} {
				if msg != "" && !strings.Contains(body, msg) {
					t.Errorf("page lacks %q", msg)
				}
			}
			if !strings.Contains(body, `aria-invalid="true"`) {
				t.Error("the field is not marked invalid")
			}
			if strings.Contains(body, tt.form.Get("password")) {
				t.Error("the password was echoed back")
			}
			// The invite is still good.
			if _, err := f.users.CheckInvite(context.Background(), tok); err != nil {
				t.Errorf("a failed sign-up spent the invite: %v", err)
			}
		})
	}
}

func TestSignupLimitsAndInvites(t *testing.T) {
	ctx := context.Background()
	f := newLoginFixture(t)
	tok := f.newInvite(t)

	f.bySignup.block["ip:"+testIP] = true
	rec := f.postSignup(t, tok, signupForm("caio", "senha-do-caio-1", "senha-do-caio-1"))
	if rec.Code != http.StatusTooManyRequests || !strings.Contains(html.UnescapeString(rec.Body.String()), msgSignupTooMany) {
		t.Errorf("blocked IP = %d", rec.Code)
	}
	if _, err := f.users.ByUsername(ctx, "caio"); err == nil {
		t.Error("an account was created from a blocked IP")
	}
	f.bySignup.block["ip:"+testIP] = false

	// The invite is used by someone else between the page and the submit.
	other := signupForm("caio", "senha-do-caio-1", "senha-do-caio-1")
	if _, err := f.users.SignUp(ctx, tok, "bia_m", "senha-da-bia-123"); err != nil {
		t.Fatal(err)
	}
	other.Set("convite", tok)
	rec = f.postSignupRaw(t, other)
	if rec.Code != problemUsed.Status || strings.Contains(rec.Body.String(), "<form") {
		t.Errorf("used invite on submit = %d", rec.Code)
	}
	if _, err := f.users.ByUsername(ctx, "caio"); err == nil {
		t.Error("an account was created with a used invite")
	}
}

// postSignupRaw submits without opening the page for the invite first
// (the invite may already be unusable), using the login page's session.
func (f loginFixture) postSignupRaw(t *testing.T, form url.Values) *httptest.ResponseRecorder {
	t.Helper()
	cookie, csrf := f.openLogin(t)
	form.Set("csrf_token", csrf)
	req := httptest.NewRequest(http.MethodPost, "/cadastro", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.RemoteAddr = testIP + ":40000"
	req.AddCookie(cookie)
	rec := httptest.NewRecorder()
	f.srv.ServeHTTP(rec, req)
	return rec
}

func TestSignupNeedsCSRF(t *testing.T) {
	f := newLoginFixture(t)
	tok := f.newInvite(t)
	form := signupForm("caio", "senha-do-caio-1", "senha-do-caio-1")
	form.Set("convite", tok)
	req := httptest.NewRequest(http.MethodPost, "/cadastro", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec := httptest.NewRecorder()
	f.srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Errorf("sign-up without CSRF = %d, want 403", rec.Code)
	}
	if _, err := f.users.ByUsername(context.Background(), "caio"); err == nil {
		t.Error("an account was created without CSRF")
	}
}
