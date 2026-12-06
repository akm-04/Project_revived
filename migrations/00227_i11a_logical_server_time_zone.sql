-- +goose Up
-- owner: identity/logicalserver/bootstrap
-- CPO-36 (owner answer 2026-11-22): a server's time zone is fixed at creation
-- and read-only while the server runs. Every server today is GMT+8 05:00 (D3),
-- so every existing row keeps that value and every new row starts with it.
ALTER TABLE logical_servers ADD COLUMN time_zone text NOT NULL DEFAULT 'GMT+8';
