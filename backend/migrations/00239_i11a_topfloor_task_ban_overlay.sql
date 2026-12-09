-- +goose Up
-- owner: operator
-- I11A CPO-14: the Top Floor task-ban overlay joins the append-only
-- operator_tuning_history. Revision 1 is seeded from the rows already in
-- top_floor_task_bans, so a harness with hand-set bans keeps them and restore
-- can return to them. Reset writes the empty factory document, which clears the
-- operator rows and leaves the source rotation bans in force (D512: the rows
-- add to the source bans; absent rows add nothing).
ALTER TABLE operator_tuning_history DROP CONSTRAINT operator_tuning_history_applied_command_check;
ALTER TABLE operator_tuning_history ADD CONSTRAINT operator_tuning_history_applied_command_check
 CHECK (applied_command IN ('tuning.recharge.set', 'tuning.recharge.restore', 'tuning.recharge.reset',
  'tuning.shop.set', 'tuning.shop.restore', 'tuning.shop.reset', 'tuning.shop.refresh',
  'tuning.summon.set', 'tuning.summon.restore', 'tuning.summon.reset',
  'tuning.memoir.set', 'tuning.memoir.restore', 'tuning.memoir.reset',
  'tuning.itemsenergy.set', 'tuning.itemsenergy.restore', 'tuning.itemsenergy.reset',
  'tuning.mail.set', 'tuning.mail.restore', 'tuning.mail.reset',
  'tuning.socialexchange.set', 'tuning.socialexchange.restore', 'tuning.socialexchange.reset',
  'tuning.socialinvite.set', 'tuning.socialinvite.restore', 'tuning.socialinvite.reset',
  'tuning.topfloor.set', 'tuning.topfloor.restore', 'tuning.topfloor.reset',
  'factory'));

INSERT INTO operator_tuning_history(overlay, revision, payload, payload_version, command_key, applied_command, restored_from, applied_at)
SELECT 'topfloor', 1,
       jsonb_build_object('version', 1, 'bans', COALESCE(jsonb_agg(jsonb_build_object(
         'mode_id', mode_id,
         'rotation_number', rotation_number,
         'banned_table_ids', banned_table_ids) ORDER BY mode_id, rotation_number), '[]'::jsonb)),
       1, 'factory', 'factory', NULL, '2000-01-01T00:00:00Z'
FROM (
  SELECT mode_id, rotation_number, jsonb_agg(banned_table_id ORDER BY banned_table_id) AS banned_table_ids
  FROM top_floor_task_bans
  GROUP BY mode_id, rotation_number
) grouped;
