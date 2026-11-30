-- Accounts: users, invites, password resets, sessions and moderation log (docs/SPEC.md §2, §8).
-- Timestamps are stored in UTC.

-- +goose Up
CREATE TABLE users (
    id            INTEGER PRIMARY KEY,
    username      TEXT    NOT NULL UNIQUE COLLATE NOCASE
                          CHECK (length(username) BETWEEN 3 AND 30),
    password_hash TEXT    NOT NULL,
    role          TEXT    NOT NULL DEFAULT 'user' CHECK (role IN ('admin', 'user')),
    invited_by    INTEGER REFERENCES users (id),
    banned_at     DATETIME,
    created_at    DATETIME NOT NULL
);

-- Tokens are never stored: only their SHA-256, so a leaked database holds no usable link.
CREATE TABLE invites (
    id         INTEGER PRIMARY KEY,
    token_hash BLOB     NOT NULL UNIQUE CHECK (length(token_hash) = 32),
    created_by INTEGER  NOT NULL REFERENCES users (id),
    created_at DATETIME NOT NULL,
    expires_at DATETIME NOT NULL,
    used_by    INTEGER  UNIQUE REFERENCES users (id),
    used_at    DATETIME,
    revoked_at DATETIME,
    CHECK ((used_by IS NULL) = (used_at IS NULL))
);
CREATE INDEX invites_created_by ON invites (created_by);

CREATE TABLE password_resets (
    id         INTEGER PRIMARY KEY,
    token_hash BLOB     NOT NULL UNIQUE CHECK (length(token_hash) = 32),
    user_id    INTEGER  NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    created_by INTEGER  NOT NULL REFERENCES users (id),
    created_at DATETIME NOT NULL,
    expires_at DATETIME NOT NULL,
    used_at    DATETIME
);

-- Layout required by github.com/alexedwards/scs/sqlite3store.
CREATE TABLE sessions (
    token  TEXT PRIMARY KEY,
    data   BLOB NOT NULL,
    expiry REAL NOT NULL
);
CREATE INDEX sessions_expiry ON sessions (expiry);

CREATE TABLE audit_log (
    id          INTEGER PRIMARY KEY,
    actor_id    INTEGER  NOT NULL REFERENCES users (id),
    action      TEXT     NOT NULL,
    target_type TEXT     NOT NULL,
    target_id   INTEGER,
    data        TEXT     NOT NULL DEFAULT '{}' CHECK (json_valid(data)),
    created_at  DATETIME NOT NULL
);
CREATE INDEX audit_log_created ON audit_log (created_at);

-- +goose Down
DROP TABLE audit_log;
DROP TABLE sessions;
DROP TABLE password_resets;
DROP TABLE invites;
DROP TABLE users;
