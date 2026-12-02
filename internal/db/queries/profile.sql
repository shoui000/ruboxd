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
    r.status,
    (SELECT COUNT(*) FROM review_likes l WHERE l.review_id = r.id) AS likes
FROM reviews r
JOIN meals m ON m.id = r.meal_id
WHERE r.user_id = sqlc.arg(user_id)
ORDER BY m.date DESC,
         CASE m.kind WHEN 'jantar' THEN 1 WHEN 'almoco' THEN 2 ELSE 3 END
LIMIT sqlc.arg(max_rows);

-- Reviews (not invalidated) in which the user ate with someone: a tagged
-- user or people without an account. For the "acompanhado" percentage.
-- name: CountAccompaniedReviews :one
SELECT COUNT(*)
FROM reviews r
WHERE r.user_id = ? AND r.status <> 'invalid'
  AND (r.extra_companions > 0 OR EXISTS (SELECT 1 FROM review_companions c WHERE c.review_id = r.id));

-- Tags the user received ("Te marcaram"), newest meal first.
-- name: ListTagsOfUser :many
SELECT r.id AS review_id, u.username AS author, m.date, m.kind
FROM review_companions c
JOIN reviews r ON r.id = c.review_id
JOIN users u ON u.id = r.user_id
JOIN meals m ON m.id = r.meal_id
WHERE c.user_id = sqlc.arg(user_id)
ORDER BY m.date DESC,
         CASE m.kind WHEN 'jantar' THEN 1 WHEN 'almoco' THEN 2 ELSE 3 END
LIMIT sqlc.arg(max_rows);

-- People the user ate with most, counted in meals: whom they tagged and who
-- tagged them, once per meal.
-- name: ListTopCompanions :many
SELECT username, COUNT(DISTINCT meal_id) AS meals
FROM (
    SELECT u.username AS username, r.meal_id AS meal_id
    FROM reviews r
    JOIN review_companions c ON c.review_id = r.id
    JOIN users u ON u.id = c.user_id
    WHERE r.user_id = sqlc.arg(user_id)
    UNION ALL
    SELECT u.username AS username, r.meal_id AS meal_id
    FROM review_companions c
    JOIN reviews r ON r.id = c.review_id
    JOIN users u ON u.id = r.user_id
    WHERE c.user_id = sqlc.arg(user_id)
) AS together
GROUP BY username
ORDER BY meals DESC, username
LIMIT sqlc.arg(max_rows);

-- The user's reviews older than a cursor (a meal date and the order of the
-- meal in that day: 1 dinner, 2 lunch, 3 breakfast), in the same order as
-- ListUserReviews, for "Ver avaliacoes mais antigas".
-- name: ListUserReviewsBefore :many
SELECT
    r.meal_id,
    m.date,
    m.kind,
    r.rating_x2,
    r.comment,
    r.status,
    (SELECT COUNT(*) FROM review_likes l WHERE l.review_id = r.id) AS likes
FROM reviews r
JOIN meals m ON m.id = r.meal_id
WHERE r.user_id = sqlc.arg(user_id)
  AND (m.date < sqlc.arg(before_date)
       OR (m.date = sqlc.arg(before_date)
           AND CASE m.kind WHEN 'jantar' THEN 1 WHEN 'almoco' THEN 2 ELSE 3 END > CAST(sqlc.arg(before_rank) AS INTEGER)))
ORDER BY m.date DESC,
         CASE m.kind WHEN 'jantar' THEN 1 WHEN 'almoco' THEN 2 ELSE 3 END
LIMIT sqlc.arg(max_rows);
