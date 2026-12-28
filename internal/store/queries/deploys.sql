-- name: CreateDeploy :one
INSERT INTO deploys (app_id, image, image_id, rollback_of, env_override, env_snapshot, status, "trigger", token_id, created_at)
VALUES (
    sqlc.arg(app_id), sqlc.arg(image), sqlc.arg(image_id), sqlc.arg(rollback_of), sqlc.arg(env_override),
    sqlc.arg(env_snapshot), sqlc.arg(status), sqlc.arg(trigger), sqlc.arg(token_id), sqlc.arg(created_at)
)
RETURNING id;

-- name: SetDeployImageID :exec
UPDATE deploys SET image_id = sqlc.arg(image_id) WHERE id = sqlc.arg(id);

-- name: SetDeployEnvSnapshot :exec
UPDATE deploys SET env_snapshot = sqlc.arg(env_snapshot) WHERE id = sqlc.arg(id);

-- name: PreviousLiveDeploy :one
SELECT * FROM deploys
WHERE app_id = sqlc.arg(app_id) AND id < sqlc.arg(before_id) AND status = sqlc.arg(succeeded_status)
ORDER BY id DESC
LIMIT 1;

-- name: SetDeployContainer :exec
UPDATE deploys SET container_id = sqlc.arg(container_id) WHERE id = sqlc.arg(id);

-- name: FinishDeploy :exec
UPDATE deploys
SET status = sqlc.arg(status), error = sqlc.arg(error), log = sqlc.arg(log), finished_at = sqlc.arg(finished_at)
WHERE id = sqlc.arg(id);

-- name: DeployByID :one
SELECT * FROM deploys WHERE id = sqlc.arg(id) AND app_id = sqlc.arg(app_id);

-- name: ListDeploys :many
SELECT * FROM deploys WHERE app_id = sqlc.arg(app_id) ORDER BY id DESC LIMIT sqlc.arg(max_rows);

-- name: FailRunningDeploys :exec
UPDATE deploys
SET status = sqlc.arg(failed_status), error = sqlc.arg(error), finished_at = sqlc.arg(finished_at)
WHERE status = sqlc.arg(running_status);
