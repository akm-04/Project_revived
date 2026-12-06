-- +goose Up
-- owner: publication
-- T0080: automatic notice sets and their per-set board wire ids.
-- A board set is an immutable revision, so its wire ids must be unique inside
-- the set, not across every server and every historical revision: replacing a
-- server's board must not collide with the revision it replaces.

ALTER TABLE publication_sets
    ADD COLUMN source text NOT NULL DEFAULT 'manual'
        CHECK (source IN ('manual', 'automatic'));

ALTER TABLE publication_items
    DROP CONSTRAINT publication_items_board_wire_id_key;

CREATE UNIQUE INDEX publication_items_board_wire_per_set
    ON publication_items(set_id, board_wire_id)
    WHERE board_wire_id IS NOT NULL;

CREATE TABLE publication_auto_hidden (
    server_id integer NOT NULL CHECK (server_id > 0),
    activity_id bigint NOT NULL CHECK (activity_id > 0),
    hidden_at timestamptz NOT NULL,
    PRIMARY KEY (server_id, activity_id)
);
