-- +goose Up
-- owner: events
-- I11A_EVENTS_WAVE_E1_V1 section 2.3: event 1107/1126 partner-dating progress,
-- one row per player per occurrence. hero_id is the selected presenting
-- partner (0 before selection), dating_day the last claimed dating day and
-- last_claim_day the 05:00 GMT+8 game day of that claim. The row is purged 15
-- days after the occurrence is settled.
CREATE TABLE event_newdate_state (
 player_id bigint NOT NULL REFERENCES players (player_id),
 occurrence_id bigint NOT NULL REFERENCES event_occurrences (id),
 hero_id bigint NOT NULL DEFAULT 0 CHECK (hero_id >= 0),
 dating_day smallint NOT NULL DEFAULT 0 CHECK (dating_day BETWEEN 0 AND 7),
 last_claim_day date,
 updated_at timestamptz NOT NULL,
 PRIMARY KEY (player_id, occurrence_id)
);
-- The bounded child purge joins the occurrence by id.
CREATE INDEX event_newdate_state_occurrence ON event_newdate_state (occurrence_id);

-- owner: content-registry
-- I11A_EVENTS_WAVE_E1_V1 section 2.3: the 1107/1126 dating catalogue is
-- immutable content of the active revision.
CREATE TABLE content_event_newdate_catalogs (
 revision_id text PRIMARY KEY REFERENCES gxb_content_revisions(revision_id),
 payload jsonb NOT NULL CHECK (jsonb_typeof(payload) = 'object'),
 payload_version smallint NOT NULL DEFAULT 0 CHECK (payload_version >= 0)
);

-- owner: content-registry
-- I11A_EVENTS_WAVE_E1_V1 section 2.3: the event 1200 account seven-day login
-- catalogue is immutable content of the active revision.
CREATE TABLE content_event_newsevenlogin_catalogs (
 revision_id text PRIMARY KEY REFERENCES gxb_content_revisions(revision_id),
 payload jsonb NOT NULL CHECK (jsonb_typeof(payload) = 'object'),
 payload_version smallint NOT NULL DEFAULT 0 CHECK (payload_version >= 0)
);
