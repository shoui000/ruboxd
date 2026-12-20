-- Read queries of the Today page (docs/SPEC.md section 11.3). Averages count
-- only 'valid' reviews (section 5) and stay in rating_x2 (1..10); the UI
-- converts them to stars.

-- One row per meal of the day that the scraper knows, with its current menu
-- version (NULL when the page only had a notice) and the review summary.
-- name: ListDayMeals :many
SELECT
    m.id,
    m.kind,
    m.notice,
    v.id         AS version_id,
    v.version_no AS version_no,
    v.created_at AS version_created_at,
    (SELECT COUNT(*) FROM reviews r
     WHERE r.meal_id = m.id AND r.status = 'valid') AS review_count,
    (SELECT AVG(r.rating_x2) FROM reviews r
     WHERE r.meal_id = m.id AND r.status = 'valid') AS avg_rating_x2,
    (SELECT COUNT(*) FROM reviews r
     WHERE r.meal_id = m.id) AS review_total
FROM meals m
LEFT JOIN menu_versions v ON v.meal_id = m.id AND v.is_current = 1
WHERE m.date = ?
ORDER BY CASE m.kind WHEN 'desjejum' THEN 1 WHEN 'almoco' THEN 2 ELSE 3 END;

-- Items of a menu version with each dish's count and average of valid
-- dish-by-dish ratings in the item's component, in any meal (the number next
-- to the dish on Today). As on Pratos and the dish page (section 5), a dish
-- served in another component is another dish; Go applies the minimum of N.
-- name: ListMenuItemsWithRatings :many
SELECT
    mi.component,
    mi.section_title,
    mi.position,
    mi.tags,
    d.id           AS dish_id,
    d.display_name,
    (SELECT COUNT(*) FROM review_item_ratings rir
     JOIN reviews r ON r.id = rir.review_id AND r.status = 'valid'
     WHERE rir.dish_id = d.id AND rir.component = mi.component) AS rating_count,
    (SELECT AVG(rir.rating_x2) FROM review_item_ratings rir
     JOIN reviews r ON r.id = rir.review_id AND r.status = 'valid'
     WHERE rir.dish_id = d.id AND rir.component = mi.component) AS avg_rating_x2
FROM menu_items mi
JOIN dishes d ON d.id = mi.dish_id
WHERE mi.menu_version_id = ?
ORDER BY mi.position;

-- Reviews of a meal, newest first: the most recent ones on the Today page,
-- a page of them on the meal page. Pending and invalid reviews stay visible
-- (docs/SPEC.md section 4) but are marked.
-- name: ListMealReviews :many
SELECT r.id, u.username, r.user_id, r.rating_x2, r.comment, r.status, r.updated_at, r.extra_companions,
       (SELECT COUNT(*) FROM review_likes l WHERE l.review_id = r.id) AS likes,
       EXISTS (SELECT 1 FROM review_likes l WHERE l.review_id = r.id AND l.user_id = sqlc.arg(viewer_id)) AS liked
FROM reviews r
JOIN users u ON u.id = r.user_id
WHERE r.meal_id = sqlc.arg(meal_id)
ORDER BY r.updated_at DESC, r.id DESC
LIMIT sqlc.arg(max_rows) OFFSET sqlc.arg(skip_rows);

-- The day of a meal, for the meal page.
-- name: GetMealDay :one
SELECT date, kind FROM meals WHERE id = ?;

-- name: GetUserMealRating :one
SELECT rating_x2 FROM reviews WHERE meal_id = ? AND user_id = ?;

-- Photos of a meal's reviews, for the thumbnails of the review list.
-- name: ListMealReviewPhotos :many
SELECT p.review_id, p.id, p.storage_key, p.thumb_key
FROM review_photos p
JOIN reviews r ON r.id = p.review_id
WHERE r.meal_id = ?
ORDER BY p.id;

-- Companions of a meal's reviews, for the "almocou com" line.
-- name: ListMealReviewCompanions :many
SELECT c.review_id, u.username
FROM review_companions c
JOIN reviews r ON r.id = c.review_id
JOIN users u ON u.id = c.user_id
WHERE r.meal_id = ?
ORDER BY u.username;
