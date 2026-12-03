// Package stats computes the statistics of docs/SPEC.md §5. Only valid
// reviews count. Ratings stay in rating_x2 (1..10); the web layer turns them
// into stars.
package stats

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/shoui000/ruboxd/internal/db/dbq"
	"github.com/shoui000/ruboxd/internal/scraper"
)

// MinRatings is how many ratings a dish needs to get an average and a place
// in the ranking (SPEC §5, "N").
const MinRatings = 3

// Sort chooses the score of the ranking.
type Sort int

const (
	// ByDish ranks by the dish's own ratings (the dish-by-dish rating).
	ByDish Sort = iota
	// ByMeal ranks by the overall rating of the meals that served the dish.
	ByMeal
)

// componentOrder is the order of the component filters: the main parts of
// lunch and dinner first.
var componentOrder = []string{
	"prato_principal", "opcao", "acompanhamento", "guarnicao", "salada", "sobremesa",
	"suco", "bebida", "fruta", "pao", "complemento", "outro",
}

// Dish is one dish in one component (the same dish can be served as
// "opcao" one day and "prato_principal" another; each is ranked apart).
type Dish struct {
	Component    string
	SectionTitle string // the original title, for "outro"
	DishID       int64
	Name         string
	normKey      string
	Tags         []string // of the latest time it was served
	TimesServed  int      // meals whose current menu had it
	LastServed   string   // YYYY-MM-DD
	DishCount    int64    // valid dish-by-dish ratings
	DishAvgX2    float64
	MealCount    int64 // valid reviews of meals that served it
	MealAvgX2    float64
}

// Ranked is a dish in the ranking. Rank is 0 when the dish has fewer than
// MinRatings of the chosen score: it has no average and goes to the end.
type Ranked struct {
	Dish
	Rank    int
	ScoreX2 float64 // 0 without a rank
	Count   int64   // ratings behind the score
}

// Reader loads dish statistics from the database.
type Reader struct{ db *sql.DB }

// NewReader returns a Reader.
func NewReader(conn *sql.DB) *Reader { return &Reader{db: conn} }

// Dishes returns every dish served up to until (YYYY-MM-DD, inclusive), per
// component, with its ratings. The order is not meaningful; see Rank.
func (r *Reader) Dishes(ctx context.Context, until string) ([]Dish, error) {
	q := dbq.New(r.db)
	apps, err := q.ListDishAppearances(ctx, until)
	if err != nil {
		return nil, fmt.Errorf("dish appearances: %w", err)
	}
	type key struct {
		component string
		dish      int64
	}
	byKey := map[key]*Dish{}
	var order []key
	meals := map[key]map[int64]bool{}
	for _, a := range apps {
		k := key{a.Component, a.DishID}
		if _, ok := byKey[k]; !ok {
			// Rows come newest first: the first one has the latest tags.
			var tags []string
			if err := json.Unmarshal([]byte(a.Tags), &tags); err != nil {
				return nil, fmt.Errorf("tags of dish %d: %w", a.DishID, err)
			}
			byKey[k] = &Dish{
				Component: a.Component, SectionTitle: a.SectionTitle.String, DishID: a.DishID,
				Name: a.DisplayName, normKey: a.NormKey, Tags: tags, LastServed: a.Date,
			}
			order = append(order, k)
			meals[k] = map[int64]bool{}
		}
		meals[k][a.MealID] = true
	}

	ratings, err := q.ListDishRatingStats(ctx)
	if err != nil {
		return nil, fmt.Errorf("dish ratings: %w", err)
	}
	for _, s := range ratings {
		if d := byKey[key{s.Component, s.DishID}]; d != nil {
			d.DishCount, d.DishAvgX2 = s.RatingCount, s.AvgRatingX2.Float64
		}
	}
	mealStats, err := q.ListDishMealStats(ctx)
	if err != nil {
		return nil, fmt.Errorf("dish meal ratings: %w", err)
	}
	for _, s := range mealStats {
		if d := byKey[key{s.Component, s.DishID}]; d != nil {
			d.MealCount, d.MealAvgX2 = s.ReviewCount, s.AvgRatingX2.Float64
		}
	}

	out := make([]Dish, 0, len(order))
	for _, k := range order {
		d := byKey[k]
		d.TimesServed = len(meals[k])
		out = append(out, *d)
	}
	return out, nil
}

// Rank orders the dishes of component ("" for all) whose name contains
// query (ignoring case, accents and extra spaces) by the score of by,
// best first. Dishes with at least MinRatings get a rank (ties by more
// ratings, then by name); the others follow without one, most rated first.
func Rank(dishes []Dish, by Sort, component, query string) []Ranked {
	query = scraper.NormKey(query)
	var ranked, few []Ranked
	for _, d := range dishes {
		if component != "" && d.Component != component {
			continue
		}
		if query != "" && !strings.Contains(d.normKey, query) {
			continue
		}
		r := Ranked{Dish: d, Count: d.DishCount, ScoreX2: d.DishAvgX2}
		if by == ByMeal {
			r.Count, r.ScoreX2 = d.MealCount, d.MealAvgX2
		}
		if r.Count < MinRatings {
			r.ScoreX2 = 0
			few = append(few, r)
			continue
		}
		ranked = append(ranked, r)
	}
	slices.SortFunc(ranked, func(a, b Ranked) int {
		return cmp.Or(cmp.Compare(b.ScoreX2, a.ScoreX2), cmp.Compare(b.Count, a.Count), byName(a, b))
	})
	slices.SortFunc(few, func(a, b Ranked) int {
		return cmp.Or(cmp.Compare(b.Count, a.Count), byName(a, b))
	})
	for i := range ranked {
		ranked[i].Rank = i + 1
	}
	return append(ranked, few...)
}

// byName orders by name, then by component and id so the order is total.
func byName(a, b Ranked) int {
	return cmp.Or(cmp.Compare(a.normKey, b.normKey), cmp.Compare(componentIndex(a.Component), componentIndex(b.Component)), cmp.Compare(a.DishID, b.DishID))
}

// Components lists the components that have dishes, in filter order.
func Components(dishes []Dish) []string {
	seen := map[string]bool{}
	for _, d := range dishes {
		seen[d.Component] = true
	}
	var out []string
	for _, c := range componentOrder {
		if seen[c] {
			out = append(out, c)
		}
	}
	return out
}

// DistinctDishes counts the dishes, whatever their components.
func DistinctDishes(dishes []Dish) int {
	ids := map[int64]bool{}
	for _, d := range dishes {
		ids[d.DishID] = true
	}
	return len(ids)
}

func componentIndex(c string) int {
	if i := slices.Index(componentOrder, c); i >= 0 {
		return i
	}
	return len(componentOrder)
}
