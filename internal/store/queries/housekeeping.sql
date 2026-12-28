-- name: ListLiveImages :many
SELECT app_id, image_id FROM deploys
WHERE status = sqlc.arg(succeeded_status) AND image_id <> ''
ORDER BY id DESC;

-- name: ListImagesInFlight :many
SELECT DISTINCT image_id FROM deploys
WHERE status = sqlc.arg(running_status) AND image_id <> '';

-- name: ListRecordedImages :many
SELECT DISTINCT image_id FROM deploys WHERE image_id <> '';

-- name: ListCurrentContainers :many
SELECT deploys.container_id FROM apps
JOIN deploys ON deploys.id = apps.current_deploy_id
WHERE deploys.container_id <> '';
