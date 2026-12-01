-- url is the path on the RU site ("/rss.xml", "/cardapio/2026-11-30"); the
-- base URL is configuration and is not repeated on every row.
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

-- Runs left "running" by a process that died mid-fetch never finish; close
-- them when the app starts.
-- name: CloseInterruptedScrapeRuns :execrows
UPDATE scrape_runs
SET finished_at = ?, status = 'error', error = 'interrupted'
WHERE status = 'running';
