-- +goose Up
-- owner: Events
-- Wave 5 audit: the cross-server origin owner count reads player_heroes by
-- (origin_table_id, player_id) so a hero identity's server population is a
-- range scan, not a sequential scan of every hero row.
CREATE INDEX IF NOT EXISTS idx_player_heroes_origin_table_id ON player_heroes (origin_table_id, player_id);
