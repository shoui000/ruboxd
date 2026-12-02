package reviews

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"

	"github.com/shoui000/ruboxd/internal/db/dbq"
	"github.com/shoui000/ruboxd/internal/scraper"
)

// ErrNotPending means the review is not waiting for a decision (another
// admin decided first, or the author dropped the report).
var ErrNotPending = errors.New("review is not pending")

// Pending is a review that reports a different menu, as the admin's
// Pendentes tab shows it (SPEC §2, §4).
type Pending struct {
	ID        int64
	AuthorID  int64
	Author    string
	MealID    int64
	Date      string
	Kind      scraper.Kind
	RatingX2  int
	Comment   string
	VersionNo int64 // the menu version the author chose
	Rows      []ReportRow
	// Others are the authors of other reports of the same meal that name a
	// dish this one reports in place of the menu.
	Others []string
}

// ReportRow is one component: what the chosen version had and what was
// reported. Differs is false when both name the same dishes.
type ReportRow struct {
	Component    string
	SectionTitle string
	Official     []string
	Reported     []string
	Differs      bool
}

// Pending lists the pending reviews, oldest meal first.
func (s *Store) Pending(ctx context.Context) ([]Pending, error) {
	q := dbq.New(s.db)
	rows, err := q.ListPendingReviews(ctx)
	if err != nil {
		return nil, fmt.Errorf("pending reviews: %w", err)
	}
	reports := map[int64][]dbq.ListMealReportsRow{} // by meal
	var out []Pending
	for _, r := range rows {
		p := Pending{
			ID: r.ID, AuthorID: r.UserID, Author: r.Username, MealID: r.MealID, Date: r.Date,
			Kind: scraper.Kind(r.Kind), RatingX2: int(r.RatingX2), Comment: r.Comment, VersionNo: r.VersionNo,
		}
		official, err := q.ListMenuItems(ctx, r.MenuVersionID)
		if err != nil {
			return nil, fmt.Errorf("pending review %d: %w", r.ID, err)
		}
		served, err := servedOf(ctx, q, r.ID)
		if err != nil {
			return nil, fmt.Errorf("pending review %d: %w", r.ID, err)
		}
		var items []VersionItem
		for _, it := range official {
			items = append(items, VersionItem{Component: it.Component, SectionTitle: it.SectionTitle.String, DishID: it.DishID, Name: it.DisplayName})
		}
		p.Rows = reportRows(items, served)

		if _, ok := reports[r.MealID]; !ok {
			if reports[r.MealID], err = q.ListMealReports(ctx, r.MealID); err != nil {
				return nil, fmt.Errorf("reports of meal %d: %w", r.MealID, err)
			}
		}
		p.Others = sameReports(p, reports[r.MealID])
		out = append(out, p)
	}
	return out, nil
}

// reportRows lines up the official dishes and the reported ones per
// component: the menu's components in order, then reported ones it lacked.
func reportRows(official []VersionItem, served []ServedItem) []ReportRow {
	var rows []ReportRow
	index := map[string]int{}
	row := func(component, title string) *ReportRow {
		if i, ok := index[component]; ok {
			return &rows[i]
		}
		index[component] = len(rows)
		rows = append(rows, ReportRow{Component: component, SectionTitle: title})
		return &rows[len(rows)-1]
	}
	for _, it := range official {
		r := row(it.Component, it.SectionTitle)
		r.Official = append(r.Official, it.Name)
	}
	for _, it := range served {
		r := row(it.Component, "")
		r.Reported = append(r.Reported, it.Text)
	}
	for i := range rows {
		rows[i].Differs = !slices.Equal(keys(rows[i].Official), keys(rows[i].Reported))
	}
	return rows
}

// keys are the sorted dish keys of names, for comparing dishes.
func keys(names []string) []string {
	out := make([]string, 0, len(names))
	for _, n := range names {
		out = append(out, scraper.NormKey(n))
	}
	slices.Sort(out)
	return out
}

// sameReports lists, without repeats, the authors of other reviews whose
// report names one of the dishes p reports in a component that differs from
// the menu.
func sameReports(p Pending, meal []dbq.ListMealReportsRow) []string {
	type dish struct{ component, key string }
	mine := map[dish]bool{}
	for _, r := range p.Rows {
		if !r.Differs {
			continue
		}
		menu := map[string]bool{}
		for _, k := range keys(r.Official) {
			menu[k] = true
		}
		for _, k := range keys(r.Reported) {
			if !menu[k] {
				mine[dish{r.Component, k}] = true
			}
		}
	}
	var out []string
	for _, m := range meal {
		if m.ReviewID != p.ID && mine[dish{m.Component, scraper.NormKey(m.RawText)}] && !slices.Contains(out, m.Username) {
			out = append(out, m.Username)
		}
	}
	return out
}

// Validate accepts pending review id with what was reported (SPEC §4): it
// counts in the statistics, and the ratings of reported dishes the site
// knows become its dish-by-dish ratings. Dishes it does not know yet only
// count if the admin promotes the report instead.
func (s *Store) Validate(ctx context.Context, actor dbq.User, id int64) error {
	return s.moderate(ctx, actor, id, "", "review.validate", func(q *dbq.Queries, r dbq.GetReviewForModerationRow) (bool, error) {
		if r.Status != "pending" {
			return false, ErrNotPending
		}
		if err := ratingsFromReport(ctx, q, id); err != nil {
			return false, err
		}
		return true, q.SetReviewModerated(ctx, s.decision(id, "valid", actor))
	})
}

// Invalidate keeps pending review id out of the statistics; it stays
// visible, marked (SPEC §4).
func (s *Store) Invalidate(ctx context.Context, actor dbq.User, id int64) error {
	return s.moderate(ctx, actor, id, "", "review.invalidate", func(q *dbq.Queries, r dbq.GetReviewForModerationRow) (bool, error) {
		if r.Status != "pending" {
			return false, ErrNotPending
		}
		return true, q.SetReviewModerated(ctx, s.decision(id, "invalid", actor))
	})
}

func (s *Store) decision(id int64, status string, actor dbq.User) dbq.SetReviewModeratedParams {
	return dbq.SetReviewModeratedParams{
		ID: id, Status: status,
		ModeratedBy: sql.NullInt64{Int64: actor.ID, Valid: true},
		ModeratedAt: sql.NullTime{Time: s.clock.Now().UTC(), Valid: true},
	}
}

// ratingsFromReport replaces the dish-by-dish ratings of review id with the
// ratings of its reported dishes that match a known dish, once each.
func ratingsFromReport(ctx context.Context, q *dbq.Queries, id int64) error {
	served, err := servedOf(ctx, q, id)
	if err != nil {
		return err
	}
	if err := q.DeleteReviewItemRatings(ctx, id); err != nil {
		return err
	}
	seen := map[DishRating]bool{}
	for _, it := range served {
		if it.RatingX2 == 0 {
			continue
		}
		dish, err := knownDish(ctx, q, it.Text)
		if err != nil {
			return err
		}
		key := DishRating{Component: it.Component, DishID: dish}
		if dish == 0 || seen[key] {
			continue
		}
		seen[key] = true
		err = q.InsertReviewItemRating(ctx, dbq.InsertReviewItemRatingParams{ReviewID: id, Component: it.Component, DishID: dish, RatingX2: int64(it.RatingX2)})
		if err != nil {
			return err
		}
	}
	return nil
}
