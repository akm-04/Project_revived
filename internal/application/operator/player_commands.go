package operator

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"time"

	"gxb.local/backend/v2/internal/application/playerdirectory"
	appplayerdisplay "gxb.local/backend/v2/internal/application/playerdisplay"
	"gxb.local/backend/v2/internal/application/playerroot"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/tx"
)

// CodePlayerRenameConflict is player.rename's permanent refusal when the stored
// display changed between the read and the write.
const CodePlayerRenameConflict = "OPERATOR_PLAYER_RENAME_CONFLICT"

// PlayerRenamer is the player-display owner's operator rename port. It runs in
// the bus transaction and applies the client rename's name validation.
type PlayerRenamer interface {
	OperatorRenameTx(context.Context, tx.Tx, identity.LogicalServerID, identity.PlayerID, string, time.Time) (appplayerdisplay.OperatorRenameResult, error)
}

type playerRenamePayload struct {
	PlayerID int64  `json:"player_id"`
	Name     string `json:"name"`
}

// PlayerRenameHandler is player.rename (G53): the client rename's rules on the
// operator path, with no rename cost, logged with both names by the bus result.
func PlayerRenameHandler(directory playerdirectory.OperatorReader, renamer PlayerRenamer) Handler {
	return func(ctx context.Context, scope tx.Scope, command Command) (any, error) {
		if directory == nil || renamer == nil || scope.Tx == nil {
			return nil, ErrUnavailable
		}
		var payload playerRenamePayload
		decoder := json.NewDecoder(bytes.NewReader(command.Payload))
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&payload); err != nil {
			return nil, Refuse(CodePayloadInvalid, "the payload must be {player_id, name}", nil)
		}
		if payload.PlayerID <= 0 {
			return nil, Refuse(CodePayloadInvalid, "player_id must be a positive id", nil)
		}
		player, exists, err := directory.OperatorPlayerTx(ctx, scope.Tx, identity.PlayerID(payload.PlayerID))
		if err != nil {
			return nil, err
		}
		if !exists {
			return nil, Refuse(CodePlayerUnknown, "the player does not exist", map[string]int64{"player_id": payload.PlayerID})
		}
		result, err := renamer.OperatorRenameTx(ctx, scope.Tx, player.LogicalServerID, player.PlayerID, payload.Name, scope.Operation.StartedAt)
		if err != nil {
			return nil, playerRenameError(err)
		}
		return result, nil
	}
}

func playerRenameError(err error) error {
	switch {
	case errors.Is(err, appplayerdisplay.ErrRequest):
		return Refuse(CodePayloadInvalid, "the name must be 2 to 16 characters and contain no banned word", nil)
	case errors.Is(err, appplayerdisplay.ErrConflict):
		return Refuse(CodePlayerRenameConflict, "the player display changed since it was read; try again", nil)
	case errors.Is(err, appplayerdisplay.ErrUnavailable):
		return ErrUnavailable
	case errors.Is(err, playerroot.ErrPlayerRootNotFound), errors.Is(err, playerroot.ErrPlayerServerMismatch):
		return Refuse(CodePlayerUnknown, "the player does not exist", nil)
	default:
		return err
	}
}
