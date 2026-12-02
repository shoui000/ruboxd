-- Photos of reviews (docs/SPEC.md section 6). The files live in the
-- storage under storage_key and thumb_key; these rows only point at them.

-- name: CountReviewPhotos :one
SELECT COUNT(*) FROM review_photos WHERE review_id = ?;

-- Photos a user added since a moment (the start of the day in Brasilia).
-- name: CountUserPhotosSince :one
SELECT COUNT(*)
FROM review_photos p
JOIN reviews r ON r.id = p.review_id
WHERE r.user_id = sqlc.arg(user_id) AND p.created_at >= sqlc.arg(since);

-- name: InsertReviewPhoto :one
INSERT INTO review_photos (review_id, storage_key, thumb_key, width, height, bytes, created_at)
VALUES (?, ?, ?, ?, ?, ?, ?)
RETURNING id;

-- name: ListReviewPhotos :many
SELECT id, storage_key, thumb_key, width, height
FROM review_photos
WHERE review_id = ?
ORDER BY id;

-- name: GetReviewPhoto :one
SELECT p.id, p.review_id, p.storage_key, p.thumb_key, r.user_id, r.meal_id
FROM review_photos p
JOIN reviews r ON r.id = p.review_id
WHERE p.id = ?;

-- name: DeleteReviewPhoto :execrows
DELETE FROM review_photos WHERE id = ?;
