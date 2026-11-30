-- +goose Up
-- owner: events
-- I11A_SKIN_EVENT_BUILDER_V1 rule 3: one immutable run document per staged
-- run; an edit creates a new run id. The occurrence pin (rule 6c) stores the
-- run id and its sha256 so the MID 229 details and the MID 3106 purchase use
-- exactly the catalogue the run was scheduled with.
CREATE TABLE event_skin_runs (
 run_id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
 template text NOT NULL CHECK (template ~ '^[a-z][a-z0-9_]*$'),
 activity_id bigint NOT NULL CHECK (activity_id > 0 AND activity_id <= 2147483647),
 name text NOT NULL CHECK (char_length(name) BETWEEN 1 AND 32),
 definition jsonb NOT NULL CHECK (jsonb_typeof(definition) = 'object'),
 sha256 text NOT NULL CHECK (sha256 ~ '^[0-9a-f]{64}$'),
 created_at timestamptz NOT NULL,
 staged_by text NOT NULL CHECK (char_length(staged_by) BETWEEN 1 AND 64)
);
-- +goose StatementBegin
CREATE FUNCTION event_skin_runs_append_only() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 RAISE EXCEPTION 'events: % rows are immutable', TG_TABLE_NAME;
END $$;
-- +goose StatementEnd
CREATE TRIGGER event_skin_runs_append_only BEFORE UPDATE OR DELETE ON event_skin_runs FOR EACH ROW EXECUTE FUNCTION event_skin_runs_append_only();

ALTER TABLE event_occurrences
 ADD COLUMN run_id bigint,
 ADD COLUMN run_sha256 text,
 ADD CONSTRAINT event_occurrences_run_pin CHECK ((run_id IS NULL) = (run_sha256 IS NULL)),
 ADD CONSTRAINT event_occurrences_run_sha CHECK (run_sha256 IS NULL OR run_sha256 ~ '^[0-9a-f]{64}$'),
 ADD CONSTRAINT event_occurrences_run_id_fkey FOREIGN KEY (run_id) REFERENCES event_skin_runs (run_id);
-- The guard that refuses publishing a different run locks the active pins.
CREATE INDEX event_occurrences_pinned_run ON event_occurrences (run_id) WHERE run_id IS NOT NULL;
