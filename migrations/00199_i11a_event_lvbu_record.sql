-- +goose Up
-- owner: events
-- I11A_EVENT_LVBU_L3_V1 section 2: event 1083 world-tournament records, one row
-- per run. rounds freezes the per-round opponent display fields, both pipe
-- teams, the star and the combat locator. Rows are purged with the state rows
-- 15 days after the occurrence settles (EA-16 ruling 13).
CREATE TABLE player_event_lvbu_record (
 record_id uuid NOT NULL PRIMARY KEY,
 occurrence_id bigint NOT NULL REFERENCES event_occurrences (id),
 player_id bigint NOT NULL REFERENCES players (player_id),
 created_at timestamptz NOT NULL,
 wins smallint NOT NULL CHECK (wins >= 0 AND wins <= 8),
 losses smallint NOT NULL CHECK (losses >= 0 AND losses <= 2),
 dollars bigint NOT NULL CHECK (dollars >= 0),
 rounds jsonb NOT NULL CHECK (jsonb_typeof(rounds) = 'array')
);
-- MID 1432 lists the newest records of one player in one occurrence.
CREATE INDEX player_event_lvbu_record_list ON player_event_lvbu_record (occurrence_id, player_id, created_at DESC);
