package events

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sort"
	"time"

	"gxb.local/backend/v2/internal/application/generation"
	"gxb.local/backend/v2/internal/application/playerroot"
	domainevents "gxb.local/backend/v2/internal/domain/events"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/policy"
	"gxb.local/backend/v2/internal/foundation/receipt"
	"gxb.local/backend/v2/internal/foundation/tx"
)

const (
	mutationActionClaim = "claim"
)

// errReceiptReplayCollision aborts the current attempt after a matching receipt
// insert collision; it is never retried and never returned to a caller.
var errReceiptReplayCollision = errors.New("events: receipt replay collision")

// MutationScope is the exact, immutable-by-convention context of one opt-in
// event mutation: the caller transaction, the locked occurrence, its exact
// definition revision and pinned content, and the content-bound grant
// operation. It exposes no commit or transaction creation authority.
type MutationScope struct {
	Tx              tx.Tx
	Actor           identity.ActorContext
	TimedOperation  generation.TimedOperation
	Occurrence      domainevents.Occurrence
	Definition      DefinitionRecord
	ContentRevision string
	GrantOperation  operation.Context
}

// MutationRequest is one compiled family action. Action, schema and policy
// version come from registered module code, never from a client parameter.
type MutationRequest struct {
	ActivityID    int64
	Action        string
	Parameters    json.RawMessage
	ResultSchema  string
	PolicyVersion string
}

// MutationBody applies one family's rules inside the runner's transaction and
// returns the terminal application snapshot.
type MutationBody func(context.Context, MutationScope) (json.RawMessage, error)

// DefinitionReader is the narrow read-only port an exact definition load
// needs; the store and the runtime both satisfy it.
type DefinitionReader interface {
	DefinitionTx(context.Context, tx.Queryer, int64, int64) (*DefinitionRecord, error)
}

// MutationEvents is the narrow events-owner port the runtime reads while it
// establishes the exact occurrence and definition context.
type MutationEvents interface {
	ClaimOccurrenceTx(context.Context, tx.Queryer, int64, int64, time.Time) (*domainevents.Occurrence, error)
	LockOccurrenceSharedTx(context.Context, tx.Tx, int64) (*domainevents.Occurrence, error)
	DefinitionTx(context.Context, tx.Queryer, int64, int64) (*DefinitionRecord, error)
}

// MutationRunner owns the shared ordering of an opt-in event mutation: exact
// receipt replay before eligibility, exact definition/content context, one
// atomic receipt with the family's effects and UNKNOWN-COMMIT reconciliation.
// It owns no price, odds, progress or shop rule.
type MutationRunner struct {
	Timed       generation.TimedRunner
	Events      MutationEvents
	Fence       ActorFence
	Players     playerroot.TxLocker
	Receipts    receipt.Store
	ReceiptRead receipt.Reader
	Modules     Modules
}

func (runner MutationRunner) ready() bool {
	return runner.Timed.Runner.DB != nil && runner.Timed.Binder.Time != nil && runner.Events != nil &&
		runner.Fence != nil && runner.Players != nil && runner.Receipts != nil && runner.ReceiptRead != nil &&
		len(runner.Modules.byID) > 0
}

// Run executes one compiled mutation. Every retry reuses the same bound
// decision time and fingerprint; a matching receipt answers before any
// occurrence, definition or content read.
func (runner MutationRunner) Run(ctx context.Context, actor identity.ActorContext, op operation.Context, request MutationRequest, body MutationBody) (json.RawMessage, error) {
	if !runner.ready() || body == nil || !actor.PlayerID.Valid() || !actor.LogicalServerID.Valid() ||
		op.ID.IsZero() || op.StartedAt.IsZero() || request.ActivityID <= 0 || request.Action == "" ||
		request.ResultSchema == "" || request.PolicyVersion == "" {
		return nil, ErrUnavailable
	}
	parameters, err := canonicalJSONObject(request.Parameters)
	if err != nil {
		return nil, fmt.Errorf("events: mutation parameters: %w", err)
	}
	fingerprint, err := mutationFingerprint(actor, request, parameters)
	if err != nil {
		return nil, err
	}
	receiptIdentity := receipt.Identity{OwnerKind: "player", OwnerKey: fmt.Sprintf("%d", int64(actor.PlayerID)), Domain: "events", Operation: request.Action, SemanticKey: op.ID.String()}

	var out json.RawMessage
	_, result, err := runner.Timed.Run(ctx, op, ClaimProfile(), tx.Options{Isolation: tx.Serializable}, ClaimRetry(),
		timedReceipt{receipt.Resolver{Reader: runner.ReceiptRead, Identity: receiptIdentity, Fingerprint: fingerprint}},
		func(c context.Context, scope generation.TimedScope) error {
			out = nil
			at := scope.Operation.DecisionAt()
			if err := runner.Fence.FenceActorTx(c, scope.Tx, actor, at); err != nil {
				return err
			}
			roots, err := runner.Players.LockPlayerRootsTx(c, scope.Tx, actor.LogicalServerID, []identity.PlayerID{actor.PlayerID})
			if err != nil {
				return err
			}
			if len(roots) != 1 {
				return claimRejected("the canonical player root is unavailable")
			}
			stored, found, err := runner.Receipts.FindTx(c, scope.Tx, receiptIdentity)
			if err != nil {
				return err
			}
			if found {
				replay, err := replayReceipt(stored, receiptIdentity, fingerprint, request.ResultSchema)
				if err != nil {
					return err
				}
				out = replay
				return nil
			}
			occurrence, err := runner.Events.ClaimOccurrenceTx(c, scope.Tx, int64(actor.LogicalServerID), request.ActivityID, at)
			if err != nil {
				return err
			}
			if occurrence == nil {
				return claimRejected("the activity is not running on this server")
			}
			locked, err := runner.Events.LockOccurrenceSharedTx(c, scope.Tx, occurrence.ID)
			if err != nil {
				return err
			}
			if locked == nil {
				return claimRejected("the activity is not running on this server")
			}
			definition, err := runner.exactDefinition(c, scope.Tx, locked.ActivityID, locked.DefinitionRevision)
			if err != nil {
				return err
			}
			grantOperation, err := bindGrantContent(scope.Operation.Operation(), definition.ContentRevision)
			if err != nil {
				return err
			}
			snapshot, err := body(c, MutationScope{
				Tx: scope.Tx, Actor: actor, TimedOperation: scope.Operation, Occurrence: *locked,
				Definition: *definition, ContentRevision: definition.ContentRevision, GrantOperation: grantOperation,
			})
			if err != nil {
				return err
			}
			if len(snapshot) == 0 || !json.Valid(snapshot) {
				return errors.New("events: mutation body returned no valid application snapshot")
			}
			record, err := receipt.New(grantOperation, receiptIdentity, request.PolicyVersion, request.ResultSchema, snapshot, fingerprint)
			if err != nil {
				return err
			}
			record.PolicyVersion = request.PolicyVersion
			record.ActorAccountUID = string(actor.AccountUID)
			record.ContextID = actor.ContextID.UUID()
			put, err := runner.Receipts.PutTx(c, scope.Tx, record)
			if err != nil {
				return err
			}
			if !put.Inserted {
				return receiptCollision(put.Receipt, receiptIdentity, fingerprint, request.ResultSchema, snapshot)
			}
			out = append(json.RawMessage(nil), snapshot...)
			return nil
		})
	if errors.Is(err, errReceiptReplayCollision) {
		stored, found, readErr := runner.ReceiptRead.Find(ctx, receiptIdentity)
		if readErr != nil {
			return nil, readErr
		}
		if !found {
			return nil, errors.New("events: replay receipt disappeared after the collision rollback")
		}
		return replayReceipt(stored, receiptIdentity, fingerprint, request.ResultSchema)
	}
	if err != nil {
		return nil, err
	}
	if result.Reconciled {
		stored, ok := result.Evidence.(receipt.Receipt)
		if !ok {
			return nil, ErrUnavailable
		}
		return replayReceipt(stored, receiptIdentity, fingerprint, request.ResultSchema)
	}
	return out, nil
}

// exactDefinition loads one stored revision for the mutation runtime.
func (runner MutationRunner) exactDefinition(ctx context.Context, query tx.Queryer, activityID, revision int64) (*DefinitionRecord, error) {
	return ExactDefinitionTx(ctx, query, runner.Events, runner.Modules, activityID, revision)
}

// ExactDefinitionTx loads one stored revision by its exact number. It never
// falls back to a latest or active revision and performs no write, claim insert
// or time advancement, so read-only callers share the mutation runtime's pin
// and catalogue checks instead of duplicating them.
func ExactDefinitionTx(ctx context.Context, query tx.Queryer, store DefinitionReader, modules Modules, activityID, revision int64) (*DefinitionRecord, error) {
	if store == nil || query == nil {
		return nil, ErrUnavailable
	}
	if revision <= 0 {
		return nil, claimRejected("the occurrence carries no definition revision")
	}
	record, err := store.DefinitionTx(ctx, query, activityID, revision)
	if err != nil {
		return nil, err
	}
	if record == nil {
		return nil, claimRejected("the definition revision is unavailable")
	}
	catalogue := modules.Catalogue(activityID)
	if catalogue == nil {
		return nil, claimRejected("the activity has no pinned catalogue capability")
	}
	if record.ContentRevision == "" {
		return nil, claimRejected("the definition has no pinned catalogue content")
	}
	if err := catalogue.CheckCatalogueTx(ctx, query, activityID, record.ContentRevision); err != nil {
		if errors.Is(err, ErrCatalogueMissing) {
			return nil, claimRejected("the pinned catalogue content is unavailable")
		}
		return nil, err
	}
	return record, nil
}

// bindGrantContent adds the stored definition pin to a value copy of the
// operation. It never replaces an existing pin.
func bindGrantContent(op operation.Context, pin string) (operation.Context, error) {
	if pin == "" {
		return operation.Context{}, claimRejected("the definition has no pinned catalogue content")
	}
	if current, bound := op.Policies.Get("content"); bound {
		if current != pin {
			return operation.Context{}, claimRejected("the operation content pin does not match the definition pin")
		}
		return op, nil
	}
	policies, err := policy.NewSet(append(op.Policies.Refs(), policy.Ref{Name: "content", Version: pin})...)
	if err != nil {
		return operation.Context{}, err
	}
	op.Policies = policies
	return op, nil
}

func replayReceipt(stored receipt.Receipt, identity receipt.Identity, fingerprint [32]byte, schema string) (json.RawMessage, error) {
	if stored.RequestFingerprint != fingerprint {
		return nil, &receipt.ConflictError{Identity: identity}
	}
	if stored.ResultSchema != schema {
		return nil, fmt.Errorf("events: stored receipt schema %q does not match %q", stored.ResultSchema, schema)
	}
	if len(stored.ResultPayload) == 0 || !json.Valid(stored.ResultPayload) {
		return nil, errors.New("events: stored receipt payload is not valid JSON")
	}
	return append(json.RawMessage(nil), stored.ResultPayload...), nil
}

func receiptCollision(stored receipt.Receipt, identity receipt.Identity, fingerprint [32]byte, schema string, snapshot json.RawMessage) error {
	if stored.RequestFingerprint != fingerprint || stored.ResultSchema != schema {
		return &receipt.ConflictError{Identity: identity}
	}
	equal, err := canonicalJSONEqual(stored.ResultPayload, snapshot)
	if err != nil {
		return err
	}
	if !equal {
		return &receipt.ConflictError{Identity: identity}
	}
	return errReceiptReplayCollision
}

func mutationFingerprint(actor identity.ActorContext, request MutationRequest, parameters json.RawMessage) ([32]byte, error) {
	return receipt.FingerprintRequest(struct {
		PlayerID        int64
		LogicalServerID int64
		ActivityID      int64
		Action          string
		Parameters      []byte
	}{int64(actor.PlayerID), int64(actor.LogicalServerID), request.ActivityID, request.Action, parameters})
}

// canonicalJSONObject renders one JSON object with sorted keys and exact
// number literals; trailing data and non-object values are refused.
func canonicalJSONObject(raw json.RawMessage) ([]byte, error) {
	value, err := decodeJSONValue(raw)
	if err != nil {
		return nil, err
	}
	if _, ok := value.(map[string]any); !ok {
		return nil, errors.New("parameters must be a JSON object")
	}
	var out bytes.Buffer
	if err := writeCanonicalJSON(&out, value); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

// canonicalJSONValue renders any single valid JSON value with sorted keys and
// exact number literals; trailing data and empty input are refused.
func canonicalJSONValue(raw json.RawMessage) ([]byte, error) {
	value, err := decodeJSONValue(raw)
	if err != nil {
		return nil, err
	}
	var out bytes.Buffer
	if err := writeCanonicalJSON(&out, value); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

func decodeJSONValue(raw json.RawMessage) (any, error) {
	if len(raw) == 0 {
		return nil, errors.New("empty JSON value")
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	var value any
	if err := decoder.Decode(&value); err != nil {
		return nil, err
	}
	if _, err := decoder.Token(); !errors.Is(err, io.EOF) {
		return nil, errors.New("trailing data after JSON value")
	}
	return value, nil
}

func canonicalJSONEqual(left, right json.RawMessage) (bool, error) {
	first, err := canonicalJSONValue(left)
	if err != nil {
		return false, err
	}
	second, err := canonicalJSONValue(right)
	if err != nil {
		return false, err
	}
	return bytes.Equal(first, second), nil
}

func writeCanonicalJSON(out *bytes.Buffer, value any) error {
	switch typed := value.(type) {
	case nil:
		out.WriteString("null")
	case bool:
		if typed {
			out.WriteString("true")
		} else {
			out.WriteString("false")
		}
	case json.Number:
		out.WriteString(typed.String())
	case string:
		encoded, err := json.Marshal(typed)
		if err != nil {
			return err
		}
		out.Write(encoded)
	case []any:
		out.WriteByte('[')
		for index, element := range typed {
			if index > 0 {
				out.WriteByte(',')
			}
			if err := writeCanonicalJSON(out, element); err != nil {
				return err
			}
		}
		out.WriteByte(']')
	case map[string]any:
		keys := make([]string, 0, len(typed))
		for key := range typed {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		out.WriteByte('{')
		for index, key := range keys {
			if index > 0 {
				out.WriteByte(',')
			}
			encoded, err := json.Marshal(key)
			if err != nil {
				return err
			}
			out.Write(encoded)
			out.WriteByte(':')
			if err := writeCanonicalJSON(out, typed[key]); err != nil {
				return err
			}
		}
		out.WriteByte('}')
	default:
		return fmt.Errorf("events: unsupported canonical JSON value %T", value)
	}
	return nil
}

type timedReceipt struct{ receipt.Resolver }

func (resolver timedReceipt) ResolveTimed(ctx context.Context, request generation.TimedResolutionRequest) (tx.Resolution, error) {
	return resolver.Resolve(ctx, tx.ResolutionRequest{Operation: request.Operation.Operation(), CommitError: request.CommitError, Attempt: request.Attempt})
}
