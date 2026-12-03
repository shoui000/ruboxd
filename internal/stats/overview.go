package stats

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/shoui000/ruboxd/internal/db/dbq"
	"github.com/shoui000/ruboxd/internal/meals"
	"github.com/shoui000/ruboxd/internal/scraper"
)

// WeeksShown is how many weeks the weekly evolution covers.
const WeeksShown = 12

// Avg is a count of valid ratings and their sum, in rating_x2.
type Avg struct {
	Count int64
	SumX2 int64
}

// X2 is the average in rating_x2, 0 without ratings.
func (a Avg) X2() float64 {
	if a.Count == 0 {
		return 0
	}
	return float64(a.SumX2) / float64(a.Count)
}

func (a *Avg) add(count, sum int64) { a.Count += count; a.SumX2 += sum }

// Week is one week of the evolution, Monday to Sunday.
type Week struct {
	Start string // the Monday, YYYY-MM-DD
	Avg
}

// WeekDish is the best or the worst dish of the week: a dish in a
// component with at least MinRatings dish-by-dish ratings in the week.
type WeekDish struct {
	Component string
	DishID    int64
	Name      string
	Date      string // the last meal of the week that served it
	Kind      scraper.Kind
	Avg
}

// Overview is what the Estatísticas page shows (SPEC §5). Only valid
// reviews count.
type Overview struct {
	Total     int64
	Since     string // date of the first rated meal; "" without reviews
	ByKind    map[scraper.Kind]Avg
	ByWeekday [7]Avg // indexed by time.Weekday: Sunday is 0
	Weeks     []Week // the last WeeksShown weeks, oldest first, empty ones too
	Alone     Avg
	Company   Avg
	// Best and Worst are the dishes of the week (Monday to until); Worst is
	// nil when only one dish qualifies, and both without any.
	Best, Worst *WeekDish
}

// Overview returns the statistics of the meals up to until (YYYY-MM-DD,
// inclusive).
func (r *Reader) Overview(ctx context.Context, until string) (Overview, error) {
	// Dates are calendar days: plain UTC keeps the arithmetic free of DST.
	end, err := time.Parse(meals.DateLayout, until)
	if err != nil {
		return Overview{}, fmt.Errorf("overview until %q: %w", until, err)
	}
	monday := end.AddDate(0, 0, -int((end.Weekday()+6)%7))
	q := dbq.New(r.db)
	o := Overview{ByKind: map[scraper.Kind]Avg{}}

	first := monday.AddDate(0, 0, -7*(WeeksShown-1))
	for i := range WeeksShown {
		o.Weeks = append(o.Weeks, Week{Start: first.AddDate(0, 0, 7*i).Format(meals.DateLayout)})
	}
	days, err := q.ListDailyRatings(ctx, until)
	if err != nil {
		return Overview{}, fmt.Errorf("daily ratings: %w", err)
	}
	for _, d := range days {
		t, err := time.Parse(meals.DateLayout, d.Date)
		if err != nil {
			return Overview{}, fmt.Errorf("meal date %q: %w", d.Date, err)
		}
		if o.Since == "" {
			o.Since = d.Date
		}
		o.Total += d.ReviewCount
		k := o.ByKind[scraper.Kind(d.Kind)]
		k.add(d.ReviewCount, d.SumRatingX2)
		o.ByKind[scraper.Kind(d.Kind)] = k
		o.ByWeekday[t.Weekday()].add(d.ReviewCount, d.SumRatingX2)
		if !t.Before(first) {
			o.Weeks[int(t.Sub(first)/(24*time.Hour))/7].add(d.ReviewCount, d.SumRatingX2)
		}
	}

	company, err := q.ListCompanyRatings(ctx, until)
	if err != nil {
		return Overview{}, fmt.Errorf("company ratings: %w", err)
	}
	for _, c := range company {
		if c.Accompanied == 1 {
			o.Company.add(c.ReviewCount, c.SumRatingX2)
		} else {
			o.Alone.add(c.ReviewCount, c.SumRatingX2)
		}
	}

	ratings, err := q.ListDishRatingsBetween(ctx, dbq.ListDishRatingsBetweenParams{FromDate: monday.Format(meals.DateLayout), ToDate: until})
	if err != nil {
		return Overview{}, fmt.Errorf("week dish ratings: %w", err)
	}
	o.Best, o.Worst = weekDishes(ratings)
	return o, nil
}

// weekDishes picks the best and the worst dish among those with at least
// MinRatings ratings; rows come oldest first. Ties go to the dish with more
// ratings, then by name; the worst is never the best dish itself.
func weekDishes(rows []dbq.ListDishRatingsBetweenRow) (best, worst *WeekDish) {
	ok := rankWeek(rows)
	if len(ok) == 0 {
		return nil, nil
	}
	best = ok[0]
	if len(ok) == 1 {
		return best, nil
	}
	tie := func(a, b *WeekDish) int {
		return cmp.Or(cmp.Compare(b.Count, a.Count), cmp.Compare(a.Name, b.Name), cmp.Compare(a.Component, b.Component))
	}
	slices.SortFunc(ok, func(a, b *WeekDish) int { return cmp.Or(cmp.Compare(a.X2(), b.X2()), tie(a, b)) })
	// With equal averages the tie order would pick the best again.
	if ok[0] == best {
		return best, ok[1]
	}
	return best, ok[0]
}

// rankWeek folds the ratings per component and dish and orders those with
// at least MinRatings, best first: ties go to more ratings, then to the
// name.
func rankWeek(rows []dbq.ListDishRatingsBetweenRow) []*WeekDish {
	type key struct {
		component string
		dish      int64
	}
	byKey := map[key]*WeekDish{}
	for _, r := range rows {
		k := key{r.Component, r.DishID}
		d := byKey[k]
		if d == nil {
			d = &WeekDish{Component: r.Component, DishID: r.DishID, Name: r.DisplayName}
			byKey[k] = d
		}
		d.Date, d.Kind = r.Date, scraper.Kind(r.Kind) // the last row is the latest meal
		d.add(1, r.RatingX2)
	}
	var ok []*WeekDish
	for _, d := range byKey {
		if d.Count >= MinRatings {
			ok = append(ok, d)
		}
	}
	slices.SortFunc(ok, func(a, b *WeekDish) int {
		return cmp.Or(cmp.Compare(b.X2(), a.X2()), cmp.Compare(b.Count, a.Count), cmp.Compare(a.Name, b.Name), cmp.Compare(a.Component, b.Component))
	})
	return ok
}

// WeekTop returns the n best dishes of the week of until (Monday to until,
// YYYY-MM-DD), with at least MinRatings dish-by-dish ratings each: the
// "Destaques da semana" of the Today page (SPEC §11.3).
func (r *Reader) WeekTop(ctx context.Context, until string, n int) ([]WeekDish, error) {
	end, err := time.Parse(meals.DateLayout, until)
	if err != nil {
		return nil, fmt.Errorf("week top until %q: %w", until, err)
	}
	monday := end.AddDate(0, 0, -int((end.Weekday()+6)%7))
	rows, err := dbq.New(r.db).ListDishRatingsBetween(ctx, dbq.ListDishRatingsBetweenParams{FromDate: monday.Format(meals.DateLayout), ToDate: until})
	if err != nil {
		return nil, fmt.Errorf("week top: %w", err)
	}
	ranked := rankWeek(rows)
	out := make([]WeekDish, 0, min(n, len(ranked)))
	for _, d := range ranked[:min(n, len(ranked))] {
		out = append(out, *d)
	}
	return out, nil
}
