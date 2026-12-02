package reviews

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/shoui000/ruboxd/internal/db/dbq"
	"github.com/shoui000/ruboxd/internal/scraper"
)

// Limits of a report of what was served (SPEC §4).
const (
	MaxServed     = 20  // dishes in one report
	MaxServedText = 200 // characters of one dish
)

var (
	// ErrServedEmpty means the author opened "comeu algo diferente" but
	// said nothing.
	ErrServedEmpty = errors.New("report says nothing about what was served")
	// ErrServed means a reported dish is invalid: unknown component, text
	// too long or too many dishes.
	ErrServed = errors.New("invalid reported dish")
)

// ServedItem is a dish the author says was served, in place of the menu
// (SPEC §4). RatingX2 is its dish-by-dish rating, 0 for none; DishID is the
// known dish it matched, 0 when the site does not know it yet.
type ServedItem struct {
	Component string
	Text      string
	RatingX2  int
	DishID    int64
}

// cleanServed trims the reported dishes, drops the empty ones and checks
// the rest.
func cleanServed(in []ServedItem) ([]ServedItem, error) {
	var out []ServedItem
	for _, it := range in {
		it.Text = strings.Join(strings.Fields(it.Text), " ")
		if it.Text == "" {
			continue
		}
		if !scraper.IsComponent(it.Component) || utf8.RuneCountInString(it.Text) > MaxServedText {
			return nil, ErrServed
		}
		if it.RatingX2 < 0 || it.RatingX2 > 10 {
			return nil, ErrRating
		}
		out = append(out, it)
	}
	if len(out) > MaxServed {
		return nil, ErrServed
	}
	if len(out) == 0 {
		return nil, ErrServedEmpty
	}
	return out, nil
}

// saveReport replaces the reported dishes of review id and sets its status:
// a report makes it pending, no report makes it valid, and an invalid
// review stays invalid (only an admin changes that).
func saveReport(ctx context.Context, q *dbq.Queries, id int64, served []ServedItem) error {
	status, err := q.GetReviewStatus(ctx, id)
	if err != nil {
		return fmt.Errorf("status: %w", err)
	}
	different := int64(0)
	if len(served) > 0 {
		different = 1
	}
	switch {
	case status == "invalid":
	case different == 1:
		status = "pending"
	default:
		status = "valid"
	}
	if err := q.SetReviewReport(ctx, dbq.SetReviewReportParams{ID: id, ServedDifferent: different, Status: status}); err != nil {
		return fmt.Errorf("status: %w", err)
	}
	if err := q.DeleteServedItems(ctx, id); err != nil {
		return fmt.Errorf("served items: %w", err)
	}
	for i, it := range served {
		dish, err := knownDish(ctx, q, it.Text)
		if err != nil {
			return fmt.Errorf("served item %d: %w", i, err)
		}
		err = q.InsertServedItem(ctx, dbq.InsertServedItemParams{
			ReviewID: id, Component: it.Component, DishID: sql.NullInt64{Int64: dish, Valid: dish != 0},
			RawText: it.Text, Position: int64(i), RatingX2: sql.NullInt64{Int64: int64(it.RatingX2), Valid: it.RatingX2 != 0},
		})
		if err != nil {
			return fmt.Errorf("served item %d: %w", i, err)
		}
	}
	return nil
}

// knownDish is the id of the dish text names, by its normalized key or an
// alias, or 0 when the site does not know it.
func knownDish(ctx context.Context, q *dbq.Queries, text string) (int64, error) {
	d, ok := scraper.ParseDish(text)
	if !ok {
		return 0, nil
	}
	id, err := q.FindDishByKey(ctx, d.Key)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	return id, err
}

// servedOf returns the reported dishes of review id.
func servedOf(ctx context.Context, q *dbq.Queries, id int64) ([]ServedItem, error) {
	rows, err := q.ListServedItems(ctx, id)
	if err != nil {
		return nil, err
	}
	var out []ServedItem
	for _, r := range rows {
		out = append(out, ServedItem{Component: r.Component, Text: r.RawText, RatingX2: int(r.RatingX2.Int64), DishID: r.DishID.Int64})
	}
	return out, nil
}
