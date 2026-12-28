-- name: CreateApp :one
INSERT INTO apps (name, domain, port, health_path, created_at, updated_at)
VALUES (sqlc.arg(name), sqlc.arg(domain), sqlc.arg(port), sqlc.arg(health_path), sqlc.arg(now), sqlc.arg(now))
RETURNING id;

-- name: AppByID :one
SELECT * FROM apps WHERE id = sqlc.arg(id);

-- name: AppByName :one
SELECT * FROM apps WHERE name = sqlc.arg(name);

-- name: ListApps :many
SELECT * FROM apps ORDER BY name;

-- name: UpdateAppSettings :exec
UPDATE apps
SET domain = sqlc.arg(domain), port = sqlc.arg(port), health_path = sqlc.arg(health_path), updated_at = sqlc.arg(updated_at)
WHERE id = sqlc.arg(id);

-- name: ClearCurrentDeploy :exec
UPDATE apps SET current_deploy_id = NULL WHERE id = sqlc.arg(id);

-- name: DeleteApp :exec
DELETE FROM apps WHERE id = sqlc.arg(id);

-- name: SetCurrentDeploy :exec
UPDATE apps SET current_deploy_id = sqlc.arg(deploy_id), updated_at = sqlc.arg(updated_at) WHERE id = sqlc.arg(id);

-- name: SetRegistryAuth :exec
UPDATE apps
SET registry_user = sqlc.arg(registry_user), registry_pass = sqlc.arg(registry_pass), updated_at = sqlc.arg(updated_at)
WHERE id = sqlc.arg(id);

-- name: RegistryAuth :one
SELECT registry_user, registry_pass FROM apps WHERE id = sqlc.arg(id);

-- name: TouchApp :exec
UPDATE apps SET updated_at = sqlc.arg(updated_at) WHERE id = sqlc.arg(id);
