// Package profile builds what the Profile page shows about its owner: who
// invited them and when they joined, their numbers and their own reviews
// (docs/SPEC.md §2). Ratings stay in rating_x2; the web layer turns them
// into stars.
package profile

import (
	"context"
	"database/sql"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/shoui000/ruboxd/internal/db/dbq"
	"github.com/shoui000/ruboxd/internal/meals"
	"github.com/shoui000/ruboxd/internal/scraper"
)

// How many items the page lists.
const (
	MaxReviews    = 50 // the user's own reviews
	MaxTags       = 20 // tags received ("Te marcaram")
	MaxCompanions = 3  // "Com quem mais comeu"
)

// Profile is the Profile page of one user.
type Profile struct {
	Username    string
	Since       time.Time // when the account was created
	InvitedBy   string    // "" for accounts nobody invited (the first admin)
	ReviewCount int64     // reviews not invalidated by an admin
	AvgX2       float64   // their average, rating_x2; 0 without reviews
	Reviews     []Review  // newest meal first, at most MaxReviews
	MoreReviews bool      // there are older reviews (see ReviewsBefore)
	// Accompanied counts the reviews (not invalidated) with someone tagged
	// or people without an account; with ReviewCount it gives the "%
	// acompanhado".
	Accompanied int64
	Tags        []Tag       // tags received, newest meal first
	EatenWith   []Companion // who they ate with most
}

// Tag is a review of someone else that tagged the user.
type Tag struct {
	ReviewID int64
	Author   string
	Date     string // YYYY-MM-DD, local
	Kind     scraper.Kind
}

// Companion is someone the user ate with, and in how many meals.
type Companion struct {
	Username string
	Meals    int64
}

// Review is one of the user's own reviews.
type Review struct {
	MealID   int64
	Date     string // YYYY-MM-DD, local
	Kind     scraper.Kind
	RatingX2 int
	Comment  string
	Status   string // valid, pending or invalid
	Likes    int64
}

// Reader reads profiles from the database.
type Reader struct{ db *sql.DB }

// NewReader returns a Reader over conn.
func NewReader(conn *sql.DB) *Reader { return &Reader{db: conn} }

// Load builds the profile of user.
func (r *Reader) Load(ctx context.Context, user dbq.User) (Profile, error) {
	q := dbq.New(r.db)
	p := Profile{Username: user.Username, Since: user.CreatedAt}
	if user.InvitedBy.Valid {
		inviter, err := q.GetUserByID(ctx, user.InvitedBy.Int64)
		if err != nil {
			return Profile{}, fmt.Errorf("get inviter of user %d: %w", user.ID, err)
		}
		p.InvitedBy = inviter.Username
	}
	stats, err := q.GetUserReviewStats(ctx, user.ID)
	if err != nil {
		return Profile{}, fmt.Errorf("review stats of user %d: %w", user.ID, err)
	}
	p.ReviewCount = stats.ReviewCount
	p.AvgX2 = stats.AvgRatingX2.Float64
	if p.Accompanied, err = q.CountAccompaniedReviews(ctx, user.ID); err != nil {
		return Profile{}, fmt.Errorf("accompanied reviews of user %d: %w", user.ID, err)
	}
	tags, err := q.ListTagsOfUser(ctx, dbq.ListTagsOfUserParams{UserID: user.ID, MaxRows: MaxTags})
	if err != nil {
		return Profile{}, fmt.Errorf("tags of user %d: %w", user.ID, err)
	}
	for _, t := range tags {
		p.Tags = append(p.Tags, Tag{ReviewID: t.ReviewID, Author: t.Author, Date: t.Date, Kind: scraper.Kind(t.Kind)})
	}
	top, err := q.ListTopCompanions(ctx, dbq.ListTopCompanionsParams{UserID: user.ID, MaxRows: MaxCompanions})
	if err != nil {
		return Profile{}, fmt.Errorf("companions of user %d: %w", user.ID, err)
	}
	for _, c := range top {
		p.EatenWith = append(p.EatenWith, Companion{Username: c.Username, Meals: c.Meals})
	}
	rows, err := q.ListUserReviews(ctx, dbq.ListUserReviewsParams{UserID: user.ID, MaxRows: MaxReviews + 1})
	if err != nil {
		return Profile{}, fmt.Errorf("list reviews of user %d: %w", user.ID, err)
	}
	for _, row := range rows {
		p.Reviews = append(p.Reviews, review(row.MealID, row.Date, row.Kind, row.RatingX2, row.Comment, row.Status, row.Likes))
	}
	p.Reviews, p.MoreReviews = cut(p.Reviews)
	return p, nil
}

func review(mealID int64, date, kind string, ratingX2 int64, comment, status string, likes int64) Review {
	return Review{MealID: mealID, Date: date, Kind: scraper.Kind(kind), RatingX2: int(ratingX2), Comment: comment, Status: status, Likes: likes}
}

// cut keeps MaxReviews reviews and tells whether there were more (one more
// is read to know).
func cut(rs []Review) ([]Review, bool) {
	if len(rs) > MaxReviews {
		return rs[:MaxReviews], true
	}
	return rs, false
}

// Cursor is where a page of reviews stops: the meal date and its order in
// the day (1 dinner, 2 lunch, 3 breakfast), as the list is sorted.
type Cursor struct {
	Date string
	Rank int
}

var kindRanks = map[scraper.Kind]int{scraper.Jantar: 1, scraper.Almoco: 2, scraper.Desjejum: 3}

// CursorAfter is the cursor of the page that follows review r.
func CursorAfter(r Review) Cursor { return Cursor{Date: r.Date, Rank: kindRanks[r.Kind]} }

// String writes the cursor for a URL: "2026-11-30.2".
func (c Cursor) String() string { return c.Date + "." + strconv.Itoa(c.Rank) }

// ParseCursor reads a cursor written by String.
func ParseCursor(s string) (Cursor, bool) {
	date, rank, ok := strings.Cut(s, ".")
	n, err := strconv.Atoi(rank)
	if !ok || err != nil || n < 1 || n > 3 {
		return Cursor{}, false
	}
	if _, err := time.Parse(meals.DateLayout, date); err != nil {
		return Cursor{}, false
	}
	return Cursor{Date: date, Rank: n}, true
}

// ReviewsBefore returns up to MaxReviews of userID's reviews older than c,
// newest first, and whether there are more after them.
func (r *Reader) ReviewsBefore(ctx context.Context, userID int64, c Cursor) ([]Review, bool, error) {
	rows, err := dbq.New(r.db).ListUserReviewsBefore(ctx, dbq.ListUserReviewsBeforeParams{
		UserID: userID, BeforeDate: c.Date, BeforeRank: int64(c.Rank), MaxRows: MaxReviews + 1,
	})
	if err != nil {
		return nil, false, fmt.Errorf("list reviews of user %d before %s: %w", userID, c, err)
	}
	var out []Review
	for _, row := range rows {
		out = append(out, review(row.MealID, row.Date, row.Kind, row.RatingX2, row.Comment, row.Status, row.Likes))
	}
	out, more := cut(out)
	return out, more, nil
}
