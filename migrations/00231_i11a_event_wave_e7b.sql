-- +goose Up
-- owner: events
-- I11A_EVENTS_WAVE_E7B_V1 section 1: event 1187 Anniversary Gacha 2 player
-- state, one row per player per occurrence. draws is the cumulative pull count
-- (the client's cur_num is draws % 60) and gifts_claimed the number of 60-pull
-- guarantee gifts already taken. The row is purged 15 days after the
-- occurrence is settled.
CREATE TABLE event_anniversary_gacha_state (
 occurrence_id bigint NOT NULL REFERENCES event_occurrences (id) ON DELETE CASCADE,
 player_id bigint NOT NULL REFERENCES players (player_id),
 draws bigint NOT NULL DEFAULT 0 CHECK (draws >= 0),
 gifts_claimed bigint NOT NULL DEFAULT 0 CHECK (gifts_claimed >= 0),
 updated_at timestamptz NOT NULL,
 PRIMARY KEY (occurrence_id, player_id)
);
-- The bounded child purge joins the occurrence by id.
CREATE INDEX event_anniversary_gacha_state_occurrence ON event_anniversary_gacha_state (occurrence_id);

-- owner: events
-- I11A_EVENTS_WAVE_E7B_V1 section 2: event 1161 Lucky Card Match board state,
-- one row per player per occurrence. cards is the nine distinct card ids in
-- pair order, record the card id revealed in each of the 18 slots (0 = closed),
-- scores the special-card currency and exchange_counts the seven shop limits.
-- The row is purged 15 days after the occurrence is settled.
CREATE TABLE event_card_match_state (
 occurrence_id bigint NOT NULL REFERENCES event_occurrences (id) ON DELETE CASCADE,
 player_id bigint NOT NULL REFERENCES players (player_id),
 cards jsonb NOT NULL DEFAULT '[]'::jsonb CHECK (jsonb_typeof(cards) = 'array'),
 record jsonb NOT NULL DEFAULT '[0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0]'::jsonb
  CHECK (jsonb_typeof(record) = 'array' AND jsonb_array_length(record) = 18),
 scores bigint NOT NULL DEFAULT 0 CHECK (scores >= 0),
 exchange_counts jsonb NOT NULL DEFAULT '[0,0,0,0,0,0,0]'::jsonb
  CHECK (jsonb_typeof(exchange_counts) = 'array' AND jsonb_array_length(exchange_counts) = 7),
 updated_at timestamptz NOT NULL,
 PRIMARY KEY (occurrence_id, player_id)
);
-- The bounded child purge joins the occurrence by id.
CREATE INDEX event_card_match_state_occurrence ON event_card_match_state (occurrence_id);
