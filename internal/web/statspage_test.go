package web

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/shoui000/ruboxd/internal/stats"
)

func TestStatsPage(t *testing.T) {
	f := newLoginFixture(t)
	f.seedToday(t) // Tuesday 12-01: one lunch review (3,5) that rated frango 4,0
	ana := f.signIn(t, "ana.l", anaPassword)

	page := flat(f.get(t, ana, "/estatisticas").Body.String())
	for _, want := range []string{
		"<title>Estatísticas · ruboxd</title>",
		`<a href="/estatisticas" aria-current="page">Estatísticas</a>`,
		"1 avaliação validada, desde 1 dez.</p>",
		`<div class="card stat-card"><span>Desjejum</span><strong>–</strong><span class="muted small">sem avaliações</span></div>`,
		`<div class="card stat-card"><span>Almoço</span><strong>3,5</strong><span class="muted small">1 aval.</span></div>`,
		`<li><span class="muted">seg</span><span class="bar" aria-hidden="true"><span class="bar-0"></span></span><strong>–</strong></li>`,
		`<li><span class="muted">ter</span><span class="bar" aria-hidden="true"><span class="bar-60"></span></span><strong>3,5</strong></li>`,
		"de 14 set. a 30 nov.; a última foi 3,5.",
		"<tr><th scope=\"row\">30 nov.</th><td>3,5</td></tr>",
		"<tr><th scope=\"row\">23 nov.</th><td>–</td></tr>",
		`<text class="last" x="300" y="59" dx="-8" dy="-10">3,5</text>`,
		"Ainda há poucas avaliações para comparar.",
		"Nenhum prato teve 3 avaliações esta semana ainda.",
		`<a href="/pratos">Ver o ranking completo de pratos</a>`,
	} {
		if !strings.Contains(page, want) {
			t.Errorf("page lacks %q", want)
		}
	}
	if strings.Contains(page, ">dom<") || strings.Contains(page, "<polyline") {
		t.Error("an empty Sunday or a one-point line is drawn")
	}

	// Two more reviews rate frango: it becomes the best dish of the week.
	at := time.Date(2026, 12, 1, 15, 0, 0, 0, time.UTC)
	f.exec(`INSERT INTO users (id, username, password_hash, role, created_at) VALUES (50, 'bia_m', 'x', 'user', ?), (51, 'caio.r', 'x', 'user', ?)`, at, at)
	f.exec(`INSERT INTO reviews (id, user_id, meal_id, menu_version_id, rating_x2, extra_companions, created_at, updated_at) VALUES (50, 50, 1, 2, 10, 2, ?, ?), (51, 51, 1, 2, 4, 0, ?, ?)`, at, at, at, at)
	f.exec(`INSERT INTO review_item_ratings (review_id, component, dish_id, rating_x2) VALUES (50, 'prato_principal', 1, 10), (51, 'prato_principal', 1, 6)`)
	page = flat(f.get(t, ana, "/estatisticas").Body.String())
	if !strings.Contains(page, `<li><a href="/pratos/1?componente=prato_principal"><span class="dish-main"><span class="label">Melhor prato da semana</span><span class="dish-name">Frango grelhado</span><span class="dish-meta">almoço de 1 dez. · 3 aval.</span></span><span class="dish-avg">4,0</span></a></li>`) {
		t.Error("frango is not the best dish of the week")
	}
	if strings.Contains(page, "Pior prato da semana") {
		t.Error("a single dish is also the worst")
	}
	if !strings.Contains(page, "<div><span>Acompanhado</span><strong>5,0</strong><span class=\"muted small\">1 aval.</span></div>") {
		t.Error("the review with people without an account is not counted as accompanied")
	}

	if rec := f.get(t, nil, "/estatisticas"); rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/login" {
		t.Errorf("without a session = %d to %q", rec.Code, rec.Header().Get("Location"))
	}
}

func TestStatsPageEmpty(t *testing.T) {
	f := newLoginFixture(t)
	ana := f.signIn(t, "ana.l", anaPassword)
	page := flat(f.get(t, ana, "/estatisticas").Body.String())
	for _, want := range []string{"Nenhuma avaliação validada ainda.", "Nenhuma avaliação nas últimas 12 semanas."} {
		if !strings.Contains(page, want) {
			t.Errorf("empty page lacks %q", want)
		}
	}
	if strings.Contains(page, `class="last"`) {
		t.Error("the empty chart has a last value")
	}
}

func TestChartOf(t *testing.T) {
	weeks := make([]stats.Week, 12)
	for i := range weeks {
		weeks[i].Start = time.Date(2026, 9, 14+7*i, 0, 0, 0, 0, time.UTC).Format("2006-01-02")
	}
	weeks[0].Avg = stats.Avg{Count: 1, SumX2: 2}  // 1,0 at the bottom
	weeks[1].Avg = stats.Avg{Count: 2, SumX2: 20} // 5,0 at the top
	weeks[3].Avg = stats.Avg{Count: 1, SumX2: 6}  // alone: a dot, no line
	weeks[10].Avg = stats.Avg{Count: 1, SumX2: 6}
	weeks[11].Avg = stats.Avg{Count: 4, SumX2: 30} // 3,75 → 3,8
	c := chartOf(weeks)
	if diff := cmp.Diff([]string{"30,140 54,10", "275,75 300,51"}, c.Lines); diff != "" {
		t.Errorf("Lines (-want +got):\n%s", diff)
	}
	if len(c.Dots) != 5 || c.Last != (chartPoint{300, 51}) || c.LastLabel != "3,8" || c.Empty {
		t.Errorf("dots %d, last %v %q, empty %v", len(c.Dots), c.Last, c.LastLabel, c.Empty)
	}
	if c.Y5 != 10 || c.Y3 != 75 || c.Y1 != 140 || c.First != "14 set." || c.Final != "30 nov." {
		t.Errorf("axis %d %d %d, dates %s to %s", c.Y5, c.Y3, c.Y1, c.First, c.Final)
	}
	if c.Label != "Média semanal das últimas 12 semanas, de 14 set. a 30 nov.; a última foi 3,8. Os valores estão na tabela a seguir." ||
		len(c.Rows) != 12 || c.Rows[1] != (statsCard{Label: "21 set.", Score: "5,0"}) || c.Rows[2].Score != "–" {
		t.Errorf("Label = %q, rows %v", c.Label, c.Rows)
	}
}

func TestSocialText(t *testing.T) {
	a := func(n, sum int64) stats.Avg { return stats.Avg{Count: n, SumX2: sum} }
	tests := []struct {
		name           string
		alone, company stats.Avg
		want           string
	}{
		{"too few alone", a(2, 12), a(5, 40), "Ainda há poucas avaliações para comparar."},
		{"too few with company", a(5, 40), a(2, 12), "Ainda há poucas avaliações para comparar."},
		{"same", a(3, 18), a(4, 24), "Sozinho ou acompanhado, a média é a mesma."},
		{"half a star more", a(3, 18), a(3, 21), "Quem come acompanhado dá, em média, meia estrela a mais."},
		{"less", a(3, 21), a(3, 18), "Quem come acompanhado dá, em média, meia estrela a menos."},
		{"one decimal", a(3, 18), a(3, 19), "Quem come acompanhado dá, em média, 0,2 estrela a mais."},
		{"plural from two", a(3, 3), a(3, 15), "Quem come acompanhado dá, em média, 2,0 estrelas a mais."},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := socialText(tt.alone, tt.company); got != tt.want {
				t.Errorf("socialText = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestStatsFormat(t *testing.T) {
	for n, want := range map[int64]string{0: "0", 999: "999", 1284: "1.284", 1234567: "1.234.567"} {
		if got := thousands(n); got != want {
			t.Errorf("thousands(%d) = %q, want %q", n, got, want)
		}
	}
	for x2, want := range map[float64]int{2: 0, 10: 100, 6: 50, 6.4: 60, 7.5: 70, 1: 0} {
		if got := scorePct(x2); got != want {
			t.Errorf("scorePct(%v) = %d, want %d", x2, got, want)
		}
	}
}
