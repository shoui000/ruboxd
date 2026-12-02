-- Statistics (docs/SPEC.md section 5). Only valid reviews count; ratings
-- stay in rating_x2 (1..10) and the UI converts them to stars.

-- Every dish served in a meal up to a date (inclusive), newest meal first:
-- the dishes of its current menu and of any older version that a valid
-- review chose (the reviewer says that one was served). The ranking folds
-- the rows per component and dish in Go: times served, last date and the
-- latest tags (the current version wins within a meal).
-- name: ListDishAppearances :many
SELECT mi.component, mi.section_title, mi.tags,
       d.id AS dish_id, d.display_name, d.norm_key,
       m.id AS meal_id, m.date
FROM menu_items mi
JOIN menu_versions v ON v.id = mi.menu_version_id
    AND (v.is_current = 1 OR EXISTS (
        SELECT 1 FROM reviews r WHERE r.menu_version_id = v.id AND r.status = 'valid'))
JOIN meals m ON m.id = v.meal_id
JOIN dishes d ON d.id = mi.dish_id
WHERE m.date <= sqlc.arg(until)
ORDER BY m.date DESC, m.id DESC, v.is_current DESC, v.version_no DESC, mi.position;

-- Dish-by-dish ratings of valid reviews, per component and dish.
-- name: ListDishRatingStats :many
SELECT rir.component, rir.dish_id,
       COUNT(*) AS rating_count,
       AVG(rir.rating_x2) AS avg_rating_x2
FROM review_item_ratings rir
JOIN reviews r ON r.id = rir.review_id AND r.status = 'valid'
GROUP BY rir.component, rir.dish_id;

-- Overall rating of the valid reviews whose menu version had the dish in
-- the component (the version the reviewer chose), per component and dish.
-- name: ListDishMealStats :many
SELECT x.component, x.dish_id,
       COUNT(*) AS review_count,
       AVG(r.rating_x2) AS avg_rating_x2
FROM reviews r
JOIN (SELECT DISTINCT menu_version_id, component, dish_id FROM menu_items) x
  ON x.menu_version_id = r.menu_version_id
WHERE r.status = 'valid'
GROUP BY x.component, x.dish_id;

-- Meals up to a date (inclusive) that served a dish in a component, newest
-- first, with the version that had it (the current one, or an older one a
-- valid review chose) and the meal's valid reviews. A meal can come twice
-- (two versions had the dish); the first row of each meal is the one to keep.
-- name: ListDishServings :many
SELECT m.id AS meal_id, m.date, m.kind,
       v.version_no, v.is_current, v.created_at AS version_created_at,
       (SELECT COUNT(*) FROM menu_versions v2 WHERE v2.meal_id = m.id) AS version_count,
       (SELECT COUNT(*) FROM reviews r
        WHERE r.meal_id = m.id AND r.status = 'valid') AS review_count,
       (SELECT AVG(r.rating_x2) FROM reviews r
        WHERE r.meal_id = m.id AND r.status = 'valid') AS avg_rating_x2
FROM menu_items mi
JOIN menu_versions v ON v.id = mi.menu_version_id
    AND (v.is_current = 1 OR EXISTS (
        SELECT 1 FROM reviews r WHERE r.menu_version_id = v.id AND r.status = 'valid'))
JOIN meals m ON m.id = v.meal_id
WHERE mi.dish_id = sqlc.arg(dish_id) AND mi.component = sqlc.arg(component)
  AND m.date <= sqlc.arg(until)
ORDER BY m.date DESC, m.id DESC, v.is_current DESC, v.version_no DESC;

-- How many valid dish-by-dish ratings of a dish in a component gave each
-- rating_x2, for the distribution.
-- name: CountDishRatings :many
SELECT rir.rating_x2, COUNT(*) AS n
FROM review_item_ratings rir
JOIN reviews r ON r.id = rir.review_id AND r.status = 'valid'
WHERE rir.dish_id = sqlc.arg(dish_id) AND rir.component = sqlc.arg(component)
GROUP BY rir.rating_x2;

-- Recent valid reviews with a comment that rated a dish in a component.
-- name: ListDishComments :many
SELECT r.id, u.username, rir.rating_x2, r.comment, m.date, m.kind
FROM review_item_ratings rir
JOIN reviews r ON r.id = rir.review_id AND r.status = 'valid' AND r.comment <> ''
JOIN users u ON u.id = r.user_id
JOIN meals m ON m.id = r.meal_id
WHERE rir.dish_id = sqlc.arg(dish_id) AND rir.component = sqlc.arg(component)
ORDER BY m.date DESC, r.updated_at DESC, r.id DESC
LIMIT sqlc.arg(max_rows);
