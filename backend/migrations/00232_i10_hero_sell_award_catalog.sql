-- +goose Up
-- owner: Content
-- I10_HERO_SELL_AWARD_V1: immutable MID 1051 reverse index per content
-- revision (item.lua gifts joined to gift.lua). No player state; empty on
-- upgrade and written by the content broadcast deploy with the revision.
CREATE TABLE content_hero_sell_award_catalogs (
 revision_id text PRIMARY KEY REFERENCES gxb_content_revisions(revision_id),
 payload jsonb NOT NULL CHECK (jsonb_typeof(payload) = 'object'),
 payload_version smallint NOT NULL DEFAULT 0 CHECK (payload_version >= 0)
);
