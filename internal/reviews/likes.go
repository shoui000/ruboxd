package reviews

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/shoui000/ruboxd/internal/db/dbq"
)

// ErrOwnReview means a user tried to like their own review.
var ErrOwnReview = errors.New("users cannot like their own review")

// Like is the state of a review's likes after ToggleLike.
type Like struct {
	Liked bool  // the user likes it now
	Count int64 // likes of the review
}

// ToggleLike likes reviewID for userID, or takes the like back if there was
// one (SPEC §4). Nobody likes their own review.
func (s *Store) ToggleLike(ctx context.Context, userID, reviewID int64) (Like, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Like{}, fmt.Errorf("like review %d: %w", reviewID, err)
	}
	defer tx.Rollback()
	q := dbq.New(tx)
	author, err := q.GetReviewAuthor(ctx, reviewID)
	if errors.Is(err, sql.ErrNoRows) {
		return Like{}, ErrReviewNotFound
	}
	if err != nil {
		return Like{}, fmt.Errorf("like review %d: %w", reviewID, err)
	}
	if author == userID {
		return Like{}, ErrOwnReview
	}
	n, err := q.DeleteReviewLike(ctx, dbq.DeleteReviewLikeParams{ReviewID: reviewID, UserID: userID})
	if err != nil {
		return Like{}, fmt.Errorf("like review %d: %w", reviewID, err)
	}
	liked := n == 0
	if liked {
		err = q.InsertReviewLike(ctx, dbq.InsertReviewLikeParams{ReviewID: reviewID, UserID: userID, CreatedAt: s.clock.Now().UTC()})
		if err != nil {
			return Like{}, fmt.Errorf("like review %d: %w", reviewID, err)
		}
	}
	count, err := q.CountReviewLikes(ctx, reviewID)
	if err != nil {
		return Like{}, fmt.Errorf("like review %d: %w", reviewID, err)
	}
	if err := tx.Commit(); err != nil {
		return Like{}, fmt.Errorf("like review %d: commit: %w", reviewID, err)
	}
	return Like{Liked: liked, Count: count}, nil
}
