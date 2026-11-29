// Package zhuge applies the event 1109 child rules (I11A_EVENT_ZHUGE_V1) in
// one receipt-bound transaction per mutating MID: actor fence, player root, the
// occurrence snapshot, the progress row, the pure transition, I5 debits and
// grants, the row upsert and the reply.
package zhuge

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strconv"
	"sync"
	"time"

	appevents "gxb.local/backend/v2/internal/application/events"
	gen "gxb.local/backend/v2/internal/application/generation"
	"gxb.local/backend/v2/internal/application/i5"
	"gxb.local/backend/v2/internal/application/playerroot"
	"gxb.local/backend/v2/internal/domain/character"
	cd "gxb.local/backend/v2/internal/domain/combat"
	"gxb.local/backend/v2/internal/domain/economy"
	"gxb.local/backend/v2/internal/domain/events"
	d "gxb.local/backend/v2/internal/domain/events/zhuge"
	"gxb.local/backend/v2/internal/domain/grant"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/domain/modes"
	n "gxb.local/backend/v2/internal/domain/statinputs"
	rules "gxb.local/backend/v2/internal/domain/statrules"
	"gxb.local/backend/v2/internal/foundation/changes"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/policy"
	"gxb.local/backend/v2/internal/foundation/receipt"
	"gxb.local/backend/v2/internal/foundation/tx"
)

const (
	PurgeAfter = appevents.MinigamePurgeAfter
	PurgeBatch = appevents.MinigamePurgeBatch
)

// Store is the event 1109 progress port.
type Store interface {
	ReadZhugeStateTx(context.Context, tx.Queryer, identity.PlayerID, int64) (d.State, int64, bool, error)
	LockZhugeStateTx(context.Context, tx.Tx, identity.PlayerID, int64, d.State, time.Time) (d.State, int64, error)
	SaveZhugeStateTx(context.Context, tx.Tx, identity.PlayerID, int64, d.State, int64, time.Time) error
	PurgeZhugeSettledTx(context.Context, tx.Tx, time.Time, int) (int64, error)
}

// Occurrences is the events owner reads and locks the child needs.
type Occurrences interface {
	ActiveOccurrenceTx(context.Context, tx.Queryer, int64, int64, time.Time) (*events.Occurrence, error)
	LockOccurrenceSharedTx(context.Context, tx.Tx, int64) (*events.Occurrence, error)
	DefinitionTx(context.Context, tx.Queryer, int64, int64) (*appevents.DefinitionRecord, error)
}

// Content reads the pinned immutable catalogues.
type Content interface {
	ActiveRevision(context.Context, tx.Queryer) (string, error)
	EventZhugeCatalogTx(context.Context, tx.Queryer, string) (d.Catalog, error)
	StatCatalogTx(context.Context, tx.Queryer, string) (rules.Catalog, error)
	StatInputCatalogTx(context.Context, tx.Queryer, string) (n.Catalog, error)
}

// Fence is the I5 actor fence.
type Fence interface {
	FenceActorTx(context.Context, tx.Tx, identity.ActorContext, time.Time) error
}

// Grants is the I5 caller-transaction settlement seam.
type Grants interface {
	SettleGrantTx(context.Context, tx.Tx, identity.ActorContext, grant.Plan, operation.Context, i5.GrantTxOptions) (i5.GrantResult, error)
}

// Roster is the Character owner's owned roster read.
type Roster interface {
	ListHeroesTx(context.Context, tx.Queryer, identity.PlayerID) ([]character.Hero, error)
	ListPetsTx(context.Context, tx.Queryer, identity.PlayerID) ([]character.Pet, error)
}

// Stacks reads the I5 item counts recovery and selections use.
type Stacks interface {
	ReadStackTx(context.Context, tx.Queryer, identity.PlayerID, int64) (economy.StackState, bool, error)
}

// Privileges is the existing Commerce VIP reader.
type Privileges interface {
	SnapshotTx(context.Context, tx.Queryer, identity.PlayerID, time.Time) (i5.PrivilegeSnapshot, error)
}

// Levels reads the player level the occurrence gates.
type Levels interface {
	PlayerLevelTx(context.Context, tx.Queryer, identity.PlayerID) (int64, bool, error)
}

// Service owns every mutating MID of event 1109.
type Service struct {
	Timed       gen.TimedRunner
	Fresh       tx.Queryer
	Store       Store
	Events      Occurrences
	Content     Content
	Fence       Fence
	Players     playerroot.TxLocker
	Costs       i5.TxMaterialCostDebiter
	Grants      Grants
	Receipts    receipt.Store
	ReceiptRead receipt.Reader
	Roster      Roster
	Stacks      Stacks
	Privileges  Privileges
	Levels      Levels
}

// TeamRequest is MID 2176.
type TeamRequest struct {
	PartnerIDs     []int64
	RentPartnerIDs []int64
	PetIDs         []int64
	RentPetIDs     []int64
}

// ExtraPartnerRequest is MID 2177.
type ExtraPartnerRequest struct {
	PartnerIDs     []int64
	RentPartnerIDs []int64
}

// EndDialogRequest is MID 2198.
type EndDialogRequest struct {
	EventID  int64
	DialogID int64
	Index    int64
	Params   d.EndDialogParams
}

// RecoverRequest is MID 2196.
type RecoverRequest struct {
	RecoverType int64
	Num         int64
}

// ClaimRequest is the 1109 arm of MID 231.
type ClaimRequest struct {
	ActivityID int64
}

func (s Service) ready() bool {
	return s.Timed.Runner.DB != nil && s.Timed.Binder.Time != nil && s.Fresh != nil && s.Store != nil && s.Events != nil &&
		s.Content != nil && s.Fence != nil && s.Players != nil && s.Costs != nil && s.Grants != nil && s.Receipts != nil &&
		s.ReceiptRead != nil && s.Roster != nil && s.Stacks != nil && s.Privileges != nil && s.Levels != nil
}

func modeProfile() tx.Profile {
	return tx.Profile{Name: "events-zhuge", AcquireTimeout: 2 * time.Second, LockTimeout: 5 * time.Second, StatementTimeout: 10 * time.Second, TransactionTimeout: 30 * time.Second, CleanupTimeout: 2 * time.Second, ReconcileTimeout: 10 * time.Second, OperationTimeout: 60 * time.Second}
}

func retry() tx.RetryPolicy {
	return tx.RetryPolicy{MaxAttempts: 6, RetryDefiniteAbort: true, DefiniteAbortBackoffBase: 20 * time.Millisecond, DefiniteAbortBackoffMax: 160 * time.Millisecond}
}

func (s Service) pin(c context.Context, op operation.Context) (operation.Context, error) {
	if !s.ready() {
		return op, d.ErrUnavailable
	}
	if _, bound := op.Policies.Get("content"); bound {
		return op, nil
	}
	revision, err := s.Content.ActiveRevision(c, s.Fresh)
	if err != nil {
		return op, err
	}
	op.Policies, err = policy.NewSet(append(op.Policies.Refs(), policy.Ref{Name: "content", Version: revision})...)
	return op, err
}

// Instantiated materializers are read-only after New, so one per revision holds.
var materializers sync.Map

func (s Service) materializer(c context.Context, q tx.Queryer, revision string) (*n.Materializer, error) {
	if cached, ok := materializers.Load(revision); ok {
		return cached.(*n.Materializer), nil
	}
	ruleCatalog, err := s.Content.StatCatalogTx(c, q, revision)
	if err != nil {
		return nil, err
	}
	inputCatalog, err := s.Content.StatInputCatalogTx(c, q, revision)
	if err != nil {
		return nil, err
	}
	materializer, err := n.New(revision, inputCatalog, ruleCatalog)
	if err != nil {
		return nil, err
	}
	materializers.Store(revision, materializer)
	return materializer, nil
}

// MemberMaxHP derives the level 100 / red+1 max HP through the stat owner.
func (s Service) memberMaxHP(c context.Context, sc gen.TimedScope, revision string, tableID, initID, star int64, pet bool) (int64, error) {
	materializer, err := s.materializer(c, sc.Tx, revision)
	if err != nil {
		return 0, err
	}
	model := "NormalHero"
	flags := []int64{0, 1, 1, 1, 1, 1}
	if pet {
		model = "Pet"
		flags = []int64{0, 1, 1}
	}
	if tableID != initID {
		for index := range flags {
			flags[index] = 1
		}
	}
	result, err := materializer.RobotHeroStats(model, tableID, 100, int(star), 16, flags)
	if err != nil {
		return 0, err
	}
	maxHP := int64(math.Round(result.Total[3]))
	if maxHP < 1 {
		return 0, d.ErrUnavailable
	}
	return maxHP, nil
}

// SelectTeam answers 2176.
func (s Service) SelectTeam(c context.Context, a identity.ActorContext, q TeamRequest, op operation.Context) (map[string]any, error) {
	return s.mutate(c, a, op, "2176", q, func(c context.Context, sc gen.TimedScope, state d.State, catalog d.Catalog, _ *cd.Stream) (d.Result, error) {
		facts, err := s.teamFacts(c, sc, a, catalog)
		if err != nil {
			return d.Result{}, err
		}
		revision, _ := sc.Operation.Operation().Policies.Get("content")
		stats := func(tableID, initID, star int64, pet bool) (int64, error) {
			return s.memberMaxHP(c, sc, revision, tableID, initID, star, pet)
		}
		return d.BuildTeam(state, catalog, d.TeamSelection{PartnerIDs: q.PartnerIDs, RentPartnerIDs: q.RentPartnerIDs, PetIDs: q.PetIDs, RentPetIDs: q.RentPetIDs}, facts, stats)
	})
}

// SetExtraPartner answers 2177.
func (s Service) SetExtraPartner(c context.Context, a identity.ActorContext, q ExtraPartnerRequest, op operation.Context) (map[string]any, error) {
	return s.mutate(c, a, op, "2177", q, func(c context.Context, sc gen.TimedScope, state d.State, catalog d.Catalog, _ *cd.Stream) (d.Result, error) {
		facts, err := s.teamFacts(c, sc, a, catalog)
		if err != nil {
			return d.Result{}, err
		}
		revision, _ := sc.Operation.Operation().Policies.Get("content")
		stats := func(tableID, initID, star int64, pet bool) (int64, error) {
			return s.memberMaxHP(c, sc, revision, tableID, initID, star, pet)
		}
		return d.ExtendTeam(state, catalog, d.TeamSelection{PartnerIDs: q.PartnerIDs, RentPartnerIDs: q.RentPartnerIDs}, facts, stats)
	})
}

func (s Service) teamFacts(c context.Context, sc gen.TimedScope, a identity.ActorContext, catalog d.Catalog) (d.TeamFacts, error) {
	_ = catalog
	heroes, err := s.Roster.ListHeroesTx(c, sc.Tx, a.PlayerID)
	if err != nil {
		return d.TeamFacts{}, err
	}
	pets, err := s.Roster.ListPetsTx(c, sc.Tx, a.PlayerID)
	if err != nil {
		return d.TeamFacts{}, err
	}
	snapshot, err := s.Privileges.SnapshotTx(c, sc.Tx, a.PlayerID, sc.Operation.DecisionAt())
	if err != nil {
		return d.TeamFacts{}, err
	}
	facts := d.TeamFacts{Heroes: map[int64]d.HeroFact{}, Pets: map[int64]d.PetFact{}, VIP: snapshot.VIPLevel}
	for _, hero := range heroes {
		facts.Heroes[hero.OriginTableID] = d.HeroFact{BaseID: hero.OriginTableID, TableID: hero.TableID, Star: hero.Star}
	}
	for _, pet := range pets {
		facts.Pets[pet.OriginTableID] = d.PetFact{BaseID: pet.OriginTableID, TableID: pet.TableID, Star: pet.Star}
	}
	return facts, nil
}

// ResetAdventure answers 2182.
func (s Service) ResetAdventure(c context.Context, a identity.ActorContext, op operation.Context) (map[string]any, error) {
	return s.mutate(c, a, op, "2182", struct{}{}, func(_ context.Context, _ gen.TimedScope, state d.State, catalog d.Catalog, stream *cd.Stream) (d.Result, error) {
		return d.ResetAdventure(state, catalog, stream)
	})
}

// StartAdventure answers 2181.
func (s Service) StartAdventure(c context.Context, a identity.ActorContext, index int64, op operation.Context) (map[string]any, error) {
	return s.mutate(c, a, op, "2181", map[string]int64{"index": index}, func(_ context.Context, _ gen.TimedScope, state d.State, catalog d.Catalog, stream *cd.Stream) (d.Result, error) {
		return d.Move(state, catalog, index, stream)
	})
}

// SelectDialog answers 2197.
func (s Service) SelectDialog(c context.Context, a identity.ActorContext, eventID, dialogID, index int64, op operation.Context) (map[string]any, error) {
	return s.mutate(c, a, op, "2197", map[string]int64{"event_id": eventID, "dialog_id": dialogID, "index": index}, func(_ context.Context, _ gen.TimedScope, state d.State, catalog d.Catalog, _ *cd.Stream) (d.Result, error) {
		return d.SelectDialog(state, catalog, eventID, dialogID, index)
	})
}

// EndDialog answers 2198 (types 1-6 and 8; type 7 refuses until L3).
func (s Service) EndDialog(c context.Context, a identity.ActorContext, q EndDialogRequest, op operation.Context) (map[string]any, error) {
	return s.mutate(c, a, op, "2198", q, func(_ context.Context, sc gen.TimedScope, state d.State, catalog d.Catalog, stream *cd.Stream) (d.Result, error) {
		return d.EndDialog(state, catalog, q.EventID, q.DialogID, q.Index, q.Params, stream, sc.Operation.DecisionAt().Unix())
	})
}

// RecoverEnergy answers 2196.
func (s Service) RecoverEnergy(c context.Context, a identity.ActorContext, q RecoverRequest, op operation.Context) (map[string]any, error) {
	return s.mutate(c, a, op, "2196", q, func(c context.Context, sc gen.TimedScope, state d.State, catalog d.Catalog, _ *cd.Stream) (d.Result, error) {
		stack, _, err := s.Stacks.ReadStackTx(c, sc.Tx, a.PlayerID, d.RecoverItem)
		if err != nil {
			return d.Result{}, err
		}
		return d.RecoverEnergy(state, catalog, q.RecoverType, q.Num, stack.Quantity)
	})
}

// Spy answers 2201.
func (s Service) Spy(c context.Context, a identity.ActorContext, goal int64, op operation.Context) (map[string]any, error) {
	return s.mutate(c, a, op, "2201", map[string]int64{"goal_energy": goal}, func(_ context.Context, _ gen.TimedScope, state d.State, catalog d.Catalog, _ *cd.Stream) (d.Result, error) {
		return d.Spy(state, catalog, goal)
	})
}

// Skip answers 2203.
func (s Service) Skip(c context.Context, a identity.ActorContext, op operation.Context) (map[string]any, error) {
	return s.mutate(c, a, op, "2203", struct{}{}, func(_ context.Context, _ gen.TimedScope, state d.State, catalog d.Catalog, _ *cd.Stream) (d.Result, error) {
		return d.Skip(state, catalog)
	})
}

// RandomTask answers 2184.
func (s Service) RandomTask(c context.Context, a identity.ActorContext, op operation.Context) (map[string]any, error) {
	return s.mutate(c, a, op, "2184", struct{}{}, func(_ context.Context, _ gen.TimedScope, state d.State, catalog d.Catalog, stream *cd.Stream) (d.Result, error) {
		return d.RandomTasks(state, catalog, stream)
	})
}

// SelectTask answers 2185.
func (s Service) SelectTask(c context.Context, a identity.ActorContext, selected int64, op operation.Context) (map[string]any, error) {
	return s.mutate(c, a, op, "2185", map[string]int64{"cur_select": selected}, func(_ context.Context, _ gen.TimedScope, state d.State, catalog d.Catalog, _ *cd.Stream) (d.Result, error) {
		return d.SelectTask(state, catalog, selected)
	})
}

// ChangeSummonType answers 2202.
func (s Service) ChangeSummonType(c context.Context, a identity.ActorContext, summonType int64, op operation.Context) (map[string]any, error) {
	return s.mutate(c, a, op, "2202", map[string]int64{"summon_type": summonType}, func(_ context.Context, _ gen.TimedScope, state d.State, catalog d.Catalog, _ *cd.Stream) (d.Result, error) {
		return d.ChangeSummonType(state, catalog, summonType)
	})
}

// NoteInfo answers 2183 as a pure read: it never inserts a progress row.
func (s Service) NoteInfo(c context.Context, a identity.ActorContext, op operation.Context) (map[string]any, error) {
	if !s.ready() || !a.PlayerID.Valid() || op.StartedAt.IsZero() {
		return nil, d.ErrUnavailable
	}
	at := op.StartedAt
	occurrence, err := s.Events.ActiveOccurrenceTx(c, s.Fresh, int64(a.LogicalServerID), d.ActivityID, at)
	if err != nil {
		return nil, err
	}
	if occurrence == nil || occurrence.State(at) != events.PhaseRunning {
		return nil, fmt.Errorf("%w: the activity is not running", d.ErrRefused)
	}
	revision, err := s.Content.ActiveRevision(c, s.Fresh)
	if err != nil {
		return nil, err
	}
	catalog, err := s.Content.EventZhugeCatalogTx(c, s.Fresh, revision)
	if err != nil {
		return nil, err
	}
	day := modes.Day(at)
	initial, err := d.Initial(catalog, day)
	if err != nil {
		return nil, err
	}
	state, _, found, err := s.Store.ReadZhugeStateTx(c, s.Fresh, a.PlayerID, occurrence.ID)
	if err != nil {
		return nil, err
	}
	if !found {
		state = initial
	}
	state = d.ResetDaily(state, day)
	return d.NoteObject(state.Note), nil
}

// LegacyBase answers 2179/2195 with the current base_info.
func (s Service) LegacyBase(c context.Context, a identity.ActorContext, op operation.Context) (map[string]any, error) {
	state, _, err := s.readState(c, a, op)
	if err != nil {
		return nil, err
	}
	return d.BaseObject(state), nil
}

// LegacyBoss answers 2194 with the bare boss_info.
func (s Service) LegacyBoss(c context.Context, a identity.ActorContext, op operation.Context) (map[string]any, error) {
	state, _, err := s.readState(c, a, op)
	if err != nil {
		return nil, err
	}
	return d.BossObject(state), nil
}

// LegacyRank answers 2187, whose client reader is empty.
func (s Service) LegacyRank(c context.Context, a identity.ActorContext, op operation.Context) (map[string]any, error) {
	if _, _, err := s.readState(c, a, op); err != nil {
		return nil, err
	}
	return map[string]any{"list": []any{}}, nil
}

func (s Service) readState(c context.Context, a identity.ActorContext, op operation.Context) (d.State, d.Catalog, error) {
	if !s.ready() || !a.PlayerID.Valid() || op.StartedAt.IsZero() {
		return d.State{}, d.Catalog{}, d.ErrUnavailable
	}
	at := op.StartedAt
	occurrence, err := s.Events.ActiveOccurrenceTx(c, s.Fresh, int64(a.LogicalServerID), d.ActivityID, at)
	if err != nil {
		return d.State{}, d.Catalog{}, err
	}
	if occurrence == nil || occurrence.State(at) != events.PhaseRunning {
		return d.State{}, d.Catalog{}, fmt.Errorf("%w: the activity is not running", d.ErrRefused)
	}
	revision, err := s.Content.ActiveRevision(c, s.Fresh)
	if err != nil {
		return d.State{}, d.Catalog{}, err
	}
	catalog, err := s.Content.EventZhugeCatalogTx(c, s.Fresh, revision)
	if err != nil {
		return d.State{}, d.Catalog{}, err
	}
	day := modes.Day(at)
	initial, err := d.Initial(catalog, day)
	if err != nil {
		return d.State{}, d.Catalog{}, err
	}
	state, _, found, err := s.Store.ReadZhugeStateTx(c, s.Fresh, a.PlayerID, occurrence.ID)
	if err != nil {
		return d.State{}, d.Catalog{}, err
	}
	if !found {
		state = initial
	}
	return d.ResetDaily(state, day), catalog, nil
}

// ClaimMilestone is the 1109 arm of MID 231: the nightly notebook claim with
// no award_id. A refusal is the events claim refusal so MID 231 answers 409.
func (s Service) ClaimMilestone(c context.Context, a identity.ActorContext, activityID, awardID int64, _ int, op operation.Context) (appevents.ClaimResult, error) {
	if activityID != d.ActivityID || awardID != 0 {
		return appevents.ClaimResult{}, fmt.Errorf("%w: activity %d award %d", appevents.ErrClaimRejected, activityID, awardID)
	}
	body, err := s.mutate(c, a, op, "231", ClaimRequest{ActivityID: activityID}, func(_ context.Context, _ gen.TimedScope, state d.State, catalog d.Catalog, _ *cd.Stream) (d.Result, error) {
		return d.ClaimNotebook(state, catalog)
	})
	if err != nil {
		if errors.Is(err, d.ErrRefused) || errors.Is(err, d.ErrInvalid) {
			return appevents.ClaimResult{}, fmt.Errorf("%w: %v", appevents.ErrClaimRejected, err)
		}
		return appevents.ClaimResult{}, err
	}
	awards, err := awardsFromReply(body)
	if err != nil {
		return appevents.ClaimResult{}, err
	}
	return appevents.ClaimResult{Awards: awards}, nil
}

// ClaimDaily is the ClaimService no-tier dispatch for activity 1109.
func (s Service) ClaimDaily(c context.Context, a identity.ActorContext, activityID int64, op operation.Context) (appevents.ClaimResult, error) {
	return s.ClaimMilestone(c, a, activityID, 0, 0, op)
}

func awardsFromReply(body map[string]any) ([]map[string]any, error) {
	raw, present := body["awards"]
	if !present {
		return []map[string]any{}, nil
	}
	switch rows := raw.(type) {
	case []map[string]any:
		return rows, nil
	case []any:
		out := make([]map[string]any, 0, len(rows))
		for _, row := range rows {
			entry, ok := row.(map[string]any)
			if !ok {
				return nil, d.ErrUnavailable
			}
			out = append(out, entry)
		}
		return out, nil
	}
	return nil, d.ErrUnavailable
}

// mutate is the shared §3 transaction of every mutating MID.
func (s Service) mutate(c context.Context, a identity.ActorContext, op operation.Context, mid string, request any, apply func(context.Context, gen.TimedScope, d.State, d.Catalog, *cd.Stream) (d.Result, error)) (map[string]any, error) {
	if !s.ready() || !a.PlayerID.Valid() || op.ID.IsZero() || op.StartedAt.IsZero() {
		return nil, d.ErrUnavailable
	}
	op, err := s.pin(c, op)
	if err != nil {
		return nil, err
	}
	id := receipt.Identity{OwnerKind: "player", OwnerKey: strconv.FormatInt(int64(a.PlayerID), 10), Domain: "events", Operation: "zhuge-" + mid, SemanticKey: op.ID.String()}
	fingerprint, err := receipt.FingerprintRequest(request)
	if err != nil {
		return nil, err
	}
	var out map[string]any
	_, result, err := s.Timed.Run(c, op, modeProfile(), tx.Options{Isolation: tx.Serializable}, retry(), timedReceipt{receipt.Resolver{Reader: s.ReceiptRead, Identity: id, Fingerprint: fingerprint}}, func(c context.Context, sc gen.TimedScope) error {
		at := sc.Operation.DecisionAt()
		if err := s.Fence.FenceActorTx(c, sc.Tx, a, at); err != nil {
			return err
		}
		level, foundLevel, err := s.Levels.PlayerLevelTx(c, sc.Tx, a.PlayerID)
		if err != nil {
			return err
		}
		if !foundLevel || level < d.LevelRequirement {
			return fmt.Errorf("%w: level %d", d.ErrRefused, level)
		}
		roots, err := s.Players.LockPlayerRootsTx(c, sc.Tx, a.LogicalServerID, []identity.PlayerID{a.PlayerID})
		if err != nil {
			return err
		}
		if len(roots) != 1 {
			return fmt.Errorf("%w: player root", d.ErrUnavailable)
		}
		occurrence, err := s.Events.ActiveOccurrenceTx(c, sc.Tx, int64(a.LogicalServerID), d.ActivityID, at)
		if err != nil {
			return err
		}
		if occurrence == nil {
			return fmt.Errorf("%w: the activity is not running", d.ErrRefused)
		}
		locked, err := s.Events.LockOccurrenceSharedTx(c, sc.Tx, occurrence.ID)
		if err != nil {
			return err
		}
		if locked == nil || locked.State(at) != events.PhaseRunning {
			return fmt.Errorf("%w: the activity is not running", d.ErrRefused)
		}
		occurrence = locked
		definition, err := s.Events.DefinitionTx(c, sc.Tx, occurrence.ActivityID, occurrence.DefinitionRevision)
		if err != nil {
			return err
		}
		if definition == nil {
			return d.ErrUnavailable
		}
		if definition.Body.Archetype != events.ArchetypeMinigame {
			return fmt.Errorf("%w: not a minigame", d.ErrRefused)
		}
		revision, _ := sc.Operation.Operation().Policies.Get("content")
		catalog, err := s.Content.EventZhugeCatalogTx(c, sc.Tx, revision)
		if err != nil {
			return err
		}
		day := modes.Day(at)
		initial, err := d.Initial(catalog, day)
		if err != nil {
			return err
		}
		state, least, err := s.Store.LockZhugeStateTx(c, sc.Tx, a.PlayerID, occurrence.ID, initial, at)
		if err != nil {
			return err
		}
		state = d.ResetDaily(state, day)
		if err := state.Validate(); err != nil {
			return err
		}
		stored, found, err := s.Receipts.FindTx(c, sc.Tx, id)
		if err != nil {
			return err
		}
		if found {
			if stored.RequestFingerprint != fingerprint {
				return &receipt.ConflictError{Identity: id}
			}
			return json.Unmarshal(stored.ResultPayload, &out)
		}
		stream := cd.NewStream(sc.Operation.Operation().Derive("events.zhuge/"+mid+"/v1", 0))
		transition, err := apply(c, sc, state, catalog, stream)
		if err != nil {
			return err
		}
		balances := map[string]int64{}
		if err := s.debit(c, sc, a.PlayerID, transition.Cost, balances); err != nil {
			return err
		}
		if err := s.settle(c, sc, a, occurrence, mid, transition.Grants); err != nil {
			return err
		}
		if err := s.Store.SaveZhugeStateTx(c, sc.Tx, a.PlayerID, occurrence.ID, transition.State, transition.State.Base.LeastUseCost, at); err != nil {
			return err
		}
		_ = least
		recorded, _ := changes.Recorded(c)
		for key, amount := range recorded {
			balances[key] = amount
		}
		changes.WriteEconomy(transition.Reply, balances)
		out = transition.Reply
		raw, err := json.Marshal(out)
		if err != nil {
			return err
		}
		r, err := receipt.New(sc.Operation.Operation(), id, d.PolicyID, "gxb.events.zhuge.v1", raw, fingerprint)
		if err != nil {
			return err
		}
		r.PolicyVersion, r.ActorAccountUID, r.ContextID = d.PolicyID, string(a.AccountUID), a.ContextID.UUID()
		_, err = s.Receipts.PutTx(c, sc.Tx, r)
		return err
	})
	if err == nil && result.Reconciled {
		stored, ok := result.Evidence.(receipt.Receipt)
		if !ok {
			return nil, d.ErrUnavailable
		}
		err = json.Unmarshal(stored.ResultPayload, &out)
	}
	return out, err
}

func (s Service) debit(c context.Context, sc gen.TimedScope, player identity.PlayerID, cost d.Cost, balances map[string]int64) error {
	material := i5.MaterialCost{}
	if cost.Crystal > 0 {
		material.Scalars = append(material.Scalars, i5.ScalarMaterialCost{ResourceKey: "crystal", Amount: cost.Crystal})
	}
	for _, item := range cost.Items {
		if item.ItemNum <= 0 || item.ItemID <= 0 {
			continue
		}
		material.Stacks = append(material.Stacks, i5.StackMaterialCost{ItemID: item.ItemID, Amount: item.ItemNum})
	}
	if len(material.Scalars) == 0 && len(material.Stacks) == 0 {
		return nil
	}
	debited, err := s.Costs.DebitMaterialCostTx(c, sc.Tx, player, material, sc.Operation.Operation())
	if errors.Is(err, economy.ErrUnknownResource) {
		return fmt.Errorf("%w: cost unavailable", d.ErrUnavailable)
	}
	if err != nil {
		return err
	}
	for _, scalar := range debited.Scalars {
		balances[scalar.ResourceKey] = scalar.Amount
	}
	return nil
}

func (s Service) settle(c context.Context, sc gen.TimedScope, a identity.ActorContext, occurrence *events.Occurrence, mid string, grants []d.Grant) error {
	if len(grants) == 0 {
		return nil
	}
	current := sc.Operation.Operation()
	lines := make([]grant.Line, 0, len(grants))
	for _, line := range grants {
		if line.ItemID > 0 {
			lines = append(lines, grant.Line{Kind: grant.StackItem, ItemID: line.ItemID, Amount: line.Amount})
			continue
		}
		lines = append(lines, grant.Line{Kind: grant.ScalarCurrency, ResourceKey: line.ResourceKey, Amount: line.Amount})
	}
	businessKey := "event:" + strconv.FormatInt(occurrence.ID, 10) + ":" + strconv.FormatInt(int64(a.PlayerID), 10) + ":zhuge:" + mid + ":" + current.ID.String()
	plan := grant.Plan{PlayerID: a.PlayerID, Source: grant.SourceIdentity{Domain: "events", Operation: "zhuge-" + mid, BusinessKey: businessKey, Occurrence: strconv.FormatInt(occurrence.ID, 10), PolicyVersion: d.PolicyID}, Lines: lines}
	_, err := s.Grants.SettleGrantTx(c, sc.Tx, a, plan, current, i5.GrantTxOptions{AllowOverflowMail: true})
	return err
}

type timedReceipt struct{ receipt.Resolver }

func (r timedReceipt) ResolveTimed(c context.Context, q gen.TimedResolutionRequest) (tx.Resolution, error) {
	return r.Resolve(c, tx.ResolutionRequest{Operation: q.Operation.Operation(), CommitError: q.CommitError, Attempt: q.Attempt})
}

// Details builds the MID 229 details object for one occurrence; it is a pure
// read and never inserts.
type Details struct {
	Store   Store
	Content Content
}

func (b Details) DetailsTx(c context.Context, q tx.Queryer, playerID identity.PlayerID, occurrence events.Occurrence, at time.Time) (map[string]any, error) {
	if b.Store == nil || b.Content == nil || q == nil || !playerID.Valid() || occurrence.ID <= 0 || at.IsZero() {
		return nil, d.ErrUnavailable
	}
	revision, err := b.Content.ActiveRevision(c, q)
	if err != nil {
		return nil, err
	}
	catalog, err := b.Content.EventZhugeCatalogTx(c, q, revision)
	if err != nil {
		return nil, err
	}
	day := modes.Day(at)
	initial, err := d.Initial(catalog, day)
	if err != nil {
		return nil, err
	}
	state, _, found, err := b.Store.ReadZhugeStateTx(c, q, playerID, occurrence.ID)
	if err != nil {
		return nil, err
	}
	if !found {
		state = initial
	}
	state = d.ResetDaily(state, day)
	return d.Details(state), nil
}

// Child is the EA-16 MINIGAME child the settlement job calls for 1109: it
// settles nothing (claim window 0) and purges progress 15 days later.
type Child struct {
	Store Store
}

// SettleMinigameTx is the MINIGAME settlement arm: no unclaimed-reward mail.
func (Child) SettleMinigameTx(context.Context, tx.Tx, events.Occurrence, time.Time) error {
	return nil
}

// PurgeMinigameTx deletes one bounded batch of settled progress rows.
func (c Child) PurgeMinigameTx(ctx context.Context, t tx.Tx, settledBefore time.Time, limit int) (int64, error) {
	if c.Store == nil {
		return 0, d.ErrUnavailable
	}
	return c.Store.PurgeZhugeSettledTx(ctx, t, settledBefore, limit)
}

var _ appevents.MinigameChild = Child{}
