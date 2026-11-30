-- name: UpsertMeal :one
INSERT INTO meals (date, kind) VALUES (?, ?)
ON CONFLICT (date, kind) DO UPDATE SET kind = excluded.kind
RETURNING id;

-- name: SetMealNotice :exec
UPDATE meals SET notice = ? WHERE id = ?;

-- name: GetMeal :one
SELECT id, date, kind, notice FROM meals WHERE date = ? AND kind = ?;

-- name: CurrentMenuVersion :one
SELECT id, version_no, content_hash, source, created_at, last_seen_at
FROM menu_versions
WHERE meal_id = ? AND is_current = 1;

-- name: ListMenuVersions :many
SELECT id, version_no, content_hash, source, created_at, last_seen_at, is_current
FROM menu_versions
WHERE meal_id = ?
ORDER BY version_no;

-- name: TouchMenuVersion :exec
UPDATE menu_versions SET last_seen_at = ? WHERE id = ?;

-- name: NextVersionNo :one
SELECT CAST(COALESCE(MAX(version_no), 0) + 1 AS INTEGER) AS next
FROM menu_versions
WHERE meal_id = ?;

-- name: ClearCurrentVersion :exec
UPDATE menu_versions SET is_current = 0 WHERE meal_id = ? AND is_current = 1;

-- name: InsertMenuVersion :one
INSERT INTO menu_versions (meal_id, version_no, content_hash, source, created_at, last_seen_at, created_by, is_current)
VALUES (?, ?, ?, ?, ?, ?, ?, 1)
RETURNING id;

-- name: DishIDByAlias :one
SELECT dish_id FROM dish_aliases WHERE norm_key = ?;

-- name: DishIDByKey :one
SELECT id FROM dishes WHERE norm_key = ?;

-- name: InsertDish :one
INSERT INTO dishes (norm_key, display_name, tags, created_at)
VALUES (?, ?, ?, ?)
RETURNING id;

-- name: InsertMenuItem :exec
INSERT INTO menu_items (menu_version_id, component, section_title, dish_id, position, tags)
VALUES (?, ?, ?, ?, ?, ?);

-- name: ListMenuItems :many
SELECT mi.component, mi.section_title, mi.position, mi.tags, d.id AS dish_id, d.display_name
FROM menu_items mi
JOIN dishes d ON d.id = mi.dish_id
WHERE mi.menu_version_id = ?
ORDER BY mi.position;
