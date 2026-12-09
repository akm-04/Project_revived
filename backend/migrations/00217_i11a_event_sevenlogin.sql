-- +goose Up
-- owner: events
-- I11A_EVENT_SEVENLOGIN_V1: event 1003 New Server Seven-Day Login. One state
-- row per (occurrence, player) holds the distinct login-day count and the last
-- game day that advanced it. The row is purged 15 days after the occurrence is
-- settled; the claimed day gifts live in the shared player_event_claims ledger.
CREATE TABLE event_sevenlogin_state (
 occurrence_id bigint NOT NULL REFERENCES event_occurrences (id),
 player_id bigint NOT NULL REFERENCES players (player_id),
 login_days integer NOT NULL CHECK (login_days >= 0 AND login_days <= 7),
 last_login_day date NOT NULL,
 updated_at timestamptz NOT NULL,
 PRIMARY KEY (occurrence_id, player_id)
);

-- owner: content-registry
-- I11A_EVENT_SEVENLOGIN_V1: the event 1003 login catalogue is immutable content
-- of the installed revision.
CREATE TABLE content_event_sevenlogin_catalogs (
 revision_id text PRIMARY KEY REFERENCES gxb_content_revisions(revision_id),
 payload jsonb NOT NULL CHECK (jsonb_typeof(payload) = 'object'),
 payload_version smallint NOT NULL DEFAULT 0 CHECK (payload_version >= 0)
);
