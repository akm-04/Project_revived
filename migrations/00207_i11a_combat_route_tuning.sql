-- +goose Up
-- owner: combat
-- CLIENT_BATTLE_ROUTE_V3 ruling 4: combat_route_tuning is an append-only
-- revision history owned by combat; the newest revision is in force. The
-- factory default is an explicit stored document at revision 1, never an
-- absent overlay, so Reset writes that document as a new revision.
CREATE TABLE combat_route_tuning (
 revision bigint PRIMARY KEY CHECK (revision >= 1),
 payload jsonb NOT NULL CHECK (jsonb_typeof(payload) = 'object'),
 payload_version smallint NOT NULL CHECK (payload_version >= 0),
 payload_sha256 text GENERATED ALWAYS AS (encode(sha256((payload::text)::bytea), 'hex')) STORED,
 command_key text NOT NULL CHECK (char_length(command_key) BETWEEN 1 AND 128),
 applied_command text NOT NULL CHECK (applied_command IN ('tuning.combat_route.set', 'tuning.combat_route.restore', 'tuning.combat_route.reset', 'factory')),
 restored_from bigint REFERENCES combat_route_tuning(revision),
 applied_at timestamptz NOT NULL
);
-- +goose StatementBegin
CREATE FUNCTION combat_route_tuning_append_only() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 RAISE EXCEPTION 'combat: % rows are immutable', TG_TABLE_NAME;
END $$;
-- +goose StatementEnd
CREATE TRIGGER combat_route_tuning_append_only BEFORE UPDATE OR DELETE ON combat_route_tuning FOR EACH ROW EXECUTE FUNCTION combat_route_tuning_append_only();

INSERT INTO combat_route_tuning(revision, payload, payload_version, command_key, applied_command, restored_from, applied_at)
VALUES (1,
 '{"version": 1, "default": "SERVER", "modes": {}, "job_deadline_seconds": 30, "auto": {"saturated_window_seconds": 60, "saturated_threshold": 1, "p95_resolve_ms": 6000, "min_samples": 20}, "verify": "off", "verify_permille": 0}'::jsonb,
 1, 'factory', 'factory', NULL, '2000-01-01T00:00:00Z');
