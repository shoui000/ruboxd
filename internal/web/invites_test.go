package web

import (
	"context"
	"html"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestShortDate(t *testing.T) {
	for in, want := range map[time.Time]string{
		time.Date(2026, 10, 2, 15, 0, 0, 0, time.UTC): "2 out.",
		time.Date(2026, 12, 1, 2, 0, 0, 0, time.UTC):  "30 nov.", // 23:00 in Brasília
		time.Date(2026, 3, 9, 12, 0, 0, 0, time.UTC):  "9 mar.",
	} {
		if got := shortDate(in); got != want {
			t.Errorf("shortDate(%v) = %q, want %q", in, got, want)
		}
	}
}

func TestInvitesPageUser(t *testing.T) {
	ctx := context.Background()
	f := newLoginFixture(t)
	f.addUser(t)
	leo, err := f.users.ByUsername(ctx, "leo_ec")
	if err != nil {
		t.Fatal(err)
	}
	cookie := f.signIn(t, "leo_ec", leoPassword)

	empty := html.UnescapeString(f.get(t, cookie, "/convites").Body.String())
	for _, want := range []string{"0 de 2", "Você ainda não convidou ninguém.", "Cada pessoa pode convidar 2 pessoas no total", "expira em 14 dias", `<a href="/convites" aria-current="page">Convites</a>`} {
		if !strings.Contains(empty, want) {
			t.Errorf("empty page lacks %q", want)
		}
	}

	used, _, err := f.users.CreateInvite(ctx, leo)
	if err != nil {
		t.Fatal(err)
	}
	f.clock.Advance(24 * time.Hour)
	if _, err := f.users.SignUp(ctx, used, "bia_m", "senha-da-bia-123"); err != nil {
		t.Fatal(err)
	}
	f.clock.Advance(24 * time.Hour)
	if _, _, err := f.users.CreateInvite(ctx, leo); err != nil {
		t.Fatal(err)
	}

	rec := f.get(t, cookie, "/convites")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	body := html.UnescapeString(rec.Body.String())
	for _, want := range []string{
		"2 de 2",
		`<span class="used"></span><span class="used"></span>`,
		"Você já usou seus 2 convites",
		"Aguardando cadastro", "criado em 3 dez. · expira em 14 dias", `<span class="pill">pendente</span>`,
		"Usado por bia_m", "criado em 1 dez. · cadastro em 2 dez.", `<span class="pill off">usado</span>`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("page lacks %q", want)
		}
	}
	if strings.Index(body, "Aguardando cadastro") > strings.Index(body, "Usado por bia_m") {
		t.Error("invites are not newest first")
	}
}

func TestInvitesPageAdmin(t *testing.T) {
	f := newLoginFixture(t)
	cookie := f.signIn(t, "ana.l", anaPassword)
	body := html.UnescapeString(f.get(t, cookie, "/convites").Body.String())
	if !strings.Contains(body, "Como admin, você pode convidar quantas pessoas quiser") || strings.Contains(body, " de 2") {
		t.Error("admin page does not show an unlimited quota")
	}
	if strings.Contains(body, "quota-dots") {
		t.Error("admin page shows quota dots")
	}
}

func TestInvitesPageNeedsLogin(t *testing.T) {
	f := newLoginFixture(t)
	if rec := f.get(t, nil, "/convites"); rec.Code != http.StatusSeeOther {
		t.Errorf("without session = %d, want 303 to the login", rec.Code)
	}
}
