-- +goose Up
-- owner: typed-economy
-- I11A_EVENTS_GAIN_LEDGER_V1 GL1: append-only gain ledger, one row per
-- scalar balance increase, item stack increase, or explicit temporal grant
-- (never passive regen). Event code reads it only through events.GainReads
-- (i5store.GainWindowTx / GainResourcesWindowTx).
CREATE TABLE player_gain_events (
 player_id bigint NOT NULL REFERENCES players(player_id) ON DELETE CASCADE,
 resource text NOT NULL,
 at timestamptz NOT NULL,
 amount bigint NOT NULL CHECK (amount > 0),
 state_version bigint NOT NULL CHECK (state_version > 0),
 PRIMARY KEY (player_id, resource, state_version)
);
CREATE INDEX player_gain_events_window ON player_gain_events (player_id, resource, at);
