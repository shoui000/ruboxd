-- Invites (docs/SPEC.md section 2, ADR 0001). Only the SHA-256 of the token
-- is stored. Timestamps are UTC; expiry and state are checked in Go with the
-- injected Clock.

-- name: CreateInvite :one
INSERT INTO invites (token_hash, created_by, created_at, expires_at, request_key)
VALUES (?, ?, ?, ?, ?)
RETURNING id;

-- Revoked invites still count: revoking does not give the quota back.
-- name: CountInvitesCreatedBy :one
SELECT COUNT(*) FROM invites WHERE created_by = ?;

-- name: GetInviteByHash :one
SELECT i.id, i.created_by, u.username AS inviter, i.created_at, i.expires_at,
       i.used_by, i.used_at, i.revoked_at
FROM invites i
JOIN users u ON u.id = i.created_by
WHERE i.token_hash = ?;

-- name: ListInvitesCreatedBy :many
SELECT i.id, i.created_at, i.expires_at, i.used_by, u.username AS used_by_username,
       i.used_at, i.revoked_at
FROM invites i
LEFT JOIN users u ON u.id = i.used_by
WHERE i.created_by = ?
ORDER BY i.created_at DESC, i.id DESC;

-- name: GetInvite :one
SELECT id, created_by, expires_at, used_by, revoked_at FROM invites WHERE id = ?;

-- Marks an invite used only if nobody used or revoked it in the meantime.
-- name: UseInvite :execrows
UPDATE invites SET used_by = ?, used_at = ?
WHERE id = ? AND used_by IS NULL AND revoked_at IS NULL;

-- name: RevokeInvite :execrows
UPDATE invites SET revoked_at = ?
WHERE id = ? AND used_by IS NULL AND revoked_at IS NULL;
