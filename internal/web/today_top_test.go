package web

import (
	"strings"
	"testing"
	"time"
)

func TestTodayWeekTop(t *testing.T) {
	f := newLoginFixture(t)
	f.seedToday(t) // frango rated 4,0 once on Tuesday 12-01
	ana := f.signIn(t, "ana.l", anaPassword)

	page := flat(f.get(t, ana, "/").Body.String())
	if !strings.Contains(page, `<aside class="card week-top" aria-labelledby="destaques"><h2 id="destaques">Destaques da semana</h2><p class="muted small">média por prato, mínimo de 3 notas</p><p class="muted small">Nenhum prato teve 3 notas esta semana ainda.</p>`) {
		t.Error("the empty highlights are wrong")
	}

	at := time.Date(2026, 12, 1, 15, 0, 0, 0, time.UTC)
	f.exec(`INSERT INTO users (id, username, password_hash, role, created_at) VALUES (50, 'bia_m', 'x', 'user', ?), (51, 'caio.r', 'x', 'user', ?)`, at, at)
	f.exec(`INSERT INTO reviews (id, user_id, meal_id, menu_version_id, rating_x2, created_at, updated_at) VALUES (50, 50, 1, 2, 10, ?, ?), (51, 51, 1, 2, 4, ?, ?)`, at, at, at, at)
	f.exec(`INSERT INTO review_item_ratings (review_id, component, dish_id, rating_x2) VALUES (50, 'prato_principal', 1, 10), (51, 'prato_principal', 1, 6)`)
	page = flat(f.get(t, ana, "/").Body.String())
	want := `<a class="week-top-row" href="/pratos/1?componente=prato_principal"><span class="week-top-line"><span>Frango grelhado</span><strong>4,0</strong></span><span class="bar" aria-hidden="true"><span class="bar-80"></span></span></a><a class="week-top-more" href="/estatisticas">Ver estatísticas</a>`
	if !strings.Contains(page, want) {
		t.Error("frango is not in the highlights with 4,0 and an 80% bar")
	}
	// A day of the week before shows that week, which had nothing.
	if page := f.get(t, ana, "/?dia=2026-11-24").Body.String(); strings.Contains(page, "week-top-row") {
		t.Error("the week before lists this week's dishes")
	}
	// A future day still stops at today.
	if page := f.get(t, ana, "/?dia=2026-12-03").Body.String(); !strings.Contains(page, "Frango grelhado</span><strong>4,0") {
		t.Error("a later day of the same week lost the highlights")
	}
}
