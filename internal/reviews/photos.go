package reviews

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/shoui000/ruboxd/internal/accounts"
	"github.com/shoui000/ruboxd/internal/db/dbq"
	"github.com/shoui000/ruboxd/internal/meals"
	"github.com/shoui000/ruboxd/internal/photos"
	"github.com/shoui000/ruboxd/internal/storage"
)

// Photo limits (SPEC §6).
const (
	MaxPhotosPerReview = 3
	MaxPhotosPerDay    = 30 // per user, counted from midnight in Brasília
)

// Photo errors. The web layer maps them to messages in Portuguese.
var (
	ErrNoReview       = errors.New("save the review before adding photos")
	ErrPhotoLimit     = errors.New("review already has 3 photos")
	ErrDailyLimit     = errors.New("user already added 30 photos today")
	ErrPhotoNotFound  = errors.New("photo does not exist")
	ErrNoPhotoStorage = errors.New("photo storage is not configured")
	// ErrFilesLeft wraps a failure to remove files after the database
	// change was committed: the action happened, only disk space is lost.
	ErrFilesLeft = errors.New("files left in storage")
)

// Photo is a stored photo of a review.
type Photo struct {
	ID            int64
	Key           string // the photo, at most photos.MaxSide
	ThumbKey      string // the thumbnail
	Width, Height int
}

// AddPhoto stores a processed upload as a photo of userID's review of
// mealID. The files are written first and removed again if the limits or
// the database refuse the photo; the limits are checked again inside the
// transaction, so two uploads at once cannot pass a limit together.
func (s *Store) AddPhoto(ctx context.Context, userID, mealID int64, res photos.Result) (Photo, error) {
	if s.files == nil {
		return Photo{}, ErrNoPhotoStorage
	}
	rv, err := dbq.New(s.db).GetUserReview(ctx, dbq.GetUserReviewParams{UserID: userID, MealID: mealID})
	if errors.Is(err, sql.ErrNoRows) {
		return Photo{}, ErrNoReview
	}
	if err != nil {
		return Photo{}, fmt.Errorf("add photo to meal %d: %w", mealID, err)
	}
	// Cheap check before writing files; the transaction checks again.
	if err := s.photoLimits(ctx, dbq.New(s.db), userID, rv.ID); err != nil {
		return Photo{}, err
	}

	p := Photo{Width: res.Width, Height: res.Height}
	if p.Key, err = s.put(ctx, res.Photo); err != nil {
		return Photo{}, fmt.Errorf("add photo to review %d: %w", rv.ID, err)
	}
	if p.ThumbKey, err = s.put(ctx, res.Thumb); err != nil {
		_ = s.removeFiles(context.WithoutCancel(ctx), p.Key)
		return Photo{}, fmt.Errorf("add photo to review %d: %w", rv.ID, err)
	}
	p.ID, err = s.insertPhoto(ctx, userID, rv.ID, p, len(res.Photo))
	if err != nil {
		// The request may be cancelled already; the files still go.
		_ = s.removeFiles(context.WithoutCancel(ctx), p.Key, p.ThumbKey)
		return Photo{}, err
	}
	return p, nil
}

func (s *Store) put(ctx context.Context, data []byte) (string, error) {
	key, err := storage.NewKey()
	if err != nil {
		return "", err
	}
	if err := s.files.Put(ctx, key, bytes.NewReader(data)); err != nil {
		return "", err
	}
	return key, nil
}

func (s *Store) insertPhoto(ctx context.Context, userID, reviewID int64, p Photo, size int) (int64, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, fmt.Errorf("add photo to review %d: %w", reviewID, err)
	}
	defer tx.Rollback()
	q := dbq.New(tx)
	if err := s.photoLimits(ctx, q, userID, reviewID); err != nil {
		return 0, err
	}
	id, err := q.InsertReviewPhoto(ctx, dbq.InsertReviewPhotoParams{
		ReviewID: reviewID, StorageKey: p.Key, ThumbKey: p.ThumbKey,
		Width: int64(p.Width), Height: int64(p.Height), Bytes: int64(size), CreatedAt: s.clock.Now().UTC(),
	})
	if err != nil {
		return 0, fmt.Errorf("add photo to review %d: %w", reviewID, err)
	}
	if err := tx.Commit(); err != nil {
		return 0, fmt.Errorf("add photo to review %d: commit: %w", reviewID, err)
	}
	return id, nil
}

// photoLimits returns ErrPhotoLimit or ErrDailyLimit when one more photo
// would pass a limit.
func (s *Store) photoLimits(ctx context.Context, q *dbq.Queries, userID, reviewID int64) error {
	n, err := q.CountReviewPhotos(ctx, reviewID)
	if err != nil {
		return fmt.Errorf("count photos of review %d: %w", reviewID, err)
	}
	if n >= MaxPhotosPerReview {
		return ErrPhotoLimit
	}
	now := s.clock.Now().In(meals.Location)
	midnight := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, meals.Location)
	n, err = q.CountUserPhotosSince(ctx, dbq.CountUserPhotosSinceParams{UserID: userID, Since: midnight.UTC()})
	if err != nil {
		return fmt.Errorf("count photos of user %d: %w", userID, err)
	}
	if n >= MaxPhotosPerDay {
		return ErrDailyLimit
	}
	return nil
}

// Photos returns the photos of reviewID, oldest first.
func (s *Store) Photos(ctx context.Context, reviewID int64) ([]Photo, error) {
	rows, err := dbq.New(s.db).ListReviewPhotos(ctx, reviewID)
	if err != nil {
		return nil, fmt.Errorf("photos of review %d: %w", reviewID, err)
	}
	out := make([]Photo, len(rows))
	for i, r := range rows {
		out[i] = Photo{ID: r.ID, Key: r.StorageKey, ThumbKey: r.ThumbKey, Width: int(r.Width), Height: int(r.Height)}
	}
	return out, nil
}

// DeletePhoto removes photo id. Its author removes it freely; an admin
// removing someone else's photo gives a reason, which goes to the audit log
// (SPEC §2). The files go after the commit; failing that is ErrFilesLeft.
func (s *Store) DeletePhoto(ctx context.Context, actor dbq.User, id int64, reason string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("delete photo %d: %w", id, err)
	}
	defer tx.Rollback()
	q := dbq.New(tx)
	actor, err = q.GetUserByID(ctx, actor.ID)
	if err != nil {
		return fmt.Errorf("delete photo %d: actor: %w", id, err)
	}
	p, err := q.GetReviewPhoto(ctx, id)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrPhotoNotFound
	}
	if err != nil {
		return fmt.Errorf("delete photo %d: %w", id, err)
	}
	moderation := p.UserID != actor.ID
	if moderation {
		if actor.Role != accounts.RoleAdmin || actor.BannedAt.Valid {
			return accounts.ErrForbidden
		}
		if reason, err = checkReason(reason); err != nil {
			return err
		}
	}
	if _, err := q.DeleteReviewPhoto(ctx, id); err != nil {
		return fmt.Errorf("delete photo %d: %w", id, err)
	}
	if moderation {
		data, err := json.Marshal(struct {
			Reason   string `json:"reason"`
			AuthorID int64  `json:"author_id"`
			MealID   int64  `json:"meal_id"`
			ReviewID int64  `json:"review_id"`
		}{reason, p.UserID, p.MealID, p.ReviewID})
		if err != nil {
			return fmt.Errorf("delete photo %d: %w", id, err)
		}
		err = q.InsertAuditLog(ctx, dbq.InsertAuditLogParams{
			ActorID: actor.ID, Action: "review.photo_delete", TargetType: "photo",
			TargetID: sql.NullInt64{Int64: id, Valid: true}, Data: string(data), CreatedAt: s.clock.Now().UTC(),
		})
		if err != nil {
			return fmt.Errorf("delete photo %d: audit: %w", id, err)
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("delete photo %d: commit: %w", id, err)
	}
	return s.removeFiles(context.WithoutCancel(ctx), p.StorageKey, p.ThumbKey)
}

// removeFiles deletes keys from the storage, wrapping a failure in
// ErrFilesLeft.
func (s *Store) removeFiles(ctx context.Context, keys ...string) error {
	if s.files == nil {
		return nil
	}
	var errs []error
	for _, k := range keys {
		if err := s.files.Delete(ctx, k); err != nil {
			errs = append(errs, err)
		}
	}
	if len(errs) > 0 {
		return fmt.Errorf("%w: %w", ErrFilesLeft, errors.Join(errs...))
	}
	return nil
}
