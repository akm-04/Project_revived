package i5

import (
	"context"
	"errors"
	"time"

	"gxb.local/backend/v2/internal/domain/economy"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/lockkey"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/tx"
)

// TxTemporalDebiter spends a regenerating resource (campaign energy) inside the caller's transaction (I9_MODE_FRAMEWORK_V1 F9).
// The caller owns the transaction and the semantic receipt. TemporalBalanceTx is the admission preview (F6): it locks and
// materializes the balance at the operation instant without changing it.
type TxTemporalDebiter interface {
	DebitTemporalTx(context.Context, tx.Tx, identity.PlayerID, string, int64, operation.Context) (economy.TemporalState, error)
	TemporalBalanceTx(context.Context, tx.Tx, identity.PlayerID, string, operation.Context) (int64, error)
}

// preparedTemporalDebit is one computed temporal debit under its already-taken
// owner locks. Apply is the only writer.
type preparedTemporalDebit struct {
	playerID identity.PlayerID
	key      string
	amount   int64
	now      time.Time
	next     economy.TemporalState
	ledger   *occultLedger
}

func (s Service) DebitTemporalTx(ctx context.Context, t tx.Tx, pid identity.PlayerID, key string, amount int64, op operation.Context) (economy.TemporalState, error) {
	prepared, err := s.prepareTemporalDebitTx(ctx, t, pid, key, amount, op)
	if err != nil {
		return economy.TemporalState{}, err
	}
	return s.applyPreparedTemporalDebitTx(ctx, t, prepared)
}

// prepareTemporalDebitTx takes the frozen owner suffix (700 -> 710 -> 720 ->
// 721) and computes the next state without writing it, so a mixed caller can
// close every lock before its first mutation.
func (s Service) prepareTemporalDebitTx(ctx context.Context, t tx.Tx, pid identity.PlayerID, key string, amount int64, op operation.Context) (preparedTemporalDebit, error) {
	if amount <= 0 {
		return preparedTemporalDebit{}, errors.New("invalid temporal debit")
	}
	var ledger *occultLedger
	if key == EnergyKey {
		// Occult tickets accrue from every energy debit and only from here; the
		// scalar rows (720) lock before the energy row (721).
		locked, err := s.lockOccultLedgerTx(ctx, t, pid, op)
		if err != nil {
			return preparedTemporalDebit{}, err
		}
		ledger = &locked
	}
	state, policy, now, err := s.lockTemporalTx(ctx, t, pid, key, op)
	if err != nil {
		return preparedTemporalDebit{}, err
	}
	next, err := s.prepareTemporalDebitState(state, amount, now, policy)
	if err != nil {
		return preparedTemporalDebit{}, err
	}
	return preparedTemporalDebit{playerID: pid, key: key, amount: amount, now: now, next: next, ledger: ledger}, nil
}

func (s Service) applyPreparedTemporalDebitTx(ctx context.Context, t tx.Tx, prepared preparedTemporalDebit) (economy.TemporalState, error) {
	if err := s.Store.SaveTemporalTx(ctx, t, prepared.next); err != nil {
		return economy.TemporalState{}, err
	}
	// Same 721-locked transaction: record the debit only, never regen or a grant.
	if err := s.Store.AppendTemporalSpendTx(ctx, t, prepared.playerID, prepared.key, prepared.now, prepared.amount, prepared.next.StateVersion); err != nil {
		return economy.TemporalState{}, err
	}
	if prepared.ledger == nil {
		return prepared.next, nil
	}
	if err := s.saveOccultLedgerTx(ctx, t, *prepared.ledger, prepared.amount, prepared.now); err != nil {
		return economy.TemporalState{}, err
	}
	// Rank 723: only this seam credits guild activity (I9_GUILD_ACTIVITY_V1 C1, C2).
	return prepared.next, s.Store.AppendGuildActivityDayTx(ctx, t, prepared.playerID, prepared.now, prepared.amount)
}

// temporalDebitLockRequirements is the exact canonical requirement set that
// prepareTemporalDebitTx takes (I5 ranks 700/710/720/721), so a mixed
// debit-and-grant caller can plan the union before its first mutation.
func temporalDebitLockRequirements(pid identity.PlayerID, key string) ([]grantLockRequirement, error) {
	reqs := make([]grantLockRequirement, 0, 5)
	if err := appendGrantLock(&reqs, grantLockRankEconomyOwner, "i5.economy-owner", lockkey.Int64(int64(pid)), grantLockEconomyOwner, "", 0, 0); err != nil {
		return nil, err
	}
	if err := appendGrantLock(&reqs, grantLockRankProgression, "i5.progression", lockkey.Int64(int64(pid)), grantLockProgression, "", 0, 0); err != nil {
		return nil, err
	}
	if key == EnergyKey {
		for _, resourceKey := range []string{OccultTicketKey, occultEnergyProgressKey} {
			if err := appendGrantLock(&reqs, grantLockRankScalar, "i5.scalar", grantChildIdentity(pid, resourceKey), grantLockScalar, resourceKey, 0, 0); err != nil {
				return nil, err
			}
		}
	}
	if err := appendGrantLock(&reqs, grantLockRankTemporal, "i5.temporal", grantChildIdentity(pid, key), grantLockTemporal, key, 0, 0); err != nil {
		return nil, err
	}
	return reqs, nil
}

func (s Service) TemporalBalanceTx(ctx context.Context, t tx.Tx, pid identity.PlayerID, key string, op operation.Context) (int64, error) {
	state, policy, now, err := s.lockTemporalTx(ctx, t, pid, key, op)
	if err != nil {
		return 0, err
	}
	materialized, err := state.Materialize(now, policy)
	return materialized.Amount, err
}

func (s Service) prepareTemporalDebitState(state economy.TemporalState, amount int64, now time.Time, policy economy.TemporalPolicy) (economy.TemporalState, error) {
	return state.Debit(amount, now, policy)
}

func (s Service) lockTemporalTx(ctx context.Context, t tx.Tx, pid identity.PlayerID, key string, op operation.Context) (economy.TemporalState, economy.TemporalPolicy, time.Time, error) {
	if s.Store == nil || s.Content == nil || t == nil || !pid.Valid() || key == "" || op.StartedAt.IsZero() {
		return economy.TemporalState{}, economy.TemporalPolicy{}, time.Time{}, errors.New("invalid temporal access")
	}
	revision, err := requireContentRevision(op)
	if err != nil {
		return economy.TemporalState{}, economy.TemporalPolicy{}, time.Time{}, err
	}
	now := op.StartedAt.UTC()
	// Frozen R5 ordering: owner 700, progression 710, temporal 721.
	if err := s.Store.LockEconomyOwnerTx(ctx, t, pid); err != nil {
		return economy.TemporalState{}, economy.TemporalPolicy{}, now, err
	}
	progression, err := s.Store.LockProgressionTx(ctx, t, pid)
	if err != nil {
		return economy.TemporalState{}, economy.TemporalPolicy{}, now, err
	}
	state, exists, err := s.Store.LockTemporalTx(ctx, t, pid, key)
	if err != nil {
		return economy.TemporalState{}, economy.TemporalPolicy{}, now, err
	}
	if !exists {
		return economy.TemporalState{}, economy.TemporalPolicy{}, now, economy.ErrUnknownResource
	}
	if state.ContentRevision != revision {
		return economy.TemporalState{}, economy.TemporalPolicy{}, now, ErrContentRevisionConflict
	}
	policy, err := s.temporalPolicyAtTx(ctx, t, pid, key, revision, progression.Level, now)
	return state, policy, now, err
}

var _ TxTemporalDebiter = Service{}
