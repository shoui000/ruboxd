// Package reviews saves and reads a user's review of a meal (docs/SPEC.md
// §4): one per user per meal, editable, open from the start of the meal,
// with an overall rating, optional per-dish ratings and a comment. Ratings
// are rating_x2 (1..10).
package reviews

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/shoui000/ruboxd/internal/clock"
	"github.com/shoui000/ruboxd/internal/db/dbq"
	"github.com/shoui000/ruboxd/internal/meals"
	"github.com/shoui000/ruboxd/internal/scraper"
	"github.com/shoui000/ruboxd/internal/storage"
)

// MaxComment is the longest comment, in characters (SPEC §4).
const MaxComment = 2000

// Errors the review form shows to the user (in Portuguese, in the web layer).
var (
	ErrMealNotFound   = errors.New("meal not found")
	ErrNotOpen        = errors.New("meal is not open for reviews yet")
	ErrNoMenu         = errors.New("meal has no menu to review")
	ErrWrongVersion   = errors.New("menu version is not of this meal")
	ErrRating         = errors.New("rating must be between 1 and 10 (half stars)")
	ErrCommentTooLong = errors.New("comment is longer than 2000 characters")
	ErrDishNotInMenu  = errors.New("rated dish is not in the chosen menu")
)

// Input is what the review form sends.
type Input struct {
	VersionID int64 // menu version the user ate; must belong to the meal
	RatingX2  int   // overall rating, required
	Comment   string
	Dishes    []DishRating // optional quick ratings; zero RatingX2 = none
	// Companions are the usernames the author ate with (see
	// ParseCompanions); Extra counts people without an account.
	Companions []string
	Extra      int
	// Different says the author ate something else than the chosen version
	// (SPEC §4): Served lists it, the review goes pending, and Dishes is
	// ignored (the dish ratings go with the reported dishes).
	Different bool
	Served    []ServedItem
}

// DishRating is the quick rating of one dish of the chosen version.
type DishRating struct {
	Component string
	DishID    int64
	RatingX2  int
}

// Review is a saved review as its author sees it.
type Review struct {
	ID        int64
	VersionID int64
	RatingX2  int
	Comment   string
	Status    string // valid, pending or invalid
	Dishes    []DishRating
	UpdatedAt time.Time
	// Companions are the tagged usernames, in alphabetical order.
	Companions []string
	Extra      int
	// Served is what the author reported eating instead of the menu; empty
	// without a report.
	Served []ServedItem
}

// Meal identifies a meal for the review form.
type Meal struct {
	ID   int64
	Date string
	Kind scraper.Kind
}

// Store saves and reads reviews.
type Store struct {
	db       *sql.DB
	clock    clock.Clock
	schedule meals.Schedule
	files    storage.Storage // photo files; nil turns photos off
}

// NewStore returns a Store; schedule says when each meal opens and files
// holds the photos (SPEC §6).
func NewStore(conn *sql.DB, clk clock.Clock, schedule meals.Schedule, files storage.Storage) *Store {
	return &Store{db: conn, clock: clk, schedule: schedule, files: files}
}

// Meal returns the meal with id, or ErrMealNotFound.
func (s *Store) Meal(ctx context.Context, id int64) (Meal, error) {
	m, err := dbq.New(s.db).GetMealByID(ctx, id)
	if errors.Is(err, sql.ErrNoRows) {
		return Meal{}, ErrMealNotFound
	}
	if err != nil {
		return Meal{}, fmt.Errorf("get meal %d: %w", id, err)
	}
	return Meal{ID: m.ID, Date: m.Date, Kind: scraper.Kind(m.Kind)}, nil
}

// Open reports whether meal accepts reviews now: from its start, forever.
func (s *Store) Open(m Meal) (bool, error) {
	return s.schedule.IsOpen(s.clock.Now(), m.Date, m.Kind)
}

// Mine returns userID's review of mealID, or nil if there is none.
func (s *Store) Mine(ctx context.Context, userID, mealID int64) (*Review, error) {
	q := dbq.New(s.db)
	row, err := q.GetUserReview(ctx, dbq.GetUserReviewParams{UserID: userID, MealID: mealID})
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("get review of user %d meal %d: %w", userID, mealID, err)
	}
	items, err := q.ListReviewItemRatings(ctx, row.ID)
	if err != nil {
		return nil, fmt.Errorf("get ratings of review %d: %w", row.ID, err)
	}
	r := &Review{
		ID: row.ID, VersionID: row.MenuVersionID, RatingX2: int(row.RatingX2),
		Comment: row.Comment, Status: row.Status, UpdatedAt: row.UpdatedAt,
	}
	for _, it := range items {
		r.Dishes = append(r.Dishes, DishRating{Component: it.Component, DishID: it.DishID, RatingX2: int(it.RatingX2)})
	}
	comps, err := q.ListReviewCompanions(ctx, row.ID)
	if err != nil {
		return nil, fmt.Errorf("get companions of review %d: %w", row.ID, err)
	}
	for _, c := range comps {
		r.Companions = append(r.Companions, c.Username)
	}
	extra, err := q.GetExtraCompanions(ctx, row.ID)
	if err != nil {
		return nil, fmt.Errorf("get companions of review %d: %w", row.ID, err)
	}
	r.Extra = int(extra)
	if r.Served, err = servedOf(ctx, q, row.ID); err != nil {
		return nil, fmt.Errorf("get report of review %d: %w", row.ID, err)
	}
	return r, nil
}

// Save creates or replaces userID's review of mealID. The per-dish ratings
// are replaced too: a dish left without a rating loses its old one. A
// report (in.Different) makes the review pending; saving without one makes
// it valid again, unless an admin invalidated it.
func (s *Store) Save(ctx context.Context, userID, mealID int64, in Input) (int64, error) {
	if in.RatingX2 < 1 || in.RatingX2 > 10 {
		return 0, ErrRating
	}
	if in.Extra < 0 || in.Extra > MaxExtra {
		return 0, ErrExtra
	}
	comment := strings.TrimSpace(in.Comment)
	if utf8.RuneCountInString(comment) > MaxComment {
		return 0, ErrCommentTooLong
	}
	var served []ServedItem
	if in.Different {
		var err error
		if served, err = cleanServed(in.Served); err != nil {
			return 0, err
		}
		in.Dishes = nil
	}
	meal, err := s.Meal(ctx, mealID)
	if err != nil {
		return 0, err
	}
	open, err := s.Open(meal)
	if err != nil {
		return 0, fmt.Errorf("save review: %w", err)
	}
	if !open {
		return 0, ErrNotOpen
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, fmt.Errorf("save review: %w", err)
	}
	defer tx.Rollback()
	q := dbq.New(tx)

	if in.VersionID == 0 {
		return 0, ErrNoMenu
	}
	n, err := q.MealVersionExists(ctx, dbq.MealVersionExistsParams{ID: in.VersionID, MealID: mealID})
	if err != nil {
		return 0, fmt.Errorf("save review: %w", err)
	}
	if n == 0 {
		return 0, ErrWrongVersion
	}
	items, err := q.ListMenuItems(ctx, in.VersionID)
	if err != nil {
		return 0, fmt.Errorf("save review: %w", err)
	}
	inMenu := map[DishRating]bool{}
	for _, it := range items {
		inMenu[DishRating{Component: it.Component, DishID: it.DishID}] = true
	}
	var dishes []DishRating
	seen := map[DishRating]bool{}
	for _, d := range in.Dishes {
		if d.RatingX2 == 0 {
			continue // no rating for this dish
		}
		if d.RatingX2 < 1 || d.RatingX2 > 10 {
			return 0, ErrRating
		}
		key := DishRating{Component: d.Component, DishID: d.DishID}
		if !inMenu[key] {
			return 0, ErrDishNotInMenu
		}
		if !seen[key] {
			seen[key] = true
			dishes = append(dishes, d)
		}
	}

	now := s.clock.Now().UTC()
	id, err := q.UpsertReview(ctx, dbq.UpsertReviewParams{
		UserID: userID, MealID: mealID, MenuVersionID: in.VersionID,
		RatingX2: int64(in.RatingX2), Comment: comment, Now: now,
	})
	if err != nil {
		return 0, fmt.Errorf("save review: %w", err)
	}
	if err := q.DeleteReviewItemRatings(ctx, id); err != nil {
		return 0, fmt.Errorf("save review: %w", err)
	}
	for _, d := range dishes {
		err := q.InsertReviewItemRating(ctx, dbq.InsertReviewItemRatingParams{
			ReviewID: id, Component: d.Component, DishID: d.DishID, RatingX2: int64(d.RatingX2),
		})
		if err != nil {
			return 0, fmt.Errorf("save review: dish %d: %w", d.DishID, err)
		}
	}
	if err := saveCompanions(ctx, q, userID, id, in.Companions, in.Extra); err != nil {
		return 0, fmt.Errorf("save review: %w", err)
	}
	if err := saveReport(ctx, q, id, served); err != nil {
		return 0, fmt.Errorf("save review: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return 0, fmt.Errorf("save review: commit: %w", err)
	}
	return id, nil
}

// Version is a menu version the user can say they ate.
type Version struct {
	ID        int64
	No        int64
	Current   bool
	CreatedAt time.Time
	Items     []VersionItem
}

// VersionItem is a dish of a version.
type VersionItem struct {
	Component    string
	SectionTitle string
	DishID       int64
	Name         string
}

// Versions returns the meal's menu versions, newest first.
func (s *Store) Versions(ctx context.Context, mealID int64) ([]Version, error) {
	q := dbq.New(s.db)
	rows, err := q.ListMenuVersions(ctx, mealID)
	if err != nil {
		return nil, fmt.Errorf("versions of meal %d: %w", mealID, err)
	}
	out := make([]Version, 0, len(rows))
	for i := len(rows) - 1; i >= 0; i-- {
		row := rows[i]
		items, err := q.ListMenuItems(ctx, row.ID)
		if err != nil {
			return nil, fmt.Errorf("items of version %d: %w", row.ID, err)
		}
		v := Version{ID: row.ID, No: row.VersionNo, Current: row.IsCurrent == 1, CreatedAt: row.CreatedAt}
		for _, it := range items {
			v.Items = append(v.Items, VersionItem{
				Component: it.Component, SectionTitle: it.SectionTitle.String, DishID: it.DishID, Name: it.DisplayName,
			})
		}
		out = append(out, v)
	}
	return out, nil
}
