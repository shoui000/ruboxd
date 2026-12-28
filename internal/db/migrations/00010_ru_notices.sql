-- +goose Up
-- Announcements of the RU site (opening hours, recess), read from its RSS and
-- linked on the Today page (docs/SPEC.md section 3.6). last_day is the last
-- local date (YYYY-MM-DD) the notice is shown.
CREATE TABLE ru_notices (
    url          TEXT     PRIMARY KEY,
    title        TEXT     NOT NULL,
    published_at DATETIME NOT NULL,
    last_day     TEXT     NOT NULL
);

-- +goose Down
DROP TABLE ru_notices;
