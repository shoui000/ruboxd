-- Adds status 'cancelled' to scrape_runs: a run stopped by a normal shutdown
-- is not a scraper failure (docs/SPEC.md §3.3). SQLite cannot change a CHECK
-- in place, so the table is rebuilt; nothing references it.

-- +goose Up
CREATE TABLE scrape_runs_new (
    id               INTEGER PRIMARY KEY,
    started_at       DATETIME NOT NULL,
    finished_at      DATETIME,
    source           TEXT     NOT NULL CHECK (source IN ('rss', 'html')),
    url              TEXT     NOT NULL,
    status           TEXT     NOT NULL CHECK (status IN ('running', 'ok', 'error', 'cancelled')),
    error            TEXT,
    versions_created INTEGER  NOT NULL DEFAULT 0
);
INSERT INTO scrape_runs_new SELECT id, started_at, finished_at, source, url, status, error, versions_created FROM scrape_runs;
DROP TABLE scrape_runs;
ALTER TABLE scrape_runs_new RENAME TO scrape_runs;
CREATE INDEX scrape_runs_started ON scrape_runs (started_at);

-- +goose Down
UPDATE scrape_runs SET status = 'error', error = 'cancelled' WHERE status = 'cancelled';
CREATE TABLE scrape_runs_old (
    id               INTEGER PRIMARY KEY,
    started_at       DATETIME NOT NULL,
    finished_at      DATETIME,
    source           TEXT     NOT NULL CHECK (source IN ('rss', 'html')),
    url              TEXT     NOT NULL,
    status           TEXT     NOT NULL CHECK (status IN ('running', 'ok', 'error')),
    error            TEXT,
    versions_created INTEGER  NOT NULL DEFAULT 0
);
INSERT INTO scrape_runs_old SELECT id, started_at, finished_at, source, url, status, error, versions_created FROM scrape_runs;
DROP TABLE scrape_runs;
ALTER TABLE scrape_runs_old RENAME TO scrape_runs;
CREATE INDEX scrape_runs_started ON scrape_runs (started_at);
