package i5

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"

	"gxb.local/backend/v2/internal/domain/economy"
	"gxb.local/backend/v2/internal/domain/grant"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/receipt"
	"gxb.local/backend/v2/internal/foundation/tx"
)

var ErrStackAdjustmentOverflowRequiresGrant = errors.New("positive stack adjustment overflow requires Grant settlement")

type StackOwnerAdjustmentResult struct {
	ReceiptID       string `json:"receipt_id"`
	ItemID          int64  `json:"item_id"`
	Delta           int64  `json:"delta"`
	BeforeQuantity  int64  `json:"before_quantity"`
	AfterQuantity   int64  `json:"after_quantity"`
	Deleted         bool   `json:"deleted"`
	ContentRevision string `json:"content_revision"`
}

// StackAdjusterTx is the caller-transaction form of the signed stack owner
// command. The caller owns actor admission, the transaction and the semantic
// key; the receipt, lock order and retained-stack fence stay the owner's.
type StackAdjusterTx interface {
	AdjustStackTx(context.Context, tx.Tx, identity.ActorContext, grant.SourceIdentity, int64, int64, operation.Context) (StackOwnerAdjustmentResult, error)
}

// AdjustStack is the canonical signed stack-owner command. It is deliberately
// separate from positive-only Grant settlement: consumption has its own
// semantic identity and receipt, so delete/recreate races never use row
// existence as replay proof.
func (s Service) AdjustStack(ctx context.Context, actor identity.ActorContext, source grant.SourceIdentity, itemID, delta int64, op operation.Context) (StackOwnerAdjustmentResult, error) {
	if err := s.validate(); err != nil {
		return StackOwnerAdjustmentResult{}, err
	}
	if !actor.PlayerID.Valid() || itemID <= 0 || op.StartedAt.IsZero() {
		return StackOwnerAdjustmentResult{}, errors.New("invalid stack adjustment command")
	}
	if err := source.Validate(); err != nil {
		return StackOwnerAdjustmentResult{}, err
	}
	id, fp, err := stackAdjustmentIdentity(actor, source, itemID, delta)
	if err != nil {
		return StackOwnerAdjustmentResult{}, err
	}
	boundOp := op
	var out StackOwnerAdjustmentResult
	resolver := receipt.Resolver{Reader: s.ReceiptRead, Identity: id, Fingerprint: fp}
	res, err := s.Runner.Run(ctx, op, s.profile(), tx.Options{Isolation: tx.Serializable}, tx.RetryPolicy{MaxAttempts: 3, RetryDefiniteAbort: true, AllowReplayAfterAuthoritativeNegative: true}, resolver, func(txctx context.Context, scope tx.Scope) error {
		if err := s.Store.FenceActorTx(txctx, scope.Tx, actor, op.StartedAt); err != nil {
			return err
		}
		result, prepared, err := s.adjustStackTx(txctx, scope.Tx, actor, source, itemID, delta, boundOp, id, fp)
		if err != nil {
			return err
		}
		out, boundOp = result, prepared
		return nil
	})
	if err != nil {
		return StackOwnerAdjustmentResult{}, err
	}
	if res.Reconciled {
		if r, ok := res.Evidence.(receipt.Receipt); ok {
			if err := decodeStackAdjustmentReceipt(r, &out); err != nil {
				return StackOwnerAdjustmentResult{}, err
			}
		}
	}
	return out, nil
}

// AdjustStackTx applies the same signed stack command inside a caller-owned
// transaction. The caller owns actor admission; this method takes the owner
// and stack locks, keeps the receipt fingerprint and the retained-stack fence,
// and never begins, commits or retries a transaction.
func (s Service) AdjustStackTx(ctx context.Context, transaction tx.Tx, actor identity.ActorContext, source grant.SourceIdentity, itemID, delta int64, op operation.Context) (StackOwnerAdjustmentResult, error) {
	if err := s.validate(); err != nil {
		return StackOwnerAdjustmentResult{}, err
	}
	if transaction == nil || !actor.PlayerID.Valid() || itemID <= 0 || op.StartedAt.IsZero() {
		return StackOwnerAdjustmentResult{}, errors.New("invalid stack adjustment transaction")
	}
	if err := source.Validate(); err != nil {
		return StackOwnerAdjustmentResult{}, err
	}
	id, fp, err := stackAdjustmentIdentity(actor, source, itemID, delta)
	if err != nil {
		return StackOwnerAdjustmentResult{}, err
	}
	out, _, err := s.adjustStackTx(ctx, transaction, actor, source, itemID, delta, op, id, fp)
	return out, err
}

func stackAdjustmentIdentity(actor identity.ActorContext, source grant.SourceIdentity, itemID, delta int64) (receipt.Identity, [32]byte, error) {
	semantic := source.SemanticKey() + ":" + strconv.FormatInt(itemID, 10)
	id := receipt.Identity{OwnerKind: "player", OwnerKey: strconv.FormatInt(int64(actor.PlayerID), 10), Domain: "stack", Operation: "adjust", SemanticKey: semantic}
	fp, err := receipt.FingerprintRequest(map[string]any{"source": source, "item_id": itemID, "delta": delta})
	return id, fp, err
}

func (s Service) adjustStackTx(ctx context.Context, transaction tx.Tx, actor identity.ActorContext, source grant.SourceIdentity, itemID, delta int64, op operation.Context, id receipt.Identity, fp [32]byte) (StackOwnerAdjustmentResult, operation.Context, error) {
	var out StackOwnerAdjustmentResult
	if prior, ok, err := s.Receipts.FindTx(ctx, transaction, id); err != nil {
		return StackOwnerAdjustmentResult{}, op, err
	} else if ok {
		if !bytes.Equal(prior.RequestFingerprint[:], fp[:]) {
			return StackOwnerAdjustmentResult{}, op, &receipt.ConflictError{Identity: id}
		}
		if err := decodeStackAdjustmentReceipt(prior, &out); err != nil {
			return StackOwnerAdjustmentResult{}, op, err
		}
		return out, op, nil
	}
	boundOp, err := s.bindActiveContentTx(ctx, transaction, op)
	if err != nil {
		return StackOwnerAdjustmentResult{}, op, err
	}
	revision, err := requireContentRevision(boundOp)
	if err != nil {
		return StackOwnerAdjustmentResult{}, boundOp, err
	}
	policy, err := s.Content.ResolveResourceTx(ctx, transaction, revision, grant.Line{Kind: grant.StackItem, ItemID: itemID, Amount: 1})
	if err != nil || policy.Stack == nil {
		if err == nil {
			err = economy.ErrUnknownResource
		}
		return StackOwnerAdjustmentResult{}, boundOp, err
	}
	// D01/frozen R5 lock order: owner 700 before stack 722.
	if err := s.Store.LockEconomyOwnerTx(ctx, transaction, actor.PlayerID); err != nil {
		return StackOwnerAdjustmentResult{}, boundOp, err
	}
	state, exists, err := s.Store.LockStackTx(ctx, transaction, actor.PlayerID, itemID, op.StartedAt.UTC())
	if err != nil {
		return StackOwnerAdjustmentResult{}, boundOp, err
	}
	before := int64(0)
	if exists {
		before = state.Quantity
	} else {
		if delta < 0 {
			return StackOwnerAdjustmentResult{}, boundOp, stackBalanceError(itemID, 0, -delta)
		}
		state = economy.StackState{PlayerID: actor.PlayerID, ItemID: itemID, Quantity: 0, StateVersion: 1, AcquiredAt: op.StartedAt.UTC(), UpdatedAt: op.StartedAt.UTC()}
	}
	planned := economy.StackCreditResult{State: state}
	if delta != 0 {
		planned, err = state.PlanAdjustment(delta, *policy.Stack, op.StartedAt.UTC())
		if err != nil {
			if errors.Is(err, economy.ErrInsufficientBalance) {
				return StackOwnerAdjustmentResult{}, boundOp, stackBalanceError(itemID, before, -delta)
			}
			return StackOwnerAdjustmentResult{}, boundOp, err
		}
		if delta > 0 && planned.Overflow > 0 {
			return StackOwnerAdjustmentResult{}, boundOp, ErrStackAdjustmentOverflowRequiresGrant
		}
	}
	after := planned.State.Quantity
	deleted := exists && delta != 0 && after == 0
	switch {
	case deleted:
		if err := s.Store.DeleteStackTx(ctx, transaction, planned.State); err != nil {
			return StackOwnerAdjustmentResult{}, boundOp, err
		}
	case delta != 0 && after > 0:
		if err := s.Store.SaveStackTx(ctx, transaction, planned.State, exists); err != nil {
			return StackOwnerAdjustmentResult{}, boundOp, err
		}
	}
	rr, err := receipt.New(boundOp, id, "I5_STACK_ADJUST", "gxb.i5.stack-adjust.v1", json.RawMessage(`{"pending":true}`), fp)
	if err != nil {
		return StackOwnerAdjustmentResult{}, boundOp, err
	}
	out = StackOwnerAdjustmentResult{ReceiptID: rr.ID.String(), ItemID: itemID, Delta: delta, BeforeQuantity: before, AfterQuantity: after, Deleted: deleted, ContentRevision: revision}
	raw, err := json.Marshal(out)
	if err != nil {
		return StackOwnerAdjustmentResult{}, boundOp, err
	}
	rr.ResultPayload = raw
	rr.PolicyVersion = source.PolicyVersion
	rr.ActorAccountUID = string(actor.AccountUID)
	rr.ContextID = actor.ContextID.UUID()
	put, err := s.Receipts.PutTx(ctx, transaction, rr)
	if err != nil {
		return StackOwnerAdjustmentResult{}, boundOp, err
	}
	if !put.Inserted {
		if err := decodeStackAdjustmentReceipt(put.Receipt, &out); err != nil {
			return StackOwnerAdjustmentResult{}, boundOp, err
		}
	}
	return out, boundOp, nil
}

func stackBalanceError(itemID, held, asked int64) error {
	return &economy.InsufficientBalanceError{ResourceKey: "stack_item:" + strconv.FormatInt(itemID, 10), Held: held, Asked: asked}
}

func decodeStackAdjustmentReceipt(r receipt.Receipt, out *StackOwnerAdjustmentResult) error {
	if r.ResultSchema != "gxb.i5.stack-adjust.v1" {
		return fmt.Errorf("unsupported stack adjustment receipt schema %q", r.ResultSchema)
	}
	return json.Unmarshal(r.ResultPayload, out)
}
