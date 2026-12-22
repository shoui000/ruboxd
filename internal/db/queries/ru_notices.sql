-- name: UpsertRUNotice :exec
INSERT INTO ru_notices (url, title, published_at, last_day)
VALUES (?, ?, ?, ?)
ON CONFLICT (url) DO UPDATE
SET title = excluded.title, published_at = excluded.published_at, last_day = excluded.last_day;

-- name: ListRUNoticeURLsSince :many
SELECT url FROM ru_notices WHERE published_at >= sqlc.arg(since);

-- name: DeleteRUNotice :exec
DELETE FROM ru_notices WHERE url = ?;

-- name: DeleteExpiredRUNotices :exec
DELETE FROM ru_notices WHERE last_day < sqlc.arg(today);

-- name: ListActiveRUNotices :many
SELECT url, title, published_at
FROM ru_notices
WHERE last_day >= sqlc.arg(today)
ORDER BY published_at DESC, url
LIMIT sqlc.arg(max_rows);
