-- +goose Up
-- owner: worldboss
-- I11A-3 F4 (CPO-28): every worldboss.set_cycle document is an append-only
-- revision, and worldboss_cycle_tuning holds the head every writer locks.
-- Revision 1 is the shipped order (default), so restoring it is the reset.
CREATE TABLE worldboss_cycle_tuning (
 singleton boolean PRIMARY KEY DEFAULT true CHECK(singleton),
 revision bigint NOT NULL CHECK(revision >= 1),
 updated_at timestamptz NOT NULL
);
CREATE TABLE worldboss_cycle_history (
 revision bigint PRIMARY KEY CHECK(revision >= 1),
 document jsonb NOT NULL CHECK(jsonb_typeof(document) = 'object'),
 document_version smallint NOT NULL CHECK(document_version >= 1),
 document_sha256 text GENERATED ALWAYS AS (encode(sha256((document::text)::bytea), 'hex')) STORED,
 command_key text NOT NULL CHECK(char_length(command_key) BETWEEN 1 AND 128),
 applied_command text NOT NULL CHECK(applied_command IN ('worldboss.set_cycle', 'worldboss.cycle.restore', 'factory')),
 restored_from bigint,
 applied_at timestamptz NOT NULL,
 FOREIGN KEY (restored_from) REFERENCES worldboss_cycle_history (revision)
);
-- +goose StatementBegin
CREATE FUNCTION worldboss_cycle_history_append_only() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 RAISE EXCEPTION 'operator: % rows are immutable', TG_TABLE_NAME;
END $$;
-- +goose StatementEnd
CREATE TRIGGER worldboss_cycle_history_append_only BEFORE UPDATE OR DELETE ON worldboss_cycle_history FOR EACH ROW EXECUTE FUNCTION worldboss_cycle_history_append_only();

INSERT INTO worldboss_cycle_tuning(singleton, revision, updated_at)
VALUES (true, 1, '2000-01-01T00:00:00Z');

INSERT INTO worldboss_cycle_history(revision, document, document_version, command_key, applied_command, applied_at)
VALUES (1, '{"all": true, "mode": "default"}'::jsonb, 1, 'factory', 'factory', '2000-01-01T00:00:00Z');