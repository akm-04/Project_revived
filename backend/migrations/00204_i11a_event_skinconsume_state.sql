-- +goose Up
-- owner: events
-- I11A_EVENT_SKINCONSUME_V1 rule 4: event 1149 purchase flags, one row per
-- player per occurrence. The three 0/1 cells are the award_str array the client
-- reads; the progress row is purged 15 days after the occurrence is settled.
CREATE TABLE player_event_skinconsume_state (
 player_id bigint NOT NULL REFERENCES players (player_id),
 occurrence_id bigint NOT NULL REFERENCES event_occurrences (id),
 payload jsonb NOT NULL CHECK (jsonb_typeof(payload) = 'object'),
 payload_version smallint NOT NULL CHECK (payload_version >= 0),
 updated_at timestamptz NOT NULL,
 PRIMARY KEY (player_id, occurrence_id)
);
-- The bounded child purge joins the occurrence by id.
CREATE INDEX player_event_skinconsume_state_occurrence ON player_event_skinconsume_state (occurrence_id);
