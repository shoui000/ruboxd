package reviews

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/shoui000/ruboxd/internal/clock"
	"github.com/shoui000/ruboxd/internal/db"
	"github.com/shoui000/ruboxd/internal/meals"
)

// noon of 2026-12-01 in Brasília.
var noon = time.Date(2026, 12, 1, 15, 0, 0, 0, time.UTC)

type fixture struct {
	s     *Store
	clock *clock.Fake
	exec  func(q string, args ...any)
	count func(q string, args ...any) int
}

// newFixture seeds users 1 (ana.l) and 2 (leo_ec) and, on 2026-12-01:
// lunch (meal 1) with version 1 (frango + alface) and the current version 2
// (peixe + alface); dinner (meal 2) with version 3. Meal 3 is tomorrow's
// breakfast, with version 4.
func newFixture(t *testing.T) fixture {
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
	f := fixture{clock: clock.NewFake(noon)}
	f.exec = func(q string, args ...any) {
		t.Helper()
		if _, err := conn.Exec(q, args...); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	f.count = func(q string, args ...any) int {
		t.Helper()
		var n int
		if err := conn.QueryRow(q, args...).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	h := func(b byte) []byte { x := make([]byte, 32); x[0] = b; return x }
	f.exec(`INSERT INTO users (id, username, password_hash, role, created_at) VALUES (1, 'ana.l', 'x', 'admin', ?), (2, 'leo_ec', 'x', 'user', ?)`, noon, noon)
	f.exec(`INSERT INTO dishes (id, norm_key, display_name, created_at) VALUES (1, 'frango', 'Frango', ?), (2, 'alface', 'Alface', ?), (3, 'peixe', 'Peixe', ?)`, noon, noon, noon)
	f.exec(`INSERT INTO meals (id, date, kind) VALUES (1, '2026-12-01', 'almoco'), (2, '2026-12-01', 'jantar'), (3, '2026-12-02', 'desjejum')`)
	f.exec(`INSERT INTO menu_versions (id, meal_id, version_no, content_hash, source, created_at, last_seen_at, is_current) VALUES
		(1, 1, 1, ?, 'rss', ?, ?, 0), (2, 1, 2, ?, 'html', ?, ?, 1), (3, 2, 1, ?, 'html', ?, ?, 1), (4, 3, 1, ?, 'html', ?, ?, 1)`,
		h(1), noon, noon, h(2), noon, noon, h(3), noon, noon, h(4), noon, noon)
	f.exec(`INSERT INTO menu_items (menu_version_id, component, dish_id, position) VALUES
		(1, 'prato_principal', 1, 0), (1, 'salada', 2, 1),
		(2, 'prato_principal', 3, 0), (2, 'salada', 2, 1),
		(3, 'prato_principal', 1, 0), (4, 'fruta', 2, 0)`)
	f.s = NewStore(conn, f.clock, meals.DefaultSchedule(), nil)
	return f
}

func TestSaveAndEdit(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)

	if r, err := f.s.Mine(ctx, 2, 1); err != nil || r != nil {
		t.Fatalf("Mine before saving = %v, %v; want nil", r, err)
	}
	id, err := f.s.Save(ctx, 2, 1, Input{
		VersionID: 2, RatingX2: 7, Comment: "  O peixe estava bom.  ",
		Dishes: []DishRating{{"prato_principal", 3, 8}, {"salada", 2, 0}}, // 0 = no rating
	})
	if err != nil {
		t.Fatalf("Save: %v", err)
	}
	got, err := f.s.Mine(ctx, 2, 1)
	if err != nil {
		t.Fatal(err)
	}
	want := &Review{ID: id, VersionID: 2, RatingX2: 7, Comment: "O peixe estava bom.", Status: "valid",
		Dishes: []DishRating{{"prato_principal", 3, 8}}, UpdatedAt: noon}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("saved review (-want +got):\n%s", diff)
	}

	// Editing later: same review, new version, ratings replaced.
	f.clock.Advance(3 * time.Hour)
	id2, err := f.s.Save(ctx, 2, 1, Input{VersionID: 1, RatingX2: 4, Dishes: []DishRating{{"salada", 2, 6}, {"salada", 2, 6}}})
	if err != nil {
		t.Fatal(err)
	}
	if id2 != id {
		t.Errorf("edit created review %d, want the same %d", id2, id)
	}
	got, _ = f.s.Mine(ctx, 2, 1)
	if got.VersionID != 1 || got.RatingX2 != 4 || got.Comment != "" || !got.UpdatedAt.Equal(noon.Add(3*time.Hour)) {
		t.Errorf("edited review = %+v", got)
	}
	if diff := cmp.Diff([]DishRating{{"salada", 2, 6}}, got.Dishes); diff != "" {
		t.Errorf("dish ratings after edit (-want +got):\n%s (old ones must go, duplicates once)", diff)
	}
	if n := f.count(`SELECT count(*) FROM reviews`); n != 1 {
		t.Errorf("%d reviews, want 1 per user per meal", n)
	}
}

func TestSaveKeepsStatus(t *testing.T) {
	// An admin invalidated the review; editing it must not make it valid.
	ctx := context.Background()
	f := newFixture(t)
	if _, err := f.s.Save(ctx, 2, 1, Input{VersionID: 2, RatingX2: 7}); err != nil {
		t.Fatal(err)
	}
	f.exec(`UPDATE reviews SET status = 'invalid'`)
	if _, err := f.s.Save(ctx, 2, 1, Input{VersionID: 2, RatingX2: 9}); err != nil {
		t.Fatal(err)
	}
	if r, _ := f.s.Mine(ctx, 2, 1); r.Status != "invalid" || r.RatingX2 != 9 {
		t.Errorf("after edit: status %s rating %d, want invalid and 9", r.Status, r.RatingX2)
	}
}

func TestSaveRejects(t *testing.T) {
	tests := []struct {
		name   string
		mealID int64
		in     Input
		want   error
	}{
		{"no overall rating", 1, Input{VersionID: 2}, ErrRating},
		{"rating above five stars", 1, Input{VersionID: 2, RatingX2: 11}, ErrRating},
		{"comment over 2000 characters", 1, Input{VersionID: 2, RatingX2: 5, Comment: strings.Repeat("é", 2001)}, ErrCommentTooLong},
		{"unknown meal", 99, Input{VersionID: 2, RatingX2: 5}, ErrMealNotFound},
		{"dinner before 17:15", 2, Input{VersionID: 3, RatingX2: 5}, ErrNotOpen},
		{"tomorrow", 3, Input{VersionID: 4, RatingX2: 5}, ErrNotOpen},
		{"version of another meal", 1, Input{VersionID: 3, RatingX2: 5}, ErrWrongVersion},
		{"no version", 1, Input{RatingX2: 5}, ErrNoMenu},
		{"dish not in the chosen version", 1, Input{VersionID: 2, RatingX2: 5, Dishes: []DishRating{{"prato_principal", 1, 6}}}, ErrDishNotInMenu},
		{"dish under the wrong component", 1, Input{VersionID: 2, RatingX2: 5, Dishes: []DishRating{{"sobremesa", 2, 6}}}, ErrDishNotInMenu},
		{"dish rating out of range", 1, Input{VersionID: 2, RatingX2: 5, Dishes: []DishRating{{"salada", 2, 12}}}, ErrRating},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t)
			if _, err := f.s.Save(context.Background(), 2, tt.mealID, tt.in); !errors.Is(err, tt.want) {
				t.Errorf("Save error = %v, want %v", err, tt.want)
			}
			if n := f.count(`SELECT count(*) FROM reviews`); n != 0 {
				t.Errorf("a rejected review was stored")
			}
		})
	}
}

func TestSaveAcceptsLimits(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	f.clock.Set(time.Date(2026, 12, 1, 20, 15, 0, 0, time.UTC)) // 17:15 in Brasília: dinner just opened
	if _, err := f.s.Save(ctx, 2, 2, Input{VersionID: 3, RatingX2: 1, Comment: strings.Repeat("é", 2000)}); err != nil {
		t.Errorf("half a star, 2000 characters, at the opening minute: %v", err)
	}
	if _, err := f.s.Save(ctx, 1, 2, Input{VersionID: 3, RatingX2: 10}); err != nil {
		t.Errorf("five stars: %v", err)
	}
}

func TestSaveConcurrentSameUser(t *testing.T) {
	// Two submits at once (double tap) still leave one review.
	ctx := context.Background()
	f := newFixture(t)
	var wg sync.WaitGroup
	for i := range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := f.s.Save(ctx, 2, 1, Input{VersionID: 2, RatingX2: 5 + i}); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if n := f.count(`SELECT count(*) FROM reviews`); n != 1 {
		t.Errorf("%d reviews after concurrent saves, want 1", n)
	}
}

func TestVersions(t *testing.T) {
	f := newFixture(t)
	vs, err := f.s.Versions(context.Background(), 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(vs) != 2 || vs[0].ID != 2 || !vs[0].Current || vs[1].ID != 1 || vs[1].Current {
		t.Fatalf("versions = %+v, want 2 (current) then 1", vs)
	}
	want := []VersionItem{{Component: "prato_principal", DishID: 3, Name: "Peixe"}, {Component: "salada", DishID: 2, Name: "Alface"}}
	if diff := cmp.Diff(want, vs[0].Items); diff != "" {
		t.Errorf("items of version 2 (-want +got):\n%s", diff)
	}
	if vs, err := f.s.Versions(context.Background(), 99); err != nil || len(vs) != 0 {
		t.Errorf("unknown meal = %v, %v; want none", vs, err)
	}
}
