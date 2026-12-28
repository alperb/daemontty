-- name: InsertAuditEvent :exec
INSERT INTO audit_events (created_at, actor_kind, actor_id, actor_label, client_ip, action, app_id, app_name, target, outcome, detail)
VALUES (
    sqlc.arg(created_at), sqlc.arg(actor_kind), sqlc.arg(actor_id), sqlc.arg(actor_label), sqlc.arg(client_ip),
    sqlc.arg(action), sqlc.arg(app_id), sqlc.arg(app_name), sqlc.arg(target), sqlc.arg(outcome), sqlc.arg(detail)
);

-- name: ListAuditEvents :many
SELECT * FROM audit_events
WHERE id < sqlc.arg(before_id)
  AND (CAST(sqlc.arg(actor_kind) AS TEXT) = '' OR actor_kind = sqlc.arg(actor_kind))
  AND (CAST(sqlc.arg(app_name) AS TEXT) = '' OR app_name = sqlc.arg(app_name))
  AND (CAST(sqlc.arg(action) AS TEXT) = '' OR action = sqlc.arg(action))
ORDER BY id DESC
LIMIT sqlc.arg(max_rows);
