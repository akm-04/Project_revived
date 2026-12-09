package dormhouse

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"gxb.local/backend/v2/internal/application/broadcast"
	gen "gxb.local/backend/v2/internal/application/generation"
	i5 "gxb.local/backend/v2/internal/application/i5"
	"gxb.local/backend/v2/internal/application/playerdirectory"
	"gxb.local/backend/v2/internal/application/playerroot"
	"gxb.local/backend/v2/internal/domain/character"
	dorm "gxb.local/backend/v2/internal/domain/dormhouse"
	"gxb.local/backend/v2/internal/domain/economy"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/ids"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/policy"
	"gxb.local/backend/v2/internal/foundation/receipt"
	"gxb.local/backend/v2/internal/foundation/tx"
	"io"
	"sort"
	"strconv"
	"time"
)

const LifecyclePolicy = "DORM_INPUT_LIFECYCLE_V1"
const ResultSchema = "gxb.dormhouse.command.v1"
const (
	Open     = "DORM_OPEN"
	Save     = "DORM_SAVE"
	Equip    = "DORM_EQUIP"
	Enter    = "DORM_ENTER"
	Exchange = "DORM_EXCHANGE"
	Start    = "DORM_START"
	Finish   = "DORM_FINISH"
	BuyGlue  = "DORM_BUY_GLUE"
)

var ErrUnavailable = errors.New("dorm: unavailable or unresolved admission")
var ErrStale = errors.New("dorm: stale captured decision time")
var ErrRetired = errors.New("dorm: Hero no longer live")
var ErrActor = errors.New("dorm: retained actor no longer live")
var ErrRejected = errors.New("dorm: command rejected")
var ErrProof = errors.New("dorm: invalid operation proof")

type Command struct {
	Family                                          string
	HouseID, ItemID, Amount, Floor, Position, Index int64
	HostID, CommentID                               int64
	HouseName, Content                              string
	Partners                                        []int64
	Furniture                                       map[string]string
}

func (c Command) noNestedFields() bool {
	return c.ItemID == 0 && c.Amount == 0 && c.Floor == 0 && c.Position == 0 && c.Index == 0 && len(c.Partners) == 0 && c.Furniture == nil
}

func (c Command) Validate() error {
	if c.HouseID < 0 || c.HouseID > dorm.MaxWireID || c.ItemID < 0 || c.ItemID > dorm.MaxWireID || c.HostID < 0 || c.HostID > dorm.MaxWireID || c.CommentID < 0 || c.CommentID > dorm.MaxWireID {
		return dorm.ErrInvalidFacts
	}
	if !socialFamily(c.Family) && (c.HostID != 0 || c.CommentID != 0 || c.HouseName != "" || c.Content != "") {
		return dorm.ErrInvalidFacts
	}
	switch c.Family {
	case ChangeName:
		if c.HouseID <= 0 || c.HostID != 0 || c.CommentID != 0 || c.Content != "" || !c.noNestedFields() {
			return dorm.ErrInvalidFacts
		}
	case HideHouse:
		if c.HouseID <= 0 || c.CommentID != 0 || c.HouseName != "" || c.Content != "" || !c.noNestedFields() {
			return dorm.ErrInvalidFacts
		}
	case PraiseHouse:
		if c.HouseID <= 0 || c.HostID <= 0 || c.CommentID != 0 || c.HouseName != "" || c.Content != "" || !c.noNestedFields() {
			return dorm.ErrInvalidFacts
		}
	case CommentHouse:
		if c.HouseID <= 0 || c.HostID <= 0 || c.Content == "" || c.CommentID != 0 || c.HouseName != "" || !c.noNestedFields() {
			return dorm.ErrInvalidFacts
		}
	case PraiseComment:
		if c.HouseID <= 0 || c.HostID <= 0 || c.CommentID <= 0 || c.HouseName != "" || c.Content != "" || !c.noNestedFields() {
			return dorm.ErrInvalidFacts
		}
	case DeleteComment:
		if c.HouseID <= 0 || c.HostID != 0 || c.CommentID <= 0 || c.HouseName != "" || c.Content != "" || !c.noNestedFields() {
			return dorm.ErrInvalidFacts
		}
	case BuyGlue:
		if c.HouseID != 0 || c.ItemID != 0 || c.Amount != 0 || c.Floor != 0 || c.Position != 0 || c.Index != 0 || len(c.Partners) != 0 || c.Furniture != nil {
			return dorm.ErrInvalidFacts
		}
	case Open:
		if c.ItemID <= 0 || c.Floor <= 0 || c.Position < 1 || c.Position > 6 {
			return dorm.ErrInvalidFacts
		}
	case Exchange:
		if c.ItemID <= 0 || c.Amount <= 0 || c.Amount > dorm.MaxWireID {
			return dorm.ErrInvalidFacts
		}
	case Save:
		if c.HouseID <= 0 || c.Furniture == nil {
			return dorm.ErrInvalidLayout
		}
	case Equip:
		if c.HouseID <= 0 || c.Index < 1 || c.Index > 5 {
			return dorm.ErrInvalidFacts
		}
	case Enter:
		if c.HouseID <= 0 {
			return dorm.ErrInvalidFacts
		}
		seen := map[int64]bool{}
		for _, p := range c.Partners {
			if p <= 0 || p > dorm.MaxWireID || seen[p] {
				return dorm.ErrInvalidFacts
			}
			seen[p] = true
		}
	case Start, Finish:
		if c.HouseID <= 0 {
			return dorm.ErrInvalidFacts
		}
	default:
		return dorm.ErrUnqualified
	}
	return nil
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
	ReadRootTx(context.Context, tx.Queryer, identity.PlayerID) (character.HeroRoot, error)
	LockRootTx(context.Context, tx.Tx, identity.PlayerID) (character.HeroRoot, error)
	ReadHeroByPartnerIDTx(context.Context, tx.Queryer, identity.PlayerID, int64) (character.Hero, error)
	LockHeroByPartnerIDTx(context.Context, tx.Tx, identity.PlayerID, int64) (character.Hero, error)
	ListHeroesTx(context.Context, tx.Queryer, identity.PlayerID) ([]character.Hero, error)
}
type OwnerPort interface {
	OwnerReader
	ForPlayerTx(context.Context, tx.Queryer, identity.PlayerID) (dorm.Root, map[int64]dorm.HeroFacts, map[int64]dorm.Room, error)
	LockRootTx(context.Context, tx.Tx, identity.PlayerID) (dorm.Root, error)
	SaveRootTx(context.Context, tx.Tx, dorm.Root, int64) error
	InsertRoomTx(context.Context, tx.Tx, dorm.Room) error
	SaveRoomTx(context.Context, tx.Tx, dorm.Room, int64) error
	SaveHeroTx(context.Context, tx.Tx, dorm.HeroFacts, int64) error
	LockAdmissionTx(context.Context, tx.Tx, identity.PlayerID, string) (Admission, bool, error)
	SaveAdmissionTx(context.Context, tx.Tx, Admission) error
}
type ContentPort interface {
	ContentReader
	HeroTemplateProgressionTx(context.Context, tx.Queryer, string, int64) (character.HeroTemplateProgression, error)
	DormInputsActive(context.Context) (string, bool, error)
	DormInputsRevisionTx(context.Context, tx.Queryer, string) (bool, error)
}
type ActorFence interface {
	FenceActorTx(context.Context, tx.Tx, identity.ActorContext, time.Time) error
}
type ValuePort interface {
	i5.DormPlayerStateReader
	LockDormPlayerStateTx(context.Context, tx.Tx, identity.PlayerID, time.Time) (i5.DormPlayerState, error)
	ListStacksTx(context.Context, tx.Queryer, identity.PlayerID) ([]economy.StackState, error)
}
type CostPort interface {
	PrepareMaterialDebitTx(context.Context, tx.Tx, identity.PlayerID, i5.MaterialCost, operation.Context) (*i5.PreparedMaterialDebit, error)
	ApplyMaterialDebitTx(context.Context, tx.Tx, *i5.PreparedMaterialDebit) (i5.MaterialDebitResult, error)
}
type Service struct {
	Timed          gen.TimedRunner
	Reads          tx.Runner
	Heroes         HeroPort
	Awakening      RawAwakeningObserver
	Owner          OwnerPort
	Content        ContentPort
	Players        playerroot.TxLocker
	Fence          ActorFence
	Costs          CostPort
	Values         ValuePort
	EXP            CharacterEXPOwner
	Exchange       i5.TxMaterialExchange
	Receipts       receipt.Store
	ReceiptRead    receipt.Reader
	GluePurchases  GluePurchaseOwner
	GlueValues     i5.TxGluePurchase
	GluePrivileges GluePrivilegeReader
	Social         SocialStore
	Directory      playerdirectory.TxDiscoveryReader
	Moderation     ModerationReader
	Broadcast      broadcast.Emitter
}

func (s Service) complete() bool {
	return s.Timed.Binder.Time != nil && s.Timed.Runner.DB != nil && s.Reads.DB != nil && s.Heroes != nil && s.Awakening != nil && s.Owner != nil && s.Content != nil && s.Players != nil && s.Fence != nil && s.Costs != nil && s.Values != nil && s.EXP != nil && s.Exchange != nil && s.Receipts != nil && s.Broadcast != nil
}

// Social commands do not touch Character progression, materials or exchange, so
// they require only the ports their transaction uses.
func (s Service) socialComplete() bool {
	return s.Timed.Binder.Time != nil && s.Timed.Runner.DB != nil && s.Reads.DB != nil && s.Heroes != nil && s.Awakening != nil && s.Owner != nil && s.Content != nil && s.Players != nil && s.Fence != nil && s.Values != nil && s.Receipts != nil && s.Social != nil && s.Directory != nil && s.Moderation != nil
}
func receiptID(d Admission) receipt.Identity {
	return receipt.Identity{OwnerKind: "player", OwnerKey: strconv.FormatInt(d.Actor.Player, 10), Domain: "dorm-house", Operation: d.Command.Family, SemanticKey: d.Operation.ID.String()}
}

// bindModerationPolicy retains the published corpus identity on the receipt,
// as the public-profile writers do.
func bindModerationPolicy(policies policy.Set, policyID string) (policy.Set, error) {
	if value, ok := policies.Get("profile-moderation"); ok {
		if value != policyID {
			return policies, ErrProof
		}
		return policies, nil
	}
	refs := append(policies.Refs(), policy.Ref{Name: "profile-moderation", Version: policyID})
	return policy.NewSet(refs...)
}
func fingerprint(c Command) ([32]byte, error) {
	return receipt.FingerprintRequest(map[string]any{"command": c, "policy": LifecyclePolicy})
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
	if r.Validate() != nil || r.Identity != receiptID(d) || r.RequestFingerprint != fp || r.OperationClass != "I7C2C_DORM_INPUT" || r.ResultSchema != ResultSchema || r.ActorAccountUID != d.Actor.AccountUID || r.ContextID != d.Actor.Context || r.PolicyVersion != LifecyclePolicy || r.OperationStartedAt.UnixMicro() != d.Operation.StartedAt.UnixMicro() {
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
	r, e := receipt.New(d.Operation, receiptID(d), "I7C2C_DORM_INPUT", ResultSchema, raw, fp)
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

// Lock the Character population and its sorted live instances before Dorm500.
// The population lock makes the enumeration a closed plan; no later discovery
// of Hero keys occurs after Dorm/value locks or mutation.
func (s Service) lockPlan(ctx context.Context, t tx.Tx, a identity.ActorContext, c Command, at time.Time) error {
	if socialFamily(c.Family) {
		return s.socialLockPlan(ctx, t, a, c, at)
	}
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
		return dorm.ErrUnqualified
	}
	if _, e = s.Heroes.LockRootTx(ctx, t, a.PlayerID); e != nil {
		return e
	}
	heroes, e := s.Heroes.ListHeroesTx(ctx, t, a.PlayerID)
	if e != nil {
		return e
	}
	sort.Slice(heroes, func(i, j int) bool { return heroes[i].PartnerID < heroes[j].PartnerID })
	for _, h := range heroes {
		if _, e = s.Heroes.LockHeroByPartnerIDTx(ctx, t, a.PlayerID, h.PartnerID); e != nil {
			return e
		}
	}
	_, e = s.Owner.LockRootTx(ctx, t, a.PlayerID)
	return e
}
func (s Service) Command(ctx context.Context, a identity.ActorContext, c Command, op operation.Context) (Result, error) {
	complete := s.complete()
	if socialFamily(c.Family) {
		complete = s.socialComplete()
	}
	if !complete || c.Validate() != nil || op.ID.IsZero() || op.StartedAt.IsZero() {
		return Result{}, dorm.ErrUnqualified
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
	revision, active, e := s.Content.DormInputsActive(ctx)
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
	if v, ok := op.Policies.Get("dorm"); ok {
		if v != LifecyclePolicy {
			return Result{}, ErrProof
		}
	} else {
		refs = append(refs, policy.Ref{Name: "dorm", Version: LifecyclePolicy})
	}
	if op.Policies, e = policy.NewSet(refs...); e != nil {
		return Result{}, e
	}
	fresh := Admission{Operation: op, DecisionAt: timed.DecisionAt(), Actor: actorRecord(a), Command: c, ContentRevision: revision, State: "PENDING"}
	for turn := 0; turn < 3; turn++ {
		chosen := fresh
		var known Result
		found := false
		admitResult, admitErr := s.Timed.Runner.Run(ctx, op, Profile(), tx.Options{Isolation: tx.Serializable}, tx.RetryPolicy{MaxAttempts: 8, RetryDefiniteAbort: true, DefiniteAbortBackoffBase: 20 * time.Millisecond, DefiniteAbortBackoffMax: 80 * time.Millisecond}, nil, func(ctx context.Context, sc tx.Scope) error {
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
			prior, exists, e := s.Owner.LockAdmissionTx(ctx, sc.Tx, a.PlayerID, c.Family)
			if e != nil {
				return e
			}
			if exists && prior.State == "PENDING" {
				chosen = prior
				return nil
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
		if chosen.Operation.ID == fresh.Operation.ID || sameCommand(chosen.Command, fresh.Command) {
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
	res, e := s.Timed.Runner.Run(ctx, d.Operation, Profile(), tx.Options{Isolation: tx.Serializable}, tx.RetryPolicy{MaxAttempts: 8, RetryDefiniteAbort: true, DefiniteAbortBackoffBase: 20 * time.Millisecond, DefiniteAbortBackoffMax: 80 * time.Millisecond}, resolver{s, d}, func(ctx context.Context, sc tx.Scope) error {
		if e := s.lockPlan(ctx, sc.Tx, a, d.Command, d.DecisionAt); e != nil {
			return e
		}
		lane, exists, e := s.Owner.LockAdmissionTx(ctx, sc.Tx, a.PlayerID, d.Command.Family)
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
		words := []string(nil)
		if d.Command.Family == ChangeName || d.Command.Family == CommentHouse {
			moderation, err := s.Moderation.ModerationPolicyTx(ctx, sc.Tx, d.ContentRevision)
			if err != nil {
				return err
			}
			bound, err := bindModerationPolicy(d.Operation.Policies, moderation.PolicyID)
			if err != nil {
				return err
			}
			d.Operation.Policies = bound
			words = moderation.Words
		}
		out.Body, e = s.apply(ctx, sc.Tx, a, d, words)
		if e != nil {
			return e
		}

		if e = s.putReceipt(ctx, sc.Tx, d, out); e != nil {
			return e
		}
		d.State = "COMMITTED"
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
		var bad *dorm.PlacementError
		if errors.As(e, &bad) {
			rejected.Body = map[string]any{"wrong_key": bad.Key}
		}
		marked, markErr := s.Reads.Run(ctx, d.Operation, Profile(), tx.Options{Isolation: tx.Serializable}, tx.RetryPolicy{MaxAttempts: 8, RetryDefiniteAbort: true, DefiniteAbortBackoffBase: 20 * time.Millisecond, DefiniteAbortBackoffMax: 80 * time.Millisecond}, nil, func(ctx context.Context, sc tx.Scope) error {
			// Current command's caller has already passed actor admission; keep original receipt identity.
			if _, err := s.Owner.LockRootTx(ctx, sc.Tx, a.PlayerID); err != nil {
				return err
			}
			lane, exists, err := s.Owner.LockAdmissionTx(ctx, sc.Tx, a.PlayerID, d.Command.Family)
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
	for _, x := range []error{dorm.ErrGlueDailyLimit, i5.ErrGluePurchaseLimit, dorm.ErrUnqualified, dorm.ErrInvalidFacts, dorm.ErrInvalidLayout, dorm.ErrInUse, dorm.ErrCooldown, dorm.ErrStaleTime, dorm.ErrHidden, economy.ErrInsufficientBalance, ErrStale, ErrRetired, ErrActor} {
		if errors.Is(e, x) {
			return true
		}
	}
	return false
}
