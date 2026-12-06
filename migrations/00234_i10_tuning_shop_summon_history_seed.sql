-- +goose Up
-- owner: commerce-privilege
-- I10 C3A tuning.shop/tuning.summon: the shop and summon overlays join the
-- append-only operator_tuning_history 00230 introduced. Revision 1 of each
-- overlay is the factory document that leaves the source policy in force, so
-- reset writes it as a new revision (the recharge rule).
ALTER TABLE operator_tuning_history DROP CONSTRAINT operator_tuning_history_applied_command_check;
ALTER TABLE operator_tuning_history ADD CONSTRAINT operator_tuning_history_applied_command_check
 CHECK (applied_command IN ('tuning.recharge.set', 'tuning.recharge.restore', 'tuning.recharge.reset',
  'tuning.shop.set', 'tuning.shop.restore', 'tuning.shop.reset',
  'tuning.summon.set', 'tuning.summon.restore', 'tuning.summon.reset', 'factory'));

INSERT INTO operator_tuning_history(overlay, revision, payload, payload_version, command_key, applied_command, restored_from, applied_at)
VALUES ('shop', 1, '{"revision": 1, "rows": []}'::jsonb, 1, 'factory', 'factory', NULL, '2000-01-01T00:00:00Z'),
       ('summon', 1, '{"version": 1}'::jsonb, 1, 'factory', 'factory', NULL, '2000-01-01T00:00:00Z');
