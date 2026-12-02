// Package profile builds what the Profile page shows about its owner: who
// invited them and when they joined, their numbers and their own reviews
// (docs/SPEC.md §2). Ratings stay in rating_x2; the web layer turns them
// into stars.
package profile

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/shoui000/ruboxd/internal/db/dbq"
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
	rows, err := q.ListUserReviews(ctx, dbq.ListUserReviewsParams{UserID: user.ID, MaxRows: MaxReviews})
	if err != nil {
		return Profile{}, fmt.Errorf("list reviews of user %d: %w", user.ID, err)
	}
	for _, row := range rows {
		p.Reviews = append(p.Reviews, Review{
			MealID:   row.MealID,
			Date:     row.Date,
			Kind:     scraper.Kind(row.Kind),
			RatingX2: int(row.RatingX2),
			Comment:  row.Comment,
			Status:   row.Status,
			Likes:    row.Likes,
		})
	}
	return p, nil
}
