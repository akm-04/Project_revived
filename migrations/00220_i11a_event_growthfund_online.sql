-- +goose Up
-- owner: events
-- I11A_EVENTS_WAVE_E1_V1 section 2.2: event 1004 Growth Fund and event 1029
-- Online Time Gift player state, one row per player per occurrence. The
-- growth-fund row records the one paid purchase; the online-gift row records
-- the claimed tier count and the instant the next tier's timer started. Both
-- rows are purged 15 days after the occurrence is settled.
CREATE TABLE event_growthfund_state (
 player_id bigint NOT NULL REFERENCES players (player_id),
 occurrence_id bigint NOT NULL REFERENCES event_occurrences (id),
 is_buy boolean NOT NULL DEFAULT false,
 bought_at timestamptz,
 updated_at timestamptz NOT NULL,
 CHECK (is_buy OR bought_at IS NULL),
 PRIMARY KEY (player_id, occurrence_id)
);
-- The bounded child purge joins the occurrence by id.
CREATE INDEX event_growthfund_state_occurrence ON event_growthfund_state (occurrence_id);

CREATE TABLE event_onlinegift_state (
 player_id bigint NOT NULL REFERENCES players (player_id),
 occurrence_id bigint NOT NULL REFERENCES event_occurrences (id),
 gift_times integer NOT NULL DEFAULT 0 CHECK (gift_times >= 0 AND gift_times <= 4),
 award_time timestamptz NOT NULL,
 updated_at timestamptz NOT NULL,
 PRIMARY KEY (player_id, occurrence_id)
);
-- The bounded child purge joins the occurrence by id.
CREATE INDEX event_onlinegift_state_occurrence ON event_onlinegift_state (occurrence_id);
