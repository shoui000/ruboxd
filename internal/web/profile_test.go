package web

import (
	"context"
	"fmt"
	"html"
	"net/http"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/shoui000/ruboxd/internal/accounts"
	"github.com/shoui000/ruboxd/internal/profile"
)

// signUpLeo creates leo_ec with an invite from ana.l and returns his id.
func (f loginFixture) signUpLeo(t *testing.T) int64 {
	t.Helper()
	ctx := context.Background()
	ana, err := f.users.ByUsername(ctx, "ana.l")
	if err != nil {
		t.Fatal(err)
	}
	tok, _, err := f.users.CreateInvite(ctx, ana)
	if err != nil {
		t.Fatal(err)
	}
	leo, err := f.users.SignUp(ctx, tok, "leo_ec", leoPassword)
	if err != nil {
		t.Fatal(err)
	}
	return leo.ID
}

// seedMeals creates n lunches, one a day backwards from 2026-12-01, each
// with a current menu version of the same id.
func (f loginFixture) seedMeals(t *testing.T, n int) {
	t.Helper()
	at := time.Date(2026, 12, 1, 14, 0, 0, 0, time.UTC)
	for i := range n {
		date := at.AddDate(0, 0, -i).Format("2006-01-02")
		f.exec(`INSERT INTO meals (id, date, kind) VALUES (?, ?, 'almoco')`, i+1, date)
		f.exec(`INSERT INTO menu_versions (id, meal_id, version_no, content_hash, source, created_at, last_seen_at, is_current)
			VALUES (?1, ?1, 1, randomblob(32), 'rss', ?2, ?2, 1)`, i+1, at)
	}
}

func TestProfilePage(t *testing.T) {
	f := newLoginFixture(t)
	leo := f.signUpLeo(t)
	f.seedMeals(t, 3)
	at := time.Date(2026, 12, 1, 15, 0, 0, 0, time.UTC)
	f.exec(`INSERT INTO reviews (user_id, meal_id, menu_version_id, rating_x2, comment, status, created_at, updated_at) VALUES
		(?1, 1, 1, 7, 'O curry estava <b>ótimo</b>.', 'valid', ?2, ?2),
		(?1, 2, 2, 5, '', 'pending', ?2, ?2),
		(?1, 3, 3, 1, '', 'invalid', ?2, ?2)`, leo, at)

	rec := f.get(t, f.signIn(t, "leo_ec", leoPassword), "/perfil")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	raw := rec.Body.String()
	body := html.UnescapeString(raw)
	for _, want := range []string{
		`<h1 class="username">leo_ec</h1>`, "desde dez. 2026 · convite de ana.l",
		"<dt>avaliações</dt><dd>2</dd>", "<dt>sua média</dt><dd>3,0</dd>", // (7 + 5) / 2; the invalid one is left out
		`href="/convites"`, "0 de 2 usados",
		"Almoço de 1 dez.", "★ 3,5", `aria-label="nota: 3,5 estrelas"`, `aria-label="nota: 0,5 estrela"`, "“O curry estava <b>ótimo</b>.”", "<span>validada</span>", `href="/avaliar/1">Editar</a>`,
		"Almoço de 30 nov.", "pendente: comeu algo diferente, aguardando revisão",
		"Almoço de 29 nov.", "invalidada pela moderação",
		`action="/sair"`, `<a href="/perfil" aria-current="page">`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("page lacks %q", want)
		}
	}
	if !regexp.MustCompile(`action="/sair">\s*<input type="hidden" name="csrf_token" value="[^"]+">`).MatchString(raw) {
		t.Error("the logout form lacks the CSRF token")
	}
	if strings.Contains(raw, "<b>ótimo") {
		t.Error("a comment was not escaped")
	}
	if strings.Index(body, "1 dez.") > strings.Index(body, "30 nov.") {
		t.Error("reviews are not newest first")
	}
	if strings.Contains(body, "Mostrando as") {
		t.Error("a short list says it was cut")
	}
}

func TestProfilePageAdminWithoutReviews(t *testing.T) {
	f := newLoginFixture(t)
	f.signUpLeo(t) // ana.l's one invite, now used
	ctx := context.Background()
	ana, err := f.users.ByUsername(ctx, "ana.l")
	if err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if _, _, err := f.users.CreateInvite(ctx, ana); err != nil {
			t.Fatal(err)
		}
	}
	body := html.UnescapeString(f.get(t, f.signIn(t, "ana.l", anaPassword), "/perfil").Body.String())
	for _, want := range []string{
		"desde dez. 2026</p>", "<dt>avaliações</dt><dd>0</dd>", "<dt>sua média</dt><dd>–</dd>",
		"3 criados · 2 aguardando cadastro", "Você ainda não avaliou nenhuma refeição",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("page lacks %q", want)
		}
	}
	if strings.Contains(body, "convite de") {
		t.Error("the first admin shows who invited her")
	}
}

func TestProfilePageSaysWhenListIsCut(t *testing.T) {
	f := newLoginFixture(t)
	leo := f.signUpLeo(t)
	f.seedMeals(t, profile.MaxReviews)
	at := time.Date(2026, 12, 1, 15, 0, 0, 0, time.UTC)
	for i := range profile.MaxReviews {
		f.exec(`INSERT INTO reviews (user_id, meal_id, menu_version_id, rating_x2, created_at, updated_at) VALUES (?1, ?2, ?2, 6, ?3, ?3)`, leo, i+1, at)
	}
	body := f.get(t, f.signIn(t, "leo_ec", leoPassword), "/perfil").Body.String()
	if want := fmt.Sprintf("Mostrando as %d avaliações mais recentes.", profile.MaxReviews); !strings.Contains(html.UnescapeString(body), want) {
		t.Errorf("page lacks %q", want)
	}
}

func TestProfileNeedsSession(t *testing.T) {
	f := newLoginFixture(t)
	rec := f.get(t, nil, "/perfil")
	if rec.Code != http.StatusSeeOther || !strings.HasPrefix(rec.Header().Get("Location"), "/login") {
		t.Errorf("status = %d, Location = %q; want a redirect to /login", rec.Code, rec.Header().Get("Location"))
	}
}

func TestInvitesSummary(t *testing.T) {
	tests := []struct {
		quota   accounts.Quota
		pending int
		want    string
	}{
		{accounts.Quota{Used: 0, Limit: 2}, 0, "0 de 2 usados"},
		{accounts.Quota{Used: 1, Limit: 2}, 1, "1 de 2 usados · 1 aguardando cadastro"},
		{accounts.Quota{Used: 2, Limit: 2}, 2, "2 de 2 usados · 2 aguardando cadastro"},
		{accounts.Quota{Used: 1, Unlimited: true}, 0, "1 criado"},
		{accounts.Quota{Used: 5, Unlimited: true}, 3, "5 criados · 3 aguardando cadastro"},
	}
	for _, tt := range tests {
		t.Run(tt.want, func(t *testing.T) {
			if got := invitesSummary(tt.quota, tt.pending); got != tt.want {
				t.Errorf("invitesSummary(%+v, %d) = %q, want %q", tt.quota, tt.pending, got, tt.want)
			}
		})
	}
}
