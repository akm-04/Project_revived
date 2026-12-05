package i4store

import (
	"context"
	"encoding/json"
	"errors"

	"gxb.local/backend/v2/internal/application/playerroot"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/tx"
)

const rankingRefreshBatchAfter = `SELECT COALESCE(jsonb_agg(player_id ORDER BY player_id),'[]'::jsonb)::text
FROM (
	SELECT player_id FROM players
	WHERE logical_server_id=$1
	  AND player_id > COALESCE((SELECT player_id FROM ranking_refresh_cursors WHERE logical_server_id=$1),0)
	ORDER BY player_id
	LIMIT $2
) batch`

const rankingRefreshCursorAdvance = `INSERT INTO ranking_refresh_cursors(logical_server_id,player_id,updated_at)
VALUES($1,$2,clock_timestamp())
ON CONFLICT(logical_server_id) DO UPDATE SET player_id=EXCLUDED.player_id,updated_at=EXCLUDED.updated_at`

// ListRankingRefreshBatchTx is the I4-owned keyset page of one server's players
// after its durable refresh cursor. A server without a cursor row starts at 0.
func (PlayerRootLocker) ListRankingRefreshBatchTx(ctx context.Context, query tx.Queryer, server identity.LogicalServerID, limit int) ([]playerroot.Root, error) {
	if query == nil || !server.Valid() || limit < 1 || limit > 500 {
		return nil, errors.New("invalid ranking refresh batch request")
	}
	var raw string
	if err := query.QueryRow(ctx, rankingRefreshBatchAfter, int32(server), limit).Scan(&raw); err != nil {
		return nil, err
	}
	var rows []int64
	if err := json.Unmarshal([]byte(raw), &rows); err != nil {
		return nil, err
	}
	out := make([]playerroot.Root, 0, len(rows))
	for _, row := range rows {
		root := playerroot.Root{PlayerID: identity.PlayerID(row), LogicalServerID: server}
		if err := root.Validate(); err != nil {
			return nil, err
		}
		out = append(out, root)
	}
	return out, nil
}

// AdvanceRankingRefreshCursorTx stores the next player id to walk for a server.
// A zero next value wraps the next run back to the start of the server.
func (PlayerRootLocker) AdvanceRankingRefreshCursorTx(ctx context.Context, transaction tx.Tx, server identity.LogicalServerID, next identity.PlayerID) error {
	if transaction == nil || !server.Valid() || next < 0 {
		return errors.New("invalid ranking refresh cursor advance")
	}
	_, err := transaction.Exec(ctx, rankingRefreshCursorAdvance, int32(server), int64(next))
	return err
}
