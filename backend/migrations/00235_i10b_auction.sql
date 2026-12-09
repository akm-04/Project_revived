-- +goose Up
-- owner: auction
-- I10B Auction (MIDs 2336/2337/2338): one global lot state machine, append-only
-- bid revisions, and the leading escrow carried on the lot row. Lots are
-- cross-server world state, not player rows; refund and winner delivery are I5
-- mail entitlements (auction_bids keeps the bidder snapshot).
CREATE TABLE auction_lots (
 lot_id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
 auction_type smallint NOT NULL CHECK (auction_type IN (1, 2)),
 position smallint NOT NULL CHECK (position BETWEEN 1 AND 3),
 item_id bigint NOT NULL CHECK (item_id > 0),
 item_num bigint NOT NULL DEFAULT 1 CHECK (item_num > 0),
 currency_type smallint NOT NULL CHECK (currency_type IN (1, 2)),
 start_price bigint NOT NULL CHECK (start_price > 0),
 current_price bigint NOT NULL CHECK (current_price > 0),
 current_buyer bigint REFERENCES players(player_id),
 current_buyer_name text NOT NULL DEFAULT '',
 start_at timestamptz NOT NULL,
 end_at timestamptz NOT NULL,
 status text NOT NULL CHECK (status IN ('OPEN', 'SETTLED', 'CLOSED', 'CANCELLED')),
 revision bigint NOT NULL DEFAULT 0 CHECK (revision >= 0),
 created_at timestamptz NOT NULL,
 updated_at timestamptz NOT NULL,
 CHECK (end_at > start_at),
 CHECK ((current_buyer IS NULL) = (revision = 0))
);
-- One open lot per type and position; settled/cancelled history stays.
CREATE UNIQUE INDEX auction_lots_open_position ON auction_lots (auction_type, position) WHERE status = 'OPEN';
CREATE INDEX auction_lots_position_latest ON auction_lots (auction_type, position, lot_id DESC);

CREATE TABLE auction_bids (
 lot_id bigint NOT NULL REFERENCES auction_lots(lot_id),
 revision bigint NOT NULL CHECK (revision >= 1),
 player_id bigint NOT NULL REFERENCES players(player_id),
 player_name text NOT NULL,
 region_name text NOT NULL,
 price bigint NOT NULL CHECK (price > 0),
 bid_at timestamptz NOT NULL,
 PRIMARY KEY (lot_id, revision)
);
