package spirit

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	gen "gxb.local/backend/v2/internal/application/generation"
	i5 "gxb.local/backend/v2/internal/application/i5"
	"gxb.local/backend/v2/internal/application/playerroot"
	"gxb.local/backend/v2/internal/domain/character"
	"gxb.local/backend/v2/internal/domain/economy"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/domain/player"
	spirit "gxb.local/backend/v2/internal/domain/spirit"
	"gxb.local/backend/v2/internal/foundation/ids"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/policy"
	"gxb.local/backend/v2/internal/foundation/receipt"
	"gxb.local/backend/v2/internal/foundation/tx"
	"io"
	"sort"
	"strings"
	"unicode/utf8"

	"strconv"
	"time"
)

const LifecyclePolicy = "SPIRIT_INPUT_LIFECYCLE_V2"
const ResultSchema = "gxb.spirit.command.v1"
const (
	Enhance = "HUNQI_ENHANCE"
	Lock    = "HUNQI_LOCK"
	Unlock  = "HUNQI_UNLOCK"
	Equip   = "HUNQI_EQUIP"
	AllOff  = "HUNQI_ONE_KEY_UNEQUIP"
	Save    = "HUNQI_SAVE_COLLOCATION"
	Delete  = "DEL_COLLOCATION"
	Apply   = "APPLY_COLLOCATION"
)

var ErrUnavailable = errors.New("spirit: unavailable or unresolved admission")
var ErrStale = errors.New("spirit: stale time")
var ErrRetired = errors.New("spirit: Hero no longer live")
var ErrActor = errors.New("spirit: actor retired")
var ErrRejected = errors.New("spirit: command rejected")
var ErrProof = errors.New("spirit: invalid retained proof")

type Command struct {
	Family                                   string
	PartnerID, SpiritID, Position, ProgramID int64
	SpiritIDs                                []int64
	Name                                     string
	Slots                                    [6]int64
}

func (c Command) Validate() error {
	for _, v := range append([]int64{c.PartnerID, c.SpiritID, c.Position, c.ProgramID}, c.SpiritIDs...) {
		if v < 0 || v > spirit.MaxID {
			return spirit.ErrInvalid
		}
	}
	switch c.Family {
	case Enhance:
		if c.SpiritID <= 0 || len(c.SpiritIDs) == 0 {
			return spirit.ErrInvalid
		}
		seen := map[int64]bool{}
		for _, id := range c.SpiritIDs {
			if id <= 0 || id == c.SpiritID || seen[id] {
				return spirit.ErrInvalid
			}
			seen[id] = true
		}
	case Lock, Unlock:
		if c.SpiritID <= 0 {
			return spirit.ErrInvalid
		}
	case Equip:
		if c.PartnerID <= 0 || c.Position < 1 || c.Position > 6 {
			return spirit.ErrInvalid
		}
	case AllOff:
		if c.PartnerID <= 0 {
			return spirit.ErrInvalid
		}
	case Save:
		if strings.TrimSpace(c.Name) != c.Name || utf8.RuneCountInString(c.Name) < 1 || utf8.RuneCountInString(c.Name) > 10 || !utf8.ValidString(c.Name) {
			return spirit.ErrInvalid
		}
		seen := map[int64]bool{}
		for _, id := range c.Slots {
			if id < 0 || id > spirit.MaxID || id > 0 && seen[id] {
				return spirit.ErrInvalid
			}
			if id > 0 {
				seen[id] = true
			}
		}
		if len(seen) == 0 {
			return spirit.ErrInvalid
		}
	case Delete:
		if c.ProgramID <= 0 {
			return spirit.ErrInvalid
		}
	case Apply:
		if c.ProgramID <= 0 || c.PartnerID <= 0 {
			return spirit.ErrInvalid
		}
	default:
		return spirit.ErrInvalid
	}
	return nil
}
func canonical(c Command) Command {
	c.SpiritIDs = append([]int64(nil), c.SpiritIDs...)
	sort.Slice(c.SpiritIDs, func(i, j int) bool { return c.SpiritIDs[i] < c.SpiritIDs[j] })
	return c
}
func sameCommand(a, b Command) bool {
	x, e := fingerprint(a)
	y, f := fingerprint(b)
	return e == nil && f == nil && x == y
}

// DurableActor retains identity references and epochs, never credentials.
type DurableActor struct {
	Account, Session, Context                          ids.UUID
	AccountUID                                         string
	Server                                             int32
	Player, Generation, SessionVersion, ContextVersion int64
}

func actorRecord(a identity.ActorContext) DurableActor {
	return DurableActor{a.AccountID.UUID(), a.SessionID.UUID(), a.ContextID.UUID(), string(a.AccountUID), int32(a.LogicalServerID), int64(a.PlayerID), a.ContextGeneration, a.SessionLivenessVersion, a.ContextLivenessVersion}
}
func (d DurableActor) Actor() (identity.ActorContext, error) {
	a := identity.ActorContext{AccountUID: identity.AccountUID(d.AccountUID), LogicalServerID: identity.LogicalServerID(d.Server), PlayerID: identity.PlayerID(d.Player), ContextGeneration: d.Generation, SessionLivenessVersion: d.SessionVersion, ContextLivenessVersion: d.ContextVersion}
	var e error
	if a.AccountID, e = identity.AccountIDFrom(d.Account); e != nil {
		return a, e
	}
	if a.SessionID, e = identity.SessionIDFrom(d.Session); e != nil {
		return a, e
	}
	if a.ContextID, e = identity.ContextIDFrom(d.Context); e != nil {
		return a, e
	}
	return a, nil
}

type Admission struct {
	Operation       operation.Context
	DecisionAt      time.Time
	Actor           DurableActor
	Command         Command
	ContentRevision string
	State           string
}
type Result struct {
	Schema          string
	Command         Command
	Actor           DurableActor
	OperationID     ids.UUID
	Entropy         [32]byte
	ContentRevision string
	DecisionAt      time.Time
	Body            map[string]any
	Rejected        string
}
type HeroPort interface {
	LockRootTx(context.Context, tx.Tx, identity.PlayerID) (character.HeroRoot, error)
	LockHeroByPartnerIDTx(context.Context, tx.Tx, identity.PlayerID, int64) (character.Hero, error)
	ReadRootTx(context.Context, tx.Queryer, identity.PlayerID) (character.HeroRoot, error)
	ReadHeroByPartnerIDTx(context.Context, tx.Queryer, identity.PlayerID, int64) (character.Hero, error)
	ListHeroesTx(context.Context, tx.Queryer, identity.PlayerID) ([]character.Hero, error)
}
type OwnerPort interface {
	ForPlayerTx(context.Context, tx.Queryer, identity.PlayerID) (spirit.Root, map[int64]spirit.HeroRoot, error)
	ReadHeroTx(context.Context, tx.Queryer, identity.PlayerID, int64) (spirit.HeroRoot, error)
	LockHeroTx(context.Context, tx.Tx, identity.PlayerID, int64) (spirit.HeroRoot, error)
	SaveHeroTx(context.Context, tx.Tx, spirit.HeroRoot, int64) error
	ListHeroFacetsTx(context.Context, tx.Queryer, identity.PlayerID) ([]spirit.HeroRoot, error)
	ReadRootTx(context.Context, tx.Queryer, identity.PlayerID) (spirit.Root, error)
	LockRootTx(context.Context, tx.Tx, identity.PlayerID) (spirit.Root, error)
	SaveRootTx(context.Context, tx.Tx, spirit.Root, int64) error
	LockAdmissionTx(context.Context, tx.Tx, identity.PlayerID, string) (Admission, bool, error)
	ReadAdmissionTx(context.Context, tx.Queryer, identity.PlayerID, string) (Admission, bool, error)
	SaveAdmissionTx(context.Context, tx.Tx, Admission) error
}
type ContentPort interface {
	HeroKindTx(context.Context, tx.Queryer, string, int64) (character.HeroKind, error)
	HeroKindsTx(context.Context, tx.Queryer, string, []int64) (map[int64]character.HeroKind, error)
	SpiritCatalogTx(context.Context, tx.Queryer, string) (spirit.Catalog, error)
	SpiritInputsActive(context.Context) (string, bool, error)
	SpiritInputsActiveTx(context.Context, tx.Queryer) (string, bool, error)
	SpiritInputsRevisionTx(context.Context, tx.Queryer, string) (bool, error)
	ResolveProgressionPolicyTx(context.Context, tx.Queryer, string) (player.ProgressionPolicy, error)
	ResolveFunctionGatePolicyTx(context.Context, tx.Queryer, string) (i5.FunctionGatePolicy, error)
}
type ActorFence interface {
	FenceActorTx(context.Context, tx.Tx, identity.ActorContext, time.Time) error
}
type ValuePort interface {
	ReadProgressionTx(context.Context, tx.Queryer, identity.PlayerID) (player.Progression, error)
	ReadSpiritFunctionEligibilityTx(context.Context, tx.Queryer, identity.PlayerID) (player.FunctionEligibility, bool, error)
	ListStacksTx(context.Context, tx.Queryer, identity.PlayerID) ([]economy.StackState, error)
}
type DebitPort interface {
	PrepareMaterialDebitTx(context.Context, tx.Tx, identity.PlayerID, i5.MaterialCost, operation.Context) (*i5.PreparedMaterialDebit, error)
	ApplyMaterialDebitTx(context.Context, tx.Tx, *i5.PreparedMaterialDebit) (i5.MaterialDebitResult, error)
}
type Service struct {
	Milestones spirit.MilestonePolicy
	Mint       spirit.MintPolicy
	Timed      gen.TimedRunner
	Reads      tx.Runner
	Heroes     HeroPort
	Owner      OwnerPort
	Content    ContentPort
	Players    playerroot.TxLocker
	Fence      ActorFence
	Values     ValuePort
	Costs      DebitPort
	Receipts   receipt.Store
}

func (s Service) complete() bool {
	return s.Timed.Binder.Time != nil && s.Timed.Runner.DB != nil && s.Reads.DB != nil && s.Heroes != nil && s.Owner != nil && s.Content != nil && s.Players != nil && s.Fence != nil && s.Values != nil && s.Costs != nil && s.Receipts != nil
}
func receiptID(d Admission) receipt.Identity {
	return receipt.Identity{OwnerKind: "player", OwnerKey: strconv.FormatInt(d.Actor.Player, 10), Domain: "spirit", Operation: d.Command.Family, SemanticKey: d.Operation.ID.String()}
}
func fingerprint(c Command) ([32]byte, error) {
	return receipt.FingerprintRequest(map[string]any{"command": canonical(c), "policy": LifecyclePolicy})
}
func (s Service) proof(ctx context.Context, q tx.Queryer, d Admission) (Result, bool, error) {
	var out Result
	r, ok, e := s.Receipts.FindTx(ctx, q, receiptID(d))
	if e != nil || !ok {
		return out, ok, e
	}
	fp, e := fingerprint(d.Command)
	if e != nil {
		return out, true, e
	}
	if r.Validate() != nil || r.Identity != receiptID(d) || r.RequestFingerprint != fp || r.OperationClass != "I7C2H_SPIRIT_INPUT" || r.ResultSchema != ResultSchema || r.ActorAccountUID != d.Actor.AccountUID || r.ContextID != d.Actor.Context || r.PolicyVersion != LifecyclePolicy || r.OperationStartedAt.UnixMicro() != d.Operation.StartedAt.UnixMicro() {
		return out, true, ErrProof
	}
	dec := json.NewDecoder(bytes.NewReader(r.ResultPayload))
	dec.DisallowUnknownFields()
	if e = dec.Decode(&out); e != nil {
		return out, true, e
	}
	var trailing any
	if dec.Decode(&trailing) != io.EOF {
		return out, true, ErrProof
	}
	if !d.DecisionAt.IsZero() && out.DecisionAt.UnixMicro() != d.DecisionAt.UnixMicro() {
		return out, true, ErrProof
	}
	if out.Schema != ResultSchema || !sameCommand(out.Command, d.Command) || out.Actor != d.Actor || out.OperationID != d.Operation.ID || out.Entropy != d.Operation.EntropySeed || out.DecisionAt.IsZero() || out.ContentRevision != d.ContentRevision || out.ContentRevision == "" || (out.Rejected == "" && out.Body == nil) || out.DecisionAt.After(r.RecordedAt) {
		return out, true, ErrProof
	}
	for _, ref := range d.Operation.Policies.Refs() {
		if v, ok := r.OperationPolicyRefs.Get(ref.Name); !ok || v != ref.Version {
			return out, true, ErrProof
		}
	}
	return out, true, nil
}
func (s Service) putReceipt(ctx context.Context, t tx.Tx, d Admission, out Result) error {
	raw, e := json.Marshal(out)
	if e != nil {
		return e
	}
	fp, e := fingerprint(d.Command)
	if e != nil {
		return e
	}
	r, e := receipt.New(d.Operation, receiptID(d), "I7C2H_SPIRIT_INPUT", ResultSchema, raw, fp)
	if e != nil {
		return e
	}
	r.ActorAccountUID = d.Actor.AccountUID
	r.ContextID = d.Actor.Context
	r.PolicyVersion = LifecyclePolicy
	r.RecordedAt = d.DecisionAt
	put, e := s.Receipts.PutTx(ctx, t, r)
	if e != nil {
		return e
	}
	if !put.Inserted {
		return ErrProof
	}
	return nil
}

// Canonical union prefix before all I5 value suffixes. Population fences retirement/fresh facets.
func (s Service) lockPlan(ctx context.Context, t tx.Tx, a identity.ActorContext, c Command, at time.Time) error {
	if e := s.Fence.FenceActorTx(ctx, t, a, at); e != nil {
		if e.Error() == "actor liveness fence rejected" {
			return ErrActor
		}
		return e
	}
	roots, e := s.Players.LockPlayerRootsTx(ctx, t, a.LogicalServerID, []identity.PlayerID{a.PlayerID})
	if e != nil {
		return e
	}
	if len(roots) != 1 {
		return spirit.ErrUnqualified
	}
	if _, e = s.Heroes.LockRootTx(ctx, t, a.PlayerID); e != nil {
		return e
	}
	pending, exists, e := s.Owner.ReadAdmissionTx(ctx, t, a.PlayerID, "SPIRIT")
	if e != nil {
		return e
	}
	if exists && pending.State == "PENDING" {
		c = pending.Command
	}
	ids, e := s.affected(ctx, t, a.PlayerID, c)
	if e != nil {
		return e
	}
	for _, id := range ids {
		if _, e = s.Heroes.LockHeroByPartnerIDTx(ctx, t, a.PlayerID, id); e != nil {
			return e
		}
	}
	if _, e = s.Owner.LockRootTx(ctx, t, a.PlayerID); e != nil {
		return e
	}
	for _, id := range ids {
		if _, e = s.Owner.LockHeroTx(ctx, t, a.PlayerID, id); e != nil {
			return e
		}
	}
	return nil
}
func (s Service) affected(ctx context.Context, q tx.Queryer, p identity.PlayerID, c Command) ([]int64, error) {
	ids := map[int64]bool{}
	if c.PartnerID > 0 {
		ids[c.PartnerID] = true
	}
	if c.Family == Apply {
		r, e := s.Owner.ReadRootTx(ctx, q, p)
		if e != nil {
			return nil, e
		}
		program, ok := r.Facts.Programs[c.ProgramID]
		if !ok {
			return nil, spirit.ErrInvalid
		}
		chosen := map[int64]bool{}
		for _, id := range program.Slots {
			if id > 0 {
				chosen[id] = true
			}
		}
		fs, e := s.Owner.ListHeroFacetsTx(ctx, q, p)
		if e != nil {
			return nil, e
		}
		for _, f := range fs {
			for _, id := range f.Facts.Slots {
				if chosen[id] {
					ids[f.PartnerID] = true
				}
			}
		}
	}
	out := []int64{}
	for id := range ids {
		out = append(out, id)
	}
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	return out, nil
}

func (s Service) Command(ctx context.Context, a identity.ActorContext, c Command, op operation.Context) (Result, error) {
	c = canonical(c)
	if !s.complete() || c.Validate() != nil || op.ID.IsZero() || op.StartedAt.IsZero() {
		return Result{}, spirit.ErrUnqualified
	}
	timed, e := s.Timed.Binder.Bind(ctx, op)
	if e != nil {
		return Result{}, e
	}
	var historical Result
	found := false
	check, err := s.Reads.Run(ctx, op, Profile(), tx.Options{Isolation: tx.RepeatableRead}, tx.RetryPolicy{MaxAttempts: 1}, nil, func(ctx context.Context, sc tx.Scope) error {
		if e := s.Fence.FenceActorTx(ctx, sc.Tx, a, timed.DecisionAt()); e != nil {
			return e
		}
		d := Admission{Operation: op, Actor: actorRecord(a), Command: c}
		r, ok, e := s.Receipts.FindTx(ctx, sc.Tx, receiptID(d))
		if e != nil || !ok {
			return e
		}
		for _, ref := range op.Policies.Refs() {
			v, ok := r.OperationPolicyRefs.Get(ref.Name)
			if !ok || v != ref.Version {
				return ErrProof
			}
		}
		d.Operation.Policies = r.OperationPolicyRefs
		d.ContentRevision, _ = r.OperationPolicyRefs.Get("content")
		historical, found, e = s.proof(ctx, sc.Tx, d)
		return e
	})
	if err != nil {
		return Result{}, err
	}
	if check.Outcome != tx.DefiniteCommit {
		return Result{}, ErrUnavailable
	}
	if found {
		return finishResult(historical)
	}
	revision, active, e := s.Content.SpiritInputsActive(ctx)
	if e != nil {
		return Result{}, e
	}
	if !active {
		return Result{}, ErrUnavailable
	}
	// Caller-pinned policies are retained for known semantic replay.
	if v, ok := op.Policies.Get("content"); ok {
		revision = v
	}
	refs := op.Policies.Refs()
	if _, ok := op.Policies.Get("content"); !ok {
		refs = append(refs, policy.Ref{Name: "content", Version: revision})
	}
	if v, ok := op.Policies.Get("spirit"); ok {
		if v != LifecyclePolicy {
			return Result{}, ErrProof
		}
	} else {
		refs = append(refs, policy.Ref{Name: "spirit", Version: LifecyclePolicy})
	}
	if c.Family == Enhance && (s.Milestones == nil || s.Milestones.Revision() != spirit.ReconstructionPolicy) {
		return Result{}, ErrUnavailable
	}
	if v, ok := op.Policies.Get("spirit_roll"); ok {
		if v != spirit.ReconstructionPolicy {
			return Result{}, ErrProof
		}
	} else {
		refs = append(refs, policy.Ref{Name: "spirit_roll", Version: spirit.ReconstructionPolicy})
	}

	if op.Policies, e = policy.NewSet(refs...); e != nil {
		return Result{}, e
	}
	fresh := Admission{Operation: op, DecisionAt: timed.DecisionAt(), Actor: actorRecord(a), Command: c, ContentRevision: revision, State: "PENDING"}
	for turn := 0; turn < 3; turn++ {
		chosen := fresh
		var known Result
		found := false
		admitResult, admitErr := s.Timed.Runner.Run(ctx, op, Profile(), tx.Options{Isolation: tx.Serializable}, tx.RetryPolicy{MaxAttempts: 16, RetryDefiniteAbort: true, DefiniteAbortBackoffBase: 20 * time.Millisecond, DefiniteAbortBackoffMax: 80 * time.Millisecond}, nil, func(ctx context.Context, sc tx.Scope) error {
			if e := s.lockPlan(ctx, sc.Tx, a, c, fresh.DecisionAt); e != nil {
				return e
			}
			var e error
			lookup := fresh
			lookup.DecisionAt = time.Time{}
			known, found, e = s.proof(ctx, sc.Tx, lookup)
			if e != nil || found {
				return e
			}
			prior, exists, e := s.Owner.LockAdmissionTx(ctx, sc.Tx, a.PlayerID, "SPIRIT")
			if e != nil {
				return e
			}
			if exists && prior.State == "PENDING" {
				chosen = prior
				return nil
			}
			if c.Family == Enhance || c.Family == Save || c.Family == Apply || c.Family == Equip && c.SpiritID > 0 {
				ok, e := s.eligible(ctx, sc.Tx, a.PlayerID, revision, fresh.DecisionAt)
				if e != nil {
					return e
				}
				if !ok {
					return spirit.ErrInvalid
				}
			}
			return s.Owner.SaveAdmissionTx(ctx, sc.Tx, fresh)
		})
		if admitErr != nil {
			return Result{}, admitErr
		}
		if admitResult.Outcome != tx.DefiniteCommit {
			return Result{}, ErrUnavailable
		}
		if found {
			return finishResult(known)
		}
		out, e := s.execute(ctx, chosen)
		if e != nil {
			return Result{}, e
		}
		if chosen.Operation.ID == fresh.Operation.ID || sameCommand(chosen.Command, fresh.Command) && chosen.Actor == fresh.Actor {
			return finishResult(out)
		}
		// A different retained operation is resolved before admitting current intent.
	}
	return Result{}, ErrUnavailable
}
func finishResult(out Result) (Result, error) {
	if out.Rejected != "" {
		return out, fmt.Errorf("%w: %s", ErrRejected, out.Rejected)
	}
	return out, nil
}

type resolver struct {
	s Service
	d Admission
}

func (r resolver) Resolve(ctx context.Context, req tx.ResolutionRequest) (tx.Resolution, error) {
	var out Result
	found := false
	res, e := r.s.Reads.Run(ctx, r.d.Operation, Profile(), tx.Options{Isolation: tx.RepeatableRead}, tx.RetryPolicy{MaxAttempts: 1}, nil, func(ctx context.Context, sc tx.Scope) error {
		var e error
		out, found, e = r.s.proof(ctx, sc.Tx, r.d)
		return e
	})
	if e != nil || res.Outcome != tx.DefiniteCommit {
		return tx.Resolution{}, e
	}
	if !found {
		return tx.Resolution{State: tx.ResolutionUnknown}, nil
	}
	return tx.Resolution{State: tx.ResolutionCommitted, Evidence: out}, nil
}
func (s Service) execute(ctx context.Context, d Admission) (Result, error) {
	a, e := d.Actor.Actor()
	if e != nil {
		return Result{}, e
	}
	var out Result
	res, e := s.Timed.Runner.Run(ctx, d.Operation, Profile(), tx.Options{Isolation: tx.Serializable}, tx.RetryPolicy{MaxAttempts: 16, RetryDefiniteAbort: true, DefiniteAbortBackoffBase: 20 * time.Millisecond, DefiniteAbortBackoffMax: 80 * time.Millisecond}, resolver{s, d}, func(ctx context.Context, sc tx.Scope) error {
		if e := s.lockPlan(ctx, sc.Tx, a, d.Command, d.DecisionAt); e != nil {
			return e
		}
		lane, exists, e := s.Owner.LockAdmissionTx(ctx, sc.Tx, a.PlayerID, "SPIRIT")
		if e != nil {
			return e
		}
		prior, found, e := s.proof(ctx, sc.Tx, d)
		if e != nil {
			return e
		}
		if found {
			out = prior
			return nil
		}
		if !exists || lane.Operation.ID != d.Operation.ID || lane.State != "PENDING" {
			return ErrUnavailable
		}
		out = Result{Schema: ResultSchema, Command: d.Command, Actor: d.Actor, OperationID: d.Operation.ID, Entropy: d.Operation.EntropySeed, ContentRevision: d.ContentRevision, DecisionAt: d.DecisionAt}
		out.Body, e = s.apply(ctx, sc.Tx, a, d)
		if out.Body != nil {
			if v, ok := out.Body["_rejected"].(string); ok {
				out.Rejected = v
				delete(out.Body, "_rejected")
			}
		}
		if e != nil {
			return e
		}

		if e = s.putReceipt(ctx, sc.Tx, d, out); e != nil {
			return e
		}
		d.State = "COMMITTED"
		if out.Rejected != "" {
			d.State = "REJECTED"
		}
		return s.Owner.SaveAdmissionTx(ctx, sc.Tx, d)
	})
	if res.Reconciled && res.Outcome == tx.DefiniteCommit {
		v, ok := res.Evidence.(Result)
		if !ok {
			return Result{}, ErrProof
		}
		return v, nil
	}
	if e != nil && res.Outcome == tx.DefiniteAbort && terminalRejection(e) {
		// Definite rollback authorizes a terminal rejection record. Unknown outcome never does.
		rejected := Result{Schema: ResultSchema, Command: d.Command, Actor: d.Actor, OperationID: d.Operation.ID, Entropy: d.Operation.EntropySeed, ContentRevision: d.ContentRevision, DecisionAt: d.DecisionAt, Rejected: e.Error()}
		marked, markErr := s.Reads.Run(ctx, d.Operation, Profile(), tx.Options{Isolation: tx.Serializable}, tx.RetryPolicy{MaxAttempts: 16, RetryDefiniteAbort: true, DefiniteAbortBackoffBase: 20 * time.Millisecond, DefiniteAbortBackoffMax: 80 * time.Millisecond}, nil, func(ctx context.Context, sc tx.Scope) error {
			// Current command's caller has already passed actor admission; keep original receipt identity.
			if _, err := s.Owner.LockRootTx(ctx, sc.Tx, a.PlayerID); err != nil {
				return err
			}
			lane, exists, err := s.Owner.LockAdmissionTx(ctx, sc.Tx, a.PlayerID, "SPIRIT")
			if err != nil {
				return err
			}
			prior, found, err := s.proof(ctx, sc.Tx, d)
			if err != nil {
				return err
			}
			if found {
				rejected = prior
				return nil
			}
			if !exists || lane.Operation.ID != d.Operation.ID {
				return ErrUnavailable
			}
			if lane.State != "PENDING" {
				return ErrUnavailable
			}
			if err = s.putReceipt(ctx, sc.Tx, d, rejected); err != nil {
				return err
			}
			d.State = "REJECTED"
			return s.Owner.SaveAdmissionTx(ctx, sc.Tx, d)
		})
		if markErr != nil {
			return Result{}, markErr
		}
		if marked.Outcome != tx.DefiniteCommit {
			return Result{}, ErrUnavailable
		}
		return rejected, nil
	}
	if e != nil {
		return Result{}, e
	}
	if res.Outcome != tx.DefiniteCommit {
		return Result{}, ErrUnavailable
	}
	return out, nil
}

// Infrastructure/proof/unknown failures retain PENDING; only definite domain or
// lifecycle rejection may advance a lane without its economic effect.
func terminalRejection(e error) bool {
	for _, x := range []error{spirit.ErrUnqualified, spirit.ErrInvalid, economy.ErrInsufficientBalance, ErrStale, ErrRetired, ErrActor} {
		if errors.Is(e, x) {
			return true
		}
	}
	return false
}
