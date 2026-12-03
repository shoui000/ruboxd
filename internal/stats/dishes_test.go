package stats

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"

	"github.com/shoui000/ruboxd/internal/db"
)

// newReader seeds three days of lunch:
//
//   - 11-28: frango (prato_principal) and grao (opcao, "vegano");
//   - 11-29: v1 had peixe (replaced, but a valid review chose it), v2
//     (current) has frango and grao (opcao, now "vegano" and "sem gluten");
//   - 11-30: grao as prato_principal; the replaced v1 had frango as
//     sobremesa, chosen only by a pending review, so it does not count;
//   - 12-05 (future): frango again, not served yet.
//
// Reviews: three valid ones on 11-28 and 11-29, one pending and one invalid.
func newReader(t *testing.T) *Reader {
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
	at := time.Date(2026, 11, 28, 15, 0, 0, 0, time.UTC)
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := conn.Exec(q, args...); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	hash := func(b byte) []byte { h := make([]byte, 32); h[0] = b; return h }
	exec(`INSERT INTO users (id, username, password_hash, role, created_at) VALUES (1, 'ana.l', 'x', 'admin', ?), (2, 'leo_ec', 'x', 'user', ?), (3, 'bia_m', 'x', 'user', ?)`, at, at, at)
	exec(`INSERT INTO dishes (id, norm_key, display_name, created_at) VALUES
		(1, 'frango grelhado', 'Frango grelhado', ?), (2, 'grao-de-bico ao curry', 'Grão-de-bico ao curry', ?), (3, 'peixe', 'Peixe', ?)`, at, at, at)
	exec(`INSERT INTO meals (id, date, kind, notice) VALUES
		(1, '2026-11-28', 'almoco', ''), (2, '2026-11-29', 'almoco', ''), (3, '2026-11-30', 'almoco', ''), (4, '2026-12-05', 'almoco', '')`)
	exec(`INSERT INTO menu_versions (id, meal_id, version_no, content_hash, source, created_at, last_seen_at, is_current) VALUES
		(1, 1, 1, ?, 'html', ?, ?, 1), (2, 2, 1, ?, 'rss', ?, ?, 0), (3, 2, 2, ?, 'html', ?, ?, 1),
		(4, 3, 2, ?, 'html', ?, ?, 1), (5, 4, 1, ?, 'html', ?, ?, 1), (6, 3, 1, ?, 'rss', ?, ?, 0)`,
		hash(1), at, at, hash(2), at, at, hash(3), at, at, hash(4), at, at, hash(5), at, at, hash(6), at, at)
	exec(`INSERT INTO menu_items (menu_version_id, component, dish_id, position, tags) VALUES
		(1, 'prato_principal', 1, 0, '[]'), (1, 'opcao', 2, 1, '["vegano"]'),
		(2, 'prato_principal', 3, 0, '[]'),
		(3, 'prato_principal', 1, 0, '[]'), (3, 'opcao', 2, 1, '["vegano","sem glúten"]'),
		(4, 'prato_principal', 2, 0, '[]'),
		(5, 'prato_principal', 1, 0, '[]'),
		(6, 'sobremesa', 1, 0, '[]')`)
	// Overall ratings: 8, 6 and 10 valid; 2 pending and 1 invalid do not count.
	// Review 3 chose the replaced v1 of 11-29 (peixe).
	exec(`INSERT INTO reviews (id, user_id, meal_id, menu_version_id, rating_x2, status, created_at, updated_at) VALUES
		(1, 1, 1, 1, 8, 'valid', ?, ?), (2, 2, 1, 1, 6, 'valid', ?, ?), (3, 3, 2, 2, 10, 'valid', ?, ?),
		(4, 1, 2, 3, 2, 'pending', ?, ?), (5, 2, 2, 3, 1, 'invalid', ?, ?), (6, 2, 3, 6, 4, 'pending', ?, ?)`,
		at, at, at, at, at, at, at, at, at, at, at, at)
	exec(`INSERT INTO review_item_ratings (review_id, component, dish_id, rating_x2) VALUES
		(1, 'prato_principal', 1, 9), (2, 'prato_principal', 1, 7), (1, 'opcao', 2, 4),
		(3, 'prato_principal', 3, 10), (4, 'prato_principal', 1, 1), (5, 'opcao', 2, 1)`)
	return NewReader(conn)
}

// byKey compares lists of dishes in any order: Dishes does not sort.
var byKey = cmpopts.SortSlices(func(a, b Dish) bool {
	if a.Component != b.Component {
		return a.Component < b.Component
	}
	return a.DishID < b.DishID
})

func TestDishes(t *testing.T) {
	r := newReader(t)
	got, err := r.Dishes(context.Background(), "2026-12-02")
	if err != nil {
		t.Fatal(err)
	}
	want := []Dish{
		{Component: "prato_principal", DishID: 2, Name: "Grão-de-bico ao curry", normKey: "grao-de-bico ao curry", Tags: []string{},
			TimesServed: 1, LastServed: "2026-11-30"},
		{Component: "prato_principal", DishID: 1, Name: "Frango grelhado", normKey: "frango grelhado", Tags: []string{},
			TimesServed: 2, LastServed: "2026-11-29", DishCount: 2, DishAvgX2: 8, MealCount: 2, MealAvgX2: 7},
		{Component: "opcao", DishID: 2, Name: "Grão-de-bico ao curry", normKey: "grao-de-bico ao curry", Tags: []string{"vegano", "sem glúten"},
			TimesServed: 2, LastServed: "2026-11-29", DishCount: 1, DishAvgX2: 4, MealCount: 2, MealAvgX2: 7},
		// The replaced v1 of 11-29 counts too: a valid review says it was served.
		{Component: "prato_principal", DishID: 3, Name: "Peixe", normKey: "peixe", Tags: []string{},
			TimesServed: 1, LastServed: "2026-11-29", DishCount: 1, DishAvgX2: 10, MealCount: 1, MealAvgX2: 10},
	}
	if diff := cmp.Diff(want, got, cmp.AllowUnexported(Dish{}), cmpopts.EquateEmpty(), byKey); diff != "" {
		t.Errorf("Dishes (-want +got):\n%s", diff)
	}
	if n := DistinctDishes(got); n != 3 {
		t.Errorf("DistinctDishes = %d, want 3", n)
	}
	if diff := cmp.Diff([]string{"prato_principal", "opcao"}, Components(got)); diff != "" {
		t.Errorf("Components (-want +got):\n%s", diff)
	}

	// The future lunch counts once its day comes.
	later, err := r.Dishes(context.Background(), "2026-12-05")
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range later {
		if d.DishID == 1 && (d.TimesServed != 3 || d.LastServed != "2026-12-05") {
			t.Errorf("frango on 12-05: served %d, last %s; want 3, 2026-12-05", d.TimesServed, d.LastServed)
		}
	}
	if none, _ := r.Dishes(context.Background(), "2026-11-01"); len(none) != 0 {
		t.Errorf("before any meal: %d dishes", len(none))
	}
}

func dish(component string, id int64, name string, dishCount int64, dishAvg float64, mealCount int64, mealAvg float64) Dish {
	return Dish{Component: component, DishID: id, Name: name, normKey: name, DishCount: dishCount, DishAvgX2: dishAvg, MealCount: mealCount, MealAvgX2: mealAvg}
}

func TestRank(t *testing.T) {
	dishes := []Dish{
		dish("opcao", 1, "grao de bico", 38, 8.4, 40, 7.8),
		dish("opcao", 2, "torta de canjiquinha", 21, 8.0, 3, 6.8),
		dish("opcao", 3, "omelete", 17, 8.0, 17, 7.2), // ties torta: fewer ratings, after it
		dish("opcao", 4, "lasanha de berinjela", 2, 10, 2, 9),
		dish("opcao", 5, "quibe de abobora", 1, 9, 30, 5),
		dish("prato_principal", 6, "frango grelhado", 3, 6, 3, 6), // exactly MinRatings
		dish("prato_principal", 7, "arroz", 0, 0, 0, 0),
	}
	type row struct {
		ID    int64
		Rank  int
		Score float64
		Count int64
	}
	tests := []struct {
		name      string
		by        Sort
		component string
		query     string
		want      []row
	}{
		{"by dish, all components", ByDish, "", "", []row{
			{1, 1, 8.4, 38}, {2, 2, 8.0, 21}, {3, 3, 8.0, 17}, {6, 4, 6, 3},
			{4, 0, 0, 2}, {5, 0, 0, 1}, {7, 0, 0, 0},
		}},
		{"by meal uses the meal count for the minimum", ByMeal, "", "", []row{
			{1, 1, 7.8, 40}, {3, 2, 7.2, 17}, {2, 3, 6.8, 3}, {6, 4, 6, 3}, {5, 5, 5, 30},
			{4, 0, 0, 2}, {7, 0, 0, 0},
		}},
		{"one component", ByDish, "prato_principal", "", []row{{6, 1, 6, 3}, {7, 0, 0, 0}}},
		{"search ignores case, accents and spaces", ByDish, "", "  ABÓBORA ", []row{{5, 0, 0, 1}}},
		{"search inside the name", ByDish, "opcao", "de", []row{{1, 1, 8.4, 38}, {2, 2, 8.0, 21}, {4, 0, 0, 2}, {5, 0, 0, 1}}},
		{"no match", ByDish, "", "feijoada", nil},
		{"unknown component", ByDish, "pao", "", nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var got []row
			for _, r := range Rank(dishes, tt.by, tt.component, tt.query) {
				got = append(got, row{r.DishID, r.Rank, r.ScoreX2, r.Count})
			}
			if diff := cmp.Diff(tt.want, got); diff != "" {
				t.Errorf("Rank (-want +got):\n%s", diff)
			}
		})
	}
}

func TestRankSameDishInTwoComponents(t *testing.T) {
	// The same dish ranks apart in each component; equal scores fall back
	// to the name and then to the component order.
	dishes := []Dish{
		dish("opcao", 1, "grao", 5, 8, 5, 8),
		dish("prato_principal", 1, "grao", 5, 8, 5, 8),
	}
	got := Rank(dishes, ByDish, "", "")
	if len(got) != 2 || got[0].Component != "prato_principal" || got[1].Component != "opcao" || got[1].Rank != 2 {
		t.Errorf("Rank = %+v", got)
	}
}
