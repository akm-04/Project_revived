-- +goose Up
-- owner: content-registry
-- I11A_RECHARGEBOARD_CONTENT_V1 B3: the event 1058/1072/1073 recharge-board
-- catalogue is immutable content of the installed revision. The revision FK
-- keeps a catalogue from outliving its revision; it does not by itself delete
-- or retain child rows when a revision is removed.
CREATE TABLE content_event_rechargeboard_catalogs (
 revision_id text PRIMARY KEY REFERENCES gxb_content_revisions(revision_id),
 payload jsonb NOT NULL CHECK (jsonb_typeof(payload) = 'object'),
 payload_version smallint NOT NULL DEFAULT 0 CHECK (payload_version >= 0)
);
