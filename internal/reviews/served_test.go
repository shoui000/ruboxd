package reviews

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
)

func TestSaveReport(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	f.exec(`INSERT INTO dish_aliases (norm_key, dish_id) VALUES ('peixe empanado', 3)`)

	// leo_ec ate something else than v2: peixe empanado (an alias of peixe),
	// a salad nobody knows, and the same alface. Dish ratings of the chosen
	// version are ignored.
	id, err := f.s.Save(ctx, 2, 1, Input{
		VersionID: 2, RatingX2: 5, Different: true,
		Dishes: []DishRating{{"prato_principal", 3, 8}},
		Served: []ServedItem{
			{Component: "prato_principal", Text: "  Peixe   empanado ", RatingX2: 6},
			{Component: "salada", Text: "Alface com laranja (vegano)"},
			{Component: "sobremesa", Text: "   "}, // empty: dropped
			{Component: "suco", Text: "Alface", RatingX2: 2},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	got, err := f.s.Mine(ctx, 2, 1)
	if err != nil {
		t.Fatal(err)
	}
	want := []ServedItem{
		{Component: "prato_principal", Text: "Peixe empanado", RatingX2: 6, DishID: 3},
		{Component: "salada", Text: "Alface com laranja (vegano)"},
		{Component: "suco", Text: "Alface", RatingX2: 2, DishID: 2},
	}
	if diff := cmp.Diff(want, got.Served); diff != "" {
		t.Errorf("Served (-want +got):\n%s", diff)
	}
	if got.Status != "pending" || len(got.Dishes) != 0 {
		t.Errorf("status %s, %d dish ratings; want pending and none", got.Status, len(got.Dishes))
	}
	if n := f.count(`SELECT served_different FROM reviews WHERE id = ?`, id); n != 1 {
		t.Errorf("served_different = %d, want 1", n)
	}

	// Saving without a report clears it and makes the review valid again.
	if _, err := f.s.Save(ctx, 2, 1, Input{VersionID: 2, RatingX2: 5}); err != nil {
		t.Fatal(err)
	}
	got, _ = f.s.Mine(ctx, 2, 1)
	if got.Status != "valid" || len(got.Served) != 0 || f.count(`SELECT served_different FROM reviews WHERE id = ?`, id) != 0 {
		t.Errorf("after dropping the report: status %s, %d served", got.Status, len(got.Served))
	}

	// An invalid review stays invalid, with or without a report.
	f.exec(`UPDATE reviews SET status = 'invalid' WHERE id = ?`, id)
	for _, different := range []bool{true, false} {
		in := Input{VersionID: 2, RatingX2: 5, Different: different, Served: []ServedItem{{Component: "salada", Text: "Couve"}}}
		if _, err := f.s.Save(ctx, 2, 1, in); err != nil {
			t.Fatal(err)
		}
		if got, _ := f.s.Mine(ctx, 2, 1); got.Status != "invalid" {
			t.Errorf("Different=%v: status %s, want invalid", different, got.Status)
		}
	}
}

func TestSaveReportErrors(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	many := make([]ServedItem, MaxServed+1)
	for i := range many {
		many[i] = ServedItem{Component: "salada", Text: "Couve"}
	}
	tests := []struct {
		name   string
		served []ServedItem
		want   error
	}{
		{"nothing said", []ServedItem{{Component: "salada", Text: "  "}}, ErrServedEmpty},
		{"no items", nil, ErrServedEmpty},
		{"unknown component", []ServedItem{{Component: "petisco", Text: "Coxinha"}}, ErrServed},
		{"outro is not a component to report", []ServedItem{{Component: "outro", Text: "Coxinha"}}, ErrServed},
		{"text too long", []ServedItem{{Component: "salada", Text: strings.Repeat("a", MaxServedText+1)}}, ErrServed},
		{"too many dishes", many, ErrServed},
		{"bad rating", []ServedItem{{Component: "salada", Text: "Couve", RatingX2: 11}}, ErrRating},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := f.s.Save(ctx, 2, 1, Input{VersionID: 2, RatingX2: 5, Different: true, Served: tt.served})
			if !errors.Is(err, tt.want) {
				t.Errorf("err = %v, want %v", err, tt.want)
			}
		})
	}
	if n := f.count(`SELECT COUNT(*) FROM reviews`); n != 0 {
		t.Errorf("%d reviews saved by invalid reports", n)
	}
	// Exactly MaxServed dishes and MaxServedText characters are fine.
	ok := append(many[:MaxServed-1:MaxServed-1], ServedItem{Component: "salada", Text: strings.Repeat("á", MaxServedText)})
	if _, err := f.s.Save(ctx, 2, 1, Input{VersionID: 2, RatingX2: 5, Different: true, Served: ok}); err != nil {
		t.Errorf("limits: %v", err)
	}
}
