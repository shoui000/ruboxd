-- Reviews (docs/SPEC.md section 4). One per user per meal; saving again
-- edits it. The status is never touched here: an edit keeps a pending or
-- invalid review as it is.

-- name: GetMealByID :one
SELECT id, date, kind FROM meals WHERE id = ?;

-- name: MealVersionExists :one
SELECT COUNT(*) FROM menu_versions WHERE id = ? AND meal_id = ?;

-- name: UpsertReview :one
INSERT INTO reviews (user_id, meal_id, menu_version_id, rating_x2, comment, created_at, updated_at)
VALUES (sqlc.arg(user_id), sqlc.arg(meal_id), sqlc.arg(menu_version_id), sqlc.arg(rating_x2), sqlc.arg(comment), sqlc.arg(now), sqlc.arg(now))
ON CONFLICT (user_id, meal_id) DO UPDATE SET
    menu_version_id = excluded.menu_version_id,
    rating_x2 = excluded.rating_x2,
    comment = excluded.comment,
    updated_at = excluded.updated_at
RETURNING id;

-- name: DeleteReviewItemRatings :exec
DELETE FROM review_item_ratings WHERE review_id = ?;

-- name: InsertReviewItemRating :exec
INSERT INTO review_item_ratings (review_id, component, dish_id, rating_x2) VALUES (?, ?, ?, ?);

-- name: GetUserReview :one
SELECT id, menu_version_id, rating_x2, comment, status, created_at, updated_at
FROM reviews
WHERE user_id = ? AND meal_id = ?;

-- name: ListReviewItemRatings :many
SELECT component, dish_id, rating_x2 FROM review_item_ratings WHERE review_id = ? ORDER BY component, dish_id;
