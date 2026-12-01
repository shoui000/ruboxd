package web

import (
	"context"
	"html"
	"net/http"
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
