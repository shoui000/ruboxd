-- Every moderation action is recorded (docs/SPEC.md section 2).
-- name: InsertAuditLog :exec
INSERT INTO audit_log (actor_id, action, target_type, target_id, data, created_at)
VALUES (?, ?, ?, ?, ?, ?);
