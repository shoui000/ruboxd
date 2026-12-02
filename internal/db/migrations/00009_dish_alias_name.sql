-- +goose Up
-- The name an absorbed dish had, for "Tambem aparece como" on the dish page
-- (docs/SPEC.md section 5, issue #134). Aliases made before keep ''.
ALTER TABLE dish_aliases ADD COLUMN display_name TEXT NOT NULL DEFAULT '';

-- +goose Down
ALTER TABLE dish_aliases DROP COLUMN display_name;
