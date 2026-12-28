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
		"Não haverá jantar hoje.",
		// The same dash as on Pratos and the dish page (#170).
		`aria-label="sem média">—</span>`, `<div class="score-number">—</div>`,
		`<a href="/" aria-current="page">Hoje</a>`,
		`<span class="menu-time">a partir das 11:00</span>`,
		`<strong>ana.l</strong><span class="review-meal">· almoço</span>`,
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
	// The breakfast has no menu yet; it is already open (06:45) but has no
	// meal to review, so no Avaliar button for it.
	if n := strings.Count(body, `class="score-action" href=`); n != 1 {
		t.Errorf("%d Avaliar buttons, want 1 (lunch)", n)
	}
	if !strings.Contains(body, "Sem cardápio publicado para esta refeição.") {
		t.Error("the empty breakfast has no message")
	}

	// Only a meal with a menu shows when it opens: the cancelled dinner will
	// not open at all (#194).
	if n := strings.Count(body, "a partir das"); n != 1 || strings.Contains(body, "abre às") {
		t.Errorf("%d cards with an opening time, want only the lunch's; 'abre às' shown = %v", n, strings.Contains(body, "abre às"))
	}
	at0 := time.Date(2026, 12, 1, 14, 0, 0, 0, time.UTC)
	f.exec(`INSERT INTO menu_versions (id, meal_id, version_no, content_hash, source, created_at, last_seen_at, is_current) VALUES (9, 2, 1, ?, 'html', ?, ?, 1)`, make([]byte, 32), at0, at0)
	f.exec(`INSERT INTO menu_items (menu_version_id, component, dish_id, position, tags) VALUES (9, 'prato_principal', 1, 0, '[]')`)
	if body := f.get(t, cookie, "/").Body.String(); !strings.Contains(body, "abre às 17:15") || !strings.Contains(body, "a partir das 17:15") {
		t.Error("a dinner with a menu does not say when it opens")
	}
	f.exec(`DELETE FROM menu_items WHERE menu_version_id = 9`)
	f.exec(`DELETE FROM menu_versions WHERE id = 9`)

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
	if strings.Contains(body, `class="review-list"`) {
		t.Error("a day without reviews has a review list")
	}
	if !strings.Contains(body, `<h2 class="reviews-title day-reviews-title off-tab" id="na-fila">`) {
		t.Error("phones show the title of an empty list")
	}
}

// Desktop lists the reviews of the three meals together, newest first;
// phones hide the ones that are not of the selected tab (#173).
func TestTodayReviewsAreOneList(t *testing.T) {
	f := newLoginFixture(t)
	f.seedToday(t) // ana.l's review 1, of the lunch, at 11:20
	at := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	f.exec(`INSERT INTO meals (id, date, kind, notice) VALUES (3, '2026-12-01', 'desjejum', '')`)
	f.exec(`INSERT INTO menu_versions (id, meal_id, version_no, content_hash, source, created_at, last_seen_at, is_current) VALUES (3, 3, 1, ?, 'html', ?, ?, 1)`, make([]byte, 32), at, at)
	f.exec(`INSERT INTO users (id, username, password_hash, role, created_at) VALUES (50, 'bia_m', 'x', 'user', ?), (51, 'caio.r', 'x', 'user', ?), (52, 'duda', 'x', 'user', ?)`, at, at, at)
	add := func(id, userID, mealID, versionID, extra int, at time.Time) {
		f.exec(`INSERT INTO reviews (id, user_id, meal_id, menu_version_id, rating_x2, extra_companions, created_at, updated_at) VALUES (?, ?, ?, ?, 8, ?, ?, ?)`, id, userID, mealID, versionID, extra, at, at)
	}
	lunch := time.Date(2026, 12, 1, 14, 20, 0, 0, time.UTC) // when review 1 was written
	add(50, 50, 3, 3, 2, at)                                // breakfast, the oldest
	add(51, 51, 3, 3, 0, lunch.Add(time.Hour))              // breakfast, reviewed after lunch
	add(52, 52, 1, 2, 0, lunch)                             // lunch, tied with review 1: higher id first
	cookie := f.signIn(t, "ana.l", anaPassword)
	article := regexp.MustCompile(`<article class="review( off-tab)?" id="avaliacao-(\d+)">.*?<span class="review-meal">· ([^<]+)</span>`)

	tests := []struct {
		tab, want string // "id meal" per review, "-" before the ones phones hide
		title     string // class of the title
	}{
		{"almoco", "-51 desjejum|52 almoço|1 almoço|-50 desjejum", "reviews-title day-reviews-title"},
		{"desjejum", "51 desjejum|-52 almoço|-1 almoço|50 desjejum", "reviews-title day-reviews-title"},
		{"jantar", "-51 desjejum|-52 almoço|-1 almoço|-50 desjejum", "reviews-title day-reviews-title off-tab"},
	}
	for _, tt := range tests {
		t.Run(tt.tab, func(t *testing.T) {
			body := flat(f.get(t, cookie, "/?refeicao="+tt.tab).Body.String())
			var got []string
			for _, m := range article.FindAllStringSubmatch(body, -1) {
				hidden := ""
				if m[1] != "" {
					hidden = "-"
				}
				got = append(got, hidden+m[2]+" "+m[3])
			}
			if g := strings.Join(got, "|"); g != tt.want {
				t.Errorf("reviews = %s, want %s", g, tt.want)
			}
			if !strings.Contains(body, `<h2 class="`+tt.title+`" id="na-fila">`) {
				t.Errorf("the title is not of class %q", tt.title)
			}
			// The verb follows the meal of each review.
			if !strings.Contains(body, "tomou café com 2 pessoas sem conta") {
				t.Error("the breakfast review lacks its companion line")
			}
		})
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

func TestTodayRUNotices(t *testing.T) {
	f := newLoginFixture(t)
	f.seedToday(t)
	cookie := f.signIn(t, "ana.l", anaPassword)
	const block = `<aside class="ru-notices"`
	if strings.Contains(f.get(t, cookie, "/").Body.String(), block) {
		t.Error("a day without notices has the notices block")
	}
	at := time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)
	f.exec(`INSERT INTO ru_notices (url, title, published_at, last_day) VALUES ('https://ru.ufes.br/conteudo/recesso', 'Recesso <b>de</b> fim de ano', ?, '2026-12-28'), ('https://ru.ufes.br/conteudo/velho', 'Aviso vencido', ?, '2026-11-30')`, at, at)

	for query, want := range map[string]bool{"": true, "?dia=2026-12-02": true, "?dia=2026-11-30": false} {
		t.Run("query "+query, func(t *testing.T) {
			body := f.get(t, cookie, "/"+query).Body.String()
			link := `<a href="https://ru.ufes.br/conteudo/recesso" rel="noopener">Recesso &lt;b&gt;de&lt;/b&gt; fim de ano</a>`
			if got := strings.Contains(body, block) && strings.Contains(body, link); got != want {
				t.Errorf("notice shown = %v, want %v", got, want)
			}
			if strings.Contains(body, "Aviso vencido") {
				t.Error("an expired notice is shown")
			}
		})
	}
}
