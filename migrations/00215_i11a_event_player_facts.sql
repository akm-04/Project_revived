-- +goose Up
-- owner: events
-- I11A_EVENTS_FACT_BRIDGE_V1 FB2: append-only backend-to-event fact log,
-- written at late lock rank 755 (EventPlayerFactsLockRank) via i5.FactObservers
-- with ON CONFLICT DO NOTHING, read lock-free via events.FactReads, and purged
-- in bounded batches after the 15-day retention ceiling.
CREATE TABLE event_player_facts (
  player_id bigint NOT NULL REFERENCES players(player_id) ON DELETE CASCADE,
  fact_key text NOT NULL,
  kind text NOT NULL,
  source_domain text NOT NULL,
  source_business_key text NOT NULL,
  delta bigint NOT NULL,
  value bigint NOT NULL,
  occurred_at timestamptz NOT NULL,
  PRIMARY KEY (player_id, fact_key)
);
CREATE INDEX event_player_facts_player_kind_at ON event_player_facts (player_id, kind, occurred_at);
