package web

import (
	"html"
	"net/http"
	"regexp"
	"strings"
	"testing"
	"time"
)

// seedToday puts on 2026-12-01 (the fixture's "today", noon in Brasília) a
// lunch whose menu changed at 11:20, with two dishes and one review, and a
// cancelled dinner.
func (f loginFixture) seedToday(t *testing.T) {
	t.Helper()
	at := time.Date(2026, 12, 1, 14, 20, 0, 0, time.UTC)
	h1, h2 := make([]byte, 32), make([]byte, 32)
	h2[0] = 1
	f.exec(`INSERT INTO dishes (id, norm_key, display_name, created_at) VALUES (1, 'frango', 'Frango grelhado', ?), (2, 'x', '<script>alert(1)</script>', ?)`, at, at)
	f.exec(`INSERT INTO meals (id, date, kind, notice) VALUES (1, '2026-12-01', 'almoco', ''), (2, '2026-12-01', 'jantar', 'Não haverá jantar hoje.')`)
	f.exec(`INSERT INTO menu_versions (id, meal_id, version_no, content_hash, source, created_at, last_seen_at, is_current) VALUES (1, 1, 1, ?, 'rss', ?, ?, 0), (2, 1, 2, ?, 'html', ?, ?, 1)`,
		h1, at.Add(-time.Hour), at, h2, at, at)
	f.exec(`INSERT INTO menu_items (menu_version_id, component, dish_id, position, tags) VALUES (2, 'prato_principal', 1, 0, '["sem lactose"]'), (2, 'sobremesa', 2, 1, '[]')`)
	f.exec(`INSERT INTO reviews (user_id, meal_id, menu_version_id, rating_x2, created_at, updated_at) VALUES (1, 1, 2, 7, ?, ?)`, at, at)
	f.exec(`INSERT INTO review_item_ratings (review_id, component, dish_id, rating_x2) VALUES (1, 'prato_principal', 1, 8)`)
}

func TestTodayPage(t *testing.T) {
	f := newLoginFixture(t)
	f.seedToday(t)
	cookie := f.signIn(t, "ana.l", anaPassword)
	rec := f.get(t, cookie, "/")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	body := html.UnescapeString(rec.Body.String())
	for _, want := range []string{
		"terça-feira", "1 dez.", "1 de dezembro",
		`refeicao=almoco" aria-current="page">Almoço</a>`,
		"alterado 11:20",
		"Frango grelhado", `<span class="tag">sem lactose</span>`,
		"média de 1 avaliação", "você deu 3,5", `<a class="score-action" href="/avaliar/1">Editar</a>`,
		"Na fila disseram…", "<strong>ana.l</strong>", "★ 3,5",
		"Não haverá jantar hoje.", "abre às 17:00",
		// The same dash as on Pratos and the dish page (#170).
		`aria-label="sem média">—</span>`, `<div class="score-number">—</div>`,
		`<a href="/" aria-current="page">Hoje</a>`,
		`<span class="menu-time">a partir das 10:30</span>`,
		`<h3 class="meal-reviews-meal">Almoço</h3>`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("page lacks %q", want)
		}
	}
	if !strings.Contains(body, `href="/?dia=2026-11-30" aria-label="Dia anterior"`) || !strings.Contains(body, `href="/?dia=2026-12-02" aria-label="Próximo dia"`) {
		t.Error("day navigation links are wrong")
	}
	if strings.Contains(rec.Body.String(), "<script>alert(1)") {
		t.Error("a dish name was not escaped")
	}
	if strings.Contains(body, "voltar para hoje") {
		t.Error("today offers to go back to today")
	}
	// Logging out lives on the profile page (mockup B-perfil), not here.
	if strings.Contains(body, `action="/sair"`) {
		t.Error("the Today page has the logout button")
	}
	if strings.Contains(body, "Ninguém avaliou as refeições deste dia ainda.") {
		t.Error("a day with a review says nobody reviewed it")
	}
	// The breakfast has no menu yet; it is already open (06:30) but has no
	// meal to review, so no Avaliar button for it.
	if n := strings.Count(body, `class="score-action" href=`); n != 1 {
		t.Errorf("%d Avaliar buttons, want 1 (lunch)", n)
	}
	if !strings.Contains(body, "O cardápio ainda não foi publicado.") {
		t.Error("the empty breakfast has no message")
	}

	// Frango has 1 dish rating, below N (3): no average, as on Pratos.
	frango := regexp.MustCompile(`Frango grelhado</span>\s*<span class="leader" aria-hidden="true"></span><span class="avg[^"]*" aria-label="([^"]+)">`)
	if m := frango.FindStringSubmatch(body); m == nil || m[1] != "sem média" {
		t.Errorf("frango below N = %v, want no average", m)
	}
	// With 3 ratings in prato_principal it shows the average (8+10+6)/3.
	at := time.Date(2026, 12, 1, 15, 0, 0, 0, time.UTC)
	f.exec(`INSERT INTO users (id, username, password_hash, role, created_at) VALUES (50, 'bia_m', 'x', 'user', ?), (51, 'caio.r', 'x', 'user', ?)`, at, at)
	f.exec(`INSERT INTO reviews (id, user_id, meal_id, menu_version_id, rating_x2, created_at, updated_at) VALUES (50, 50, 1, 2, 10, ?, ?), (51, 51, 1, 2, 4, ?, ?)`, at, at, at, at)
	f.exec(`INSERT INTO review_item_ratings (review_id, component, dish_id, rating_x2) VALUES (50, 'prato_principal', 1, 10), (51, 'prato_principal', 1, 6)`)
	body = html.UnescapeString(f.get(t, cookie, "/").Body.String())
	if m := frango.FindStringSubmatch(body); m == nil || m[1] != "média 4,0" {
		t.Errorf("frango with N ratings = %v, want média 4,0", m)
	}
}

func TestTodayPageParams(t *testing.T) {
	f := newLoginFixture(t)
	f.seedToday(t)
	cookie := f.signIn(t, "ana.l", anaPassword)
	selected := regexp.MustCompile(`refeicao=(\w+)" aria-current="page"`)

	tests := []struct {
		query, wantDay, wantMeal string
		back                     bool
	}{
		{"", "terça-feira", "almoco", false},
		{"?refeicao=jantar", "terça-feira", "jantar", false},
		{"?refeicao=ceia", "terça-feira", "almoco", false},     // unknown meal: default
		{"?dia=2026-11-30", "segunda-feira", "desjejum", true}, // other day opens on breakfast
		{"?dia=30-11-2026", "terça-feira", "almoco", false},    // bad date: today
		{"?dia=2026-12-02&refeicao=jantar", "quarta-feira", "jantar", true},
	}
	for _, tt := range tests {
		t.Run(tt.query, func(t *testing.T) {
			body := html.UnescapeString(f.get(t, cookie, "/"+tt.query).Body.String())
			if !strings.Contains(body, tt.wantDay) {
				t.Errorf("page lacks %q", tt.wantDay)
			}
			if m := selected.FindStringSubmatch(body); m == nil || m[1] != tt.wantMeal {
				t.Errorf("selected meal = %v, want %s", m, tt.wantMeal)
			}
			if strings.Contains(body, "voltar para hoje") != tt.back {
				t.Errorf("'voltar para hoje' shown = %v, want %v", !tt.back, tt.back)
			}
		})
	}
}

func TestTodayWeekDays(t *testing.T) {
	f := newLoginFixture(t)
	f.seedToday(t)
	cookie := f.signIn(t, "ana.l", anaPassword)
	button := regexp.MustCompile(`<a href="/\?dia=([0-9-]+)" aria-label="([^"]+)"( aria-current="date")?><span class="week-day-name">([^<]+)</span><span class="week-day-num">(\d+)</span></a>`)
	weekdays := "2026-11-30 seg 30|2026-12-01 ter 1|2026-12-02 qua 2|2026-12-03 qui 3|2026-12-04 sex 4"

	tests := []struct {
		name, query string
		want        string // "date abbr day" per button, "|" between them
		current     string
	}{
		{"today, a Tuesday", "", weekdays, "2026-12-01"},
		{"Monday", "?dia=2026-11-30", weekdays, "2026-11-30"},
		{"Friday", "?dia=2026-12-04", weekdays, "2026-12-04"},
		{"Saturday is added to the week", "?dia=2026-12-05", weekdays + "|2026-12-05 sáb 5", "2026-12-05"},
		{"Sunday closes the week", "?dia=2026-12-06", weekdays + "|2026-12-06 dom 6", "2026-12-06"},
		{"week across months", "?dia=2027-01-01", "2026-12-28 seg 28|2026-12-29 ter 29|2026-12-30 qua 30|2026-12-31 qui 31|2027-01-01 sex 1", "2027-01-01"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			body := html.UnescapeString(f.get(t, cookie, "/"+tt.query).Body.String())
			var got []string
			var current []string
			for _, m := range button.FindAllStringSubmatch(body, -1) {
				got = append(got, m[1]+" "+m[4]+" "+m[5])
				if m[3] != "" {
					current = append(current, m[1])
				}
			}
			if g := strings.Join(got, "|"); g != tt.want {
				t.Errorf("day buttons = %s, want %s", g, tt.want)
			}
			if len(current) != 1 || current[0] != tt.current {
				t.Errorf("current day = %v, want [%s]", current, tt.current)
			}
		})
	}
	// The buttons show "SEG 30" but are named in full for screen readers.
	body := html.UnescapeString(f.get(t, cookie, "/").Body.String())
	if !strings.Contains(body, `<a href="/?dia=2026-11-30" aria-label="segunda-feira, 30 de novembro">`) {
		t.Error("the Monday button has no full name")
	}
}

func TestTodayPageNoReviews(t *testing.T) {
	f := newLoginFixture(t)
	f.seedToday(t)
	cookie := f.signIn(t, "ana.l", anaPassword)
	body := html.UnescapeString(f.get(t, cookie, "/?dia=2026-11-30").Body.String())
	if !strings.Contains(body, "Ninguém avaliou as refeições deste dia ainda.") {
		t.Error("a day without reviews does not say so")
	}
	if strings.Contains(body, `class="meal-reviews`) {
		t.Error("a day without reviews lists a meal's reviews")
	}
}

func TestLongDate(t *testing.T) {
	if got := longDate(time.Date(2026, 3, 9, 0, 0, 0, 0, time.UTC)); got != "9 de março" {
		t.Errorf("longDate = %q", got)
	}
	if got := hhmm(time.Date(2026, 12, 1, 20, 5, 0, 0, time.UTC)); got != "17:05" {
		t.Errorf("hhmm = %q, want Brasília time", got)
	}
}

func TestTodayPageWithoutMyReview(t *testing.T) {
	f := newLoginFixture(t)
	f.seedToday(t)
	f.exec(`UPDATE reviews SET comment = 'O frango <b>secou</b>.', status = 'pending'`)
	f.addUser(t)
	cookie := f.signIn(t, "leo_ec", leoPassword)
	body := f.get(t, cookie, "/").Body.String()
	for _, want := range []string{
		"você ainda não avaliou",
		`<a class="score-action" href="/avaliar/1">Avaliar</a>`,
		"“O frango &lt;b&gt;secou&lt;/b&gt;.”",
		`<span class="pill off">aguardando revisão</span>`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("page lacks %q", want)
		}
	}
}
