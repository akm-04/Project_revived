package i5

import (
	"context"
	"errors"

	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/domain/objective"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/tx"
)

// OpenObjectiveLocker locks a player's incomplete, unclaimed objective rows.
type OpenObjectiveLocker interface {
	LockOpenObjectivesTx(context.Context, tx.Tx, identity.PlayerID) ([]objective.Instance, []ObjectiveDefinition, error)
}

// FactObserver converts recorded facts into a family's own side state. It runs
// in the same transaction, after objectives, and sees the whole fact batch.
type FactObserver interface {
	ObserveTx(context.Context, tx.Tx, operation.Context, ...objective.Fact) error
}

// FactObservers fans one prepared batch to each observer in order and aborts on
// the first error. A member runs after the caller's owner locks and may only
// append rows at or above rank 745: never FOR SHARE or FOR UPDATE an event
// occurrence (rank 355), an objective, a character or an i5 row.
type FactObservers []FactObserver

func (observers FactObservers) ObserveTx(ctx context.Context, t tx.Tx, op operation.Context, facts ...objective.Fact) error {
	for _, observer := range observers {
		if observer == nil {
			continue
		}
		if err := observer.ObserveTx(ctx, t, op, facts...); err != nil {
			return err
		}
	}
	return nil
}

// ObjectiveFacts is the objective fact port (I9_MODE_FRAMEWORK_V1 F11, I9_MODE_FOUNDATION_V1 MF3): a mode owner reports what
// it settled inside its own transaction, and every open objective accepting the fact kind advances once per fact identity.
type ObjectiveFacts struct {
	Owner    Service
	Open     OpenObjectiveLocker
	Observer FactObserver
}

func (f ObjectiveFacts) RecordTx(ctx context.Context, t tx.Tx, op operation.Context, facts ...objective.Fact) error {
	if f.Open == nil || f.Owner.Store == nil || f.Owner.Receipts == nil {
		return errors.New("objective fact port unavailable")
	}
	locked := make(map[identity.PlayerID]*lockedObjectives)
	for _, fact := range facts {
		if err := fact.Validate(); err != nil {
			return err
		}
		if f.Owner.Missions != nil {
			if err := f.recordMission(ctx, t, op, fact); err != nil {
				return err
			}
		}
		objectives, known := locked[fact.PlayerID]
		if !known {
			var err error
			objectives, err = f.lockObjectives(ctx, t, fact.PlayerID)
			if err != nil {
				return err
			}
			locked[fact.PlayerID] = objectives
		}
		if err := f.recordLocked(ctx, t, op, fact, objectives); err != nil {
			return err
		}
	}
	if f.Observer == nil {
		return nil
	}
	return f.Observer.ObserveTx(ctx, t, op, facts...)
}

// lockedObjectives is one player's open-objective snapshot taken once per RecordTx batch. Each applied fact replaces its
// row in memory so the next fact starts from the same progress and version the old per-fact re-lock would have read.
type lockedObjectives struct {
	instances []objective.Instance
	stored    []ObjectiveDefinition
}

func (f ObjectiveFacts) lockObjectives(ctx context.Context, t tx.Tx, player identity.PlayerID) (*lockedObjectives, error) {
	instances, stored, err := f.Open.LockOpenObjectivesTx(ctx, t, player)
	if err != nil {
		return nil, err
	}
	return &lockedObjectives{instances: append([]objective.Instance(nil), instances...), stored: stored}, nil
}

func (f ObjectiveFacts) recordLocked(ctx context.Context, t tx.Tx, op operation.Context, fact objective.Fact, objectives *lockedObjectives) error {
	for index, instance := range objectives.instances {
		// The old per-fact lock excluded rows that completed earlier in the batch; keep that boundary.
		if instance.CompletedAt != nil || instance.DefinitionRevision == "I9_MISSIONS_V1" {
			continue
		}
		definition, err := f.Owner.resolveObjectiveDefinitionTx(ctx, t, instance, objectives.stored[index])
		if err != nil {
			return err
		}
		if definition.Definition.AcceptedFactKind != fact.Kind {
			continue
		}
		next, changed, err := f.Owner.ApplyObjectiveFactTx(ctx, t, definition, instance, fact, op)
		if err != nil {
			return err
		}
		if changed {
			objectives.instances[index] = next
		}
	}
	return nil
}
