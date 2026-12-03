-- Companions of a review (docs/SPEC.md section 4): users tagged by the
-- author, plus reviews.extra_companions people without an account.

-- name: ListReviewCompanions :many
SELECT u.id, u.username
FROM review_companions c
JOIN users u ON u.id = c.user_id
WHERE c.review_id = ?
ORDER BY u.username;

-- name: DeleteReviewCompanions :exec
DELETE FROM review_companions WHERE review_id = ?;

-- name: InsertReviewCompanion :exec
INSERT INTO review_companions (review_id, user_id) VALUES (?, ?);

-- name: SetExtraCompanions :exec
UPDATE reviews SET extra_companions = ? WHERE id = ?;

-- name: GetExtraCompanions :one
SELECT extra_companions FROM reviews WHERE id = ?;

-- Usernames the author may tag: everyone not banned.
-- name: ListTaggableUsernames :many
SELECT username FROM users WHERE banned_at IS NULL ORDER BY username;

-- name: ListCompanionDeclines :many
SELECT user_id FROM review_companion_declines WHERE review_id = ?;

-- Removes the tag of user_id and remembers the decline. Returns 0 when the
-- user was not tagged on that review.
-- name: DeleteReviewCompanion :execrows
DELETE FROM review_companions WHERE review_id = ? AND user_id = ?;

-- name: InsertCompanionDecline :exec
INSERT OR IGNORE INTO review_companion_declines (review_id, user_id) VALUES (?, ?);
