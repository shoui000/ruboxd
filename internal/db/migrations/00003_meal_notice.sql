-- Notice published instead of (or alongside) a menu, e.g. a cancelled meal (docs/SPEC.md §3.2).

-- +goose Up
ALTER TABLE meals ADD COLUMN notice TEXT NOT NULL DEFAULT '';

-- +goose Down
ALTER TABLE meals DROP COLUMN notice;
