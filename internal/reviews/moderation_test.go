package reviews

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/shoui000/ruboxd/internal/accounts"
	"github.com/shoui000/ruboxd/internal/db/dbq"
)

var (
	ana = dbq.User{ID: 1} // admin
	leo = dbq.User{ID: 2} // regular user
)

// leoReview saves leo_ec's lunch review with a comment, a dish rating and a
// like, and returns its id.
func leoReview(t *testing.T, f fixture) int64 {
	t.Helper()
	id, err := f.s.Save(context.Background(), 2, 1, Input{
		VersionID: 2, RatingX2: 7, Comment: "Peixe cru.",
		Dishes: []DishRating{{Component: "prato_principal", DishID: 3, RatingX2: 2}},
	})
	if err != nil {
		t.Fatal(err)
	}
	f.exec(`INSERT INTO review_likes (review_id, user_id, created_at) VALUES (?, 1, ?)`, id, noon)
	return id
}

func TestForModeration(t *testing.T) {
	f := newFixture(t)
	id := leoReview(t, f)
	got, err := f.s.ForModeration(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	want := Moderated{ID: id, AuthorID: 2, Author: "leo_ec", MealID: 1, Date: "2026-12-01", Kind: "almoco", RatingX2: 7, Comment: "Peixe cru.", Status: "valid"}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("ForModeration (-want +got):\n%s", diff)
	}
	if _, err := f.s.ForModeration(context.Background(), 999); !errors.Is(err, ErrReviewNotFound) {
		t.Errorf("missing review: err = %v, want ErrReviewNotFound", err)
	}
}

func TestDeleteComment(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	id := leoReview(t, f)

	changed, err := f.s.DeleteComment(ctx, ana, id, "  Ofensivo.  ")
	if err != nil || !changed {
		t.Fatalf("DeleteComment = %v, %v; want true, nil", changed, err)
	}
	r, err := f.s.Mine(ctx, 2, 1)
	if err != nil {
		t.Fatal(err)
	}
	if r.Comment != "" || r.RatingX2 != 7 || len(r.Dishes) != 1 || r.Status != "valid" {
		t.Errorf("after DeleteComment the review is %+v; want only the comment gone", r)
	}
	// moderated_by/moderated_at belong to the status (validated or
	// invalidated by whom); who deleted the comment is in the audit log.
	if n := f.count(`SELECT COUNT(*) FROM reviews WHERE id = ? AND moderated_by IS NULL AND moderated_at IS NULL`, id); n != 1 {
		t.Error("deleting the comment marked the status as moderated")
	}
	if n := f.count(`SELECT COUNT(*) FROM audit_log WHERE actor_id = 1 AND action = 'review.comment_delete' AND target_type = 'review' AND target_id = ?
		AND json_extract(data, '$.reason') = 'Ofensivo.' AND json_extract(data, '$.author_id') = 2 AND json_extract(data, '$.meal_id') = 1`, id); n != 1 {
		t.Errorf("audit entries = %d, want 1 with the trimmed reason, author and meal", n)
	}
	if n := f.count(`SELECT COUNT(*) FROM audit_log WHERE data LIKE '%Peixe cru%'`); n != 0 {
		t.Error("the deleted comment went to the audit log")
	}

	// No comment left: nothing to do and nothing to log.
	changed, err = f.s.DeleteComment(ctx, ana, id, "de novo")
	if err != nil || changed {
		t.Errorf("second DeleteComment = %v, %v; want false, nil", changed, err)
	}
	if n := f.count(`SELECT COUNT(*) FROM audit_log`); n != 1 {
		t.Errorf("audit entries = %d after a no-op, want 1", n)
	}
}

func TestDelete(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	id := leoReview(t, f)
	other, err := f.s.Save(ctx, 1, 1, Input{VersionID: 2, RatingX2: 10})
	if err != nil {
		t.Fatal(err)
	}

	if err := f.s.Delete(ctx, ana, id, "Spam."); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`SELECT COUNT(*) FROM reviews WHERE id = ?`,
		`SELECT COUNT(*) FROM review_item_ratings WHERE review_id = ?`,
		`SELECT COUNT(*) FROM review_likes WHERE review_id = ?`,
	} {
		if n := f.count(q, id); n != 0 {
			t.Errorf("%s = %d after Delete, want 0", q, n)
		}
	}
	if n := f.count(`SELECT COUNT(*) FROM reviews WHERE id = ?`, other); n != 1 {
		t.Error("Delete removed another review")
	}
	if n := f.count(`SELECT COUNT(*) FROM audit_log WHERE action = 'review.delete' AND target_id = ? AND json_extract(data, '$.reason') = 'Spam.'`, id); n != 1 {
		t.Errorf("audit entries = %d, want 1", n)
	}
	// leo_ec may review the meal again.
	if _, err := f.s.Save(ctx, 2, 1, Input{VersionID: 2, RatingX2: 4}); err != nil {
		t.Errorf("saving again after the delete: %v", err)
	}
}

func TestModerationRejects(t *testing.T) {
	f := newFixture(t)
	f.exec(`INSERT INTO users (id, username, password_hash, role, created_at, banned_at) VALUES (3, 'ex.admin', 'x', 'admin', ?, ?)`, noon, noon)
	id := leoReview(t, f)
	long := strings.Repeat("é", MaxModerationReason+1)

	for _, tc := range []struct {
		name   string
		actor  dbq.User
		review int64
		reason string
		want   error
	}{
		{"regular user", leo, id, "motivo", accounts.ErrForbidden},
		{"banned admin", dbq.User{ID: 3}, id, "motivo", accounts.ErrForbidden},
		{"blank reason", ana, id, "  \n ", ErrReason},
		{"reason too long", ana, id, long, ErrReason},
		{"missing review", ana, 999, "motivo", ErrReviewNotFound},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			if _, err := f.s.DeleteComment(ctx, tc.actor, tc.review, tc.reason); !errors.Is(err, tc.want) {
				t.Errorf("DeleteComment err = %v, want %v", err, tc.want)
			}
			if err := f.s.Delete(ctx, tc.actor, tc.review, tc.reason); !errors.Is(err, tc.want) {
				t.Errorf("Delete err = %v, want %v", err, tc.want)
			}
		})
	}
	if n := f.count(`SELECT COUNT(*) FROM reviews WHERE id = ? AND comment = 'Peixe cru.'`, id); n != 1 {
		t.Error("a refused request changed the review")
	}
	if n := f.count(`SELECT COUNT(*) FROM audit_log`); n != 0 {
		t.Errorf("refused requests wrote %d audit entries", n)
	}
	// The longest reason is accepted, counted in characters.
	if _, err := f.s.DeleteComment(context.Background(), ana, id, long[:len(long)-len("é")]); err != nil {
		t.Errorf("reason of %d characters: %v", MaxModerationReason, err)
	}
}
