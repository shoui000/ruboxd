-- Session store for scs (docs/SPEC.md section 7). expiry is Unix time in
-- seconds (REAL); expired rows are never returned and are deleted by
-- DeleteExpiredSessions.

-- name: FindSession :one
SELECT data FROM sessions WHERE token = sqlc.arg(token) AND expiry > sqlc.arg(now);

-- name: CommitSession :exec
INSERT INTO sessions (token, data, expiry) VALUES (?, ?, ?)
ON CONFLICT (token) DO UPDATE SET data = excluded.data, expiry = excluded.expiry;

-- name: DeleteSession :exec
DELETE FROM sessions WHERE token = ?;

-- name: ListSessions :many
SELECT token, data FROM sessions WHERE expiry > ?;

-- name: DeleteExpiredSessions :execrows
DELETE FROM sessions WHERE expiry <= ?;
