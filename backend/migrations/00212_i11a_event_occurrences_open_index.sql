-- +goose Up
-- owner: events
-- I11A_EVENTS_SHARED_SEAMS_V1 S4: the active-hook read filters the open set
-- (logical_server_id, starts_at <= at) and excludes cancelled/settled rows.
-- This partial index keeps that scan bounded by the open occurrences instead
-- of the server's whole history. Index only; no data change.
CREATE INDEX event_occurrences_open_server
    ON event_occurrences (logical_server_id, starts_at)
    WHERE cancelled_at IS NULL AND settled_at IS NULL;
