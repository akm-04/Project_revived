-- +goose Up
-- owner: events
-- I11A_EVENTS_X33_FAMILIES_V1 section 5: event 1100 Lucky Wheel-Solar player
-- state, one row per player per occurrence. normal_luck is the 1083-style luck
-- counter, super_count the rare-pool hits, score the draw count and
-- exchange_counts the eight shop limits. The row is purged 15 days after the
-- occurrence is settled.
CREATE TABLE event_solarwheel_state (
 occurrence_id bigint NOT NULL REFERENCES event_occurrences (id),
 player_id bigint NOT NULL REFERENCES players (player_id),
 normal_luck integer NOT NULL DEFAULT 0 CHECK (normal_luck >= 0),
 super_count integer NOT NULL DEFAULT 0 CHECK (super_count >= 0),
 score integer NOT NULL DEFAULT 0 CHECK (score >= 0),
 last_free_day date,
 exchange_counts jsonb NOT NULL DEFAULT '[0,0,0,0,0,0,0,0]'::jsonb
  CHECK (jsonb_typeof(exchange_counts) = 'array' AND jsonb_array_length(exchange_counts) = 8),
 updated_at timestamptz NOT NULL,
 PRIMARY KEY (occurrence_id, player_id)
);
-- The bounded child purge joins the occurrence by id.
CREATE INDEX event_solarwheel_state_occurrence ON event_solarwheel_state (occurrence_id);

-- owner: content-registry
-- I11A_EVENTS_X33_FAMILIES_V1 section 5: the event 1100 catalogue is immutable
-- content of the active revision, pinned exactly like the 1149 catalogue.
CREATE TABLE content_event_solarwheel_catalogs (
 revision_id text PRIMARY KEY REFERENCES gxb_content_revisions(revision_id),
 payload jsonb NOT NULL CHECK (jsonb_typeof(payload) = 'object'),
 payload_version smallint NOT NULL DEFAULT 0 CHECK (payload_version >= 0)
);
