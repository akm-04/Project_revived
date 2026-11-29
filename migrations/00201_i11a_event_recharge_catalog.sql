-- +goose Up
-- owner: content-registry
-- I11A_EVENT_RECHARGE_V1 section 2: the event 1102/1103 recharge-board
-- catalogue is immutable content of the active revision, pinned exactly like
-- the event 1083 catalogue.
CREATE TABLE content_event_recharge_catalogs (
 revision_id text PRIMARY KEY REFERENCES gxb_content_revisions(revision_id),
 payload jsonb NOT NULL CHECK (jsonb_typeof(payload) = 'object'),
 payload_version smallint NOT NULL DEFAULT 0 CHECK (payload_version >= 0)
);
