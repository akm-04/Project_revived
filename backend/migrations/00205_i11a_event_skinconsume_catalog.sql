-- +goose Up
-- owner: content-registry
-- I11A_EVENT_SKINCONSUME_V1 rule 3: the event 1149 catalogue is immutable
-- content of the active revision, pinned exactly like the event 1083 and
-- 1102/1103 catalogues.
CREATE TABLE content_event_skinconsume_catalogs (
 revision_id text PRIMARY KEY REFERENCES gxb_content_revisions(revision_id),
 payload jsonb NOT NULL CHECK (jsonb_typeof(payload) = 'object'),
 payload_version smallint NOT NULL DEFAULT 0 CHECK (payload_version >= 0)
);
