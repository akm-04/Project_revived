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

	ca "gxb.local/backend/v2/internal/application/characterasset"
	combat "gxb.local/backend/v2/internal/application/combat"
	appevents "gxb.local/backend/v2/internal/application/events"
	gen "gxb.local/backend/v2/internal/application/generation"
	"gxb.local/backend/v2/internal/application/i5"
	"gxb.local/backend/v2/internal/application/playerdirectory"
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
	"gxb.local/backend/v2/internal/foundation/ids"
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
	ZhugeLadderTx(context.Context, tx.Queryer, int64, int) ([]d.LadderRow, error)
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
	HeroPieceMappingsTx(context.Context, tx.Queryer, string) ([]character.HeroPieceMapping, error)
	HeroKindsTx(context.Context, tx.Queryer, string, []int64) (map[int64]character.HeroKind, error)
}

// Heroes is the Character owner's story-award seam.
type Heroes interface {
	LockStoryRosterTx(context.Context, tx.Tx, identity.PlayerID) error
	OwnsOriginTx(context.Context, tx.Tx, identity.PlayerID, int64) (bool, error)
	AwardStoryPartnerTx(context.Context, tx.Tx, identity.PlayerID, int64, string, operation.Context) (character.Hero, *character.CollectionAdmissionProof, error)
}

// HeroWire projects a granted hero into the stock award row.
type HeroWire func(character.Hero) (map[string]any, error)

// Fragments is the summon owner's duplicate conversion of an owned hero.
type Fragments interface {
	HeroFragmentsTx(context.Context, tx.Queryer, string, int64) ([2]int64, error)
}

// Directory is the existing I4 profile projection the 2200 rank row reads.
type Directory interface {
	ProfileTx(context.Context, tx.Queryer, identity.PlayerID) (playerdirectory.Profile, bool, error)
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

// BattleCounts is the Girls Log producer port (I9_11_GIRLS_LOG_V1 G2): one
// count per owned hero that fought in a first server-settled result.
type BattleCounts interface {
	ObserveBattleTx(context.Context, tx.Tx, identity.PlayerID, []int64, time.Time) error
}

// CombatPort is the server-report combat seam the 2198 type 7 fight uses, the
// same shape as the 1083 tournament (I11A_EVENT_LVBU_L3_V1).
type CombatPort interface {
	MonsterWaves(int64) ([][]combat.Participant, error)
	StartTx(context.Context, tx.Tx, ca.CoherentReadScope, combat.StartRequest) (combat.Started, error)
	Resolve(context.Context, operation.Context, ids.UUID) (combat.Resolved, error)
	// ResolveForClientBattle is the 2198 request path's explicit client battle
	// decision (CLIENT_BATTLE_ROUTE_V3 ruling 3); the reconciler never calls it.
	ResolveForClientBattle(context.Context, operation.Context, ids.UUID, combat.ClientBattleDecision) (combat.Resolved, error)
	TerminalTx(context.Context, tx.Tx, combat.TerminalRequest) (combat.Settled, error)
}

// Service owns every mutating MID of event 1109.
type Service struct {
	Timed        gen.TimedRunner
	Fresh        tx.Queryer
	Store        Store
	Events       Occurrences
	Content      Content
	Fence        Fence
	Players      playerroot.TxLocker
	Costs        i5.TxMaterialCostDebiter
	Grants       Grants
	Receipts     receipt.Store
	ReceiptRead  receipt.Reader
	Roster       Roster
	Stacks       Stacks
	Privileges   Privileges
	Levels       Levels
	Heroes       Heroes
	HeroWire     HeroWire
	Fragments    Fragments
	Combat       CombatPort
	BattleCounts BattleCounts
	Directory    Directory

	// Notebook counters read the Shared Event Foundation ledgers; nil ports
	// leave the stored state.Base.Missions values untouched.
	Facts         appevents.FactReads
	Spends        appevents.SpendReads
	Gains         appevents.GainReads
	ScrollItemIDs []int64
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

// SummonRequest is MID 2188.
type SummonRequest struct {
	SummonType  int64
	SummonIndex int64
}

// BossRequest is MID 2193.
type BossRequest struct {
	Damage int64
}

// ExchangeRequest is MID 2199.
type ExchangeRequest struct {
	ID int64
}

// ShopRequest is MID 2191.
type ShopRequest struct {
	ItemID int64
}

// UseItemRequest is MID 2192.
type UseItemRequest struct {
	ItemID    int64
	PartnerID int64
}

// ClaimRequest is the 1109 arm of MID 231.
type ClaimRequest struct {
	ActivityID int64
}

func (s Service) ready() bool {
	return s.Timed.Runner.DB != nil && s.Timed.Binder.Time != nil && s.Fresh != nil && s.Store != nil && s.Events != nil &&
		s.Content != nil && s.Fence != nil && s.Players != nil && s.Costs != nil && s.Grants != nil && s.Receipts != nil &&
		s.ReceiptRead != nil && s.Roster != nil && s.Stacks != nil && s.Privileges != nil && s.Levels != nil &&
		s.Heroes != nil && s.HeroWire != nil && s.Fragments != nil && s.Directory != nil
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
	if !s.ready() || !a.PlayerID.Valid() || op.ID.IsZero() || op.StartedAt.IsZero() {
		return nil, d.ErrUnavailable
	}
	op, err := s.pin(c, op)
	if err != nil {
		return nil, err
	}
	revision, _ := op.Policies.Get("content")
	catalog, err := s.Content.EventZhugeCatalogTx(c, s.Fresh, revision)
	if err != nil {
		return nil, err
	}
	dialog, found := catalog.Dialog(q.DialogID)
	if !found {
		return nil, fmt.Errorf("%w: dialog %d", d.ErrUnavailable, q.DialogID)
	}
	if dialog.ResultType == 7 {
		return s.endDialogBattle(c, a, q, op, revision)
	}
	return s.mutate(c, a, op, "2198", q, func(_ context.Context, sc gen.TimedScope, state d.State, catalog d.Catalog, stream *cd.Stream) (d.Result, error) {
		return d.EndDialog(state, catalog, q.EventID, q.DialogID, q.Index, q.Params, nil, stream, sc.Operation.DecisionAt().Unix())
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

// Sweep answers 2178.
func (s Service) Sweep(c context.Context, a identity.ActorContext, op operation.Context) (map[string]any, error) {
	return s.mutate(c, a, op, "2178", struct{}{}, func(c context.Context, sc gen.TimedScope, state d.State, catalog d.Catalog, stream *cd.Stream) (d.Result, error) {
		facts, err := s.sweepFacts(c, sc, a.PlayerID)
		if err != nil {
			return d.Result{}, err
		}
		heroes, err := s.heroLines(c, sc.Tx, sc.Operation.Operation().Policies, catalog)
		if err != nil {
			return d.Result{}, err
		}
		return d.Sweep(state, catalog, facts.TheKStar, facts.Discount, heroes, sc.Operation.DecisionAt().Unix(), stream)
	})
}

// CompleteTask answers 2186.
func (s Service) CompleteTask(c context.Context, a identity.ActorContext, isWin int64, op operation.Context) (map[string]any, error) {
	return s.mutate(c, a, op, "2186", map[string]int64{"is_win": isWin}, func(c context.Context, sc gen.TimedScope, state d.State, catalog d.Catalog, _ *cd.Stream) (d.Result, error) {
		heroes, err := s.heroLines(c, sc.Tx, sc.Operation.Operation().Policies, catalog)
		if err != nil {
			return d.Result{}, err
		}
		return d.CompleteTask(state, catalog, isWin == 1, heroes, sc.Operation.DecisionAt().Unix())
	})
}

// Summon answers 2188.
func (s Service) Summon(c context.Context, a identity.ActorContext, q SummonRequest, op operation.Context) (map[string]any, error) {
	return s.mutate(c, a, op, "2188", q, func(c context.Context, sc gen.TimedScope, state d.State, catalog d.Catalog, stream *cd.Stream) (d.Result, error) {
		heroes, err := s.heroLines(c, sc.Tx, sc.Operation.Operation().Policies, catalog)
		if err != nil {
			return d.Result{}, err
		}
		roster, err := s.Roster.ListHeroesTx(c, sc.Tx, a.PlayerID)
		if err != nil {
			return d.Result{}, err
		}
		return d.SummonBox(state, catalog, q.SummonType, q.SummonIndex, heroStar(roster, 10001144), heroes, sc.Operation.DecisionAt().Unix(), stream)
	})
}

// FightBoss answers 2193.
func (s Service) FightBoss(c context.Context, a identity.ActorContext, q BossRequest, op operation.Context) (map[string]any, error) {
	return s.mutate(c, a, op, "2193", q, func(c context.Context, sc gen.TimedScope, state d.State, catalog d.Catalog, _ *cd.Stream) (d.Result, error) {
		heroes, err := s.heroLines(c, sc.Tx, sc.Operation.Operation().Policies, catalog)
		if err != nil {
			return d.Result{}, err
		}
		return d.FightBoss(state, catalog, q.Damage, heroes, sc.Operation.DecisionAt().Unix())
	})
}

// ExchangeBook answers 2199.
func (s Service) ExchangeBook(c context.Context, a identity.ActorContext, q ExchangeRequest, op operation.Context) (map[string]any, error) {
	return s.mutate(c, a, op, "2199", q, func(c context.Context, sc gen.TimedScope, state d.State, catalog d.Catalog, _ *cd.Stream) (d.Result, error) {
		heroes, err := s.heroLines(c, sc.Tx, sc.Operation.Operation().Policies, catalog)
		if err != nil {
			return d.Result{}, err
		}
		facts, err := s.shopFacts(c, sc, a.PlayerID)
		if err != nil {
			return d.Result{}, err
		}
		return d.ExchangeBook(state, catalog, q.ID, facts, heroes, sc.Operation.DecisionAt().Unix())
	})
}

// BuyShopItem answers 2191.
func (s Service) BuyShopItem(c context.Context, a identity.ActorContext, q ShopRequest, op operation.Context) (map[string]any, error) {
	return s.mutate(c, a, op, "2191", q, func(_ context.Context, sc gen.TimedScope, state d.State, catalog d.Catalog, _ *cd.Stream) (d.Result, error) {
		return d.BuyShopItem(state, catalog, q.ItemID, sc.Operation.DecisionAt().Unix())
	})
}

// UseItem answers 2192.
func (s Service) UseItem(c context.Context, a identity.ActorContext, q UseItemRequest, op operation.Context) (map[string]any, error) {
	return s.mutate(c, a, op, "2192", q, func(c context.Context, sc gen.TimedScope, state d.State, catalog d.Catalog, _ *cd.Stream) (d.Result, error) {
		stack, _, err := s.Stacks.ReadStackTx(c, sc.Tx, a.PlayerID, q.ItemID)
		if err != nil {
			return d.Result{}, err
		}
		return d.UseItem(state, catalog, q.ItemID, q.PartnerID, stack.Quantity)
	})
}

// AdventureLog answers 2200: the player's last twenty grants and the bounded
// logical-server rank by least stamina.
func (s Service) AdventureLog(c context.Context, a identity.ActorContext, op operation.Context) (map[string]any, error) {
	state, _, occurrence, err := s.readState(c, a, op)
	if err != nil {
		return nil, err
	}
	logs := make([]any, 0, len(state.ItemLog))
	for _, entry := range state.ItemLog {
		logs = append(logs, map[string]any{"item_id": entry.ItemID, "item_num": entry.ItemNum, "time": entry.At})
	}
	rows, err := s.Store.ZhugeLadderTx(c, s.Fresh, occurrence.ID, RankLimit)
	if err != nil {
		return nil, err
	}
	rank := make([]any, 0, len(rows))
	for _, row := range rows {
		profile, found, err := s.Directory.ProfileTx(c, s.Fresh, row.Player)
		if err != nil {
			return nil, err
		}
		if !found {
			continue
		}
		rank = append(rank, map[string]any{
			"player_info": map[string]any{"player_id": int64(profile.PlayerID), "player_name": profile.Name, "avatar_id": profile.AvatarID, "avatar_frame_id": profile.AvatarFrameID},
			"cost":        row.Least,
		})
	}
	return map[string]any{"item_logs": logs, "rank_list": rank}, nil
}

// RankLimit is the bounded 2200 world rank (ZR U20: top 50).
const RankLimit = 50

type sweepFacts struct {
	TheKStar int64
	Discount bool
}

// sweepFacts reads the two 2178 inputs: The K.'s star selects the drop pool and
// either 50001736 or 10001200 applies U13's ten-stamina reduction.
func (s Service) sweepFacts(c context.Context, sc gen.TimedScope, player identity.PlayerID) (sweepFacts, error) {
	roster, err := s.Roster.ListHeroesTx(c, sc.Tx, player)
	if err != nil {
		return sweepFacts{}, err
	}
	facts := sweepFacts{TheKStar: heroStar(roster, 10001242)}
	for _, hero := range roster {
		if hero.OriginTableID == 10001200 {
			facts.Discount = true
		}
	}
	stack, _, err := s.Stacks.ReadStackTx(c, sc.Tx, player, 50001736)
	if err != nil {
		return sweepFacts{}, err
	}
	if stack.Quantity > 0 {
		facts.Discount = true
	}
	return facts, nil
}

func heroStar(roster []character.Hero, origin int64) int64 {
	for _, hero := range roster {
		if hero.OriginTableID == origin {
			return hero.Star
		}
	}
	return 0
}

// shopFacts reads the roster and the two memoir stacks the 2199 gates name.
func (s Service) shopFacts(c context.Context, sc gen.TimedScope, player identity.PlayerID) (d.ShopFacts, error) {
	roster, err := s.Roster.ListHeroesTx(c, sc.Tx, player)
	if err != nil {
		return d.ShopFacts{}, err
	}
	facts := d.ShopFacts{Heroes: make(map[int64]d.HeroFact, len(roster)), Items: map[int64]int64{}}
	for _, hero := range roster {
		facts.Heroes[hero.OriginTableID] = d.HeroFact{BaseID: hero.OriginTableID, TableID: hero.TableID, Star: hero.Star, Awakened: hero.TableID != hero.OriginTableID}
	}
	for _, itemID := range []int64{230001006, 230001009} {
		stack, _, err := s.Stacks.ReadStackTx(c, sc.Tx, player, itemID)
		if err != nil {
			return d.ShopFacts{}, err
		}
		facts.Items[itemID] = stack.Quantity
	}
	return facts, nil
}

// heroLinesCache holds one immutable revision's item -> hero map.
var heroLinesCache sync.Map

// heroLines resolves every gift and dropbox item id that awards a hero. A
// piece-mapped id is a hero card whose count is the item count; a hero template
// id is the hero entity itself (2199 gift 90009101).
func (s Service) heroLines(c context.Context, q tx.Queryer, policies policy.Set, catalog d.Catalog) (map[int64]d.HeroLine, error) {
	revision, _ := policies.Get("content")
	if cached, ok := heroLinesCache.Load(revision); ok {
		return cached.(map[int64]d.HeroLine), nil
	}
	candidates := map[int64]struct{}{}
	for _, gift := range catalog.Gifts {
		for _, item := range gift.Items {
			if item.ItemID > 0 {
				candidates[item.ItemID] = struct{}{}
			}
		}
	}
	for _, rows := range catalog.Dropboxes {
		for _, row := range rows {
			if row.ItemID > 0 {
				candidates[row.ItemID] = struct{}{}
			}
		}
	}
	out := make(map[int64]d.HeroLine, len(candidates))
	pieces, err := s.Content.HeroPieceMappingsTx(c, q, revision)
	if err != nil {
		return nil, err
	}
	for _, piece := range pieces {
		if _, present := candidates[piece.ItemID]; present {
			out[piece.ItemID] = d.HeroLine{TableID: piece.OriginTableID, Card: true}
		}
	}
	remaining := make([]int64, 0, len(candidates))
	for itemID := range candidates {
		if _, mapped := out[itemID]; !mapped {
			remaining = append(remaining, itemID)
		}
	}
	if len(remaining) > 0 {
		kinds, err := s.Content.HeroKindsTx(c, q, revision, remaining)
		if err != nil {
			return nil, err
		}
		for itemID := range kinds {
			out[itemID] = d.HeroLine{TableID: itemID}
		}
	}
	heroLinesCache.Store(revision, out)
	return out, nil
}

// heroDecision is one resolved hero award: a hero to materialize or an owned
// hero paying its duplicate conversion.
type heroDecision struct {
	award d.HeroAward
	owned bool
	stone [2]int64
}

// prepareHeroAwards takes the Character roster lock (rank 400, before every I5
// debit) and resolves each hero award.
func (s Service) prepareHeroAwards(c context.Context, sc gen.TimedScope, player identity.PlayerID, revision string, awards []d.HeroAward) ([]heroDecision, error) {
	if len(awards) == 0 {
		return nil, nil
	}
	if err := s.Heroes.LockStoryRosterTx(c, sc.Tx, player); err != nil {
		return nil, err
	}
	out := make([]heroDecision, 0, len(awards))
	seen := make(map[int64]bool, len(awards))
	for _, award := range awards {
		if award.TableID <= 0 || award.Count < 1 || award.AwardIndex < 0 {
			return nil, d.ErrUnavailable
		}
		owned, err := s.Heroes.OwnsOriginTx(c, sc.Tx, player, award.TableID)
		if err != nil {
			return nil, err
		}
		// A ten-draw may carry the same hero twice. The first award creates it
		// and every later one is a duplicate conversion, even though the roster
		// read above still shows it unowned.
		duplicate := seen[award.TableID]
		seen[award.TableID] = true
		decision := heroDecision{award: award, owned: owned || duplicate}
		if decision.owned {
			stone, err := s.Fragments.HeroFragmentsTx(c, sc.Tx, revision, award.TableID)
			if err != nil {
				return nil, fmt.Errorf("%w: hero %d fragments", d.ErrUnavailable, award.TableID)
			}
			decision.stone = stone
		}
		out = append(out, decision)
	}
	return out, nil
}

// awardHeroes materializes new heroes, converts owned or repeated cards through
// the shared owner and fills the reply award rows.
func (s Service) awardHeroes(c context.Context, sc gen.TimedScope, a identity.ActorContext, revision string, decisions []heroDecision, reply map[string]any) ([]d.Grant, error) {
	if len(decisions) == 0 {
		return nil, nil
	}
	awards, ok := reply["awards"].([]any)
	if !ok {
		return nil, d.ErrUnavailable
	}
	extra := make([]d.Grant, 0, len(decisions))
	for _, decision := range decisions {
		if decision.award.AwardIndex >= len(awards) {
			return nil, d.ErrUnavailable
		}
		if decision.owned {
			total := decision.stone[1] * decision.award.Count
			awards[decision.award.AwardIndex] = map[string]any{"table_id": decision.stone[0], "item_num": total, "is_partner": false, "to_stone": true}
			extra = append(extra, d.Grant{ItemID: decision.stone[0], Amount: total})
			continue
		}
		hero, admission, err := s.Heroes.AwardStoryPartnerTx(c, sc.Tx, a.PlayerID, decision.award.TableID, revision, sc.Operation.Operation())
		if err != nil {
			return nil, err
		}
		if admission == nil {
			return nil, fmt.Errorf("%w: the hero %d was already created", d.ErrRefused, decision.award.TableID)
		}
		wire, err := s.HeroWire(hero)
		if err != nil {
			return nil, err
		}
		wire["is_partner"] = true
		wire["to_stone"] = false
		wire["item_num"] = int64(1)
		awards[decision.award.AwardIndex] = wire
		if decision.award.Count == 1 {
			continue
		}
		stone, err := s.Fragments.HeroFragmentsTx(c, sc.Tx, revision, decision.award.TableID)
		if err != nil {
			return nil, fmt.Errorf("%w: hero %d fragments", d.ErrUnavailable, decision.award.TableID)
		}
		// The box window has one fixed slot per draw, so the extra cards of a
		// newly materialized hero convert to stones without an extra reply row
		// (ZhugeOpenTenBoxWindow.lua:88-101,347-355). The stones are granted in
		// the same settlement and reach the backpack on its next refresh.
		total := stone[1] * (decision.award.Count - 1)
		extra = append(extra, d.Grant{ItemID: stone[0], Amount: total})
	}
	reply["awards"] = awards
	return extra, nil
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
	state, _, _, err := s.readState(c, a, op)
	if err != nil {
		return nil, err
	}
	return d.BaseObject(state), nil
}

// LegacyBoss answers 2194 with the bare boss_info.
func (s Service) LegacyBoss(c context.Context, a identity.ActorContext, op operation.Context) (map[string]any, error) {
	state, _, _, err := s.readState(c, a, op)
	if err != nil {
		return nil, err
	}
	return d.BossObject(state), nil
}

// LegacyRank answers 2187, whose client reader is empty.
func (s Service) LegacyRank(c context.Context, a identity.ActorContext, op operation.Context) (map[string]any, error) {
	if _, _, _, err := s.readState(c, a, op); err != nil {
		return nil, err
	}
	return map[string]any{"list": []any{}}, nil
}

func (s Service) readState(c context.Context, a identity.ActorContext, op operation.Context) (d.State, d.Catalog, *events.Occurrence, error) {
	if !s.ready() || !a.PlayerID.Valid() || op.StartedAt.IsZero() {
		return d.State{}, d.Catalog{}, nil, d.ErrUnavailable
	}
	at := op.StartedAt
	occurrence, err := s.Events.ActiveOccurrenceTx(c, s.Fresh, int64(a.LogicalServerID), d.ActivityID, at)
	if err != nil {
		return d.State{}, d.Catalog{}, nil, err
	}
	if occurrence == nil || occurrence.State(at) != events.PhaseRunning {
		return d.State{}, d.Catalog{}, nil, fmt.Errorf("%w: the activity is not running", d.ErrRefused)
	}
	revision, err := s.Content.ActiveRevision(c, s.Fresh)
	if err != nil {
		return d.State{}, d.Catalog{}, nil, err
	}
	catalog, err := s.Content.EventZhugeCatalogTx(c, s.Fresh, revision)
	if err != nil {
		return d.State{}, d.Catalog{}, nil, err
	}
	day := modes.Day(at)
	initial, err := d.Initial(catalog, day)
	if err != nil {
		return d.State{}, d.Catalog{}, nil, err
	}
	state, _, found, err := s.Store.ReadZhugeStateTx(c, s.Fresh, a.PlayerID, occurrence.ID)
	if err != nil {
		return d.State{}, d.Catalog{}, nil, err
	}
	if !found {
		state = initial
	}
	state = d.ResetDaily(state, day)
	missions, err := s.notebookMissions(c, s.Fresh, a.PlayerID, occurrence, revision, at, state.Base.Missions)
	if err != nil {
		return d.State{}, d.Catalog{}, nil, err
	}
	state.Base.Missions = missions
	return state, catalog, occurrence, nil
}

// ClaimMilestone is the 1109 arm of MID 231: the nightly notebook claim with
// no award_id. A refusal is the events claim refusal so MID 231 answers 409.
func (s Service) ClaimMilestone(c context.Context, a identity.ActorContext, activityID, awardID int64, _ int, op operation.Context) (appevents.ClaimResult, error) {
	if activityID != d.ActivityID || awardID != 0 {
		return appevents.ClaimResult{}, fmt.Errorf("%w: activity %d award %d", appevents.ErrClaimRejected, activityID, awardID)
	}
	body, err := s.mutate(c, a, op, "231", ClaimRequest{ActivityID: activityID}, func(c context.Context, sc gen.TimedScope, state d.State, catalog d.Catalog, _ *cd.Stream) (d.Result, error) {
		at := sc.Operation.DecisionAt()
		occurrence, err := s.Events.ActiveOccurrenceTx(c, sc.Tx, int64(a.LogicalServerID), d.ActivityID, at)
		if err != nil {
			return d.Result{}, err
		}
		revision, _ := sc.Operation.Operation().Policies.Get("content")
		missions, err := s.notebookMissions(c, sc.Tx, a.PlayerID, occurrence, revision, at, state.Base.Missions)
		if err != nil {
			return d.Result{}, err
		}
		state.Base.Missions = missions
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
		stream := cd.NewStream(sc.Operation.Operation().Derive("events.zhuge/"+mid+"/v1/"+strconv.FormatInt(int64(a.PlayerID), 10), 0))
		transition, err := apply(c, sc, state, catalog, stream)
		if err != nil {
			return err
		}
		_ = least
		return s.settleTransition(c, sc, a, occurrence, mid, revision, transition, fingerprint, id, &out)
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

// settleTransition applies one pure transition's awards, costs, grants, state
// save and receipt. Both the single-transaction MIDs and the two-transaction
// 2198 type 7 fight settle through it, so the receipt stays the one answer.
func (s Service) settleTransition(c context.Context, sc gen.TimedScope, a identity.ActorContext, occurrence *events.Occurrence, mid, revision string, transition d.Result, fingerprint [32]byte, id receipt.Identity, out *map[string]any) error {
	at := sc.Operation.DecisionAt()
	decisions, err := s.prepareHeroAwards(c, sc, a.PlayerID, revision, transition.HeroAwards)
	if err != nil {
		return err
	}
	balances := map[string]int64{}
	if err := s.debit(c, sc, a.PlayerID, transition.Cost, balances); err != nil {
		return err
	}
	heroGrants, err := s.awardHeroes(c, sc, a, revision, decisions, transition.Reply)
	if err != nil {
		return err
	}
	for _, grant := range heroGrants {
		transition.State.LogGrant(grant.ItemID, grant.Amount, at.Unix())
	}
	if err := s.settle(c, sc, a, occurrence, mid, append(transition.Grants, heroGrants...)); err != nil {
		return err
	}
	if err := s.Store.SaveZhugeStateTx(c, sc.Tx, a.PlayerID, occurrence.ID, transition.State, transition.State.Base.LeastUseCost, at); err != nil {
		return err
	}
	recorded, _ := changes.Recorded(c)
	for key, amount := range recorded {
		balances[key] = amount
	}
	changes.WriteEconomy(transition.Reply, balances)
	*out = transition.Reply
	raw, err := json.Marshal(*out)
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

	Facts         appevents.FactReads
	Spends        appevents.SpendReads
	Gains         appevents.GainReads
	ScrollItemIDs []int64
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
	missions, err := b.notebookMissions(c, q, playerID, occurrence, revision, at, state.Base.Missions)
	if err != nil {
		return nil, err
	}
	state.Base.Missions = missions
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
