-- +goose Up
-- owner: operator
-- I11A T0123 D5/CPO-15: the operator campaign drop multiplier overlay joins
-- the append-only operator_tuning_history as its own overlay. Revision 1 is the
-- factory document: no rows, so Normal and Elite drops follow the source D81
-- law unchanged. A row multiplies drop counts after the roll, by item kind and
-- scope; reset writes the same empty document as a new revision.
CREATE TABLE campaign_drop_tuning (
 singleton boolean PRIMARY KEY DEFAULT true CHECK (singleton),
 payload jsonb NOT NULL CHECK (jsonb_typeof(payload) = 'object'),
 payload_version smallint NOT NULL DEFAULT 0 CHECK (payload_version >= 0),
 revision bigint NOT NULL DEFAULT 0,
 updated_at timestamptz NOT NULL
);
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
  'tuning.skinshop.set', 'tuning.skinshop.restore', 'tuning.skinshop.reset',
  'tuning.campaigndrop.set', 'tuning.campaigndrop.restore', 'tuning.campaigndrop.reset',
  'factory'));

INSERT INTO operator_tuning_history(overlay, revision, payload, payload_version, command_key, applied_command, restored_from, applied_at)
VALUES ('campaigndrop', 1,
        '{"version": 1, "rows": []}'::jsonb,
        1, 'factory', 'factory', NULL, '2000-01-01T00:00:00Z');