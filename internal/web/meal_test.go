package web

import (
	"fmt"
	"html"
	"net/http"
	"regexp"
	"strings"
	"testing"
	"time"
)

// addLunchReviews adds n valid reviews of lunch (meal 1) by new users, each
// newer than the last and all newer than moderationSetup's.
func (f loginFixture) addLunchReviews(t *testing.T, n int) {
	t.Helper()
	for i := 0; i < n; i++ {
		at := time.Date(2026, 12, 1, 15, 1+i, 0, 0, time.UTC)
		id := int64(100 + i)
		f.exec(`INSERT INTO users (id, username, password_hash, role, created_at) VALUES (?, ?, 'x', 'user', ?)`, id, fmt.Sprintf("u%02d", i), at)
		f.exec(`INSERT INTO reviews (user_id, meal_id, menu_version_id, rating_x2, created_at, updated_at) VALUES (?, 1, 2, 6, ?, ?)`, id, at, at)
	}
}

func flat(body string) string {
	return regexp.MustCompile(`>\s+<`).ReplaceAllString(html.UnescapeString(body), "><")
}

func TestMealPage(t *testing.T) {
	f, ana, leo := moderationSetup(t) // ana.l's review 1 and leo_ec's review 2 on lunch
	rec := f.get(t, leo, "/refeicoes/1")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	page := flat(rec.Body.String())
	for _, want := range []string{
		"<title>Almoço de 1 de dezembro · ruboxd</title>",
		"terça-feira", "<h1>1 de dezembro</h1>",
		`<a class="today-link" href="/?dia=2026-12-01&refeicao=almoco">voltar para o dia</a>`,
		`<h2 id="menu-almoco">Almoço</h2>`, "alterado 11:20", "Frango grelhado",
		"média de 2 avaliações", "você deu 1,5",
		`<h2 class="reviews-title">2 avaliações</h2>`,
		`<article class="review" id="avaliacao-1">`, `<article class="review" id="avaliacao-2">`,
		`<input type="hidden" name="pagina" value="1">`,
	} {
		if !strings.Contains(page, want) {
			t.Errorf("meal page lacks %q", want)
		}
	}
	if strings.Contains(page, "review-meal") {
		t.Error("the page of one meal repeats its name on each review")
	}
	if strings.Contains(page, "Moderar") {
		t.Error("a user sees the moderation link")
	}
	if strings.Contains(rec.Body.String(), "<b>cru</b>") {
		t.Error("a comment was not escaped")
	}
	if strings.Contains(page, `class="pager"`) {
		t.Error("one page of reviews has a pager")
	}
	if body := f.get(t, ana, "/refeicoes/1").Body.String(); !strings.Contains(body, `href="/admin/avaliacoes/2"`) {
		t.Error("the admin has no moderation link")
	}

	// The cancelled dinner has a page too.
	if body := html.UnescapeString(f.get(t, leo, "/refeicoes/2").Body.String()); !strings.Contains(body, "Não haverá jantar hoje.") || !strings.Contains(body, "Ninguém avaliou esta refeição ainda.") {
		t.Error("the dinner page lacks the notice or the empty message")
	}

	for _, path := range []string{"/refeicoes/999", "/refeicoes/abc", "/refeicoes/1?pagina=0", "/refeicoes/1?pagina=x", "/refeicoes/1?pagina=9223372036854775807", "/refeicoes/1?pagina=100001"} {
		if code := f.get(t, leo, path).Code; code != http.StatusNotFound {
			t.Errorf("%s = %d, want 404", path, code)
		}
	}
	if rec := f.get(t, nil, "/refeicoes/1"); rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/login" {
		t.Errorf("without a session = %d to %q, want the login", rec.Code, rec.Header().Get("Location"))
	}
}

func TestMealPagePages(t *testing.T) {
	f, _, leo := moderationSetup(t)
	f.addLunchReviews(t, 29) // 31 reviews: 30 on page 1, review 1 (the oldest) on page 2

	first := flat(f.get(t, leo, "/refeicoes/1").Body.String())
	if n := strings.Count(first, `<article class="review"`); n != 30 {
		t.Errorf("page 1 lists %d reviews, want 30", n)
	}
	if !strings.Contains(first, `<h2 class="reviews-title">31 avaliações</h2>`) || !strings.Contains(first, `<span></span><a href="/refeicoes/1?pagina=2">Mais antigas →</a>`) {
		t.Error("page 1 lacks the total or the link to older reviews")
	}
	second := flat(f.get(t, leo, "/refeicoes/1?pagina=2").Body.String())
	if n := strings.Count(second, `<article class="review"`); n != 1 || !strings.Contains(second, `id="avaliacao-1"`) {
		t.Errorf("page 2 lists %d reviews, want only review 1", n)
	}
	if !strings.Contains(second, `<a href="/refeicoes/1">← Mais recentes</a>`) || strings.Contains(second, "Mais antigas") {
		t.Error("page 2 links are wrong")
	}
	if !strings.Contains(second, `<input type="hidden" name="pagina" value="2">`) {
		t.Error("the like form on page 2 does not say its page")
	}
	if body := f.get(t, leo, "/refeicoes/1?pagina=3").Body.String(); !strings.Contains(body, "Não há avaliações nesta página.") {
		t.Error("a page past the end lacks its message")
	}
}

func TestLikeFromMealPage(t *testing.T) {
	f, _, leo := moderationSetup(t)
	tests := []struct {
		name  string
		extra []string
		want  string
	}{
		{"first page", []string{"pagina", "1"}, "/refeicoes/1#avaliacao-1"},
		{"second page", []string{"pagina", "2"}, "/refeicoes/1?pagina=2#avaliacao-1"},
		{"bad page goes to Today", []string{"pagina", "-1"}, "/?dia=2026-12-01&refeicao=almoco#avaliacao-1"},
		{"huge page goes to Today", []string{"pagina", "100001"}, "/?dia=2026-12-01&refeicao=almoco#avaliacao-1"},
		{"no page goes to Today", nil, "/?dia=2026-12-01&refeicao=almoco#avaliacao-1"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := f.postLike(t, leo, "1", true, tt.extra...)
			if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != tt.want {
				t.Errorf("like = %d to %q, want %q", rec.Code, rec.Header().Get("Location"), tt.want)
			}
		})
	}
}

func TestTodayLinksToAllReviews(t *testing.T) {
	f, _, leo := moderationSetup(t)
	link := `<a href="/refeicoes/1">Ver todas as`
	if body := f.get(t, leo, "/?refeicao=almoco").Body.String(); strings.Contains(body, link) {
		t.Error("Today links to all reviews when it already lists them")
	}
	f.addLunchReviews(t, 9) // 11 reviews, Today lists 10
	body := flat(f.get(t, leo, "/?refeicao=almoco").Body.String())
	if n := strings.Count(body, `<article class="review"`); n != 10 {
		t.Errorf("Today lists %d reviews, want 10", n)
	}
	if !strings.Contains(body, `<a href="/refeicoes/1">Ver todas as 11 avaliações do almoço</a>`) {
		t.Error("Today lacks the link to all 11 reviews")
	}
	// Phones only show the link of the selected meal.
	const hidden = `<p class="reviews-more off-tab">`
	if strings.Contains(body, hidden) {
		t.Error("the link of the selected meal is hidden on phones")
	}
	if body := f.get(t, leo, "/?refeicao=jantar").Body.String(); !strings.Contains(body, hidden) {
		t.Error("phones show the link of a meal that is not selected")
	}
	if strings.Contains(body, `name="pagina"`) {
		t.Error("the like forms on Today carry a page")
	}
}
