-- name: CreateToken :one
INSERT INTO tokens (app_id, name, token_hash, created_at)
VALUES (sqlc.arg(app_id), sqlc.arg(name), sqlc.arg(token_hash), sqlc.arg(created_at))
RETURNING id;

-- name: ListTokens :many
SELECT * FROM tokens WHERE app_id = sqlc.arg(app_id) ORDER BY id;

-- name: RevokeToken :execrows
UPDATE tokens SET revoked_at = sqlc.arg(revoked_at)
WHERE id = sqlc.arg(id) AND app_id = sqlc.arg(app_id) AND revoked_at IS NULL;

-- name: LiveTokenByHash :one
SELECT * FROM tokens WHERE token_hash = sqlc.arg(token_hash) AND revoked_at IS NULL;

-- name: TouchToken :exec
UPDATE tokens SET last_used_at = sqlc.arg(last_used_at) WHERE id = sqlc.arg(id);
