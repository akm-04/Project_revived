package operator

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"sort"
	"time"

	d "gxb.local/backend/v2/internal/domain/worldboss"
	"gxb.local/backend/v2/internal/foundation/tx"
)

// WorldBossCycleSetter is the worldboss owner's M10 write port.
type WorldBossCycleSetter interface {
	SetCycleTx(context.Context, tx.Tx, []int64, string, []int64, time.Time) ([]d.CycleChange, error)
}

type worldBossCyclePayload struct {
	Server  int64   `json:"server"`
	All     bool    `json:"all"`
	Mode    string  `json:"mode"`
	BossIDs []int64 `json:"boss_ids"`
}

// WorldBossCyclePage is the worldboss.set_cycle reply.
type WorldBossCyclePage struct {
	Servers []d.CycleChange `json:"servers"`
}

// WorldBossSetCycleHandler is M10: it pins the current boss, a fixed boss
// order, or restores the shipped order, for one server or every registered one.
func WorldBossSetCycleHandler(setter WorldBossCycleSetter, servers ServerDirectory) Handler {
	return func(ctx context.Context, scope tx.Scope, command Command) (any, error) {
		if setter == nil || servers == nil || scope.Tx == nil {
			return nil, ErrUnavailable
		}
		var payload worldBossCyclePayload
		decoder := json.NewDecoder(bytes.NewReader(command.Payload))
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&payload); err != nil {
			return nil, Refuse(CodePayloadInvalid, "the payload must be {server | all, mode, boss_ids}", nil)
		}
		if payload.All && payload.Server != 0 || !payload.All && payload.Server <= 0 {
			return nil, Refuse(CodePayloadInvalid, "send either a positive server or all", nil)
		}
		switch payload.Mode {
		case d.CycleDefault, d.CycleCurrentBoss, d.FixedCycleMode:
		default:
			return nil, Refuse(CodePayloadInvalid, "mode must be default, current_boss or fixed_cycle", nil)
		}
		if err := validateWorldBossCycleIDs(payload.Mode, payload.BossIDs); err != nil {
			return nil, err
		}
		serverIDs := []int64{payload.Server}
		if payload.All {
			registered, err := servers.OperatorServersTx(ctx, scope.Tx)
			if err != nil {
				return nil, err
			}
			serverIDs = make([]int64, 0, len(registered))
			for _, server := range registered {
				serverIDs = append(serverIDs, server.ServerID)
			}
			sort.Slice(serverIDs, func(left, right int) bool { return serverIDs[left] < serverIDs[right] })
			if len(serverIDs) == 0 {
				return nil, Refuse(CodePayloadInvalid, "no registered server to change", nil)
			}
		}
		changes, err := setter.SetCycleTx(ctx, scope.Tx, serverIDs, payload.Mode, payload.BossIDs, scope.Operation.StartedAt.UTC())
		if err != nil {
			if errors.Is(err, d.ErrInvalid) {
				return nil, Refuse(CodePayloadInvalid, "the boss order or server scope is invalid", nil)
			}
			return nil, err
		}
		return WorldBossCyclePage{Servers: changes}, nil
	}
}

func validateWorldBossCycleIDs(mode string, ids []int64) *Refusal {
	switch mode {
	case d.CycleDefault:
		if len(ids) != 0 {
			return Refuse(CodePayloadInvalid, "default takes no boss_ids", nil)
		}
	case d.CycleCurrentBoss:
		if len(ids) != 1 || !d.ValidCycle(ids) {
			return Refuse(CodePayloadInvalid, "current_boss takes exactly one boss id in 10011..10015", nil)
		}
	case d.FixedCycleMode:
		if !d.ValidCycle(ids) {
			return Refuse(CodePayloadInvalid, "fixed_cycle takes one to five distinct boss ids in 10011..10015", nil)
		}
	}
	return nil
}
