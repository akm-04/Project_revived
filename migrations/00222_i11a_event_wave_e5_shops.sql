-- +goose Up
-- owner: events
-- I11A_EVENTS_WAVE_E5_V1 section 1.2: event 1180 Secret Shop player state,
-- one row per player per occurrence. refresh_times is the manual refresh
-- counter, buy_count the milestone progress and item_info the ten current slots
-- (item_id, discount, is_buy). The row is purged 15 days after settle.
CREATE TABLE event_secret_shop_state (
 occurrence_id bigint NOT NULL REFERENCES event_occurrences (id),
 player_id bigint NOT NULL REFERENCES players (player_id),
 refresh_times integer NOT NULL DEFAULT 0 CHECK (refresh_times >= 0),
 buy_count integer NOT NULL DEFAULT 0 CHECK (buy_count >= 0),
 item_info jsonb NOT NULL DEFAULT '[]'::jsonb CHECK (jsonb_typeof(item_info) = 'array'),
 updated_at timestamptz NOT NULL,
 PRIMARY KEY (occurrence_id, player_id)
);
CREATE INDEX event_secret_shop_state_occurrence ON event_secret_shop_state (occurrence_id);

-- I11A_EVENTS_WAVE_E5_V1 section 1.2: event 1185 shopping cart, one row per
-- player per occurrence. items maps the string slot id to its quantity.
CREATE TABLE event_market_carts (
 occurrence_id bigint NOT NULL REFERENCES event_occurrences (id),
 player_id bigint NOT NULL REFERENCES players (player_id),
 items jsonb NOT NULL DEFAULT '{}'::jsonb CHECK (jsonb_typeof(items) = 'object'),
 updated_at timestamptz NOT NULL,
 PRIMARY KEY (occurrence_id, player_id)
);
CREATE INDEX event_market_carts_occurrence ON event_market_carts (occurrence_id);

-- I11A_EVENTS_WAVE_E5_V1 section 1.2: event 1185 personal buy counters, one row
-- per player, occurrence and slot, so a bill only touches the slots it buys.
CREATE TABLE event_market_player_buys (
 occurrence_id bigint NOT NULL REFERENCES event_occurrences (id),
 player_id bigint NOT NULL REFERENCES players (player_id),
 slot_id integer NOT NULL CHECK (slot_id > 0),
 buy_count integer NOT NULL DEFAULT 0 CHECK (buy_count >= 0),
 updated_at timestamptz NOT NULL,
 PRIMARY KEY (occurrence_id, player_id, slot_id)
);
CREATE INDEX event_market_player_buys_occurrence ON event_market_player_buys (occurrence_id);

-- I11A_EVENTS_WAVE_E5_V1 section 1.2: event 1185 all-server buy counters, one
-- row per occurrence and slot. 1185 is an all_server activity, so the cap is
-- shared by every player of the occurrence.
CREATE TABLE event_market_server_buys (
 occurrence_id bigint NOT NULL REFERENCES event_occurrences (id),
 slot_id integer NOT NULL CHECK (slot_id > 0),
 buy_count integer NOT NULL DEFAULT 0 CHECK (buy_count >= 0),
 updated_at timestamptz NOT NULL,
 PRIMARY KEY (occurrence_id, slot_id)
);
