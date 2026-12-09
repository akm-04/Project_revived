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

// Worldboss cycle command and read names (I11A-3 M10, F4).
const (
	CommandWorldBossSetCycle     = "worldboss.set_cycle"
	CommandWorldBossCycleRestore = "worldboss.cycle.restore"
	ReadWorldBossCycleHistory    = "worldboss.cycle.history"

	CodeWorldBossCycleRevisionRequired = "WORLDBOSS_CYCLE_REVISION_REQUIRED"
	CodeWorldBossCycleRevisionUnknown  = "WORLDBOSS_CYCLE_REVISION_UNKNOWN"
)

// WorldBossCycleSetter is the worldboss owner's M10 write port.
type WorldBossCycleSetter interface {
	SetCycleTx(context.Context, tx.Tx, []int64, string, []int64, time.Time) ([]d.CycleChange, error)
}

// WorldBossCycleRevisions is the worldboss owner's append-only cycle history.
// LockCycleHeadTx serializes every writer on the head singleton row.
type WorldBossCycleRevisions interface {
	LockCycleHeadTx(context.Context, tx.Tx) (int64, error)
	CycleRevisionTx(context.Context, tx.Queryer, int64) (d.CycleRevision, bool, error)
	InsertCycleRevisionTx(context.Context, tx.Tx, d.CycleRevision) (int64, error)
}

type worldBossCyclePayload struct {
	Server  int64   `json:"server"`
	All     bool    `json:"all"`
	Mode    string  `json:"mode"`
	BossIDs []int64 `json:"boss_ids"`
}

type worldBossCycleRestorePayload struct {
	Revision int64 `json:"revision"`
}

// WorldBossCyclePage is the worldboss.set_cycle reply.
type WorldBossCyclePage struct {
	Servers  []d.CycleChange `json:"servers"`
	Revision int64           `json:"revision"`
}

// WorldBossCycleRestorePage is the worldboss.cycle.restore reply.
type WorldBossCycleRestorePage struct {
	Servers      []d.CycleChange `json:"servers"`
	Revision     int64           `json:"revision"`
	RestoredFrom int64           `json:"restored_from"`
}

// WorldBossSetCycleHandler is M10: it pins the current boss, a fixed boss
// order, or restores the shipped order, for one server or every registered one.
// Every applied document is kept as the next history revision (F4).
func WorldBossSetCycleHandler(setter WorldBossCycleSetter, servers ServerDirectory, revisions WorldBossCycleRevisions) Handler {
	return func(ctx context.Context, scope tx.Scope, command Command) (any, error) {
		if setter == nil || servers == nil || revisions == nil || scope.Tx == nil {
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
		serverIDs, err := worldBossCycleServers(ctx, scope.Tx, servers, payload.All, payload.Server)
		if err != nil {
			return nil, err
		}
		revision, err := revisions.LockCycleHeadTx(ctx, scope.Tx)
		if err != nil {
			return nil, err
		}
		changes, err := setter.SetCycleTx(ctx, scope.Tx, serverIDs, payload.Mode, payload.BossIDs, scope.Operation.StartedAt.UTC())
		if err != nil {
			if errors.Is(err, d.ErrInvalid) {
				return nil, Refuse(CodePayloadInvalid, "the boss order or server scope is invalid", nil)
			}
			return nil, err
		}
		document := d.CycleDocument{Server: payload.Server, All: payload.All, Mode: payload.Mode, BossIDs: append([]int64(nil), payload.BossIDs...)}
		applied, err := revisions.InsertCycleRevisionTx(ctx, scope.Tx, d.CycleRevision{
			Revision: revision + 1, Document: document, CommandKey: command.Envelope.SemanticKey,
			Command: CommandWorldBossSetCycle, AppliedAt: scope.Operation.StartedAt.UTC(),
		})
		if err != nil {
			return nil, err
		}
		return WorldBossCyclePage{Servers: changes, Revision: applied}, nil
	}
}

// WorldBossCycleRestoreHandler (F4) reads one history revision, validates the
// stored document and applies it as the next history revision.
func WorldBossCycleRestoreHandler(setter WorldBossCycleSetter, servers ServerDirectory, revisions WorldBossCycleRevisions) Handler {
	return func(ctx context.Context, scope tx.Scope, command Command) (any, error) {
		if setter == nil || servers == nil || revisions == nil || scope.Tx == nil {
			return nil, ErrUnavailable
		}
		var payload worldBossCycleRestorePayload
		decoder := json.NewDecoder(bytes.NewReader(command.Payload))
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&payload); err != nil || payload.Revision < 1 {
			return nil, Refuse(CodePayloadInvalid, "the payload must be {revision} with a positive history revision", nil)
		}
		current, err := revisions.LockCycleHeadTx(ctx, scope.Tx)
		if err != nil {
			return nil, err
		}
		if command.Envelope.ExpectedRevision == nil {
			return nil, Refuse(CodeWorldBossCycleRevisionRequired, "expected_revision is required for a cycle restore", map[string]int64{"current_revision": current})
		}
		if *command.Envelope.ExpectedRevision != current {
			return nil, StaleRevision(current)
		}
		previous, found, err := revisions.CycleRevisionTx(ctx, scope.Tx, payload.Revision)
		if err != nil {
			return nil, err
		}
		if !found {
			return nil, Refuse(CodeWorldBossCycleRevisionUnknown, "no worldboss cycle revision has that number", map[string]int64{"revision": payload.Revision})
		}
		if err = previous.Document.Validate(); err != nil {
			return nil, Refuse(CodePayloadInvalid, "the stored cycle document is invalid", map[string]int64{"revision": payload.Revision})
		}
		serverIDs, err := worldBossCycleServers(ctx, scope.Tx, servers, previous.Document.All, previous.Document.Server)
		if err != nil {
			return nil, err
		}
		changes, err := setter.SetCycleTx(ctx, scope.Tx, serverIDs, previous.Document.Mode, previous.Document.BossIDs, scope.Operation.StartedAt.UTC())
		if err != nil {
			if errors.Is(err, d.ErrInvalid) {
				return nil, Refuse(CodePayloadInvalid, "the stored boss order or server scope is invalid", nil)
			}
			return nil, err
		}
		applied, err := revisions.InsertCycleRevisionTx(ctx, scope.Tx, d.CycleRevision{
			Revision: current + 1, Document: previous.Document, CommandKey: command.Envelope.SemanticKey,
			Command: CommandWorldBossCycleRestore, RestoredFrom: payload.Revision, AppliedAt: scope.Operation.StartedAt.UTC(),
		})
		if err != nil {
			return nil, err
		}
		return WorldBossCycleRestorePage{Servers: changes, Revision: applied, RestoredFrom: payload.Revision}, nil
	}
}

// worldBossCycleServers expands the document's scope; all is read inside the
// command transaction so the reply and the stored servers disagree never.
func worldBossCycleServers(ctx context.Context, q tx.Queryer, servers ServerDirectory, all bool, server int64) ([]int64, error) {
	if !all {
		return []int64{server}, nil
	}
	registered, err := servers.OperatorServersTx(ctx, q)
	if err != nil {
		return nil, err
	}
	serverIDs := make([]int64, 0, len(registered))
	for _, row := range registered {
		serverIDs = append(serverIDs, row.ServerID)
	}
	sort.Slice(serverIDs, func(left, right int) bool { return serverIDs[left] < serverIDs[right] })
	if len(serverIDs) == 0 {
		return nil, Refuse(CodePayloadInvalid, "no registered server to change", nil)
	}
	return serverIDs, nil
}

func validateWorldBossCycleIDs(mode string, ids []int64) *Refusal {
	if d.ValidateOperatorCycle(mode, ids) == nil {
		return nil
	}
	switch mode {
	case d.CycleDefault:
		return Refuse(CodePayloadInvalid, "default takes no boss_ids", nil)
	case d.CycleCurrentBoss:
		return Refuse(CodePayloadInvalid, "current_boss takes exactly one boss id in 10011..10015", nil)
	default:
		return Refuse(CodePayloadInvalid, "fixed_cycle takes one to five distinct boss ids in 10011..10015", nil)
	}
}
