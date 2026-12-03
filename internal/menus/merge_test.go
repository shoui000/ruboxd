package menus

import (
	"context"
	"errors"
	"testing"

	"github.com/shoui000/ruboxd/internal/scraper"
)

func TestMergeDishes(t *testing.T) {
	ctx := context.Background()
	s, conn, _ := newStore(t)
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := conn.Exec(q, args...); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	count := func(q string, args ...any) int {
		t.Helper()
		var n int
		if err := conn.QueryRow(q, args...).Scan(&n); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
		return n
	}
	// Dish 1 "Grão de bico" and 2 "Arroz" on 11-30; dish 3 "Grão-de-bico ao
	// curry" on 12-01.
	nov30 := lunch("Grão de bico", "Arroz")
	mustSave(t, s, nov30, SourceRSS, NewVersion)
	mustSave(t, s, scraper.Menu{Date: "2026-12-01", Kind: scraper.Almoco, Items: []scraper.Item{
		{Component: "prato_principal", Dish: dish("Grão-de-bico ao curry")},
	}}, SourceRSS, NewVersion)
	exec(`INSERT INTO users (id, username, password_hash, role, created_at) VALUES (1, 'ana.l', 'x', 'admin', ?), (2, 'leo_ec', 'x', 'user', ?)`, t0, t0)
	exec(`INSERT INTO reviews (id, user_id, meal_id, menu_version_id, rating_x2, created_at, updated_at) VALUES (1, 1, 1, 1, 6, ?, ?), (2, 2, 1, 1, 6, ?, ?)`, t0, t0, t0, t0)
	// Review 1 rated both dishes as prato principal: it keeps dish 3's rating.
	exec(`INSERT INTO review_item_ratings (review_id, component, dish_id, rating_x2) VALUES (1, 'prato_principal', 1, 8), (1, 'prato_principal', 3, 6), (2, 'prato_principal', 1, 4)`)
	exec(`INSERT INTO review_served_items (review_id, component, dish_id, raw_text, position) VALUES (2, 'opcao', 1, 'Grão de bico', 0)`)
	exec(`INSERT INTO dish_aliases (norm_key, dish_id) VALUES ('grao de bico cozido', 1)`)

	if err := s.MergeDishes(ctx, 1, 3, 3); !errors.Is(err, ErrSameDish) {
		t.Errorf("same dish: %v", err)
	}
	for _, ids := range [][2]int64{{3, 99}, {99, 1}} {
		if err := s.MergeDishes(ctx, 1, ids[0], ids[1]); !errors.Is(err, ErrDishNotFound) {
			t.Errorf("merge %v: %v", ids, err)
		}
	}
	if err := s.MergeDishes(ctx, 1, 3, 1); err != nil {
		t.Fatal(err)
	}

	checks := []struct {
		what string
		q    string
		want int
	}{
		{"dish 1 is gone", `SELECT COUNT(*) FROM dishes WHERE id = 1`, 0},
		{"menus name dish 3", `SELECT COUNT(*) FROM menu_items WHERE dish_id = 3`, 2},
		{"review 1 keeps only dish 3's rating", `SELECT COUNT(*) FROM review_item_ratings WHERE review_id = 1 AND dish_id = 3 AND rating_x2 = 6`, 1},
		{"review 1 has one rating", `SELECT COUNT(*) FROM review_item_ratings WHERE review_id = 1`, 1},
		{"review 2's rating moved", `SELECT COUNT(*) FROM review_item_ratings WHERE review_id = 2 AND dish_id = 3 AND rating_x2 = 4`, 1},
		{"the report names dish 3", `SELECT COUNT(*) FROM review_served_items WHERE dish_id = 3`, 1},
		{"the old key is an alias with its name", `SELECT COUNT(*) FROM dish_aliases WHERE norm_key = 'grao de bico' AND dish_id = 3 AND display_name = 'Grão de bico'`, 1},
		{"the old aliases follow", `SELECT COUNT(*) FROM dish_aliases WHERE norm_key = 'grao de bico cozido' AND dish_id = 3`, 1},
		{"the merge is in the audit log", `SELECT COUNT(*) FROM audit_log WHERE action = 'dish.merge' AND actor_id = 1 AND target_id = 3`, 1},
	}
	for _, c := range checks {
		if got := count(c.q); got != c.want {
			t.Errorf("%s: %d, want %d", c.what, got, c.want)
		}
	}

	// Issue #32: reading the same menu again changes nothing.
	mustSave(t, s, nov30, SourceRSS, Unchanged)
	if n := count(`SELECT COUNT(*) FROM menu_versions WHERE meal_id = 1`); n != 1 {
		t.Errorf("%d versions of 11-30, want 1", n)
	}
	// And a new menu with the old name finds dish 3.
	mustSave(t, s, scraper.Menu{Date: "2026-12-02", Kind: scraper.Almoco, Items: []scraper.Item{
		{Component: "prato_principal", Dish: dish("Grão de Bico")},
	}}, SourceRSS, NewVersion)
	if n := count(`SELECT COUNT(*) FROM menu_items WHERE dish_id = 3`); n != 3 {
		t.Errorf("dish 3 in %d menus, want 3", n)
	}
	if n := count(`SELECT COUNT(*) FROM dishes`); n != 2 {
		t.Errorf("%d dishes, want 2 (no new one for the old name)", n)
	}
}

func TestMergeDishesRollsBack(t *testing.T) {
	// An audit entry by a user that does not exist fails the merge: nothing
	// may stay half done.
	s, conn, _ := newStore(t)
	mustSave(t, s, lunch("Grão de bico", "Arroz"), SourceRSS, NewVersion)
	if err := s.MergeDishes(context.Background(), 42, 2, 1); err == nil {
		t.Fatal("merge by an unknown admin succeeded")
	}
	var n int
	if err := conn.QueryRow(`SELECT COUNT(*) FROM dishes`).Scan(&n); err != nil || n != 2 {
		t.Errorf("%d dishes after a failed merge, want 2", n)
	}
}
