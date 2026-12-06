-- +goose Up
-- owner: operator
-- I11A CPO-14: the memoir, items-energy, mail, social-exchange and social-invite
-- overlays join the append-only operator_tuning_history 00233 introduced.
-- Revision 1 of each overlay is the factory document that leaves the source
-- policy in force, so reset writes it as a new revision. Active tables are not
-- touched: a non-factory row already in force stays in force.
ALTER TABLE operator_tuning_history DROP CONSTRAINT operator_tuning_history_applied_command_check;
ALTER TABLE operator_tuning_history ADD CONSTRAINT operator_tuning_history_applied_command_check
 CHECK (applied_command IN ('tuning.recharge.set', 'tuning.recharge.restore', 'tuning.recharge.reset',
  'tuning.shop.set', 'tuning.shop.restore', 'tuning.shop.reset',
  'tuning.summon.set', 'tuning.summon.restore', 'tuning.summon.reset',
  'tuning.memoir.set', 'tuning.memoir.restore', 'tuning.memoir.reset',
  'tuning.itemsenergy.set', 'tuning.itemsenergy.restore', 'tuning.itemsenergy.reset',
  'tuning.mail.set', 'tuning.mail.restore', 'tuning.mail.reset',
  'tuning.socialexchange.set', 'tuning.socialexchange.restore', 'tuning.socialexchange.reset',
  'tuning.socialinvite.set', 'tuning.socialinvite.restore', 'tuning.socialinvite.reset',
  'factory'));

INSERT INTO operator_tuning_history(overlay, revision, payload, payload_version, command_key, applied_command, restored_from, applied_at)
VALUES ('memoir', 1, '{"version": 1, "box_rates": {}}'::jsonb, 1, 'factory', 'factory', NULL, '2000-01-01T00:00:00Z'),
       ('itemsenergy', 1, '{"version": 1}'::jsonb, 1, 'factory', 'factory', NULL, '2000-01-01T00:00:00Z'),
       ('mail', 1, '{"version": 1, "overflow_after_login_seconds": 3600, "ordinary_seconds": 604800}'::jsonb, 1, 'factory', 'factory', NULL, '2000-01-01T00:00:00Z'),
       ('socialexchange', 1, '{"version": 1, "revision": "factory", "products": []}'::jsonb, 1, 'factory', 'factory', NULL, '2000-01-01T00:00:00Z'),
       ('socialinvite', 1, '{"version": 1, "revision": "factory", "invitation_off": false}'::jsonb, 1, 'factory', 'factory', NULL, '2000-01-01T00:00:00Z');
