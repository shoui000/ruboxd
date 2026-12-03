-- Merging duplicate dishes (docs/SPEC.md sections 2 and 3.5). Everything
-- that pointed at the absorbed dish moves to the one that stays.

-- name: GetDish :one
SELECT id, norm_key, display_name FROM dishes WHERE id = ?;

-- name: ListVersionsWithDish :many
SELECT DISTINCT menu_version_id FROM menu_items WHERE dish_id = ?;

-- name: MoveMenuItems :exec
UPDATE menu_items SET dish_id = sqlc.arg(keep) WHERE dish_id = sqlc.arg(gone);

-- Ratings of the absorbed dish in reviews that also rated the dish that
-- stays in the same component: those reviews keep the rating of the dish
-- that stays.
-- name: ListClashingRatings :many
SELECT g.review_id, g.component
FROM review_item_ratings g
JOIN review_item_ratings k
  ON k.review_id = g.review_id AND k.component = g.component AND k.dish_id = sqlc.arg(keep)
WHERE g.dish_id = sqlc.arg(gone);

-- name: DeleteRating :exec
DELETE FROM review_item_ratings WHERE review_id = ? AND component = ? AND dish_id = ?;

-- name: MoveRatings :exec
UPDATE review_item_ratings SET dish_id = sqlc.arg(keep) WHERE dish_id = sqlc.arg(gone);

-- name: MoveServedItems :exec
UPDATE review_served_items SET dish_id = sqlc.arg(keep) WHERE dish_id = sqlc.arg(gone);

-- name: MoveAliases :exec
UPDATE dish_aliases SET dish_id = sqlc.arg(keep) WHERE dish_id = sqlc.arg(gone);

-- name: InsertAlias :exec
INSERT INTO dish_aliases (norm_key, dish_id, display_name) VALUES (?, ?, ?);

-- name: DeleteDish :exec
DELETE FROM dishes WHERE id = ?;

-- The items of a version with each dish's key, to hash it again.
-- name: ListVersionItemKeys :many
SELECT mi.component, mi.section_title, mi.tags, d.norm_key
FROM menu_items mi
JOIN dishes d ON d.id = mi.dish_id
WHERE mi.menu_version_id = ?
ORDER BY mi.position;

-- name: SetVersionHash :exec
UPDATE menu_versions SET content_hash = ? WHERE id = ?;

-- name: ListDishAliasNames :many
SELECT display_name FROM dish_aliases WHERE dish_id = ? AND display_name <> '' ORDER BY display_name;

-- Every dish with how many menus name it, for the admin's Pratos tab.
-- name: ListDishesForAdmin :many
SELECT d.id, d.display_name,
       (SELECT COUNT(*) FROM menu_items mi WHERE mi.dish_id = d.id) AS uses
FROM dishes d
ORDER BY d.display_name, d.id;
