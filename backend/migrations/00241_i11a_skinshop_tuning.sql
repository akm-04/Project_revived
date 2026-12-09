-- +goose Up
-- owner: operator
-- I11A T0008: the operator-controlled skin shop joins the append-only
-- operator_tuning_history as its own overlay. Revision 1 is the factory
-- document: stock_only exposes exactly the 32 rows shipped in the stock
-- avartar_mall.lua, with no discount, price or currency override, so a fresh
-- install serves the stock table unchanged. Reset writes the same document as
-- a new revision.
CREATE TABLE skinshop_tuning (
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
  'factory'));

INSERT INTO operator_tuning_history(overlay, revision, payload, payload_version, command_key, applied_command, restored_from, applied_at)
VALUES ('skinshop', 1,
        '{"revision": 1, "mode": "stock_only", "pinned": [], "disabled": [], "global_discount": 0, "discount": {}, "price": {}, "currency": {}, "rotation": {"period_hours": 24, "seed": 0, "count": 0}}'::jsonb,
        1, 'factory', 'factory', NULL, '2000-01-01T00:00:00Z');
