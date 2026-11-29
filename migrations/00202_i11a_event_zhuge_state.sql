-- +goose Up
-- owner: events
-- I11A_EVENT_ZHUGE_V1 §2 (EA-16): event 1109 progress, one row per player per
-- occurrence. Progress is cleared 15 days after the occurrence settles (ruling 13).
CREATE TABLE player_event_zhuge_state (
 player_id bigint NOT NULL REFERENCES players (player_id),
 occurrence_id bigint NOT NULL REFERENCES event_occurrences (id),
 reset_day date NOT NULL,
 least_use_cost bigint NOT NULL DEFAULT 0 CHECK (least_use_cost >= 0),
 payload jsonb NOT NULL CHECK (jsonb_typeof(payload) = 'object'),
 payload_version smallint NOT NULL CHECK (payload_version >= 0),
 updated_at timestamptz NOT NULL,
 PRIMARY KEY (player_id, occurrence_id)
);
-- 2200's rank reads one occurrence ordered by least stamina cost.
CREATE INDEX player_event_zhuge_state_rank ON player_event_zhuge_state (occurrence_id, least_use_cost, player_id);
