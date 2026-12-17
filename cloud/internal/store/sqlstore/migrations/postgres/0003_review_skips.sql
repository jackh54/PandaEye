-- PandaEye schema v3 (postgres): staff review queue skips.

-- A player staff skipped in the review queue until `until` (unix microseconds); one row per player.
CREATE TABLE review_skips (
	tenant_id   TEXT NOT NULL REFERENCES tenants (id),
	player_uuid TEXT NOT NULL,
	skipped_by  TEXT NOT NULL,
	note        TEXT NOT NULL DEFAULT '',
	until       BIGINT NOT NULL,
	created_at  BIGINT NOT NULL,
	PRIMARY KEY (tenant_id, player_uuid)
);
