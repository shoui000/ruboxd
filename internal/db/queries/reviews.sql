-- Reviews (docs/SPEC.md section 4). One per user per meal; saving again
-- edits it. UpsertReview leaves the status alone; SetReviewReport sets it
-- from the report of what was served (pending with one, valid without),
-- and an invalid review stays invalid.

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

-- Marks whether the review reports a different menu and sets its status.
-- name: SetReviewReport :exec
UPDATE reviews SET served_different = sqlc.arg(served_different), status = sqlc.arg(status)
WHERE id = sqlc.arg(id);

-- name: GetReviewStatus :one
SELECT status FROM reviews WHERE id = ?;

-- name: DeleteServedItems :exec
DELETE FROM review_served_items WHERE review_id = ?;

-- name: InsertServedItem :exec
INSERT INTO review_served_items (review_id, component, dish_id, raw_text, position, rating_x2)
VALUES (?, ?, ?, ?, ?, ?);

-- name: ListServedItems :many
SELECT component, dish_id, raw_text, position, rating_x2
FROM review_served_items WHERE review_id = ? ORDER BY position;

-- A known dish by its normalized key or one of its aliases.
-- name: FindDishByKey :one
SELECT d.id FROM dishes d
LEFT JOIN dish_aliases a ON a.dish_id = d.id
WHERE d.norm_key = sqlc.arg(key) OR a.norm_key = sqlc.arg(key)
LIMIT 1;
