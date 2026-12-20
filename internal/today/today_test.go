package today

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/shoui000/ruboxd/internal/db"
	"github.com/shoui000/ruboxd/internal/meals"
	"github.com/shoui000/ruboxd/internal/scraper"
)

// sp is an instant in America/Sao_Paulo.
func sp(date string, hh, mm int) time.Time {
	d, err := time.ParseInLocation(meals.DateLayout, date, meals.Location)
	if err != nil {
		panic(err)
	}
	return time.Date(d.Year(), d.Month(), d.Day(), hh, mm, 0, 0, meals.Location)
}

var v2At = time.Date(2026, 11, 30, 14, 20, 0, 0, time.UTC) // 11:20 in Brasília

// newReader seeds 2026-11-30: lunch changed (v1 rss, v2 html) with three
// dishes, one of them in an unknown section; dinner cancelled (notice only);
// no breakfast at all. Two valid reviews and one pending.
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
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := conn.Exec(q, args...); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	hash := func(b byte) []byte { h := make([]byte, 32); h[0] = b; return h }
	exec(`INSERT INTO users (id, username, password_hash, role, created_at) VALUES (1, 'ana.l', 'x', 'admin', ?), (2, 'leo_ec', 'x', 'user', ?), (3, 'bia_m', 'x', 'user', ?)`, v2At, v2At, v2At)
	exec(`INSERT INTO dishes (id, norm_key, display_name, created_at) VALUES (1, 'frango', 'Frango grelhado', ?), (2, 'grao', 'Grão-de-bico ao curry', ?), (3, 'peru', 'Peru assado', ?)`, v2At, v2At, v2At)
	exec(`INSERT INTO meals (id, date, kind, notice) VALUES (1, '2026-11-30', 'almoco', ''), (2, '2026-11-30', 'jantar', 'Não haverá jantar.')`)
	exec(`INSERT INTO menu_versions (id, meal_id, version_no, content_hash, source, created_at, last_seen_at, is_current) VALUES
		(1, 1, 1, ?, 'rss', ?, ?, 0), (2, 1, 2, ?, 'html', ?, ?, 1)`, hash(1), v2At.Add(-3*time.Hour), v2At, hash(2), v2At, v2At)
	exec(`INSERT INTO menu_items (menu_version_id, component, section_title, dish_id, position, tags) VALUES
		(2, 'prato_principal', NULL, 1, 0, '["sem lactose"]'),
		(2, 'opcao', NULL, 2, 1, '["vegano"]'),
		(2, 'outro', 'Ceia de Natal', 3, 2, '[]')`)
	exec(`INSERT INTO reviews (id, user_id, meal_id, menu_version_id, rating_x2, status, created_at, updated_at) VALUES
		(1, 1, 1, 2, 8, 'valid', ?, ?), (2, 2, 1, 2, 5, 'valid', ?, ?), (3, 3, 1, 2, 1, 'pending', ?, ?)`,
		v2At, v2At, v2At, v2At, v2At, v2At)
	exec(`INSERT INTO review_item_ratings (review_id, component, dish_id, rating_x2) VALUES (1, 'prato_principal', 1, 6), (2, 'prato_principal', 1, 9)`)
	return NewReader(conn, meals.DefaultSchedule())
}

func TestLoad(t *testing.T) {
	r := newReader(t)
	now := sp("2026-11-30", 12, 0)
	day, err := r.Load(context.Background(), "2026-11-30", now, 0)
	if err != nil {
		t.Fatal(err)
	}
	if day.Current != scraper.Almoco {
		t.Errorf("Current = %s, want almoco at noon", day.Current)
	}
	if len(day.Meals) != 3 {
		t.Fatalf("%d meals, want always 3", len(day.Meals))
	}
	breakfast, lunch, dinner := day.Meals[0], day.Meals[1], day.Meals[2]

	if breakfast.ID != 0 || breakfast.Label != "Desjejum" || len(breakfast.Items) != 0 || !breakfast.Open {
		t.Errorf("breakfast = %+v, want an unknown meal that is already open", breakfast)
	}

	wantItems := []Item{
		{Label: "Prato principal", DishID: 1, Name: "Frango grelhado", Tags: []string{"sem lactose"}, Count: 2}, // below N: no average
		{Label: "Opção", DishID: 2, Name: "Grão-de-bico ao curry", Tags: []string{"vegano"}},
		{Label: "Ceia de Natal", DishID: 3, Name: "Peru assado", Tags: []string{}},
	}
	if diff := cmp.Diff(wantItems, lunch.Items); diff != "" {
		t.Errorf("lunch items (-want +got):\n%s", diff)
	}
	if !lunch.Changed || !lunch.ChangedAt.Equal(v2At) || lunch.VersionID != 2 {
		t.Errorf("lunch change = %v at %v (v%d), want changed at 11:20 to version 2", lunch.Changed, lunch.ChangedAt, lunch.VersionID)
	}
	if lunch.ReviewCount != 2 || lunch.AvgX2 != 6.5 {
		t.Errorf("lunch reviews = %d avg %v, want 2 valid with avg 6.5 (the pending one does not count)", lunch.ReviewCount, lunch.AvgX2)
	}
	if !lunch.Open || !lunch.Opens.Equal(sp("2026-11-30", 10, 30)) {
		t.Errorf("lunch opens %v (open %v), want 10:30 and open", lunch.Opens, lunch.Open)
	}

	if dinner.Notice != "Não haverá jantar." || len(dinner.Items) != 0 || dinner.Changed {
		t.Errorf("dinner = %+v, want only the notice", dinner)
	}
	if dinner.Open {
		t.Error("dinner is open at noon")
	}
}

func TestLoadOtherDays(t *testing.T) {
	r := newReader(t)
	// Another day opens on breakfast, and a future day is not open yet.
	day, err := r.Load(context.Background(), "2026-12-01", sp("2026-11-30", 20, 0), 0)
	if err != nil {
		t.Fatal(err)
	}
	if day.Current != scraper.Desjejum {
		t.Errorf("Current = %s, want desjejum on another day", day.Current)
	}
	for _, m := range day.Meals {
		if m.Open || m.ID != 0 || m.Items != nil {
			t.Errorf("%s of an empty future day = %+v", m.Kind, m)
		}
	}
	if _, err := r.Load(context.Background(), "30/11/2026", sp("2026-11-30", 20, 0), 0); err == nil {
		t.Error("Load accepted a date in the wrong format")
	}
}

func TestLoadFirstVersionIsNotChanged(t *testing.T) {
	r := newReader(t)
	h := make([]byte, 32)
	h[0] = 9
	at := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
	for _, st := range []struct {
		q    string
		args []any
	}{
		{`INSERT INTO meals (id, date, kind) VALUES (9, '2026-12-02', 'almoco')`, nil},
		{`INSERT INTO menu_versions (id, meal_id, version_no, content_hash, source, created_at, last_seen_at, is_current) VALUES (9, 9, 1, ?, 'html', ?, ?, 1)`, []any{h, at, at}},
		{`INSERT INTO menu_items (menu_version_id, component, dish_id, position) VALUES (9, 'salada', 1, 0)`, nil},
	} {
		if _, err := r.db.Exec(st.q, st.args...); err != nil {
			t.Fatal(err)
		}
	}
	day, err := r.Load(context.Background(), "2026-12-02", sp("2026-12-02", 12, 0), 0)
	if err != nil {
		t.Fatal(err)
	}
	lunch := day.Meals[1]
	if lunch.Changed || len(lunch.Items) != 1 || lunch.Items[0].Label != "Salada" {
		t.Errorf("lunch with one version = changed %v, items %+v; want not changed", lunch.Changed, lunch.Items)
	}
}

// TestLoadItemAverages checks the number next to each dish on Today: the
// average of the dish in that component, as on Pratos and the dish page, and
// only from stats.MinRatings valid ratings (SPEC §5, issue #154).
func TestLoadItemAverages(t *testing.T) {
	// The extra ratings come from another lunch (meal 8, 2026-11-29), whose
	// valid reviews 80..82 and pending review 83 rate any component.
	type rating struct {
		review    int64
		component string
		dish      int64
		x2        int
	}
	tests := []struct {
		name    string
		extra   []rating
		dish    int64 // a dish of the 2026-11-30 lunch
		count   int64
		avgX2   float64
		wantAvg bool
	}{
		{
			name: "below N the dish has no average",
			dish: 1, count: 2,
		},
		{
			name:  "N ratings in the component give the average",
			extra: []rating{{80, "prato_principal", 1, 3}},
			dish:  1, count: 3, avgX2: 6, wantAvg: true,
		},
		{
			name:  "ratings of the same dish in another component do not count",
			extra: []rating{{80, "opcao", 1, 10}, {81, "opcao", 1, 10}, {82, "opcao", 1, 10}},
			dish:  1, count: 2,
		},
		{
			name:  "a dish rated only in another component has no ratings",
			extra: []rating{{80, "suco", 2, 8}, {81, "suco", 2, 7}, {82, "suco", 2, 8}},
			dish:  2,
		},
		{
			name:  "pending reviews do not count",
			extra: []rating{{83, "prato_principal", 1, 1}},
			dish:  1, count: 2,
		},
		{
			name: "the average mixes no other component",
			extra: []rating{
				{80, "prato_principal", 1, 3}, {81, "opcao", 1, 10}, {82, "opcao", 1, 10},
			},
			dish: 1, count: 3, avgX2: 6, wantAvg: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := newReader(t)
			h := make([]byte, 32)
			h[0] = 8
			at := time.Date(2026, 11, 29, 15, 0, 0, 0, time.UTC)
			for _, st := range []struct {
				q    string
				args []any
			}{
				{`INSERT INTO meals (id, date, kind) VALUES (8, '2026-11-29', 'almoco')`, nil},
				{`INSERT INTO menu_versions (id, meal_id, version_no, content_hash, source, created_at, last_seen_at, is_current) VALUES (8, 8, 1, ?, 'html', ?, ?, 1)`, []any{h, at, at}},
				{`INSERT INTO reviews (id, user_id, meal_id, menu_version_id, rating_x2, status, created_at, updated_at) VALUES
					(80, 1, 8, 8, 6, 'valid', ?, ?), (81, 2, 8, 8, 6, 'valid', ?, ?), (82, 3, 8, 8, 6, 'valid', ?, ?)`,
					[]any{at, at, at, at, at, at}},
				{`INSERT INTO users (id, username, password_hash, role, created_at) VALUES (4, 'caio.s', 'x', 'user', ?)`, []any{at}},
				{`INSERT INTO reviews (id, user_id, meal_id, menu_version_id, rating_x2, status, created_at, updated_at) VALUES (83, 4, 8, 8, 6, 'pending', ?, ?)`, []any{at, at}},
			} {
				if _, err := r.db.Exec(st.q, st.args...); err != nil {
					t.Fatalf("%s: %v", st.q, err)
				}
			}
			for _, x := range tt.extra {
				if _, err := r.db.Exec(`INSERT INTO review_item_ratings (review_id, component, dish_id, rating_x2) VALUES (?, ?, ?, ?)`,
					x.review, x.component, x.dish, x.x2); err != nil {
					t.Fatal(err)
				}
			}
			day, err := r.Load(context.Background(), "2026-11-30", sp("2026-11-30", 12, 0), 0)
			if err != nil {
				t.Fatal(err)
			}
			var got *Item
			for i, it := range day.Meals[1].Items {
				if it.DishID == tt.dish {
					got = &day.Meals[1].Items[i]
				}
			}
			if got == nil {
				t.Fatalf("dish %d is not on the lunch menu", tt.dish)
			}
			if got.Count != tt.count || got.AvgX2 != tt.avgX2 || got.HasAvg() != tt.wantAvg {
				t.Errorf("dish %d = %d ratings, avg %v (has avg %v); want %d, %v (%v)",
					tt.dish, got.Count, got.AvgX2, got.HasAvg(), tt.count, tt.avgX2, tt.wantAvg)
			}
		})
	}
}

func TestLoadReviewsAndViewer(t *testing.T) {
	r := newReader(t)
	ctx := context.Background()
	// Review 2 (leo_ec, 5) edited later than review 1 (ana.l, 8); review 3
	// (bia_m) is pending but stays visible.
	if _, err := r.db.Exec(`UPDATE reviews SET updated_at = ?, comment = 'Melhorou.' WHERE id = 2`, v2At.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	day, err := r.Load(ctx, "2026-11-30", sp("2026-11-30", 13, 0), 2)
	if err != nil {
		t.Fatal(err)
	}
	lunch := day.Meals[1]
	if lunch.MyRatingX2 != 5 {
		t.Errorf("viewer's rating = %d, want leo_ec's 5", lunch.MyRatingX2)
	}
	var got []string
	for _, rv := range lunch.Reviews {
		got = append(got, rv.Username+":"+rv.Status)
	}
	want := []string{"leo_ec:valid", "bia_m:pending", "ana.l:valid"}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("reviews, newest first (-want +got):\n%s", diff)
	}
	if lunch.Reviews[0].Comment != "Melhorou." || lunch.Reviews[0].RatingX2 != 5 {
		t.Errorf("first review = %+v", lunch.Reviews[0])
	}

	other, _ := r.Load(ctx, "2026-11-30", sp("2026-11-30", 13, 0), 99)
	if other.Meals[1].MyRatingX2 != 0 {
		t.Error("a user without a review got a rating")
	}
	if len(other.Meals[2].Reviews) != 0 {
		t.Error("the cancelled dinner has reviews")
	}
}

func TestLoadMealPages(t *testing.T) {
	r := newReader(t)
	ctx := context.Background()
	// 3 reviews from newReader plus 30 more: 33 on lunch, the newest last.
	for i := 0; i < 30; i++ {
		id := int64(10 + i)
		at := v2At.Add(time.Duration(i+1) * time.Minute)
		if _, err := r.db.Exec(`INSERT INTO users (id, username, password_hash, role, created_at) VALUES (?, ?, 'x', 'user', ?)`, id, fmt.Sprintf("u%02d", i), at); err != nil {
			t.Fatal(err)
		}
		if _, err := r.db.Exec(`INSERT INTO reviews (user_id, meal_id, menu_version_id, rating_x2, status, created_at, updated_at) VALUES (?, 1, 2, 6, 'valid', ?, ?)`, id, at, at); err != nil {
			t.Fatal(err)
		}
	}
	now := sp("2026-11-30", 13, 0)
	names := func(rs []ReviewItem) []string {
		var out []string
		for _, rv := range rs {
			out = append(out, rv.Username)
		}
		return out
	}

	tests := []struct {
		name      string
		page      int
		wantLen   int
		wantFirst string
		wantLast  string
		wantMore  bool
		wantPage  int
	}{
		{"first page has the newest 30", 1, ReviewsPerPage, "u29", "u00", true, 1},
		{"zero is the first page", 0, ReviewsPerPage, "u29", "u00", true, 1},
		{"second page has the 3 oldest", 2, 3, "bia_m", "ana.l", false, 2},
		{"past the end is empty", 3, 0, "", "", false, 3},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p, err := r.LoadMeal(ctx, 1, tt.page, now, 2)
			if err != nil {
				t.Fatal(err)
			}
			got := names(p.Meal.Reviews)
			if len(got) != tt.wantLen || p.More != tt.wantMore || p.Page != tt.wantPage {
				t.Fatalf("got %d reviews, More %v, Page %d; want %d, %v, %d", len(got), p.More, p.Page, tt.wantLen, tt.wantMore, tt.wantPage)
			}
			if tt.wantLen > 0 && (got[0] != tt.wantFirst || got[len(got)-1] != tt.wantLast) {
				t.Errorf("reviews from %s to %s, want %s to %s", got[0], got[len(got)-1], tt.wantFirst, tt.wantLast)
			}
			if p.Date != "2026-11-30" || p.Meal.Kind != scraper.Almoco || p.Meal.ReviewTotal != 33 || p.Meal.ReviewCount != 32 {
				t.Errorf("meal = %s %s, %d reviews, %d valid", p.Date, p.Meal.Kind, p.Meal.ReviewTotal, p.Meal.ReviewCount)
			}
			if p.Meal.MyRatingX2 != 5 || len(p.Meal.Items) != 3 || !p.Meal.Changed {
				t.Errorf("meal = %+v", p.Meal)
			}
		})
	}

	day, err := r.Load(ctx, "2026-11-30", now, 2)
	if err != nil {
		t.Fatal(err)
	}
	if got := len(day.Meals[1].Reviews); got != ReviewsPerMeal || day.Meals[1].ReviewTotal != 33 {
		t.Errorf("Today lists %d of %d reviews, want %d of 33", got, day.Meals[1].ReviewTotal, ReviewsPerMeal)
	}

	if _, err := r.LoadMeal(ctx, 999, 1, now, 2); !errors.Is(err, ErrMealNotFound) {
		t.Errorf("unknown meal: err = %v, want ErrMealNotFound", err)
	}
	// The cancelled dinner has a page too, without menu or reviews.
	dinner, err := r.LoadMeal(ctx, 2, 1, now, 2)
	if err != nil {
		t.Fatal(err)
	}
	if dinner.Meal.Notice != "Não haverá jantar." || len(dinner.Meal.Reviews) != 0 || dinner.More || dinner.Meal.ReviewTotal != 0 {
		t.Errorf("dinner = %+v", dinner)
	}
}
