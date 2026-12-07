-- +goose Up
-- owner: topfloor
-- I11A CPO-33 / D515: per-player Top Floor seal-hero storage. The global
-- tuning.topfloor seal_hero_open switch gates every read and write; closing the
-- switch never clears a stored seal.
ALTER TABLE top_floor_players ADD COLUMN seal_table_id bigint NOT NULL DEFAULT 0 CHECK (seal_table_id >= 0);
