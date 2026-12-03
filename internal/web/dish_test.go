package web

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/shoui000/ruboxd/internal/scraper"
	"github.com/shoui000/ruboxd/internal/stats"
)

func TestDishPage(t *testing.T) {
	f := newLoginFixture(t)
	f.seedToday(t) // frango (prato principal) rated 4,0 once on the 12-01 lunch, menu changed at 11:20
	ana := f.signIn(t, "ana.l", anaPassword)

	page := flat(f.get(t, ana, "/pratos/1").Body.String())
	for _, want := range []string{
		"<title>Frango grelhado · ruboxd</title>",
		`<a href="/pratos" aria-current="page">Pratos</a>`,
		`<div class="label">Prato principal</div><h1>Frango grelhado</h1><p class="tag">sem lactose</p>`,
		"Só <strong>1 avaliação</strong> até agora. A média aparece a partir de 3",
		`<a href="/refeicoes/1"><span class="dish-main"><span><strong>1 dez.</strong> · almoço</span><span class="dish-meta">servido na versão 2 (trocado às 11:20)</span></span>`,
		`<span class="serving-avg none">—</span><span class="muted small">1 aval.</span>`,
	} {
		if !strings.Contains(page, want) {
			t.Errorf("page lacks %q", want)
		}
	}
	if strings.Contains(page, "O que disseram") || strings.Contains(page, "Distribuição") {
		t.Error("the page has comments or a distribution it should not")
	}

	// Two more ratings (5,0 and 3,0) and a comment rank it.
	at := time.Date(2026, 12, 1, 15, 0, 0, 0, time.UTC)
	f.exec(`INSERT INTO users (id, username, password_hash, role, created_at) VALUES (50, 'bia_m', 'x', 'user', ?), (51, 'caio.r', 'x', 'user', ?)`, at, at)
	f.exec(`INSERT INTO reviews (id, user_id, meal_id, menu_version_id, rating_x2, comment, created_at, updated_at) VALUES (50, 50, 1, 2, 10, 'Frango <b>suculento</b>.', ?, ?), (51, 51, 1, 2, 4, '', ?, ?)`, at, at, at, at)
	f.exec(`INSERT INTO review_item_ratings (review_id, component, dish_id, rating_x2) VALUES (50, 'prato_principal', 1, 10), (51, 'prato_principal', 1, 6)`)
	rec := f.get(t, ana, "/pratos/1?componente=prato_principal")
	page = flat(rec.Body.String())
	for _, want := range []string{
		`<div class="dish-big">4,0</div><p>média de <strong>3 avaliações</strong> do prato<br>refeições com ele: <strong>3,5</strong><br>1º entre os pratos principais</p>`,
		`<li><span class="muted">★ 5</span><span class="bar" aria-hidden="true"><span class="bar-100"></span></span><span>1</span></li>`,
		`<li><span class="muted">★ 2</span><span class="bar" aria-hidden="true"><span class="bar-0"></span></span><span>0</span></li>`,
		`<span class="serving-avg">3,5</span><span class="muted small">3 aval.</span>`,
		`<strong>bia_m</strong><span class="review-rating" aria-label="nota do prato: 5,0">★ 5,0</span>`,
		`<p class="muted small review-when">almoço de 1 dez.</p>`,
	} {
		if !strings.Contains(page, want) {
			t.Errorf("ranked page lacks %q", want)
		}
	}
	if i5, i1 := strings.Index(page, "★ 5</span>"), strings.Index(page, "★ 1</span>"); i5 < 0 || i1 < i5 {
		t.Error("the bands do not go from ★ 5 down to ★ 1")
	}
	if strings.Contains(rec.Body.String(), "<b>suculento</b>") || strings.Contains(f.get(t, ana, "/pratos/2").Body.String(), "<script>alert(1)") {
		t.Error("a comment or a dish name was not escaped")
	}

	for _, path := range []string{"/pratos/999", "/pratos/abc", "/pratos/2?componente=prato_principal", "/pratos/1?componente=xyz"} {
		if code := f.get(t, ana, path).Code; code != http.StatusNotFound {
			t.Errorf("%s = %d, want 404", path, code)
		}
	}
	if rec := f.get(t, nil, "/pratos/1"); rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/login" {
		t.Errorf("without a session = %d to %q", rec.Code, rec.Header().Get("Location"))
	}
}

func TestDishPageOtherComponents(t *testing.T) {
	f := newLoginFixture(t)
	f.seedToday(t)
	// Frango was also the dessert of the 11-30 lunch.
	at := time.Date(2026, 11, 30, 15, 0, 0, 0, time.UTC)
	f.exec(`INSERT INTO meals (id, date, kind, notice) VALUES (3, '2026-11-30', 'almoco', '')`)
	f.exec(`INSERT INTO menu_versions (id, meal_id, version_no, content_hash, source, created_at, last_seen_at, is_current) VALUES (3, 3, 1, ?, 'html', ?, ?, 1)`, make([]byte, 32), at, at)
	f.exec(`INSERT INTO menu_items (menu_version_id, component, dish_id, position, tags) VALUES (3, 'sobremesa', 1, 0, '[]')`)
	ana := f.signIn(t, "ana.l", anaPassword)
	page := flat(f.get(t, ana, "/pratos/1").Body.String())
	if !strings.Contains(page, `Também servido como: <a href="/pratos/1?componente=sobremesa">Sobremesa</a>`) {
		t.Error("the page does not link the other component")
	}
	other := flat(f.get(t, ana, "/pratos/1?componente=sobremesa").Body.String())
	if !strings.Contains(other, `<div class="label">Sobremesa</div>`) || !strings.Contains(other, "cardápio sem alteração") || !strings.Contains(other, "Nenhuma avaliação até agora.") {
		t.Error("the dessert page is wrong")
	}
}

func TestBarStep(t *testing.T) {
	for _, tt := range []struct{ n, top, want int64 }{
		{0, 14, 0}, {1, 14, 10}, {3, 14, 20}, {7, 14, 50}, {14, 14, 100}, {5, 0, 0},
	} {
		if got := barStep(tt.n, tt.top); got != tt.want {
			t.Errorf("barStep(%d, %d) = %d, want %d", tt.n, tt.top, got, tt.want)
		}
	}
}

func TestServingRow(t *testing.T) {
	changed := time.Date(2026, 11, 30, 14, 20, 0, 0, time.UTC)
	tests := []struct {
		name string
		sv   stats.Serving
		note string
		avg  string
		n    string
	}{
		{"menu never changed", stats.Serving{Versions: 1, VersionNo: 1, Current: true, ReviewCount: 3, AvgX2: 8}, "cardápio sem alteração", "4,0", "3 aval."},
		{"came in a new version", stats.Serving{Versions: 2, VersionNo: 2, Current: true, ChangedAt: changed}, "servido na versão 2 (trocado às 11:20)", "—", "sem avaliações"},
		{"only in a replaced version", stats.Serving{Versions: 2, VersionNo: 1, ReviewCount: 1}, "estava na versão 1, depois trocada", "—", "1 aval."},
		{"current first version of a meal with more", stats.Serving{Versions: 3, VersionNo: 1, Current: true, ReviewCount: 2}, "versão 1 de 3", "—", "2 aval."},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tt.sv.Date, tt.sv.Kind, tt.sv.MealID = "2026-11-30", scraper.Jantar, 7
			got := servingRow(tt.sv)
			if got.Note != tt.note || got.Score != tt.avg || got.Count != tt.n || got.Date != "30 nov." || got.Meal != "jantar" || got.URL != "/refeicoes/7" {
				t.Errorf("servingRow = %+v", got)
			}
		})
	}
}

func TestDishPageLimitsServings(t *testing.T) {
	f := newLoginFixture(t)
	f.seedToday(t)
	// 21 more lunches with frango: 22 servings, the page lists 20.
	for i := 0; i < 21; i++ {
		at := time.Date(2026, 10, 1+i, 15, 0, 0, 0, time.UTC)
		id := 100 + i
		h := make([]byte, 32)
		h[0] = byte(i)
		f.exec(`INSERT INTO meals (id, date, kind, notice) VALUES (?, ?, 'almoco', '')`, id, at.Format("2006-01-02"))
		f.exec(`INSERT INTO menu_versions (id, meal_id, version_no, content_hash, source, created_at, last_seen_at, is_current) VALUES (?, ?, 1, ?, 'html', ?, ?, 1)`, id, id, h, at, at)
		f.exec(`INSERT INTO menu_items (menu_version_id, component, dish_id, position, tags) VALUES (?, 'prato_principal', 1, 0, '[]')`, id)
	}
	ana := f.signIn(t, "ana.l", anaPassword)
	page := flat(f.get(t, ana, "/pratos/1").Body.String())
	if n := strings.Count(page, `<a href="/refeicoes/`); n != servingsShown {
		t.Errorf("%d servings listed, want %d", n, servingsShown)
	}
	if !strings.Contains(page, "E mais 2 vezes antes disso.") || !strings.Contains(page, "<strong>1 dez.</strong>") || strings.Contains(page, "<strong>1 out.</strong>") {
		t.Error("the list does not keep the newest 20 and count the rest")
	}
}
