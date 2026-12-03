package stats

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"

	"github.com/shoui000/ruboxd/internal/scraper"
)

func TestBand(t *testing.T) {
	for x2, want := range map[int]int{1: 1, 2: 1, 3: 2, 4: 2, 7: 4, 8: 4, 9: 5, 10: 5} {
		if got := Band(x2); got != want {
			t.Errorf("Band(%d) = %d, want %d", x2, got, want)
		}
	}
}

// newDishReader is newReader plus a third valid rating of frango (5,0) with
// a comment on review 1, a pending comment, and frango also in the replaced
// v1 of 11-29 (so that meal has two versions with it).
func newDishReader(t *testing.T) *Reader {
	t.Helper()
	r := newReader(t)
	for _, q := range []string{
		`INSERT INTO users (id, username, password_hash, role, created_at) VALUES (4, 'caio.r', 'x', 'user', '2026-11-28 15:00:00+00:00')`,
		`INSERT INTO reviews (id, user_id, meal_id, menu_version_id, rating_x2, status, created_at, updated_at) VALUES (7, 4, 1, 1, 4, 'valid', '2026-11-28 16:00:00+00:00', '2026-11-28 16:00:00+00:00')`,
		`INSERT INTO review_item_ratings (review_id, component, dish_id, rating_x2) VALUES (7, 'prato_principal', 1, 10)`,
		`UPDATE reviews SET comment = 'Bem temperado.' WHERE id = 1`,
		`UPDATE reviews SET comment = 'Pendente.' WHERE id = 4`,
		`INSERT INTO menu_items (menu_version_id, component, dish_id, position, tags) VALUES (2, 'prato_principal', 1, 1, '[]')`,
	} {
		if _, err := r.db.Exec(q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	return r
}

func TestDishDetail(t *testing.T) {
	r := newDishReader(t)
	ctx := context.Background()
	d, err := r.DishDetail(ctx, 1, "", "2026-12-02")
	if err != nil {
		t.Fatal(err)
	}
	if d.Component != "prato_principal" || d.Rank != 1 || d.RankedInComponent != 1 || d.Count != 3 || d.DishCount != 3 {
		t.Errorf("frango: component %s, rank %d of %d, %d ratings", d.Component, d.Rank, d.RankedInComponent, d.Count)
	}
	if want := [5]int64{0, 0, 0, 1, 2}; d.Bands != want {
		t.Errorf("Bands = %v, want %v (9 and 10 are ★ 5, 7 is ★ 4)", d.Bands, want)
	}
	if diff := cmp.Diff([]string{"prato_principal"}, d.Components); diff != "" {
		t.Errorf("Components (-want +got):\n%s (the sobremesa of a pending review does not count)", diff)
	}
	wantServings := []Serving{
		// 11-29 had frango in v1 (replaced) and v2 (current): listed once, as v2.
		{MealID: 2, Date: "2026-11-29", Kind: scraper.Almoco, VersionNo: 2, Current: true, Versions: 2, ReviewCount: 1, AvgX2: 10},
		{MealID: 1, Date: "2026-11-28", Kind: scraper.Almoco, VersionNo: 1, Current: true, Versions: 1, ReviewCount: 3, AvgX2: 6},
	}
	if diff := cmp.Diff(wantServings, d.Servings, cmpopts.IgnoreFields(Serving{}, "ChangedAt")); diff != "" {
		t.Errorf("Servings (-want +got):\n%s", diff)
	}
	wantComments := []Comment{{ReviewID: 1, Username: "ana.l", RatingX2: 9, Comment: "Bem temperado.", Date: "2026-11-28", Kind: scraper.Almoco}}
	if diff := cmp.Diff(wantComments, d.Comments); diff != "" {
		t.Errorf("Comments (-want +got):\n%s (pending reviews do not count)", diff)
	}

	// Grão-de-bico: last served as prato_principal (11-30), also an opção.
	g, err := r.DishDetail(ctx, 2, "", "2026-12-02")
	if err != nil {
		t.Fatal(err)
	}
	if g.Component != "prato_principal" || g.Rank != 0 || len(g.Servings) != 1 || g.Servings[0].Date != "2026-11-30" {
		t.Errorf("grão default = %s, rank %d, servings %+v", g.Component, g.Rank, g.Servings)
	}
	if diff := cmp.Diff([]string{"prato_principal", "opcao"}, g.Components); diff != "" {
		t.Errorf("grão Components (-want +got):\n%s", diff)
	}
	o, err := r.DishDetail(ctx, 2, "opcao", "2026-12-02")
	if err != nil {
		t.Fatal(err)
	}
	if o.Component != "opcao" || len(o.Servings) != 2 || o.Bands != [5]int64{0, 1, 0, 0, 0} {
		t.Errorf("grão opção = %s, %d servings, bands %v", o.Component, len(o.Servings), o.Bands)
	}

	// Peixe was only in a replaced version that a valid review chose.
	p, err := r.DishDetail(ctx, 3, "", "2026-12-02")
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Servings) != 1 || p.Servings[0].Current || p.Servings[0].VersionNo != 1 || p.Servings[0].Versions != 2 {
		t.Errorf("peixe servings = %+v", p.Servings)
	}

	for _, tt := range []struct {
		name      string
		id        int64
		component string
		until     string
	}{
		{"unknown dish", 999, "", "2026-12-02"},
		{"component it was never served in", 1, "opcao", "2026-12-02"},
		{"replaced version only a pending review chose", 1, "sobremesa", "2026-12-02"},
		{"before it was first served", 1, "", "2026-11-01"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := r.DishDetail(ctx, tt.id, tt.component, tt.until); !errors.Is(err, ErrDishNotFound) {
				t.Errorf("err = %v, want ErrDishNotFound", err)
			}
		})
	}
}

func TestDishDetailCommentsLimit(t *testing.T) {
	r := newReader(t)
	for i := 0; i < CommentsPerDish+2; i++ {
		id := 100 + i
		if _, err := r.db.Exec(`INSERT INTO users (id, username, password_hash, role, created_at) VALUES (?, ?, 'x', 'user', '2026-11-28 15:00:00+00:00')`, id, fmt.Sprintf("user%02d", i)); err != nil {
			t.Fatal(err)
		}
		at := time.Date(2026, 11, 28, 16, i, 0, 0, time.UTC)
		if _, err := r.db.Exec(`INSERT INTO reviews (id, user_id, meal_id, menu_version_id, rating_x2, comment, status, created_at, updated_at) VALUES (?, ?, 1, 1, 6, 'ok', 'valid', ?, ?)`, id, id, at, at); err != nil {
			t.Fatal(err)
		}
		if _, err := r.db.Exec(`INSERT INTO review_item_ratings (review_id, component, dish_id, rating_x2) VALUES (?, 'opcao', 2, 6)`, id); err != nil {
			t.Fatal(err)
		}
	}
	d, err := r.DishDetail(context.Background(), 2, "opcao", "2026-12-02")
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Comments) != CommentsPerDish || d.Comments[0].ReviewID != 100+CommentsPerDish+1 {
		t.Errorf("%d comments, first %d; want %d, newest first", len(d.Comments), d.Comments[0].ReviewID, CommentsPerDish)
	}
}
