package stats

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/shoui000/ruboxd/internal/db/dbq"
	"github.com/shoui000/ruboxd/internal/scraper"
)

// ErrDishNotFound means the dish was never served (in the component).
var ErrDishNotFound = errors.New("dish not found")

// CommentsPerDish is how many recent comments the dish page lists.
const CommentsPerDish = 10

// DishDetail is what the dish page shows of a dish in one component
// (SPEC §5).
type DishDetail struct {
	Ranked
	// RankedInComponent counts the ranked dishes of the component, for
	// "1º entre as opções".
	RankedInComponent int
	// Components lists every component the dish was served in, in filter
	// order (the page links to the others).
	Components []string
	// Bands counts the dish-by-dish ratings per star: Bands[0] is ★ 1 and
	// Bands[4] is ★ 5. A half star counts in the band above (4,5 is ★ 5).
	Bands [5]int64
	// Aliases are the names of dishes an admin merged into this one.
	Aliases  []string
	Servings []Serving // newest first
	Comments []Comment // newest first, at most CommentsPerDish
}

// Serving is one meal that served the dish.
type Serving struct {
	MealID int64
	Date   string // YYYY-MM-DD
	Kind   scraper.Kind
	// VersionNo is the menu version that had the dish; Current says it is
	// the meal's current menu, and ChangedAt is when that version appeared.
	VersionNo   int64
	Current     bool
	ChangedAt   time.Time
	Versions    int64 // the meal's menu versions; 1 means it never changed
	ReviewCount int64 // the meal's valid reviews
	AvgX2       float64
}

// Comment is a valid review with a comment that rated the dish.
type Comment struct {
	ReviewID int64
	Username string
	RatingX2 int // the dish's rating in the review
	Comment  string
	Date     string
	Kind     scraper.Kind
}

// Band is the star band (1 to 5) of a rating_x2: a half star goes up.
func Band(ratingX2 int) int { return (ratingX2 + 1) / 2 }

// DishDetail returns dish dishID in component as served up to until
// (YYYY-MM-DD, inclusive). An empty component picks the one it was served
// in last. ErrDishNotFound means it was never served there.
func (r *Reader) DishDetail(ctx context.Context, dishID int64, component, until string) (DishDetail, error) {
	all, err := r.Dishes(ctx, until)
	if err != nil {
		return DishDetail{}, err
	}
	var d DishDetail
	var mine []Dish
	for _, x := range all {
		if x.DishID == dishID {
			mine = append(mine, x)
		}
	}
	if len(mine) == 0 {
		return DishDetail{}, ErrDishNotFound
	}
	d.Components = Components(mine)
	if component == "" {
		latest := mine[0]
		for _, x := range mine[1:] {
			if x.LastServed > latest.LastServed {
				latest = x
			}
		}
		component = latest.Component
	}
	found := false
	for _, rk := range Rank(all, ByDish, component, "") {
		if rk.Rank > 0 {
			d.RankedInComponent++
		}
		if rk.DishID == dishID {
			d.Ranked, found = rk, true
		}
	}
	if !found {
		return DishDetail{}, ErrDishNotFound
	}

	q := dbq.New(r.db)
	bands, err := q.CountDishRatings(ctx, dbq.CountDishRatingsParams{DishID: dishID, Component: component})
	if err != nil {
		return DishDetail{}, fmt.Errorf("dish %d ratings: %w", dishID, err)
	}
	for _, b := range bands {
		if n := Band(int(b.RatingX2)); n >= 1 && n <= 5 {
			d.Bands[n-1] += b.N
		}
	}

	servings, err := q.ListDishServings(ctx, dbq.ListDishServingsParams{DishID: dishID, Component: component, Until: until})
	if err != nil {
		return DishDetail{}, fmt.Errorf("dish %d servings: %w", dishID, err)
	}
	seen := map[int64]bool{}
	for _, s := range servings {
		if seen[s.MealID] {
			continue // an older version of a meal already listed
		}
		seen[s.MealID] = true
		d.Servings = append(d.Servings, Serving{
			MealID: s.MealID, Date: s.Date, Kind: scraper.Kind(s.Kind),
			VersionNo: s.VersionNo, Current: s.IsCurrent == 1, ChangedAt: s.VersionCreatedAt,
			Versions: s.VersionCount, ReviewCount: s.ReviewCount, AvgX2: s.AvgRatingX2.Float64,
		})
	}

	if d.Aliases, err = q.ListDishAliasNames(ctx, dishID); err != nil {
		return DishDetail{}, fmt.Errorf("dish %d aliases: %w", dishID, err)
	}
	comments, err := q.ListDishComments(ctx, dbq.ListDishCommentsParams{DishID: dishID, Component: component, MaxRows: CommentsPerDish})
	if err != nil {
		return DishDetail{}, fmt.Errorf("dish %d comments: %w", dishID, err)
	}
	for _, c := range comments {
		d.Comments = append(d.Comments, Comment{
			ReviewID: c.ID, Username: c.Username, RatingX2: int(c.RatingX2), Comment: c.Comment,
			Date: c.Date, Kind: scraper.Kind(c.Kind),
		})
	}
	return d, nil
}
