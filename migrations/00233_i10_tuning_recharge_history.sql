-- +goose Up
-- owner: commerce-privilege
-- I10 tuning.recharge: append-only revision history of the recharge overlay.
-- commerce_recharge_tuning (00109) stays the active overlay the gameplay read
-- decodes; every writer appends here and upserts that singleton in one
-- transaction. The factory document is an explicit revision 1, never an absent
-- overlay, so reset writes it as a new revision (mirrors 00207 combat route).
CREATE TABLE operator_tuning_history (
 overlay text NOT NULL,
 revision bigint NOT NULL CHECK (revision >= 1),
 payload jsonb NOT NULL CHECK (jsonb_typeof(payload) = 'object'),
 payload_version smallint NOT NULL CHECK (payload_version >= 0),
 payload_sha256 text GENERATED ALWAYS AS (encode(sha256((payload::text)::bytea), 'hex')) STORED,
 command_key text NOT NULL CHECK (char_length(command_key) BETWEEN 1 AND 128),
 applied_command text NOT NULL CHECK (applied_command IN ('tuning.recharge.set', 'tuning.recharge.restore', 'tuning.recharge.reset', 'factory')),
 restored_from bigint,
 applied_at timestamptz NOT NULL,
 PRIMARY KEY (overlay, revision),
 FOREIGN KEY (overlay, restored_from) REFERENCES operator_tuning_history (overlay, revision)
);
-- +goose StatementBegin
CREATE FUNCTION operator_tuning_history_append_only() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 RAISE EXCEPTION 'operator: % rows are immutable', TG_TABLE_NAME;
END $$;
-- +goose StatementEnd
CREATE TRIGGER operator_tuning_history_append_only BEFORE UPDATE OR DELETE ON operator_tuning_history FOR EACH ROW EXECUTE FUNCTION operator_tuning_history_append_only();

INSERT INTO operator_tuning_history(overlay, revision, payload, payload_version, command_key, applied_command, restored_from, applied_at)
VALUES ('recharge', 1, '{"version": 1, "mode": "GRANT", "products": {}}'::jsonb, 1, 'factory', 'factory', NULL, '2000-01-01T00:00:00Z');
