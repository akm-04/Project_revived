-- +goose Up
-- owner: worldboss
-- I11A-3 M10 (CONTROL_PLANE_OBLIGATIONS_V1 CPO-28): the operator may pin a
-- fixed boss order instead of the shipped 10011..10015 catalog chain. The
-- worldboss owner reads this config from the occurrence row it already locks
-- (internal/domain/worldboss/state.go Defeat).
ALTER TABLE worldboss_occurrences
  ADD COLUMN cycle_mode text NOT NULL DEFAULT '' CHECK (cycle_mode IN ('', 'fixed_cycle')),
  ADD COLUMN cycle_boss_ids bigint[] NOT NULL DEFAULT '{}'::bigint[];
