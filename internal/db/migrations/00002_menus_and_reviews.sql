-- Menus, dishes, reviews and scraper runs (docs/SPEC.md §3, §4, §8).
-- Timestamps are stored in UTC. Meal dates are local dates (America/Sao_Paulo) as YYYY-MM-DD.
-- Ratings are integers 1..10 (half stars); conversion to 0.5..5 happens only in the UI.

-- +goose Up
CREATE TABLE meals (
    id   INTEGER PRIMARY KEY,
    date TEXT    NOT NULL CHECK (date GLOB '[0-9][0-9][0-9][0-9]-[0-1][0-9]-[0-3][0-9]'),
    kind TEXT    NOT NULL CHECK (kind IN ('desjejum', 'almoco', 'jantar')),
    UNIQUE (date, kind)
);

CREATE TABLE dishes (
    id           INTEGER PRIMARY KEY,
    norm_key     TEXT     NOT NULL UNIQUE CHECK (norm_key <> ''),
    display_name TEXT     NOT NULL,
    tags         TEXT     NOT NULL DEFAULT '[]' CHECK (json_valid(tags)),
    created_at   DATETIME NOT NULL
);

CREATE TABLE dish_aliases (
    norm_key TEXT    PRIMARY KEY CHECK (norm_key <> ''),
    dish_id  INTEGER NOT NULL REFERENCES dishes (id) ON DELETE CASCADE
);

CREATE TABLE menu_versions (
    id           INTEGER PRIMARY KEY,
    meal_id      INTEGER  NOT NULL REFERENCES meals (id) ON DELETE CASCADE,
    version_no   INTEGER  NOT NULL CHECK (version_no >= 1),
    content_hash BLOB     NOT NULL CHECK (length(content_hash) = 32),
    source       TEXT     NOT NULL CHECK (source IN ('rss', 'html', 'admin', 'report')),
    created_at   DATETIME NOT NULL,
    last_seen_at DATETIME NOT NULL,
    created_by   INTEGER  REFERENCES users (id),
    is_current   INTEGER  NOT NULL DEFAULT 0 CHECK (is_current IN (0, 1)),
    UNIQUE (meal_id, version_no)
);
-- At most one current version per meal.
CREATE UNIQUE INDEX menu_versions_one_current ON menu_versions (meal_id) WHERE is_current = 1;

CREATE TABLE menu_items (
    id              INTEGER PRIMARY KEY,
    menu_version_id INTEGER NOT NULL REFERENCES menu_versions (id) ON DELETE CASCADE,
    component       TEXT    NOT NULL CHECK (component IN (
                        'pao', 'complemento', 'bebida', 'suco', 'fruta',
                        'salada', 'prato_principal', 'opcao', 'acompanhamento',
                        'guarnicao', 'sobremesa', 'outro')),
    -- Original section title, kept for 'outro' (unknown sections, SPEC §3.2).
    section_title   TEXT,
    dish_id         INTEGER NOT NULL REFERENCES dishes (id),
    position        INTEGER NOT NULL CHECK (position >= 0),
    tags            TEXT    NOT NULL DEFAULT '[]' CHECK (json_valid(tags)),
    UNIQUE (menu_version_id, position)
);
CREATE INDEX menu_items_dish ON menu_items (dish_id);

CREATE TABLE reviews (
    id               INTEGER PRIMARY KEY,
    user_id          INTEGER  NOT NULL REFERENCES users (id),
    meal_id          INTEGER  NOT NULL REFERENCES meals (id),
    menu_version_id  INTEGER  NOT NULL REFERENCES menu_versions (id),
    rating_x2        INTEGER  NOT NULL CHECK (rating_x2 BETWEEN 1 AND 10),
    comment          TEXT     NOT NULL DEFAULT '' CHECK (length(comment) <= 2000),
    served_different INTEGER  NOT NULL DEFAULT 0 CHECK (served_different IN (0, 1)),
    status           TEXT     NOT NULL DEFAULT 'valid' CHECK (status IN ('valid', 'pending', 'invalid')),
    moderated_by     INTEGER  REFERENCES users (id),
    moderated_at     DATETIME,
    extra_companions INTEGER  NOT NULL DEFAULT 0 CHECK (extra_companions BETWEEN 0 AND 20),
    created_at       DATETIME NOT NULL,
    updated_at       DATETIME NOT NULL,
    UNIQUE (user_id, meal_id)
);
CREATE INDEX reviews_meal ON reviews (meal_id, status);

CREATE TABLE review_served_items (
    id        INTEGER PRIMARY KEY,
    review_id INTEGER NOT NULL REFERENCES reviews (id) ON DELETE CASCADE,
    component TEXT    NOT NULL,
    dish_id   INTEGER REFERENCES dishes (id),
    raw_text  TEXT    NOT NULL CHECK (length(raw_text) BETWEEN 1 AND 200),
    position  INTEGER NOT NULL CHECK (position >= 0)
);
CREATE INDEX review_served_items_review ON review_served_items (review_id);

CREATE TABLE review_item_ratings (
    review_id INTEGER NOT NULL REFERENCES reviews (id) ON DELETE CASCADE,
    component TEXT    NOT NULL,
    dish_id   INTEGER NOT NULL REFERENCES dishes (id),
    rating_x2 INTEGER NOT NULL CHECK (rating_x2 BETWEEN 1 AND 10),
    PRIMARY KEY (review_id, component, dish_id)
);
CREATE INDEX review_item_ratings_dish ON review_item_ratings (dish_id);

CREATE TABLE review_companions (
    review_id INTEGER NOT NULL REFERENCES reviews (id) ON DELETE CASCADE,
    user_id   INTEGER NOT NULL REFERENCES users (id),
    PRIMARY KEY (review_id, user_id)
);
CREATE INDEX review_companions_user ON review_companions (user_id);

CREATE TABLE review_photos (
    id          INTEGER PRIMARY KEY,
    review_id   INTEGER  NOT NULL REFERENCES reviews (id) ON DELETE CASCADE,
    storage_key TEXT     NOT NULL UNIQUE,
    thumb_key   TEXT     NOT NULL UNIQUE,
    width       INTEGER  NOT NULL CHECK (width > 0),
    height      INTEGER  NOT NULL CHECK (height > 0),
    bytes       INTEGER  NOT NULL CHECK (bytes > 0),
    created_at  DATETIME NOT NULL
);
CREATE INDEX review_photos_review ON review_photos (review_id);

CREATE TABLE review_likes (
    review_id  INTEGER  NOT NULL REFERENCES reviews (id) ON DELETE CASCADE,
    user_id    INTEGER  NOT NULL REFERENCES users (id),
    created_at DATETIME NOT NULL,
    PRIMARY KEY (review_id, user_id)
);

CREATE TABLE scrape_runs (
    id               INTEGER PRIMARY KEY,
    started_at       DATETIME NOT NULL,
    finished_at      DATETIME,
    source           TEXT     NOT NULL CHECK (source IN ('rss', 'html')),
    url              TEXT     NOT NULL,
    status           TEXT     NOT NULL CHECK (status IN ('running', 'ok', 'error')),
    error            TEXT,
    versions_created INTEGER  NOT NULL DEFAULT 0
);
CREATE INDEX scrape_runs_started ON scrape_runs (started_at);

-- +goose Down
DROP TABLE scrape_runs;
DROP TABLE review_likes;
DROP TABLE review_photos;
DROP TABLE review_companions;
DROP TABLE review_item_ratings;
DROP TABLE review_served_items;
DROP TABLE reviews;
DROP TABLE menu_items;
DROP TABLE menu_versions;
DROP TABLE dish_aliases;
DROP TABLE dishes;
DROP TABLE meals;
