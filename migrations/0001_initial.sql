CREATE TABLE admin (
	id            INTEGER PRIMARY KEY CHECK (id = 1),
	password_hash TEXT    NOT NULL,
	updated_at    INTEGER NOT NULL
);

CREATE TABLE sessions (
	token_hash TEXT    PRIMARY KEY,
	created_at INTEGER NOT NULL,
	expires_at INTEGER NOT NULL
);

CREATE TABLE apps (
	id                INTEGER PRIMARY KEY,
	name              TEXT    NOT NULL UNIQUE,
	domain            TEXT    NOT NULL UNIQUE,
	port              INTEGER NOT NULL,
	health_path       TEXT    NOT NULL DEFAULT '',
	registry_user     TEXT    NOT NULL DEFAULT '',
	registry_pass     BLOB,
	current_deploy_id INTEGER REFERENCES deploys(id) ON DELETE SET NULL,
	created_at        INTEGER NOT NULL,
	updated_at        INTEGER NOT NULL
);

CREATE TABLE env_vars (
	app_id INTEGER NOT NULL REFERENCES apps(id) ON DELETE CASCADE,
	key    TEXT    NOT NULL,
	value  BLOB    NOT NULL,
	PRIMARY KEY (app_id, key)
);

CREATE TABLE tokens (
	id           INTEGER PRIMARY KEY,
	app_id       INTEGER NOT NULL REFERENCES apps(id) ON DELETE CASCADE,
	name         TEXT    NOT NULL,
	token_hash   TEXT    NOT NULL UNIQUE,
	created_at   INTEGER NOT NULL,
	last_used_at INTEGER,
	revoked_at   INTEGER
);

CREATE TABLE deploys (
	id           INTEGER PRIMARY KEY,
	app_id       INTEGER NOT NULL REFERENCES apps(id) ON DELETE CASCADE,
	image        TEXT    NOT NULL,
	env_override BLOB,
	status       TEXT    NOT NULL,
	trigger      TEXT    NOT NULL,
	token_id     INTEGER REFERENCES tokens(id) ON DELETE SET NULL,
	container_id TEXT    NOT NULL DEFAULT '',
	error        TEXT    NOT NULL DEFAULT '',
	log          TEXT    NOT NULL DEFAULT '',
	created_at   INTEGER NOT NULL,
	finished_at  INTEGER
);

CREATE INDEX deploys_app ON deploys(app_id, id DESC);
