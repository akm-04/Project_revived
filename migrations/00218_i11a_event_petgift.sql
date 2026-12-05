-- +goose Up
-- owner: events
-- I11A_EVENTS_X33_FAMILIES_V1 section 1: event 1057 purchase counts, one row
-- per player per occurrence. The counts array is the details.buy_nums list the
-- client reads; extending an occurrence keeps it and a new occurrence starts
-- at zero. The row is purged 15 days after the occurrence is settled.
CREATE TABLE event_petgift_state (
 occurrence_id bigint NOT NULL REFERENCES event_occurrences (id),
 player_id bigint NOT NULL REFERENCES players (player_id),
 counts jsonb NOT NULL DEFAULT '[0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0]'::jsonb
  CHECK (jsonb_typeof(counts) = 'array' AND jsonb_array_length(counts) = 18),
 updated_at timestamptz NOT NULL,
 PRIMARY KEY (occurrence_id, player_id)
);
-- The bounded child purge joins the occurrence by id.
CREATE INDEX event_petgift_state_occurrence ON event_petgift_state (occurrence_id);

-- owner: content-registry
-- I11A_EVENTS_X33_FAMILIES_V1 section 4: the event 1057 pet-gift catalogue is
-- immutable content of the active revision.
CREATE TABLE content_event_petgift_catalogs (
 revision_id text PRIMARY KEY REFERENCES gxb_content_revisions(revision_id),
 payload jsonb NOT NULL CHECK (jsonb_typeof(payload) = 'object'),
 payload_version smallint NOT NULL DEFAULT 0 CHECK (payload_version >= 0)
);
