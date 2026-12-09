package operator

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"time"

	"gxb.local/backend/v2/internal/domain/logicalserver"
	"gxb.local/backend/v2/internal/foundation/tx"
)

// ErrServerNameMismatch is the owner's signal that confirm_name is not the
// server's current name, so a retirement typo cannot hide the wrong server.
var ErrServerNameMismatch = errors.New("operator: the confirmation name does not match the server name")

// ServerCreate is one server.create result.
type ServerCreate struct {
	ServerID int64  `json:"server_id"`
	Name     string `json:"name"`
	Visible  bool   `json:"visible"`
	TimeZone string `json:"time_zone"`
}

// ServerRetire is one server.retire result. VisibleServers is the count that
// remains after the retirement.
type ServerRetire struct {
	ServerID       int64     `json:"server_id"`
	Name           string    `json:"name"`
	RetiredAt      time.Time `json:"retired_at"`
	VisibleServers int64     `json:"visible_servers"`
}

// ServerCreation is one server.create request the owner applies in its
// transaction: the name is already normalized and the zone is the creation
// value.
type ServerCreation struct {
	Name     string
	Visible  bool
	TimeZone string
	At       time.Time
}

// ServerRetirement is one server.retire request the owner applies in its
// transaction.
type ServerRetirement struct {
	ServerID    int64
	ConfirmName string
	At          time.Time
}

// ServerLifecycleWriter is the logicalserver owner's lifecycle port. One call
// is one transaction: it locks the server rows before it allocates or retires.
type ServerLifecycleWriter interface {
	CreateServerTx(context.Context, tx.Tx, ServerCreation) (ServerCreate, error)
	RetireServerTx(context.Context, tx.Tx, ServerRetirement) (ServerRetire, error)
}

// ServerLifecycleCommands is server.create and server.retire (S6/S7).
type ServerLifecycleCommands struct {
	Store ServerLifecycleWriter
	Clock func() time.Time
}

func (commands ServerLifecycleCommands) now() time.Time {
	if commands.Clock == nil {
		return time.Now().UTC()
	}
	return commands.Clock().UTC()
}

// Handlers registers both lifecycle commands on the operator bus.
func (commands ServerLifecycleCommands) Handlers() map[string]Handler {
	return map[string]Handler{
		"server.create": commands.createHandler,
		"server.retire": commands.retireHandler,
	}
}

type serverCreatePayload struct {
	Name    string `json:"name"`
	Visible *bool  `json:"visible"`
}

type serverRetirePayload struct {
	ServerID    int64  `json:"server_id"`
	ConfirmName string `json:"confirm_name"`
}

func (commands ServerLifecycleCommands) createHandler(ctx context.Context, scope tx.Scope, command Command) (any, error) {
	if commands.Store == nil || scope.Tx == nil {
		return nil, ErrUnavailable
	}
	var payload serverCreatePayload
	decoder := json.NewDecoder(bytes.NewReader(command.Payload))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&payload); err != nil {
		return nil, Refuse(CodePayloadInvalid, "the payload must be {name, visible}", nil)
	}
	name, err := NormalizeServerName(payload.Name)
	if err != nil {
		return nil, err
	}
	if payload.Visible == nil {
		return nil, Refuse(CodePayloadInvalid, "visible is required", nil)
	}
	return commands.Store.CreateServerTx(ctx, scope.Tx, ServerCreation{Name: name, Visible: *payload.Visible, TimeZone: logicalserver.DefaultTimeZone, At: commands.now()})
}

func (commands ServerLifecycleCommands) retireHandler(ctx context.Context, scope tx.Scope, command Command) (any, error) {
	if commands.Store == nil || scope.Tx == nil {
		return nil, ErrUnavailable
	}
	var payload serverRetirePayload
	decoder := json.NewDecoder(bytes.NewReader(command.Payload))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&payload); err != nil {
		return nil, Refuse(CodePayloadInvalid, "the payload must be {server_id, confirm_name}", nil)
	}
	if payload.ServerID <= 0 {
		return nil, Refuse(CodePayloadInvalid, "server_id must be a positive id", nil)
	}
	if payload.ConfirmName == "" {
		return nil, Refuse(CodePayloadInvalid, "confirm_name is required", nil)
	}
	result, err := commands.Store.RetireServerTx(ctx, scope.Tx, ServerRetirement{ServerID: payload.ServerID, ConfirmName: payload.ConfirmName, At: commands.now()})
	if err != nil {
		return nil, serverRetireError(payload.ServerID, err)
	}
	return result, nil
}

func serverRetireError(serverID int64, err error) error {
	var minimum *logicalserver.MinimumVisibleServersError
	if errors.As(err, &minimum) {
		return Refuse(CodeServerMinimumVisible, "server_id "+strconv.FormatInt(serverID, 10)+": "+minimum.Error(), map[string]int64{"minimum": int64(minimum.Minimum), "visible": int64(minimum.Visible)})
	}
	if errors.Is(err, ErrServerNameMismatch) {
		return Refuse(CodePayloadInvalid, "confirm_name does not match the current name of server_id "+strconv.FormatInt(serverID, 10), nil)
	}
	return serverRenameError(err)
}
