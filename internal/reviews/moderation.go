package reviews

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/shoui000/ruboxd/internal/accounts"
	"github.com/shoui000/ruboxd/internal/db/dbq"
	"github.com/shoui000/ruboxd/internal/scraper"
)

// MaxModerationReason is the longest reason a deletion accepts, in
// characters (the same as a ban's).
const MaxModerationReason = accounts.MaxBanReason

// Moderation errors. The web layer maps them to messages in Portuguese.
var (
	ErrReviewNotFound = errors.New("review does not exist")
	ErrReason         = errors.New("moderation needs a reason of 1 to 500 characters")
)

// Moderated is a review as the admin sees it before deleting.
type Moderated struct {
	ID       int64
	AuthorID int64
	Author   string
	MealID   int64
	Date     string
	Kind     scraper.Kind
	RatingX2 int
	Comment  string
	Status   string
}

// ForModeration reads review id for the admin's confirmation page.
func (s *Store) ForModeration(ctx context.Context, id int64) (Moderated, error) {
	r, err := dbq.New(s.db).GetReviewForModeration(ctx, id)
	if errors.Is(err, sql.ErrNoRows) {
		return Moderated{}, ErrReviewNotFound
	}
	if err != nil {
		return Moderated{}, fmt.Errorf("review %d for moderation: %w", id, err)
	}
	return Moderated{
		ID: r.ID, AuthorID: r.UserID, Author: r.Username, MealID: r.MealID, Date: r.Date,
		Kind: scraper.Kind(r.Kind), RatingX2: int(r.RatingX2), Comment: r.Comment, Status: r.Status,
	}, nil
}

// DeleteComment empties the comment of review id (SPEC §2): the rating
// stays and the review keeps counting. It reports false when there was no
// comment to delete. Only admins do it, with a reason for the audit log.
func (s *Store) DeleteComment(ctx context.Context, actor dbq.User, id int64, reason string) (bool, error) {
	reason, err := checkReason(reason)
	if err != nil {
		return false, err
	}
	var changed bool
	err = s.moderate(ctx, actor, id, reason, "review.comment_delete", func(q *dbq.Queries, r dbq.GetReviewForModerationRow) (bool, error) {
		n, err := q.ClearReviewComment(ctx, id)
		changed = n > 0
		return changed, err
	})
	return changed, err
}

// Delete removes review id with its dish ratings, companions, photos and
// likes (SPEC §2). Only admins do it, with a reason for the audit log.
// The photo files go after the commit;
// failing that is ErrFilesLeft (the review is gone all the same).
func (s *Store) Delete(ctx context.Context, actor dbq.User, id int64, reason string) error {
	reason, err := checkReason(reason)
	if err != nil {
		return err
	}
	var keys []string
	err = s.moderate(ctx, actor, id, reason, "review.delete", func(q *dbq.Queries, _ dbq.GetReviewForModerationRow) (bool, error) {
		photos, err := q.ListReviewPhotos(ctx, id)
		if err != nil {
			return false, err
		}
		for _, p := range photos {
			keys = append(keys, p.StorageKey, p.ThumbKey)
		}
		n, err := q.DeleteReview(ctx, id)
		return n > 0, err
	})
	if err != nil {
		return err
	}
	return s.removeFiles(context.WithoutCancel(ctx), keys...)
}

// checkReason trims a moderation reason and checks its length.
func checkReason(reason string) (string, error) {
	reason = strings.TrimSpace(reason)
	if reason == "" || utf8.RuneCountInString(reason) > MaxModerationReason {
		return "", ErrReason
	}
	return reason, nil
}

// moderate runs change on review id in a transaction, after checking that
// the actor is still an admin, and writes the audit log (with reason, which
// the caller checked; it may be empty) when change did something.
func (s *Store) moderate(ctx context.Context, actor dbq.User, id int64, reason, action string,
	change func(*dbq.Queries, dbq.GetReviewForModerationRow) (bool, error)) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("%s %d: %w", action, id, err)
	}
	defer tx.Rollback()
	q := dbq.New(tx)

	actor, err = q.GetUserByID(ctx, actor.ID)
	if err != nil {
		return fmt.Errorf("%s %d: actor: %w", action, id, err)
	}
	if actor.Role != accounts.RoleAdmin || actor.BannedAt.Valid {
		return accounts.ErrForbidden
	}
	r, err := q.GetReviewForModeration(ctx, id)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrReviewNotFound
	}
	if err != nil {
		return fmt.Errorf("%s %d: %w", action, id, err)
	}
	changed, err := change(q, r)
	if err != nil {
		return fmt.Errorf("%s %d: %w", action, id, err)
	}
	if !changed {
		return nil
	}
	// The deleted text does not go to the log: deleting it is the point.
	data, err := json.Marshal(struct {
		Reason   string `json:"reason,omitempty"`
		AuthorID int64  `json:"author_id"`
		MealID   int64  `json:"meal_id"`
	}{reason, r.UserID, r.MealID})
	if err != nil {
		return fmt.Errorf("%s %d: %w", action, id, err)
	}
	err = q.InsertAuditLog(ctx, dbq.InsertAuditLogParams{
		ActorID: actor.ID, Action: action, TargetType: "review",
		TargetID: sql.NullInt64{Int64: id, Valid: true}, Data: string(data), CreatedAt: s.clock.Now().UTC(),
	})
	if err != nil {
		return fmt.Errorf("%s %d: audit: %w", action, id, err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("%s %d: commit: %w", action, id, err)
	}
	return nil
}
