package events

import (
	"context"
	"errors"
	"time"

	appi5 "gxb.local/backend/v2/internal/application/i5"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/domain/objective"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/tx"
)

// EventPlayerFactsLockRank is the append-only event fact row (FB2). It is
// strictly above every i5 rank (740) and adventure.OccurrenceLockRank (750)
// because a fact observer runs after its caller's owner locks and
// i5.FactObservers requires rank 745 or higher. The observer never locks
// event_occurrences (355): its running check is a plain indexed read.
const EventPlayerFactsLockRank uint16 = 755

// PlayerFactRow is one append-only backend-to-event fact. FactKey is
// objective.Fact.Key(), so a replayed fact of the same (player, source,
// business key, kind) can never be appended twice.
type PlayerFactRow struct {
	PlayerID          identity.PlayerID
	FactKey           string
	Kind              string
	SourceDomain      string
	SourceBusinessKey string
	Delta             int64
	Value             int64
	OccurredAt        time.Time
}

// FactReads is the lock-free event family read port over half-open
// [from, to) windows. It never locks and never advances shared state.
type FactReads interface {
	SumFactDeltaTx(context.Context, tx.Queryer, identity.PlayerID, string, time.Time, time.Time) (int64, error)
	// SumFactDeltaByDomainsTx sums delta of one kind from the named source
	// domains only, so a PVP win counts only for the modes a policy names.
	SumFactDeltaByDomainsTx(context.Context, tx.Queryer, identity.PlayerID, string, []string, time.Time, time.Time) (int64, error)
	MaxFactValueTx(context.Context, tx.Queryer, identity.PlayerID, string, time.Time, time.Time) (int64, error)
	CountFactsTx(context.Context, tx.Queryer, identity.PlayerID, string, time.Time, time.Time) (int64, error)
}

// FactWriter is the observer's write side. HasRunningOccurrenceTx is a plain
// indexed read of the open occurrences of one server.
type FactWriter interface {
	HasRunningOccurrenceTx(context.Context, tx.Queryer, identity.LogicalServerID, time.Time) (bool, error)
	InsertPlayerFactTx(context.Context, tx.Tx, PlayerFactRow) (bool, error)
}

// FactPurger deletes one bounded batch of facts older than cutoff.
type FactPurger interface {
	PurgeEventPlayerFactsBeforeTx(context.Context, tx.Tx, time.Time, int) (int64, error)
}

// PlayerServerReader resolves one player's logical server without locking.
// It matches i4store.PlayerDirectoryReader.ServerTx, which the server already
// exposes for in-transaction directory reads.
type PlayerServerReader interface {
	ServerTx(context.Context, tx.Queryer, identity.PlayerID) (identity.LogicalServerID, bool, error)
}

// FactObserver records objective facts for active event occurrences without
// locking event_occurrences. It appends rows at EventPlayerFactsLockRank and
// is the events member of i5.FactObservers.
type FactObserver struct {
	Servers PlayerServerReader
	Store   FactWriter
}

var _ appi5.FactObserver = FactObserver{}

func (o FactObserver) ObserveTx(ctx context.Context, t tx.Tx, op operation.Context, facts ...objective.Fact) error {
	if len(facts) == 0 {
		return nil
	}
	if o.Store == nil || o.Servers == nil {
		return errors.New("event fact observer unavailable")
	}
	if op.StartedAt.IsZero() {
		return errors.New("event fact observer: authoritative time required")
	}
	running := make(map[identity.PlayerID]bool, 1)
	for _, fact := range facts {
		hasRunning, resolved := running[fact.PlayerID]
		if !resolved {
			var err error
			hasRunning, err = o.runningFor(ctx, t, fact.PlayerID, op.StartedAt)
			if err != nil {
				return err
			}
			running[fact.PlayerID] = hasRunning
		}
		if !hasRunning {
			continue
		}
		if err := o.append(ctx, t, fact, op.StartedAt); err != nil {
			return err
		}
	}
	return nil
}

func (o FactObserver) runningFor(ctx context.Context, t tx.Tx, playerID identity.PlayerID, at time.Time) (bool, error) {
	server, found, err := o.Servers.ServerTx(ctx, t, playerID)
	if err != nil {
		return false, err
	}
	if !found || !server.Valid() {
		return false, nil
	}
	return o.Store.HasRunningOccurrenceTx(ctx, t, server, at)
}

func (o FactObserver) append(ctx context.Context, t tx.Tx, fact objective.Fact, at time.Time) error {
	key, err := fact.Key()
	if err != nil {
		return err
	}
	_, err = o.Store.InsertPlayerFactTx(ctx, t, PlayerFactRow{
		PlayerID: fact.PlayerID, FactKey: key, Kind: fact.Kind,
		SourceDomain: fact.SourceDomain, SourceBusinessKey: fact.SourceBusinessKey,
		Delta: fact.Delta, Value: fact.Value, OccurredAt: at.UTC(),
	})
	return err
}
