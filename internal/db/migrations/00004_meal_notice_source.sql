-- Source that wrote meals.notice, so a lower-priority source cannot change a
-- notice written by a higher one (docs/SPEC.md §3.4). '' = nobody (no notice).

-- +goose Up
ALTER TABLE meals ADD COLUMN notice_source TEXT NOT NULL DEFAULT ''
    CHECK (notice_source IN ('', 'rss', 'html', 'admin', 'report'));

-- +goose Down
ALTER TABLE meals DROP COLUMN notice_source;
