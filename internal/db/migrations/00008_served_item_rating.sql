-- +goose Up
-- The dish-by-dish rating of a reported dish (docs/SPEC.md section 4): the
-- reported dish may not exist in dishes yet, so the rating stays with the
-- reported item until an admin validates the review.
ALTER TABLE review_served_items ADD COLUMN rating_x2 INTEGER
    CHECK (rating_x2 IS NULL OR rating_x2 BETWEEN 1 AND 10);

-- +goose Down
ALTER TABLE review_served_items DROP COLUMN rating_x2;
