package playerdisplay

import (
	"context"
	"time"

	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/tx"
)

// OperatorRenameResult is one operator rename row: the player and both names.
type OperatorRenameResult struct {
	PlayerID int64  `json:"player_id"`
	OldName  string `json:"old_name"`
	NewName  string `json:"new_name"`
}

// OperatorRenameTx applies the client rename's name validation and display
// write in the caller's (operator bus) transaction. It takes no actor, receipt
// or rename charge; the canonical owner and the directory revert together.
func (s Service) OperatorRenameTx(ctx context.Context, transaction tx.Tx, server identity.LogicalServerID, playerID identity.PlayerID, name string, at time.Time) (OperatorRenameResult, error) {
	if transaction == nil || !server.Valid() || !playerID.Valid() || at.IsZero() {
		return OperatorRenameResult{}, ErrRequest
	}
	if s.Players == nil || s.Store == nil || s.Content == nil || s.Directory.Source == nil || s.Directory.Sink == nil {
		return OperatorRenameResult{}, ErrUnavailable
	}
	if _, err := s.Players.LockPlayerRootsTx(ctx, transaction, server, []identity.PlayerID{playerID}); err != nil {
		return OperatorRenameResult{}, err
	}
	revision, err := s.Content.ActiveRevision(ctx, transaction)
	if err != nil {
		return OperatorRenameResult{}, err
	}
	catalog, err := s.Content.ReadPlayerDisplayCatalogTx(ctx, transaction, revision)
	if err != nil {
		return OperatorRenameResult{}, err
	}
	if catalog.ValidateName(name) != nil {
		return OperatorRenameResult{}, ErrRequest
	}
	current, err := s.Store.ReadDisplayStateTx(ctx, transaction, playerID, true)
	if err != nil {
		return OperatorRenameResult{}, err
	}
	if current.Validate() != nil {
		return OperatorRenameResult{}, ErrConflict
	}
	result := OperatorRenameResult{PlayerID: int64(playerID), OldName: current.Basis.Profile.DisplayName, NewName: current.Basis.Profile.DisplayName}
	if current.Basis.Profile.DisplayName == name {
		return result, nil
	}
	next := current
	next.Basis.Profile.DisplayName = name
	if err := s.Store.SaveDisplayStateTx(ctx, transaction, current, next, at); err != nil {
		return OperatorRenameResult{}, err
	}
	if err := s.Directory.ReconcileDirectoryTx(ctx, transaction, playerID, operation.Context{StartedAt: at}); err != nil {
		return OperatorRenameResult{}, err
	}
	result.NewName = name
	return result, nil
}
