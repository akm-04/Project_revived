-- +goose Up
-- owner: identity/logicalserver/bootstrap
-- T0057 D-10: durable per-server ranking refresh cursor. The R7 refresh job
-- walks one server's player ids with a keyset page (player_id > cursor ORDER
-- BY player_id LIMIT 50) and stores the last refreshed id here, wrapping to 0
-- after a short page. Servers above 10,000 players therefore resume across
-- runs instead of restarting at id 0. This is job progress (cache), not
-- player truth: losing it only re-walks the server from the start.
CREATE TABLE ranking_refresh_cursors (
  logical_server_id integer PRIMARY KEY REFERENCES logical_servers(logical_server_id),
  player_id bigint NOT NULL DEFAULT 0 CHECK (
    player_id = 0
    OR (player_id > logical_server_id::bigint * 100000
        AND player_id < (logical_server_id::bigint + 1) * 100000)
  ),
  updated_at timestamptz NOT NULL
);
