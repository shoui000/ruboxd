-- Password resets (docs/SPEC.md section 2, ADR 0001). An admin creates a
-- single-use link that expires in 24h; only the SHA-256 of the token is
-- stored. Expiry is checked in Go with the injected Clock.

-- name: CreatePasswordReset :one
INSERT INTO password_resets (token_hash, user_id, created_by, created_at, expires_at)
VALUES (?, ?, ?, ?, ?)
RETURNING id;

-- name: GetPasswordResetByHash :one
SELECT r.id, r.user_id, u.username, r.expires_at, r.used_at
FROM password_resets r
JOIN users u ON u.id = r.user_id
WHERE r.token_hash = ?;

-- Uses a link only if nobody used it in the meantime.
-- name: UsePasswordReset :execrows
UPDATE password_resets SET used_at = ? WHERE id = ? AND used_at IS NULL;

-- A new password closes every other open link of the same user.
-- name: CloseOpenPasswordResets :exec
UPDATE password_resets SET used_at = sqlc.arg(now)
WHERE user_id = sqlc.arg(user_id) AND used_at IS NULL;
