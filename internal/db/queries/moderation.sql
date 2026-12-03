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

-- A review as the admin sees it before deleting its comment or all of it.
-- name: GetReviewForModeration :one
SELECT r.id, r.user_id, u.username, r.meal_id, m.date, m.kind, r.rating_x2, r.comment, r.status
FROM reviews r
JOIN users u ON u.id = r.user_id
JOIN meals m ON m.id = r.meal_id
WHERE r.id = ?;

-- moderated_by and moderated_at stay: they tell who set the status. Who
-- deleted the comment is in the audit_log.
-- name: ClearReviewComment :execrows
UPDATE reviews SET comment = '' WHERE id = ? AND comment <> '';

-- Ratings, companions, photos and likes go with it (ON DELETE CASCADE).
-- name: DeleteReview :execrows
DELETE FROM reviews WHERE id = ?;

-- Pending reviews (a report of a different menu), oldest meal first, for
-- the admin's Pendentes tab.
-- name: ListPendingReviews :many
SELECT r.id, r.user_id, u.username, r.meal_id, m.date, m.kind, r.rating_x2, r.comment,
       r.menu_version_id, v.version_no
FROM reviews r
JOIN users u ON u.id = r.user_id
JOIN meals m ON m.id = r.meal_id
JOIN menu_versions v ON v.id = r.menu_version_id
WHERE r.status = 'pending'
ORDER BY m.date, m.id, r.updated_at, r.id;

-- Reported dishes of the meal's reviews that still stand (not invalid), to
-- tell who else reported the same.
-- name: ListMealReports :many
SELECT r.id AS review_id, u.username, s.component, s.raw_text
FROM review_served_items s
JOIN reviews r ON r.id = s.review_id
JOIN users u ON u.id = r.user_id
WHERE r.meal_id = ? AND r.served_different = 1 AND r.status <> 'invalid'
ORDER BY u.username;

-- name: SetReviewModerated :exec
UPDATE reviews SET status = sqlc.arg(status), moderated_by = sqlc.arg(moderated_by), moderated_at = sqlc.arg(moderated_at)
WHERE id = sqlc.arg(id);

-- name: SetReviewVersion :exec
UPDATE reviews SET menu_version_id = sqlc.arg(menu_version_id) WHERE id = sqlc.arg(id);

-- name: GetReviewVersion :one
SELECT menu_version_id FROM reviews WHERE id = ?;
