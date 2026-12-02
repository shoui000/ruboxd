// Package today builds what the Today page shows for one day: each meal's
// current menu with the dishes' averages, the notice, when the meal opens
// for reviews and whether the menu changed (docs/SPEC.md §3.4, §4, §11.3).
// Ratings stay in rating_x2; the web layer turns them into stars.
package today

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/shoui000/ruboxd/internal/db/dbq"
	"github.com/shoui000/ruboxd/internal/meals"
	"github.com/shoui000/ruboxd/internal/scraper"
)

// componentLabels are the section titles of the menu, in Portuguese.
var componentLabels = map[string]string{
	"pao":             "Pão",
	"complemento":     "Complemento",
	"bebida":          "Bebida",
	"suco":            "Suco",
	"fruta":           "Fruta",
	"salada":          "Salada",
	"prato_principal": "Prato principal",
	"opcao":           "Opção",
	"acompanhamento":  "Acompanhamento",
	"guarnicao":       "Guarnição",
	"sobremesa":       "Sobremesa",
}

// ComponentLabel is the section title shown for a menu item: the Portuguese
// name of the component, or the original title of an unknown section.
func ComponentLabel(component, sectionTitle string) string {
	if l, ok := componentLabels[component]; ok && component != "outro" {
		return l
	}
	return sectionTitle
}

// KindLabel names a meal in Portuguese ("Almoço").
func KindLabel(k scraper.Kind) string { return kindLabels[k] }

// kindLabels name the meals in Portuguese.
var kindLabels = map[scraper.Kind]string{
	scraper.Desjejum: "Desjejum",
	scraper.Almoco:   "Almoço",
	scraper.Jantar:   "Jantar",
}

// Day is one date on the Today page.
type Day struct {
	Date    string // YYYY-MM-DD, local
	Meals   []Meal // always the three meals, in order; missing ones have no menu
	Current scraper.Kind
}

// Meal is one meal of the day.
type Meal struct {
	ID          int64 // 0 when the scraper has not seen this meal
	Kind        scraper.Kind
	Label       string // "Almoço"
	Notice      string // e.g. a cancelled meal (SPEC §3.2)
	Items       []Item
	Changed     bool      // the current menu is not the first version
	ChangedAt   time.Time // when the current version appeared
	VersionID   int64
	ReviewCount int64
	AvgX2       float64 // average of valid reviews, rating_x2; 0 without reviews
	Opens       time.Time
	Open        bool // accepts reviews now
	MyRatingX2  int  // the viewer's overall rating, 0 when they did not review
	Reviews     []ReviewItem
}

// ReviewItem is a review in the "Na fila disseram…" list.
type ReviewItem struct {
	ID int64
	// Likes counts the review's likes; Liked says the viewer is one of
	// them, and Mine that the viewer wrote it (no button then).
	Likes  int64
	Liked  bool
	Mine   bool
	Photos []PhotoItem
	// Companions are the tagged usernames; Extra the people without an
	// account (SPEC §4).
	Companions []string
	Extra      int
	Username   string
	RatingX2   int
	Comment    string
	Status     string // valid, pending or invalid
	UpdatedAt  time.Time
}

// PhotoItem is a photo of a review in the list: the thumbnail links to
// the photo.
type PhotoItem struct {
	Key, ThumbKey string
}

// ReviewsPerMeal is how many recent reviews the Today page lists per meal.
const ReviewsPerMeal = 10

// Item is one dish of a menu.
type Item struct {
	Label  string // "Prato principal", or the original title of an unknown section
	DishID int64
	Name   string
	Tags   []string
	Count  int64   // valid ratings of the dish, in any meal
	AvgX2  float64 // 0 without ratings
}

// Reader loads days from the database.
type Reader struct {
	db       *sql.DB
	schedule meals.Schedule
}

// NewReader returns a Reader with the meal schedule (RUBOXD_MEAL_OPENS).
func NewReader(conn *sql.DB, schedule meals.Schedule) *Reader {
	return &Reader{db: conn, schedule: schedule}
}

// Load returns date (YYYY-MM-DD) as seen at now by the user viewerID (0
// for nobody).
func (r *Reader) Load(ctx context.Context, date string, now time.Time, viewerID int64) (Day, error) {
	q := dbq.New(r.db)
	rows, err := q.ListDayMeals(ctx, date)
	if err != nil {
		return Day{}, fmt.Errorf("load day %s: %w", date, err)
	}
	byKind := map[scraper.Kind]dbq.ListDayMealsRow{}
	for _, row := range rows {
		byKind[scraper.Kind(row.Kind)] = row
	}

	day := Day{Date: date, Current: r.currentFor(date, now)}
	for _, kind := range meals.Kinds {
		opens, err := r.schedule.Opens(date, kind)
		if err != nil {
			return Day{}, fmt.Errorf("load day %s: %w", date, err)
		}
		m := Meal{Kind: kind, Label: kindLabels[kind], Opens: opens, Open: !now.Before(opens)}
		if row, ok := byKind[kind]; ok {
			m.ID = row.ID
			m.Notice = row.Notice
			m.ReviewCount = row.ReviewCount
			m.AvgX2 = row.AvgRatingX2.Float64
			if m.Reviews, err = reviewsOf(ctx, q, row.ID, viewerID); err != nil {
				return Day{}, fmt.Errorf("load day %s %s: %w", date, kind, err)
			}
			mine, err := q.GetUserMealRating(ctx, dbq.GetUserMealRatingParams{MealID: row.ID, UserID: viewerID})
			switch {
			case err == nil:
				m.MyRatingX2 = int(mine)
			case !errors.Is(err, sql.ErrNoRows):
				return Day{}, fmt.Errorf("load day %s %s: %w", date, kind, err)
			}
			if row.VersionID.Valid {
				m.VersionID = row.VersionID.Int64
				m.Changed = row.VersionNo.Int64 > 1
				m.ChangedAt = row.VersionCreatedAt.Time
				if m.Items, err = r.items(ctx, q, m.VersionID); err != nil {
					return Day{}, fmt.Errorf("load day %s %s: %w", date, kind, err)
				}
			}
		}
		day.Meals = append(day.Meals, m)
	}
	return day, nil
}

// currentFor is the meal tab that opens first: the last one that started
// today, or breakfast on other days.
func (r *Reader) currentFor(date string, now time.Time) scraper.Kind {
	if date == meals.Today(now) {
		return r.schedule.Current(now)
	}
	return scraper.Desjejum
}

func reviewsOf(ctx context.Context, q *dbq.Queries, mealID, viewerID int64) ([]ReviewItem, error) {
	rows, err := q.ListMealReviews(ctx, dbq.ListMealReviewsParams{ViewerID: viewerID, MealID: mealID, MaxRows: ReviewsPerMeal})
	if err != nil {
		return nil, err
	}
	photos, err := q.ListMealReviewPhotos(ctx, mealID)
	if err != nil {
		return nil, err
	}
	byReview := map[int64][]PhotoItem{}
	for _, p := range photos {
		byReview[p.ReviewID] = append(byReview[p.ReviewID], PhotoItem{Key: p.StorageKey, ThumbKey: p.ThumbKey})
	}
	comps, err := q.ListMealReviewCompanions(ctx, mealID)
	if err != nil {
		return nil, err
	}
	withWhom := map[int64][]string{}
	for _, c := range comps {
		withWhom[c.ReviewID] = append(withWhom[c.ReviewID], c.Username)
	}
	out := make([]ReviewItem, 0, len(rows))
	for _, row := range rows {
		out = append(out, ReviewItem{
			ID: row.ID, Likes: row.Likes, Liked: row.Liked, Mine: row.UserID == viewerID, Username: row.Username, RatingX2: int(row.RatingX2), Comment: row.Comment,
			Status: row.Status, UpdatedAt: row.UpdatedAt, Photos: byReview[row.ID],
			Companions: withWhom[row.ID], Extra: int(row.ExtraCompanions),
		})
	}
	return out, nil
}

func (r *Reader) items(ctx context.Context, q *dbq.Queries, versionID int64) ([]Item, error) {
	rows, err := q.ListMenuItemsWithRatings(ctx, versionID)
	if err != nil {
		return nil, err
	}
	items := make([]Item, 0, len(rows))
	for _, row := range rows {
		label := ComponentLabel(row.Component, row.SectionTitle.String)
		var tags []string
		if err := json.Unmarshal([]byte(row.Tags), &tags); err != nil {
			return nil, fmt.Errorf("tags of dish %d: %w", row.DishID, err)
		}
		items = append(items, Item{
			Label: label, DishID: row.DishID, Name: row.DisplayName, Tags: tags,
			Count: row.RatingCount, AvgX2: row.AvgRatingX2.Float64,
		})
	}
	return items, nil
}
