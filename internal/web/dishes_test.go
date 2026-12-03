package web

import (
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestDishesPage(t *testing.T) {
	f := newLoginFixture(t)
	f.seedToday(t) // lunch of 12-01: frango (rated 4,0 once) and a dish named <script>
	ana := f.signIn(t, "ana.l", anaPassword)

	page := flat(f.get(t, ana, "/pratos").Body.String())
	for _, want := range []string{
		"<title>Pratos · ruboxd</title>",
		`<a href="/pratos" aria-current="page">Pratos</a>`,
		"2 pratos já servidos no RU de Goiabeiras.",
		`<a href="/pratos" aria-current="page">Todos</a>`,
		`<a href="/pratos?componente=prato_principal">Prato principal</a>`,
		`<a href="/pratos?componente=sobremesa">Sobremesa</a>`,
		`<a href="/pratos" aria-current="page">Nota do prato</a>`,
		`<a href="/pratos?ordem=refeicao">Nota da refeição</a>`,
		"Média das notas dadas a este prato na avaliação prato a prato.",
		`<span class="dish-name">Frango grelhado</span>`,
		`<span class="dish-meta">servido 1 vez · último 1 dez. · <span class="tag">sem lactose</span></span>`,
		`<span class="dish-avg none" aria-label="sem média">—</span><span class="muted small">1 avaliação</span>`,
		`<span class="muted small">sem avaliações</span>`,
		"Pratos com menos de 3 avaliações aparecem no fim, sem posição no ranking.",
	} {
		if !strings.Contains(page, want) {
			t.Errorf("page lacks %q", want)
		}
	}
	if raw := f.get(t, ana, "/pratos").Body.String(); strings.Contains(raw, "<script>alert(1)") {
		t.Error("a dish name was not escaped")
	}

	// Two more ratings of frango (5,0 and 3,0) give it a rank: (4 + 5 + 3) / 3.
	at := time.Date(2026, 12, 1, 15, 0, 0, 0, time.UTC)
	f.exec(`INSERT INTO users (id, username, password_hash, role, created_at) VALUES (50, 'bia_m', 'x', 'user', ?), (51, 'caio.r', 'x', 'user', ?)`, at, at)
	f.exec(`INSERT INTO reviews (id, user_id, meal_id, menu_version_id, rating_x2, created_at, updated_at) VALUES (50, 50, 1, 2, 10, ?, ?), (51, 51, 1, 2, 4, ?, ?)`, at, at, at, at)
	f.exec(`INSERT INTO review_item_ratings (review_id, component, dish_id, rating_x2) VALUES (50, 'prato_principal', 1, 10), (51, 'prato_principal', 1, 6)`)
	page = flat(f.get(t, ana, "/pratos").Body.String())
	if !strings.Contains(page, `<li><a href="/pratos/1?componente=prato_principal"><span class="dish-rank">1</span><span class="dish-main"><span class="label">Prato principal</span><span class="dish-name">Frango grelhado</span>`) ||
		!strings.Contains(page, `<span class="dish-avg">4,0</span><span class="muted small">3 aval.</span>`) {
		t.Error("frango is not ranked first with 4,0 from 3 ratings")
	}
	// By meal: the lunch's three reviews (3,5, 5,0 and 2,0) average 3,5.
	page = flat(f.get(t, ana, "/pratos?ordem=refeicao").Body.String())
	if !strings.Contains(page, `<span class="dish-avg">3,5</span><span class="muted small">3 aval.</span>`) ||
		!strings.Contains(page, "Média da nota geral das refeições em que o prato apareceu.") ||
		!strings.Contains(page, `<a href="/pratos?ordem=refeicao" aria-current="page">Nota da refeição</a>`) {
		t.Error("the meal ranking is wrong")
	}
}

func TestDishesPageParams(t *testing.T) {
	f := newLoginFixture(t)
	f.seedToday(t)
	ana := f.signIn(t, "ana.l", anaPassword)
	tests := []struct {
		name    string
		path    string
		want    []string
		notWant []string
	}{
		{"filter keeps the search and the order", "/pratos?q=fr&ordem=refeicao&componente=prato_principal", []string{
			`<a href="/pratos?componente=prato_principal&ordem=refeicao&q=fr" aria-current="page">Prato principal</a>`,
			`<a href="/pratos?componente=sobremesa&ordem=refeicao&q=fr">Sobremesa</a>`,
			`<a href="/pratos?componente=prato_principal&q=fr">Nota do prato</a>`,
			`<input type="search" name="q" value="fr"`,
			`<input type="hidden" name="componente" value="prato_principal">`,
			`<input type="hidden" name="ordem" value="refeicao">`,
			"Frango grelhado",
		}, nil},
		{"one component", "/pratos?componente=sobremesa", []string{`class="dish-name"><script>alert(1)</script></span>`}, []string{"Frango grelhado"}},
		{"unknown component shows all", "/pratos?componente=pao", []string{`<a href="/pratos" aria-current="page">Todos</a>`, "Frango grelhado"}, nil},
		{"search ignores case and accents", "/pratos?q=FRÁNGO", []string{"Frango grelhado"}, []string{"alert(1)"}},
		{"no match", "/pratos?q=<b>feijoada</b>", []string{"Nenhum prato encontrado para “<b>feijoada</b>”."}, []string{"dish-list"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := f.get(t, ana, tt.path)
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d", rec.Code)
			}
			page := flat(rec.Body.String())
			for _, w := range tt.want {
				if !strings.Contains(page, w) {
					t.Errorf("page lacks %q", w)
				}
			}
			for _, w := range tt.notWant {
				if strings.Contains(page, w) {
					t.Errorf("page has %q", w)
				}
			}
		})
	}
	if raw := f.get(t, ana, "/pratos?q=<b>x</b>").Body.String(); strings.Contains(raw, "<b>x</b>") {
		t.Error("the search was not escaped")
	}
	if rec := f.get(t, nil, "/pratos"); rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/login" {
		t.Errorf("without a session = %d to %q", rec.Code, rec.Header().Get("Location"))
	}
}

func TestDishesPageEmpty(t *testing.T) {
	f := newLoginFixture(t)
	ana := f.signIn(t, "ana.l", anaPassword)
	page := flat(f.get(t, ana, "/pratos").Body.String())
	if !strings.Contains(page, "0 pratos já servidos") || !strings.Contains(page, "Nenhum prato servido ainda.") {
		t.Error("the empty page lacks its messages")
	}
}

func TestComponentName(t *testing.T) {
	for _, tt := range []struct{ component, title, want string }{
		{"opcao", "", "Opção"},
		{"outro", "Ceia de Natal", "Ceia de Natal"},
		{"outro", "", "Outros"},
	} {
		if got := componentName(tt.component, tt.title); got != tt.want {
			t.Errorf("componentName(%q, %q) = %q, want %q", tt.component, tt.title, got, tt.want)
		}
	}
}
