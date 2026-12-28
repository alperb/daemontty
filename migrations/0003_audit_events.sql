CREATE TABLE audit_events (
	id          INTEGER PRIMARY KEY,
	created_at  INTEGER NOT NULL,
	actor_kind  TEXT    NOT NULL,
	actor_id    INTEGER,
	actor_label TEXT    NOT NULL DEFAULT '',
	client_ip   TEXT    NOT NULL DEFAULT '',
	action      TEXT    NOT NULL,
	app_id      INTEGER,
	app_name    TEXT    NOT NULL DEFAULT '',
	target      TEXT    NOT NULL DEFAULT '',
	outcome     TEXT    NOT NULL,
	detail      TEXT    NOT NULL DEFAULT ''
);

CREATE INDEX audit_events_recent ON audit_events(id DESC);

CREATE INDEX audit_events_app ON audit_events(app_name, id DESC);
