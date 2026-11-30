-- name: StartScrapeRun :one
INSERT INTO scrape_runs (started_at, source, url, status)
VALUES (?, ?, ?, 'running')
RETURNING id;

-- name: FinishScrapeRun :exec
UPDATE scrape_runs
SET finished_at = ?, status = ?, error = ?, versions_created = ?
WHERE id = ?;

-- name: ListScrapeRuns :many
SELECT id, started_at, finished_at, source, url, status, error, versions_created
FROM scrape_runs
ORDER BY id DESC
LIMIT ?;
