-- name: CreateSession :exec
INSERT INTO sessions (token_hash, created_at, expires_at)
VALUES (sqlc.arg(token_hash), sqlc.arg(created_at), sqlc.arg(expires_at));

-- name: SessionExpiry :one
SELECT expires_at FROM sessions WHERE token_hash = sqlc.arg(token_hash);

-- name: DeleteSession :exec
DELETE FROM sessions WHERE token_hash = sqlc.arg(token_hash);

-- name: DeleteAllSessions :exec
DELETE FROM sessions;

-- name: PruneSessions :exec
DELETE FROM sessions WHERE expires_at <= sqlc.arg(now);
