-- Notice published instead of a menu, e.g. a cancelled meal (docs/SPEC.md §3.2).
-- The length limit keeps a misparsed page from turning into a huge notice.

-- +goose Up
ALTER TABLE meals ADD COLUMN notice TEXT NOT NULL DEFAULT '' CHECK (length(notice) <= 2000);

-- +goose Down
ALTER TABLE meals DROP COLUMN notice;
