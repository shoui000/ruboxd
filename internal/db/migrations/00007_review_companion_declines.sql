-- +goose Up
-- People who said "Nao estava" to a companion tag (docs/SPEC.md section 4):
-- the author cannot tag them again on that review.
CREATE TABLE review_companion_declines (
    review_id INTEGER NOT NULL REFERENCES reviews (id) ON DELETE CASCADE,
    user_id   INTEGER NOT NULL REFERENCES users (id),
    PRIMARY KEY (review_id, user_id)
);

-- +goose Down
DROP TABLE review_companion_declines;
