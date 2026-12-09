package i5

import (
	"context"
	"errors"
	"strings"

	"gxb.local/backend/v2/internal/domain/economy"
	"gxb.local/backend/v2/internal/domain/grant"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/receipt"
	"gxb.local/backend/v2/internal/foundation/tx"
)

// ErrTemporalGrantAlreadySettled means the inner Grant entitlement already has
// terminal receipt evidence while the caller is trying to prepare a fresh
// temporal (and optional material) spend. Spending in this state would destroy
// exactly-once composition, so the seam fails closed.
var ErrTemporalGrantAlreadySettled = errors.New("temporal grant restoration already settled")

// TemporalGrantRequest is the mixed I5 composition for a caller that spends a
// regenerating resource (campaign energy), may also debit material, and
// settles a Grant. Cost and TemporalAmount may each be absent; Restoration is
// required. The seam exists so the whole lock union is taken before the first
// write: the 610 mail namespace never follows a 700+ economy lock (D-07).
type TemporalGrantRequest struct {
	Cost           MaterialCost
	TemporalKey    string
	TemporalAmount int64
	Restoration    grant.Plan
	// Options are forwarded to the Grant settlement unchanged.
	Options GrantTxOptions
}

// TemporalGrantResult contains only I5-owned effects. The caller persists its
// own rows and semantic receipt in the same transaction.
type TemporalGrantResult struct {
	Temporal economy.TemporalState
	Debit    MaterialDebitResult
	Grant    GrantResult
}

// PreparedTemporalGrant is intentionally opaque outside package i5. It is a
// closed D01 plan: Apply must not discover a new lock identity.
type PreparedTemporalGrant struct {
	playerID         identity.PlayerID
	actor            identity.ActorContext
	op               operation.Context
	request          TemporalGrantRequest
	contentRevision  string
	grantPreflight   grantPreflight
	grantIdentity    receipt.Identity
	grantFingerprint [32]byte
	debit            *MaterialDebitResult
	temporal         *preparedTemporalDebit
}

// TxTemporalGrant is the I5-owned Prepare/Apply seam for a mixed temporal
// debit and Grant. It never begins/commits/retries a transaction and exposes
// no Store, SQL or raw lock key.
type TxTemporalGrant interface {
	PrepareTemporalGrantTx(context.Context, tx.Tx, identity.ActorContext, TemporalGrantRequest, operation.Context) (*PreparedTemporalGrant, error)
	ApplyTemporalGrantTx(context.Context, tx.Tx, *PreparedTemporalGrant) (TemporalGrantResult, error)
}

var _ TxTemporalGrant = Service{}

func (r TemporalGrantRequest) hasCost() bool {
	return len(r.Cost.Scalars) > 0 || len(r.Cost.Stacks) > 0
}

func (r TemporalGrantRequest) hasTemporal() bool { return r.TemporalAmount > 0 }

func (r TemporalGrantRequest) validate() error {
	if r.TemporalAmount < 0 {
		return errors.New("temporal grant amount must not be negative")
	}
	if r.hasTemporal() && strings.TrimSpace(r.TemporalKey) == "" {
		return errors.New("temporal grant requires a resource key")
	}
	if !r.hasCost() && !r.hasTemporal() {
		return errors.New("temporal grant request has no debit")
	}
	return r.Restoration.Validate()
}

// PrepareTemporalGrantTx closes and acquires the complete I5 lock union --
// Grant plan, temporal owner suffix and optional material cost -- before any
// canonical mutation. Re-locking an identity already represented in the opaque
// plan is allowed; discovering a new identity later is not.
func (s Service) PrepareTemporalGrantTx(ctx context.Context, t tx.Tx, actor identity.ActorContext, req TemporalGrantRequest, op operation.Context) (*PreparedTemporalGrant, error) {
	if err := s.validate(); err != nil {
		return nil, err
	}
	if t == nil || !actor.PlayerID.Valid() {
		return nil, errors.New("temporal grant transaction/actor required")
	}
	if req.Restoration.PlayerID != actor.PlayerID {
		return nil, errors.New("temporal grant actor/player mismatch")
	}
	if err := req.validate(); err != nil {
		return nil, err
	}
	contentRevision, err := requireContentRevision(op)
	if err != nil {
		return nil, err
	}
	now := op.StartedAt.UTC()
	if now.IsZero() {
		return nil, errors.New("temporal grant requires operation time")
	}

	grantID, _, err := req.Restoration.ReceiptIdentities()
	if err != nil {
		return nil, err
	}
	grantFP, err := receiptFingerprintForGrant(req.Restoration)
	if err != nil {
		return nil, err
	}
	// Fail before acquiring debit locks when the nested entitlement already has
	// terminal evidence; I5 must never "skip grant but still spend".
	if _, ok, err := s.findGrantReceiptTx(ctx, t, req.Restoration, grantFP); err != nil {
		return nil, err
	} else if ok {
		return nil, ErrTemporalGrantAlreadySettled
	}

	debiter := MaterialCostDebiter{Store: s.Store, Content: s.Content}
	grantPF, err := s.preflightGrantTx(ctx, t, req.Restoration, contentRevision, grantPreflightOptions{AllowOverflowMail: req.Options.AllowOverflowMail}, now)
	if err != nil {
		return nil, err
	}
	union := make([]grantLockRequirement, 0, len(grantPF.Locks)+5)
	union = append(union, grantPF.Locks...)
	var costPF materialCostPreflight
	if req.hasCost() {
		costPF, err = debiter.preflightMaterialCostTx(ctx, t, actor.PlayerID, req.Cost, op)
		if err != nil {
			return nil, err
		}
		union = append(union, costPF.Locks...)
	}
	if req.hasTemporal() {
		temporalReqs, err := temporalDebitLockRequirements(actor.PlayerID, req.TemporalKey)
		if err != nil {
			return nil, err
		}
		union = append(union, temporalReqs...)
	}
	union, err = canonicalGrantLockRequirements(union)
	if err != nil {
		return nil, err
	}
	grantPF.Locks = union
	if err := s.acquireGrantLocksTx(ctx, t, actor.PlayerID, grantPF, now); err != nil {
		return nil, err
	}
	// A waiter may have observed no receipt before blocking and resume after a
	// winning transaction commits. Recheck while the complete union is held.
	if _, ok, err := s.findGrantReceiptTx(ctx, t, req.Restoration, grantFP); err != nil {
		return nil, err
	} else if ok {
		return nil, ErrTemporalGrantAlreadySettled
	}
	prepared := &PreparedTemporalGrant{
		playerID:         actor.PlayerID,
		actor:            actor,
		op:               op,
		request:          req,
		contentRevision:  contentRevision,
		grantPreflight:   grantPF,
		grantIdentity:    grantID,
		grantFingerprint: grantFP,
	}
	// Prepare the temporal shortfall first so a caller that previously debited
	// energy before material keeps answering the energy refusal.
	if req.hasTemporal() {
		temporal, err := s.prepareTemporalDebitTx(ctx, t, actor.PlayerID, req.TemporalKey, req.TemporalAmount, op)
		if err != nil {
			return nil, err
		}
		prepared.temporal = &temporal
	}
	if req.hasCost() {
		debit, err := debiter.prepareMaterialDebitStateTx(ctx, t, actor.PlayerID, costPF)
		if err != nil {
			return nil, err
		}
		prepared.debit = &debit
	}
	return prepared, nil
}

// ApplyTemporalGrantTx applies only the identities/effects closed by Prepare.
// Transaction rollback remains the atomicity boundary if any write or receipt
// persistence fails.
func (s Service) ApplyTemporalGrantTx(ctx context.Context, t tx.Tx, prepared *PreparedTemporalGrant) (TemporalGrantResult, error) {
	if err := s.validate(); err != nil {
		return TemporalGrantResult{}, err
	}
	if t == nil || prepared == nil || !prepared.playerID.Valid() {
		return TemporalGrantResult{}, errors.New("prepared temporal grant required")
	}
	// Defensive same-transaction replay check before the first write.
	if _, ok, err := s.findGrantReceiptTx(ctx, t, prepared.request.Restoration, prepared.grantFingerprint); err != nil {
		return TemporalGrantResult{}, err
	} else if ok {
		return TemporalGrantResult{}, ErrTemporalGrantAlreadySettled
	}
	var result TemporalGrantResult
	// Temporal first keeps the caller's historical energy-before-material write
	// order; Prepare already holds every lock either write needs.
	if prepared.temporal != nil {
		state, err := s.applyPreparedTemporalDebitTx(ctx, t, *prepared.temporal)
		if err != nil {
			return TemporalGrantResult{}, err
		}
		result.Temporal = state
	}
	if prepared.debit != nil {
		debiter := MaterialCostDebiter{Store: s.Store, Content: s.Content}
		if err := debiter.applyPreparedMaterialDebitTx(ctx, t, *prepared.debit); err != nil {
			return TemporalGrantResult{}, err
		}
		result.Debit = *prepared.debit
	}
	granted, err := s.applyPreparedGrantTx(ctx, t, prepared.actor, prepared.request.Restoration, prepared.op, prepared.request.Options, prepared.contentRevision, prepared.grantPreflight, prepared.grantIdentity, prepared.grantFingerprint)
	if err != nil {
		return TemporalGrantResult{}, err
	}
	result.Grant = granted
	return result, nil
}
