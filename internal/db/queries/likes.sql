-- Likes of reviews (docs/SPEC.md section 4). One per user per review.

-- name: GetReviewAuthor :one
SELECT user_id FROM reviews WHERE id = ?;

-- name: DeleteReviewLike :execrows
DELETE FROM review_likes WHERE review_id = ? AND user_id = ?;

-- name: InsertReviewLike :exec
INSERT OR IGNORE INTO review_likes (review_id, user_id, created_at) VALUES (?, ?, ?);

-- name: CountReviewLikes :one
SELECT COUNT(*) FROM review_likes WHERE review_id = ?;
