-- Invites (docs/SPEC.md section 2, ADR 0001). Only the SHA-256 of the token
-- is stored. Timestamps are UTC; expiry and state are checked in Go with the
-- injected Clock.

-- name: CreateInvite :one
INSERT INTO invites (token_hash, created_by, created_at, expires_at)
VALUES (?, ?, ?, ?)
RETURNING id;

-- Revoked invites still count: revoking does not give the quota back.
-- name: CountInvitesCreatedBy :one
SELECT COUNT(*) FROM invites WHERE created_by = ?;
