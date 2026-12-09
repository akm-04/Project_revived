-- +goose Up
-- owner: typed-economy
-- I11A_EVENTS_SHARED_SEAMS_V1 S2 (T0056): append-only spend ledger, one row per
-- balance or stack decrease. Event code reads it only through
-- i5store.SpendWindowTx; nothing queries it directly. Kept forever (R8
-- data.kind ledger, backup true), no purge. The balance or stack row lock the
-- writer already holds serialises the append, and a rolled-back retry rolls the
-- row back, so one decrease is counted once.
CREATE TABLE player_spend_events (
 player_id bigint NOT NULL REFERENCES players(player_id) ON DELETE CASCADE,
 resource text NOT NULL,
 at timestamptz NOT NULL,
 amount bigint NOT NULL CHECK (amount > 0),
 state_version bigint NOT NULL CHECK (state_version > 0),
 PRIMARY KEY (player_id, resource, state_version)
);
CREATE INDEX player_spend_events_window ON player_spend_events (player_id, resource, at);
