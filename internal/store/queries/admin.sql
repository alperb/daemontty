-- name: UpsertAdminPassword :exec
INSERT INTO admin (id, password_hash, updated_at)
VALUES (1, sqlc.arg(password_hash), sqlc.arg(updated_at))
ON CONFLICT (id) DO UPDATE SET password_hash = excluded.password_hash, updated_at = excluded.updated_at;

-- name: AdminPasswordHash :one
SELECT password_hash FROM admin WHERE id = 1;
