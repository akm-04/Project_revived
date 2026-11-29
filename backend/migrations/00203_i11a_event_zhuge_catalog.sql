-- +goose Up
-- owner: content-registry
-- I11A_EVENT_ZHUGE_V1 §1: the event 1109 catalogue is immutable content of the
-- active revision, pinned exactly like the 1083 and recharge catalogues (D02).
CREATE TABLE content_event_zhuge_catalogs (
 revision_id text PRIMARY KEY REFERENCES gxb_content_revisions(revision_id),
 payload jsonb NOT NULL CHECK (jsonb_typeof(payload) = 'object'),
 payload_version smallint NOT NULL DEFAULT 0 CHECK (payload_version >= 0)
);
