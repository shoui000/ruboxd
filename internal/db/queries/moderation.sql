-- Moderation by admins (docs/SPEC.md section 2). Every action also writes
-- the audit_log (audit.sql).

-- name: BanUser :execrows
UPDATE users SET banned_at = ? WHERE id = ? AND banned_at IS NULL;

-- Invites of a banned user that could still be used. Expired ones stay
-- expired: revoking them would change what the list shows for nothing.
-- name: RevokeUsableInvitesOf :execrows
UPDATE invites SET revoked_at = sqlc.arg(now)
WHERE created_by = sqlc.arg(user_id)
  AND used_by IS NULL AND revoked_at IS NULL AND expires_at > sqlc.arg(now);

-- Every user with the numbers of the admin's user list, oldest first so
-- that an inviter always comes before the people they invited.
-- name: ListUsersForAdmin :many
SELECT
    u.id,
    u.username,
    u.role,
    u.invited_by,
    u.banned_at,
    u.created_at,
    (SELECT COUNT(*) FROM reviews r WHERE r.user_id = u.id) AS review_count,
    (SELECT COUNT(*) FROM invites i WHERE i.created_by = u.id) AS invite_count
FROM users u
ORDER BY u.created_at, u.id;
