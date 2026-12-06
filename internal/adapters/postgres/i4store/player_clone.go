package i4store

import (
	"context"
	"errors"

	"gxb.local/backend/v2/internal/adapters/postgres/kernelstore"
	"gxb.local/backend/v2/internal/application/playerdata"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/domain/logicalserver"
	"gxb.local/backend/v2/internal/foundation/tx"
)

type ClonePlayerAllocator struct{}

// AllocateClonePlayerTx advances the target logical server's player cursor under
// its row lock, exactly as a new-character login does. The clone inserts the
// player row itself from the source snapshot.
func (ClonePlayerAllocator) AllocateClonePlayerTx(ctx context.Context, transaction tx.Tx, serverID int32) (int64, bool, error) {
	server, err := loadServerForUpdate(ctx, transaction, identity.LogicalServerID(serverID))
	if errors.Is(err, kernelstore.ErrNoRows) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, err
	}
	next, playerID, err := server.Allocate()
	if errors.Is(err, logicalserver.ErrServerFull) {
		return 0, true, playerdata.ErrCloneTargetServerClosed
	}
	if err != nil {
		return 0, true, err
	}
	tag, err := transaction.Exec(ctx, advanceServerCursor, serverID, int64(next.NextPlayerID), int64(server.NextPlayerID))
	if err != nil {
		return 0, true, err
	}
	if tag.RowsAffected() != 1 {
		return 0, true, errors.New("logical-server allocator cursor lost")
	}
	return int64(playerID), true, nil
}
