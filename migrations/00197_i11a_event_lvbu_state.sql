-- +goose Up
-- owner: events
-- I11A_EVENT_LVBU_V1 §2 (EA-16): event 1083 progress, one row per player per
-- occurrence. Progress is cleared 15 days after the occurrence settles (ruling 13).
CREATE TABLE player_event_lvbu_state (
 player_id bigint NOT NULL REFERENCES players (player_id),
 occurrence_id bigint NOT NULL REFERENCES event_occurrences (id),
 reset_day date NOT NULL,
 score bigint NOT NULL DEFAULT 0 CHECK (score >= 0),
 payload jsonb NOT NULL CHECK (jsonb_typeof(payload) = 'object'),
 payload_version smallint NOT NULL CHECK (payload_version >= 0),
 updated_at timestamptz NOT NULL,
 PRIMARY KEY (player_id, occurrence_id)
);
-- MID 1436 ladder and the settlement rank mail read one occurrence by score.
CREATE INDEX player_event_lvbu_state_ladder ON player_event_lvbu_state (occurrence_id, score DESC, player_id);
