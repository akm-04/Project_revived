package characterstore

import (
	"context"
	"errors"

	"gxb.local/backend/v2/internal/foundation/tx"
)

// CountOriginOwnersOnServerTx counts the distinct players on one logical
// server that own a Hero of one base identity. The players table guarantees
// every player id lies in [server*100000, (server+1)*100000), so the server
// partition needs no join and the read stays inside the character owner.
func (Store) CountOriginOwnersOnServerTx(ctx context.Context, q tx.Queryer, serverID, originTableID int64) (int64, error) {
	if q == nil || serverID < 1 || originTableID < 1 {
		return 0, errors.New("character store: invalid server origin owner count")
	}
	var count int64
	err := q.QueryRow(ctx, `SELECT COUNT(DISTINCT player_id) FROM player_heroes
		WHERE origin_table_id=$1 AND player_id >= $2::bigint*100000 AND player_id < ($2::bigint+1)*100000`,
		originTableID, serverID).Scan(&count)
	return count, err
}
