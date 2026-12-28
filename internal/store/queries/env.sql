-- name: DeleteEnv :exec
DELETE FROM env_vars WHERE app_id = sqlc.arg(app_id);

-- name: InsertEnv :exec
INSERT INTO env_vars (app_id, key, value) VALUES (sqlc.arg(app_id), sqlc.arg(key), sqlc.arg(value));

-- name: ListEnv :many
SELECT key, value FROM env_vars WHERE app_id = sqlc.arg(app_id) ORDER BY key;
