-- +goose Up
-- owner: operator
-- CPO-16 V5: tuning.shop.refresh writes one shop type's forced refresh instant
-- to the shop overlay's append-only operator_tuning_history, so its command
-- name joins the shared applied_command constraint. No table or row changes.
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
  'factory'));
