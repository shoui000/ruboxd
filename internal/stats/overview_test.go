package stats

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/shoui000/ruboxd/internal/db"
	"github.com/shoui000/ruboxd/internal/db/dbq"
	"github.com/shoui000/ruboxd/internal/scraper"
)

// newOverviewReader seeds, around Wednesday 2026-12-02:
//
//	meal 1  09-01 almoco  r1 6 (before the 12 weeks)
//	meal 2  11-30 almoco  r2 8 (tagged bia_m), r3 10 (+1 without account), r4 4
//	meal 3  11-30 jantar  r5 2
//	meal 4  12-01 desjejum r6 7 pending
//	meal 5  12-05 almoco  r7 10 (future)
//	meal 6  11-29 almoco  r8 9 (Sunday of the week before)
//
// Dish ratings this week: frango (prato principal) 8, 10, 6; peixe (opcao)
// 4, 2, 3, the last one at dinner; pudim (sobremesa) 10, 10 (too few);
// frango also 1 on 11-29 (last week) and 1 in the pending review.
func newOverviewReader(t *testing.T) *Reader {
	t.Helper()
	ctx := context.Background()
	conn, err := db.Open(ctx, filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	if _, err := db.Migrate(ctx, conn); err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 11, 30, 15, 0, 0, 0, time.UTC)
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := conn.Exec(q, args...); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	for i, name := range []string{"ana.l", "bia_m", "caio.r", "duda_s"} {
		exec(`INSERT INTO users (id, username, password_hash, role, created_at) VALUES (?, ?, 'x', 'user', ?)`, i+1, name, at)
	}
	exec(`INSERT INTO dishes (id, norm_key, display_name, created_at) VALUES (1, 'frango', 'Frango', ?), (2, 'peixe', 'Peixe', ?), (3, 'pudim', 'Pudim', ?)`, at, at, at)
	meals := []struct {
		date, kind string
	}{{"2026-09-01", "almoco"}, {"2026-11-30", "almoco"}, {"2026-11-30", "jantar"}, {"2026-12-01", "desjejum"}, {"2026-12-05", "almoco"}, {"2026-11-29", "almoco"}}
	for i, m := range meals {
		h := make([]byte, 32)
		h[0] = byte(i)
		exec(`INSERT INTO meals (id, date, kind, notice) VALUES (?, ?, ?, '')`, i+1, m.date, m.kind)
		exec(`INSERT INTO menu_versions (id, meal_id, version_no, content_hash, source, created_at, last_seen_at, is_current) VALUES (?, ?, 1, ?, 'html', ?, ?, 1)`, i+1, i+1, h, at, at)
	}
	reviews := []struct {
		id, user, meal, x2, extra int
		status                    string
	}{
		{1, 1, 1, 6, 0, "valid"}, {2, 1, 2, 8, 0, "valid"}, {3, 2, 2, 10, 1, "valid"}, {4, 3, 2, 4, 0, "valid"},
		{5, 1, 3, 2, 0, "valid"}, {6, 1, 4, 7, 0, "pending"}, {7, 1, 5, 10, 0, "valid"}, {8, 4, 6, 9, 0, "valid"},
	}
	for _, r := range reviews {
		exec(`INSERT INTO reviews (id, user_id, meal_id, menu_version_id, rating_x2, extra_companions, status, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			r.id, r.user, r.meal, r.meal, r.x2, r.extra, r.status, at, at)
	}
	exec(`INSERT INTO review_companions (review_id, user_id) VALUES (2, 2)`)
	exec(`INSERT INTO review_item_ratings (review_id, component, dish_id, rating_x2) VALUES
		(2, 'prato_principal', 1, 8), (3, 'prato_principal', 1, 10), (4, 'prato_principal', 1, 6),
		(2, 'opcao', 2, 4), (4, 'opcao', 2, 2), (5, 'opcao', 2, 3),
		(3, 'sobremesa', 3, 10), (4, 'sobremesa', 3, 10),
		(8, 'prato_principal', 1, 1), (6, 'prato_principal', 1, 1)`)
	return NewReader(conn)
}

func TestOverview(t *testing.T) {
	r := newOverviewReader(t)
	o, err := r.Overview(context.Background(), "2026-12-02")
	if err != nil {
		t.Fatal(err)
	}
	if o.Total != 6 || o.Since != "2026-09-01" {
		t.Errorf("Total %d since %s, want 6 since 2026-09-01 (no pending, no future)", o.Total, o.Since)
	}
	wantKind := map[scraper.Kind]Avg{scraper.Almoco: {5, 37}, scraper.Jantar: {1, 2}}
	if diff := cmp.Diff(wantKind, o.ByKind); diff != "" {
		t.Errorf("ByKind (-want +got):\n%s", diff)
	}
	wantDays := [7]Avg{time.Sunday: {1, 9}, time.Monday: {4, 24}, time.Tuesday: {1, 6}}
	if o.ByWeekday != wantDays {
		t.Errorf("ByWeekday = %v, want %v", o.ByWeekday, wantDays)
	}
	if len(o.Weeks) != WeeksShown || o.Weeks[0].Start != "2026-09-14" || o.Weeks[11].Start != "2026-11-30" {
		t.Fatalf("weeks from %s to %s (%d)", o.Weeks[0].Start, o.Weeks[len(o.Weeks)-1].Start, len(o.Weeks))
	}
	for i, w := range o.Weeks {
		want := Avg{}
		switch i {
		case 10:
			want = Avg{1, 9} // Sunday 11-29 closes the week of 11-23
		case 11:
			want = Avg{4, 24}
		}
		if w.Avg != want {
			t.Errorf("week %s = %v, want %v", w.Start, w.Avg, want)
		}
	}
	if o.Company != (Avg{2, 18}) || o.Alone != (Avg{4, 21}) {
		t.Errorf("company %v alone %v, want {2 18} and {4 21}", o.Company, o.Alone)
	}
	wantBest := &WeekDish{Component: "prato_principal", DishID: 1, Name: "Frango", Date: "2026-11-30", Kind: scraper.Almoco, Avg: Avg{3, 24}}
	wantWorst := &WeekDish{Component: "opcao", DishID: 2, Name: "Peixe", Date: "2026-11-30", Kind: scraper.Jantar, Avg: Avg{3, 9}}
	if diff := cmp.Diff(wantBest, o.Best); diff != "" {
		t.Errorf("Best (-want +got):\n%s", diff)
	}
	if diff := cmp.Diff(wantWorst, o.Worst); diff != "" {
		t.Errorf("Worst (-want +got):\n%s", diff)
	}

	// On a Sunday the week still starts on Monday.
	sun, err := r.Overview(context.Background(), "2026-12-06")
	if err != nil {
		t.Fatal(err)
	}
	if sun.Weeks[11].Start != "2026-11-30" || sun.Total != 7 {
		t.Errorf("on Sunday: last week %s, total %d; want 2026-11-30 and 7 (the 12-05 lunch now counts)", sun.Weeks[11].Start, sun.Total)
	}
	if _, err := r.Overview(context.Background(), "ontem"); err == nil {
		t.Error("a bad date was accepted")
	}
}

func TestOverviewEmpty(t *testing.T) {
	r := newOverviewReader(t)
	o, err := r.Overview(context.Background(), "2026-08-01")
	if err != nil {
		t.Fatal(err)
	}
	if o.Total != 0 || o.Since != "" || o.Best != nil || o.Worst != nil || len(o.Weeks) != WeeksShown || o.Alone.X2() != 0 {
		t.Errorf("empty overview = %+v", o)
	}
}

func TestWeekDishes(t *testing.T) {
	row := func(component string, id int64, name, date, kind string, x2 int64) dbq.ListDishRatingsBetweenRow {
		return dbq.ListDishRatingsBetweenRow{Component: component, DishID: id, DisplayName: name, Date: date, Kind: kind, RatingX2: x2}
	}
	three := func(component string, id int64, name string, x2 ...int64) []dbq.ListDishRatingsBetweenRow {
		var out []dbq.ListDishRatingsBetweenRow
		for _, x := range x2 {
			out = append(out, row(component, id, name, "2026-12-01", "almoco", x))
		}
		return out
	}
	tests := []struct {
		name            string
		rows            []dbq.ListDishRatingsBetweenRow
		best, worst     string
		bestNil, worNil bool
	}{
		{"nothing", nil, "", "", true, true},
		{"too few ratings", three("opcao", 1, "a", 10, 10), "", "", true, true},
		{"one dish is only the best", three("opcao", 1, "a", 10, 10, 10), "a", "", false, true},
		{"tie goes to more ratings", append(three("opcao", 1, "a", 8, 8, 8), three("opcao", 2, "b", 8, 8, 8, 8)...), "b", "a", false, false},
		{"tie with equal counts goes by name, and the worst is never the best", append(three("opcao", 2, "b", 6, 6, 6), three("opcao", 1, "a", 6, 6, 6)...), "a", "b", false, false},
		{"the worst tie also goes to more ratings", append(append(three("opcao", 1, "x", 4, 4, 4, 4, 4), three("opcao", 2, "y", 4, 4, 4)...), three("opcao", 3, "z", 8, 8, 8)...), "z", "x", false, false},
		{"same dish in two components counts apart", append(three("opcao", 1, "a", 2, 2, 2), three("salada", 1, "a", 9, 9, 9)...), "a/salada", "a/opcao", false, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			best, worst := weekDishes(tt.rows)
			name := func(d *WeekDish) string {
				if d == nil {
					return ""
				}
				if tt.name == "same dish in two components counts apart" {
					return d.Name + "/" + d.Component
				}
				return d.Name
			}
			if (best == nil) != tt.bestNil || (worst == nil) != tt.worNil || name(best) != tt.best || name(worst) != tt.worst {
				t.Errorf("best %q worst %q, want %q and %q", name(best), name(worst), tt.best, tt.worst)
			}
		})
	}
}

func TestWeekTop(t *testing.T) {
	r := newOverviewReader(t) // this week: frango 8,0 (3 notes) and peixe 3,0 (3 notes); pudim has 2
	top, err := r.WeekTop(context.Background(), "2026-12-02", 5)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, d := range top {
		names = append(names, d.Name)
	}
	if diff := cmp.Diff([]string{"Frango", "Peixe"}, names); diff != "" {
		t.Errorf("WeekTop (-want +got):\n%s", diff)
	}
	if one, _ := r.WeekTop(context.Background(), "2026-12-02", 1); len(one) != 1 || one[0].Name != "Frango" {
		t.Errorf("WeekTop(1) = %+v", one)
	}
	// Next Monday starts a new week with nothing yet.
	if next, _ := r.WeekTop(context.Background(), "2026-12-07", 5); len(next) != 0 {
		t.Errorf("next week = %+v", next)
	}
	if _, err := r.WeekTop(context.Background(), "x", 5); err == nil {
		t.Error("a bad date was accepted")
	}
}
