-- Usernames are stored normalized (lowercase, see docs/SPEC.md section 2); the column is also
-- COLLATE NOCASE, so lookups and the UNIQUE constraint ignore case.
-- name: CreateUser :one
INSERT INTO users (username, password_hash, role, invited_by, created_at)
VALUES (?, ?, ?, ?, ?)
RETURNING id;

-- name: GetUserByUsername :one
SELECT id, username, password_hash, role, invited_by, banned_at, created_at
FROM users
WHERE username = ?;

-- Role and ban as stored now, read inside a write transaction so a caller's
-- copy of the user cannot be stale.
-- name: GetUserAccess :one
SELECT role, banned_at
FROM users
WHERE id = ?;
