-- +goose Up
-- owner: commerce-privilege
-- I11A_EVENT_RECHARGE_V1 section 1: append-only paid-recharge ledger, one row per
-- settled tap. The events owner reads it only through commerceprivilege's two SUM
-- ports; no event code queries it directly. Kept forever (R8 data.kind ledger,
-- backup true), no purge. A tap replayed through its receipt never reaches the
-- insert, and the unique operation id makes a second write of one operation fail.
CREATE TABLE commerce_charge_events (
 event_id uuid NOT NULL PRIMARY KEY,
 player_id bigint NOT NULL REFERENCES players (player_id) ON DELETE CASCADE,
 logical_server_id integer NOT NULL REFERENCES logical_servers (logical_server_id),
 charge_id bigint NOT NULL CHECK (charge_id > 0),
 qualifying_diamonds bigint NOT NULL CHECK (qualifying_diamonds > 0),
 at timestamptz NOT NULL,
 operation_id uuid NOT NULL UNIQUE
);
CREATE INDEX commerce_charge_events_player_at ON commerce_charge_events (player_id, at);
CREATE INDEX commerce_charge_events_server_at ON commerce_charge_events (logical_server_id, at);
