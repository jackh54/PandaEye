-- PandaEye schema v3 (sqlite): staff review queue skips.

-- A player staff skipped in the review queue until `until` (unix microseconds); one row per player.
CREATE TABLE review_skips (
	tenant_id   TEXT NOT NULL REFERENCES tenants (id),
	player_uuid TEXT NOT NULL,
	skipped_by  TEXT NOT NULL,
	note        TEXT NOT NULL DEFAULT '',
	until       INTEGER NOT NULL,
	created_at  INTEGER NOT NULL,
	PRIMARY KEY (tenant_id, player_uuid)
);
