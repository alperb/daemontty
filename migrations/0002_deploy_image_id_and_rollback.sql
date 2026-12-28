ALTER TABLE deploys ADD COLUMN image_id TEXT NOT NULL DEFAULT '';

ALTER TABLE deploys ADD COLUMN rollback_of INTEGER REFERENCES deploys(id) ON DELETE SET NULL;

ALTER TABLE deploys ADD COLUMN env_snapshot BLOB;

CREATE INDEX deploys_app_status ON deploys(app_id, status, id DESC);
