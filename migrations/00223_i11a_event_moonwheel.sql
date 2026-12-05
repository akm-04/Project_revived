-- +goose Up
-- owner: events
-- I11A_EVENTS_WAVE_E6_V1 section 1.1: event 1090 Lucky Wheel-Moon player
-- state, one row per player per occurrence. normal_luck is the luck counter,
-- super_count the rare-pool hits, summon_times the paid draw count and
-- exchange_counts the nine shop limits. The row is purged 15 days after the
-- occurrence is settled.
CREATE TABLE event_moonwheel_state (
 occurrence_id bigint NOT NULL REFERENCES event_occurrences (id),
 player_id bigint NOT NULL REFERENCES players (player_id),
 normal_luck integer NOT NULL DEFAULT 0 CHECK (normal_luck >= 0),
 super_count integer NOT NULL DEFAULT 0 CHECK (super_count >= 0),
 summon_times integer NOT NULL DEFAULT 0 CHECK (summon_times >= 0),
 exchange_counts jsonb NOT NULL DEFAULT '[0,0,0,0,0,0,0,0,0]'::jsonb
  CHECK (jsonb_typeof(exchange_counts) = 'array' AND jsonb_array_length(exchange_counts) = 9),
 updated_at timestamptz NOT NULL,
 PRIMARY KEY (occurrence_id, player_id)
);
-- The bounded child purge joins the occurrence by id.
CREATE INDEX event_moonwheel_state_occurrence ON event_moonwheel_state (occurrence_id);

-- owner: content-registry
-- I11A_EVENTS_WAVE_E6_V1 section 1.1: the event 1090 catalogue is immutable
-- content of the active revision, pinned exactly like the 1100 catalogue.
CREATE TABLE content_event_moonwheel_catalogs (
 revision_id text PRIMARY KEY REFERENCES gxb_content_revisions(revision_id),
 payload jsonb NOT NULL CHECK (jsonb_typeof(payload) = 'object'),
 payload_version smallint NOT NULL DEFAULT 0 CHECK (payload_version >= 0)
);
