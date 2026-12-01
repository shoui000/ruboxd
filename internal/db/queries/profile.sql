-- Read queries of the Profile page (docs/SPEC.md section 2). Ratings stay
-- in rating_x2 (1..10); the UI converts them to stars. Reviews an admin
-- invalidated do not count in the user's numbers, but stay in the list.

-- name: GetUserReviewStats :one
SELECT
    COUNT(*)          AS review_count,
    AVG(r.rating_x2)  AS avg_rating_x2
FROM reviews r
WHERE r.user_id = ? AND r.status <> 'invalid';

-- Newest meals first; within a day, dinner before lunch before breakfast.
-- name: ListUserReviews :many
SELECT
    r.meal_id,
    m.date,
    m.kind,
    r.rating_x2,
    r.comment,
    r.status
FROM reviews r
JOIN meals m ON m.id = r.meal_id
WHERE r.user_id = sqlc.arg(user_id)
ORDER BY m.date DESC,
         CASE m.kind WHEN 'jantar' THEN 1 WHEN 'almoco' THEN 2 ELSE 3 END
LIMIT sqlc.arg(max_rows);
