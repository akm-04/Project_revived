package operator

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"time"

	"gxb.local/backend/v2/internal/application/playerdata"
	"gxb.local/backend/v2/internal/foundation/tx"
)

const (
	// CodeLoginExists is accounts.clone's permanent refusal when the chosen
	// login is already registered.
	CodeLoginExists = "OPERATOR_LOGIN_EXISTS"
	// CodeCloneRefused is accounts.clone's permanent refusal for an input the
	// owner rules reject with a reason (name rules, password bounds, a closed
	// target server).
	CodeCloneRefused = "OPERATOR_CLONE_REFUSED"
)

// AccountCloner applies accounts.clone inside the operator command transaction.
type AccountCloner interface {
	Clone(context.Context, tx.Tx, playerdata.CloneRequest, time.Time) (playerdata.CloneResult, error)
}

// AccountsModule is the accounts module (G51-F F5/G52): it owns the clone
// command; the login list and set-password commands come with the same owner.
func AccountsModule() Module {
	return Module{
		ID:         "accounts",
		Title:      "Accounts",
		Role:       RoleRoot,
		LogChannel: "accounts",
		Commands: []CommandSpec{
			{Name: "accounts.clone", Class: ClassLive, Help: "Copy one player's own progress into a new account, login and character on a chosen server; shared data is left with the source.", Fields: []Field{
				NewField("source_player_id", FieldInt, true, "player id whose progress is copied").Bounded(1, 999_999_999_999),
				NewField("target_server", FieldInt, true, "logical server id the cloned character is created on").Bounded(1, 999_999_999),
				NewField("login", FieldString, true, "new login name for the cloned account"),
				NewField("password", FieldString, true, "new login password; 6 to 128 characters, never logged"),
				NewField("name", FieldString, true, "new player name, under the client rename rules"),
			}},
		},
	}
}

// CloneAccountHandler is accounts.clone: it decodes the five fields and applies
// the clone in the bus transaction. The password never enters the reply or the
// audit row (the bus stores only the payload digest).
func CloneAccountHandler(cloner AccountCloner) Handler {
	return func(ctx context.Context, scope tx.Scope, command Command) (any, error) {
		if cloner == nil || scope.Tx == nil {
			return nil, ErrUnavailable
		}
		var request playerdata.CloneRequest
		decoder := json.NewDecoder(bytes.NewReader(command.Payload))
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&request); err != nil {
			return nil, Refuse(CodePayloadInvalid, "the payload must be {source_player_id, target_server, login, password, name}", nil)
		}
		result, err := cloner.Clone(ctx, scope.Tx, request, scope.Operation.StartedAt)
		if err != nil {
			return nil, cloneAccountRefusal(err)
		}
		return result, nil
	}
}

func cloneAccountRefusal(err error) error {
	var refusal *playerdata.CloneRefusal
	switch {
	case errors.As(err, &refusal):
		return Refuse(CodeCloneRefused, refusal.Reason, refusal.Detail)
	case errors.Is(err, playerdata.ErrCloneSourceUnknown):
		return Refuse(CodePlayerUnknown, "the source player does not exist", nil)
	case errors.Is(err, playerdata.ErrCloneTargetServerGone):
		return Refuse(CodeServerNotFound, "the target server does not exist", nil)
	case errors.Is(err, playerdata.ErrCloneTargetServerClosed):
		return Refuse(CodeCloneRefused, "the target server is not admitting new characters", nil)
	case errors.Is(err, playerdata.ErrCloneLoginExists):
		return Refuse(CodeLoginExists, "the login is already registered", nil)
	case errors.Is(err, playerdata.ErrCloneNameInvalid):
		return Refuse(CodeCloneRefused, "the name is refused by the client rename rules", nil)
	case errors.Is(err, playerdata.ErrCloneCatalogUnavailable), errors.Is(err, playerdata.ErrUnavailable):
		return ErrUnavailable
	}
	return err
}
