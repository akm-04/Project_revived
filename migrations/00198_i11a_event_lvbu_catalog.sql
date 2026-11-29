-- +goose Up
-- owner: content-registry
-- I11A_EVENT_LVBU_V1 §1: the event 1083 catalogue is immutable content of the
-- active revision, pinned exactly like the world boss catalogue.
CREATE TABLE content_event_lvbu_catalogs (
 revision_id text PRIMARY KEY REFERENCES gxb_content_revisions(revision_id),
 payload jsonb NOT NULL CHECK (jsonb_typeof(payload) = 'object'),
 payload_version smallint NOT NULL DEFAULT 0 CHECK (payload_version >= 0)
);
