-- +goose Up
-- owner: events
-- I11A_EVENTS_WAVE_E6_V1 section 1.2: events 1121 Consume Gift and 1122 Charge
-- Gift share this player state, one row per player per occurrence. flip_count
-- is the cumulative flip count (the client's cur_num is flip_count % 30),
-- last_free_day the game day of the last daily free consume-gift flip, and
-- cat_claimed the number of 30-flip cat rewards already claimed. The row is
-- purged 15 days after the occurrence is settled.
CREATE TABLE event_flip_gift_state (
 occurrence_id bigint NOT NULL REFERENCES event_occurrences (id) ON DELETE CASCADE,
 player_id bigint NOT NULL REFERENCES players (player_id),
 flip_count bigint NOT NULL DEFAULT 0 CHECK (flip_count >= 0),
 last_free_day integer NOT NULL DEFAULT 0,
 cat_claimed bigint NOT NULL DEFAULT 0 CHECK (cat_claimed >= 0),
 updated_at timestamptz NOT NULL,
 PRIMARY KEY (occurrence_id, player_id)
);
-- The bounded child purge joins the occurrence by id.
CREATE INDEX event_flip_gift_state_occurrence ON event_flip_gift_state (occurrence_id);
