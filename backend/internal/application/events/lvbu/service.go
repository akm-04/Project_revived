// Package lvbu applies the event 1083 child rules (I11A_EVENT_LVBU_V1) in one
// receipt-bound transaction per mutating MID: actor fence, player root, the
// occurrence snapshot, the progress row, the pure transition, I5 debits and
// grants, the row upsert and the reply.
package lvbu

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	ca "gxb.local/backend/v2/internal/application/characterasset"
	"gxb.local/backend/v2/internal/application/combat"
	appevents "gxb.local/backend/v2/internal/application/events"
	gen "gxb.local/backend/v2/internal/application/generation"
	"gxb.local/backend/v2/internal/application/i5"
	"gxb.local/backend/v2/internal/application/playerdirectory"
	"gxb.local/backend/v2/internal/application/playerroot"
	"gxb.local/backend/v2/internal/domain/character"
	cd "gxb.local/backend/v2/internal/domain/combat"
	"gxb.local/backend/v2/internal/domain/economy"
	"gxb.local/backend/v2/internal/domain/events"
	d "gxb.local/backend/v2/internal/domain/events/lvbu"
	"gxb.local/backend/v2/internal/domain/grant"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/domain/itemsenergy"
	"gxb.local/backend/v2/internal/domain/modes"
	"gxb.local/backend/v2/internal/domain/topfloor"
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

// Client hard-coded shop unlock items (LvbuShopWindow.lua:64,74); the other
// gates read the Kratos and Lvlingqi heroes named by the generated catalogue.
const (
	memoirUnlockItem       int64 = 230001005
	raisingChildUnlockItem int64 = 230001008
)

// twiceAwakeCompleteRawStage is xyd.AwakeTwiceStage.COMPLETE: the character raw
// awakening stage the client treats as twice-awakened (enums.lua:2309-2314).
const twiceAwakeCompleteRawStage int64 = 3

// heroItemType is the client item table row of a hero: gift vectors name the
// hero by this entry instead of a stack item (eventstore.ContentGifts uses the
// same rule).
const heroItemType int64 = -1

// Store is the event 1083 progress port.
type Store interface {
	ReadLvbuStateTx(context.Context, tx.Queryer, identity.PlayerID, int64) (d.State, int64, bool, error)
	LockLvbuStateTx(context.Context, tx.Tx, identity.PlayerID, int64, d.State, time.Time) (d.State, int64, error)
	SaveLvbuStateTx(context.Context, tx.Tx, identity.PlayerID, int64, d.State, int64, time.Time) error
	PurgeLvbuSettledTx(context.Context, tx.Tx, time.Time, int) (int64, error)
	LvbuCandidatesTx(context.Context, tx.Queryer, int64, identity.PlayerID, int64, int, []int64) ([]d.Candidate, error)
	LvbuLadderTx(context.Context, tx.Queryer, int64, int) ([]d.LadderRow, error)
	LvbuSelfRankTx(context.Context, tx.Queryer, int64, identity.PlayerID, int64) (int64, error)
	InsertLvbuRecordTx(context.Context, tx.Tx, d.Record) error
	SettleLvbuRecordTx(context.Context, tx.Tx, d.Record) (bool, error)
	DeletePendingLvbuRecordTx(context.Context, tx.Tx, d.Record) error
	ReadLvbuRecordsTx(context.Context, tx.Queryer, identity.PlayerID, int64, int) ([]d.Record, error)
	ReadPendingLvbuRecordTx(context.Context, tx.Queryer, identity.PlayerID, int64) (d.Record, bool, error)
	ListPendingLvbuRunsTx(context.Context, tx.Queryer, time.Time, int) ([]d.Record, error)
	ReadLvbuRecordTx(context.Context, tx.Queryer, identity.PlayerID, ids.UUID) (d.Record, bool, error)
	PurgeLvbuRecordsSettledTx(context.Context, tx.Tx, time.Time, int) (int64, error)
	HasPendingLvbuRunsSettledBeforeTx(context.Context, tx.Queryer, time.Time) (bool, error)
}

// Occurrences is the events owner reads and locks the child needs.
type Occurrences interface {
	ActiveOccurrenceTx(context.Context, tx.Queryer, int64, int64, time.Time) (*events.Occurrence, error)
	LockOccurrenceSharedTx(context.Context, tx.Tx, int64) (*events.Occurrence, error)
	DefinitionTx(context.Context, tx.Queryer, int64, int64) (*appevents.DefinitionRecord, error)
}

// Content reads the catalog of the pinned immutable content revision.
type Content interface {
	ActiveRevision(context.Context, tx.Queryer) (string, error)
	EventLvbuCatalogTx(context.Context, tx.Queryer, string) (d.Catalog, error)
	HeroAcquisitionByItemTx(context.Context, tx.Queryer, string, int64) (character.HeroAcquisitionTemplate, error)
	DailyBuyInputsTx(context.Context, tx.Queryer, string) (itemsenergy.Catalog, error)
	TopFloorCatalogTx(context.Context, tx.Queryer, string) (topfloor.Catalog, error)
}

// Fence is the I5 actor fence.
type Fence interface {
	FenceActorTx(context.Context, tx.Tx, identity.ActorContext, time.Time) error
}

// Grants is the I5 caller-transaction settlement seam.
type Grants interface {
	SettleGrantTx(context.Context, tx.Tx, identity.ActorContext, grant.Plan, operation.Context, i5.GrantTxOptions) (i5.GrantResult, error)
}

// Heroes is the Character owner's story-award seam: the same one the summon
// reply builds its hero rows from.
type Heroes interface {
	LockStoryRosterTx(context.Context, tx.Tx, identity.PlayerID) error
	OwnsOriginTx(context.Context, tx.Tx, identity.PlayerID, int64) (bool, error)
	AwardStoryPartnerTx(context.Context, tx.Tx, identity.PlayerID, int64, string, operation.Context) (character.Hero, *character.CollectionAdmissionProof, error)
}

// HeroWire projects an awarded hero into the stock row (heroproj.StockAwardHero).
type HeroWire func(character.Hero) (map[string]any, error)

// Fragments is the summon owner's duplicate conversion of an owned hero.
type Fragments interface {
	HeroFragmentsTx(context.Context, tx.Queryer, string, int64) ([2]int64, error)
}

// Roster is the Character roster read the shop gates use.
type Roster interface {
	ListHeroesTx(context.Context, tx.Queryer, identity.PlayerID) ([]character.Hero, error)
}

// Awakenings reads the twice-awake stage that selects the fengxian tier.
type Awakenings interface {
	ListRawAwakeningsTx(context.Context, tx.Queryer, identity.PlayerID, []int64) (map[int64]character.RawAwakeningBirth, error)
}

// Privileges is the existing Commerce VIP reader (commerceprivilege.Provider).
type Privileges interface {
	SnapshotTx(context.Context, tx.Queryer, identity.PlayerID, time.Time) (i5.PrivilegeSnapshot, error)
}

// Stacks reads the I5 item counts the 1430/1438 gates use.
type Stacks interface {
	ReadStackTx(context.Context, tx.Queryer, identity.PlayerID, int64) (economy.StackState, bool, error)
}

// Balances reads the lvbu_coin balance a negative 1426 row clamps its loss to.
type Balances interface {
	ReadScalarTx(context.Context, tx.Queryer, identity.PlayerID, string) (economy.ScalarBalance, bool, error)
}

// CombatPort is the server-resolved battle owner seam for the tournament
// rounds (I11A_EVENT_LVBU_L3_V1 sections 1-3).
type CombatPort interface {
	StartManyTx(context.Context, tx.Tx, ca.CoherentReadScope, []combat.StartRequest) ([]combat.Started, error)
	Resolve(context.Context, operation.Context, ids.UUID) (combat.Resolved, error)
	// ResolveForClientBattle is the 1431 request's explicit client battle decision.
	ResolveForClientBattle(context.Context, operation.Context, ids.UUID, combat.ClientBattleDecision) (combat.Resolved, error)
	// ResolveBatchForClientBattle is the 1431 request's wave issue and resolution
	// (CLIENT_BATTLE_ROUTE_V3 wave 2a); the stock re-send continues its waves.
	ResolveBatchForClientBattle(context.Context, operation.Context, []ids.UUID, combat.ClientBattleDecision) ([]combat.Resolved, error)
	TerminalTx(context.Context, tx.Tx, combat.TerminalRequest) (combat.Settled, error)
	CloseTx(context.Context, tx.Tx, combat.TerminalRequest) (combat.Closed, error)
	// CloseFailedRunTx closes a run's remaining rounds around a required
	// PERMANENT_FAILED round in the caller's transaction.
	CloseFailedRunTx(context.Context, tx.Tx, []combat.TerminalRequest) ([]combat.Closed, error)
	CurrentAttemptTx(context.Context, tx.Queryer, cd.Locator) (combat.CurrentAttempt, bool, error)
	AttemptTx(context.Context, tx.Queryer, ids.UUID) (cd.Attempt, bool, error)
	// ResolutionTx reads a round's persisted resolution while it is still
	// RESOLUTION_READY.
	ResolutionTx(context.Context, tx.Queryer, ids.UUID) (combat.Resolved, bool, error)
	ReplayTx(context.Context, tx.Queryer, ids.UUID, cd.Retention, time.Time) (combat.Resolved, bool, error)
}

// Directory is the existing I4 player profile projection the rank window reads.
type Directory interface {
	ProfileTx(context.Context, tx.Queryer, identity.PlayerID) (playerdirectory.Profile, bool, error)
}

// Service owns every mutating MID of event 1083.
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
	Heroes      Heroes
	HeroWire    HeroWire
	Fragments   Fragments
	Roster      Roster
	Awakenings  Awakenings
	Privileges  Privileges
	Stacks      Stacks
	Balances    Balances
	Combat      CombatPort
	Directory   Directory
}

// GoForwardRequest is MID 1426.
type GoForwardRequest struct {
	CampaignID int64
	EventID    int64
	IsSucc     int64
}

// SetTeamRequest is MID 1425/1434.
type SetTeamRequest struct {
	Team []int64
}

// SummonRequest is MID 1428.
type SummonRequest struct {
	SummonType  int64
	SummonIndex int64
}

// ShopRequest is MID 1430/3117.
type ShopRequest struct {
	ID  int64
	Num int64
}

// ExchangeRequest is MID 1437.
type ExchangeRequest struct {
	ID int64
}

// ClaimRequest is the 1083 arm of MID 231.
type ClaimRequest struct {
	ActivityID int64
	AwardID    int64
}

func (s Service) ready() bool {
	return s.Timed.Runner.DB != nil && s.Timed.Binder.Time != nil && s.Fresh != nil && s.Store != nil && s.Events != nil && s.Content != nil &&
		s.Fence != nil && s.Players != nil && s.Costs != nil && s.Grants != nil && s.Receipts != nil && s.ReceiptRead != nil &&
		s.Heroes != nil && s.HeroWire != nil && s.Fragments != nil && s.Roster != nil && s.Awakenings != nil &&
		s.Privileges != nil && s.Stacks != nil && s.Balances != nil
}

func modeProfile() tx.Profile {
	return tx.Profile{Name: "events-lvbu", AcquireTimeout: 2 * time.Second, LockTimeout: 5 * time.Second, StatementTimeout: 10 * time.Second, TransactionTimeout: 30 * time.Second, CleanupTimeout: 2 * time.Second, ReconcileTimeout: 10 * time.Second, OperationTimeout: 60 * time.Second}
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

// RandomTeam answers 1424.
func (s Service) RandomTeam(c context.Context, a identity.ActorContext, op operation.Context) (map[string]any, error) {
	return s.mutate(c, a, op, "1424", struct{}{}, func(_ context.Context, _ gen.TimedScope, state d.State, catalog d.Catalog, stream *cd.Stream) (d.Result, error) {
		return d.RandomTeam(state, catalog, stream)
	})
}

// SetTeam answers 1425.
func (s Service) SetTeam(c context.Context, a identity.ActorContext, team []int64, op operation.Context) (map[string]any, error) {
	return s.mutate(c, a, op, "1425", SetTeamRequest{Team: team}, func(_ context.Context, _ gen.TimedScope, state d.State, _ d.Catalog, _ *cd.Stream) (d.Result, error) {
		return d.SetTeam(state, team)
	})
}

// GoForward answers 1426.
func (s Service) GoForward(c context.Context, a identity.ActorContext, q GoForwardRequest, op operation.Context) (map[string]any, error) {
	return s.mutate(c, a, op, "1426", q, func(c context.Context, sc gen.TimedScope, state d.State, catalog d.Catalog, stream *cd.Stream) (d.Result, error) {
		balance, _, err := s.Balances.ReadScalarTx(c, sc.Tx, a.PlayerID, "lvbu_coin")
		if err != nil {
			return d.Result{}, err
		}
		return d.GoForward(state, catalog, q.CampaignID, q.EventID, q.IsSucc, balance.Amount, stream)
	})
}

// BuyWalk answers 1427.
func (s Service) BuyWalk(c context.Context, a identity.ActorContext, op operation.Context) (map[string]any, error) {
	return s.mutate(c, a, op, "1427", struct{}{}, func(_ context.Context, _ gen.TimedScope, state d.State, catalog d.Catalog, _ *cd.Stream) (d.Result, error) {
		return d.BuyWalk(state, catalog)
	})
}

// SetCurrentHero answers 1434.
func (s Service) SetCurrentHero(c context.Context, a identity.ActorContext, team []int64, op operation.Context) (map[string]any, error) {
	return s.mutate(c, a, op, "1434", SetTeamRequest{Team: team}, func(_ context.Context, _ gen.TimedScope, state d.State, _ d.Catalog, _ *cd.Stream) (d.Result, error) {
		return d.SetCurrentHero(state, team)
	})
}

// GiveUpTeam answers 1435.
func (s Service) GiveUpTeam(c context.Context, a identity.ActorContext, op operation.Context) (map[string]any, error) {
	return s.mutate(c, a, op, "1435", struct{}{}, func(_ context.Context, _ gen.TimedScope, state d.State, _ d.Catalog, _ *cd.Stream) (d.Result, error) {
		return d.GiveUpTeam(state)
	})
}

// ShowRule answers 1536.
func (s Service) ShowRule(c context.Context, a identity.ActorContext, op operation.Context) (map[string]any, error) {
	return s.mutate(c, a, op, "1536", struct{}{}, func(_ context.Context, _ gen.TimedScope, state d.State, _ d.Catalog, _ *cd.Stream) (d.Result, error) {
		return d.ShowRule(state)
	})
}

// Summon answers 1428.
func (s Service) Summon(c context.Context, a identity.ActorContext, q SummonRequest, op operation.Context) (map[string]any, error) {
	return s.mutate(c, a, op, "1428", q, func(_ context.Context, _ gen.TimedScope, state d.State, catalog d.Catalog, stream *cd.Stream) (d.Result, error) {
		return d.Summon(state, catalog, q.SummonType, q.SummonIndex, stream)
	})
}

// ClaimMilestone answers the 1083 arm of MID 231: one raffle milestone per
// occurrence. A permanent refusal is the events claim refusal so the MID 231
// edge keeps answering 409 (EA-7).
func (s Service) ClaimMilestone(c context.Context, a identity.ActorContext, activityID, awardID int64, _ int, op operation.Context) (appevents.ClaimResult, error) {
	if activityID != d.ActivityID {
		return appevents.ClaimResult{}, fmt.Errorf("%w: activity %d is not 1083", appevents.ErrClaimRejected, activityID)
	}
	q := ClaimRequest{ActivityID: activityID, AwardID: awardID}
	body, err := s.mutate(c, a, op, "231", q, func(c context.Context, sc gen.TimedScope, state d.State, catalog d.Catalog, _ *cd.Stream) (d.Result, error) {
		heroes, err := s.heroGiftItems(c, sc, catalog)
		if err != nil {
			return d.Result{}, err
		}
		return d.ClaimMilestone(state, catalog, awardID, heroes)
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

// ShopExchange answers 1437.
func (s Service) ShopExchange(c context.Context, a identity.ActorContext, q ExchangeRequest, op operation.Context) (map[string]any, error) {
	return s.mutate(c, a, op, "1437", q, func(c context.Context, sc gen.TimedScope, state d.State, catalog d.Catalog, _ *cd.Stream) (d.Result, error) {
		snapshot, err := s.Privileges.SnapshotTx(c, sc.Tx, a.PlayerID, sc.Operation.DecisionAt())
		if err != nil {
			return d.Result{}, err
		}
		heroes, err := s.heroGiftItems(c, sc, catalog)
		if err != nil {
			return d.Result{}, err
		}
		return d.ShopExchange(state, catalog, q.ID, snapshot.VIPLevel, heroes)
	})
}

// GetCard answers 1438.
func (s Service) GetCard(c context.Context, a identity.ActorContext, op operation.Context) (map[string]any, error) {
	return s.mutate(c, a, op, "1438", struct{}{}, func(c context.Context, sc gen.TimedScope, state d.State, catalog d.Catalog, _ *cd.Stream) (d.Result, error) {
		hero, err := catalog.MiscInt("lvbu_partner_id")
		if err != nil {
			return d.Result{}, d.ErrUnavailable
		}
		card, err := catalog.MiscInt("lvbu_broken_card")
		if err != nil {
			return d.Result{}, d.ErrUnavailable
		}
		heroes, err := s.Roster.ListHeroesTx(c, sc.Tx, a.PlayerID)
		if err != nil {
			return d.Result{}, err
		}
		_, owned := heroByOrigin(heroes, hero)
		stack, _, err := s.Stacks.ReadStackTx(c, sc.Tx, a.PlayerID, card)
		if err != nil {
			return d.Result{}, err
		}
		return d.CardGrant(state, catalog, d.CardFacts{HeroOwned: owned, CardCount: stack.Quantity})
	})
}

// Repair answers 1429.
func (s Service) Repair(c context.Context, a identity.ActorContext, op operation.Context) (map[string]any, error) {
	return s.mutate(c, a, op, "1429", struct{}{}, func(_ context.Context, _ gen.TimedScope, state d.State, catalog d.Catalog, _ *cd.Stream) (d.Result, error) {
		return d.Repair(state, catalog)
	})
}

// ShopBuy answers 1430.
func (s Service) ShopBuy(c context.Context, a identity.ActorContext, q ShopRequest, op operation.Context) (map[string]any, error) {
	return s.mutate(c, a, op, "1430", q, func(c context.Context, sc gen.TimedScope, state d.State, catalog d.Catalog, _ *cd.Stream) (d.Result, error) {
		facts, err := s.shopFacts(c, sc, a.PlayerID, catalog)
		if err != nil {
			return d.Result{}, err
		}
		heroes, err := s.heroGiftItems(c, sc, catalog)
		if err != nil {
			return d.Result{}, err
		}
		return d.ShopBuy(state, catalog, q.ID, q.Num, facts, heroes)
	})
}

// ExchangeLvbuSP answers 3117: the client names the stage it computed from its
// own hero; the server re-derives it and refuses a stale request.
func (s Service) ExchangeLvbuSP(c context.Context, a identity.ActorContext, q ShopRequest, op operation.Context) (map[string]any, error) {
	return s.mutate(c, a, op, "3117", q, func(c context.Context, sc gen.TimedScope, state d.State, catalog d.Catalog, _ *cd.Stream) (d.Result, error) {
		facts, err := s.shopFacts(c, sc, a.PlayerID, catalog)
		if err != nil {
			return d.Result{}, err
		}
		stage := d.LvbuspStage(catalog, facts.KratosStar, facts.KratosFengxianTier)
		if stage <= 0 {
			return d.Result{}, fmt.Errorf("%w: the SP shop is not unlocked", d.ErrRefused)
		}
		if q.ID != stage {
			return d.Result{}, fmt.Errorf("%w: the SP stage moved to %d", d.ErrRefused, stage)
		}
		heroes, err := s.heroGiftItems(c, sc, catalog)
		if err != nil {
			return d.Result{}, err
		}
		return d.ExchangeLvbuSP(state, catalog, stage, q.Num, heroes)
	})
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
	id := receipt.Identity{OwnerKind: "player", OwnerKey: strconv.FormatInt(int64(a.PlayerID), 10), Domain: "events", Operation: "lvbu-" + mid, SemanticKey: op.ID.String()}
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
		catalog, err := s.Content.EventLvbuCatalogTx(c, sc.Tx, revision)
		if err != nil {
			return err
		}
		day := modes.Day(at)
		initial, err := d.Initial(catalog, day)
		if err != nil {
			return err
		}
		state, score, err := s.Store.LockLvbuStateTx(c, sc.Tx, a.PlayerID, occurrence.ID, initial, at)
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
		stream := cd.NewStream(sc.Operation.Operation().Derive("events.lvbu/"+mid+"/v1", 0))
		transition, err := apply(c, sc, state, catalog, stream)
		if err != nil {
			return err
		}
		decisions, err := s.prepareHeroes(c, sc, a.PlayerID, revision, transition.HeroAwards)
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
		if err := s.settle(c, sc, a, occurrence, mid, append(transition.Grants, heroGrants...)); err != nil {
			return err
		}
		if err := s.Store.SaveLvbuStateTx(c, sc.Tx, a.PlayerID, occurrence.ID, transition.State, score, at); err != nil {
			return err
		}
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
		r, err := receipt.New(sc.Operation.Operation(), id, d.PolicyID, "gxb.events.lvbu.v1", raw, fingerprint)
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

// heroDecision is one resolved HeroAward: a hero to materialize, or an owned
// hero paying its fragments.
type heroDecision struct {
	award d.HeroAward
	owned bool
	stone [2]int64
}

// prepareHeroes takes the Character roster lock (rank 400, before every I5
// debit) and refuses an owned hero the transition must not duplicate.
func (s Service) prepareHeroes(c context.Context, sc gen.TimedScope, player identity.PlayerID, revision string, awards []d.HeroAward) ([]heroDecision, error) {
	if len(awards) == 0 {
		return nil, nil
	}
	if err := s.Heroes.LockStoryRosterTx(c, sc.Tx, player); err != nil {
		return nil, err
	}
	out := make([]heroDecision, 0, len(awards))
	for _, award := range awards {
		owned, err := s.Heroes.OwnsOriginTx(c, sc.Tx, player, award.TableID)
		if err != nil {
			return nil, err
		}
		decision := heroDecision{award: award, owned: owned}
		if owned {
			if award.RefuseWhenOwned {
				return nil, fmt.Errorf("%w: the hero %d is owned", d.ErrRefused, award.TableID)
			}
			stone, err := s.Fragments.HeroFragmentsTx(c, sc.Tx, revision, award.TableID)
			if err != nil {
				return nil, fmt.Errorf("%w: the hero %d fragments", d.ErrUnavailable, award.TableID)
			}
			decision.stone = stone
		}
		out = append(out, decision)
	}
	return out, nil
}

// awardHeroes materializes the new heroes and fills their reply rows; an owned
// gift hero pays the stone line instead.
func (s Service) awardHeroes(c context.Context, sc gen.TimedScope, a identity.ActorContext, revision string, decisions []heroDecision, reply map[string]any) ([]d.Grant, error) {
	extra := make([]d.Grant, 0, len(decisions))
	for _, decision := range decisions {
		if decision.owned {
			extra = append(extra, d.Grant{ItemID: decision.stone[0], Amount: decision.stone[1]})
			if err := fillAwardRow(reply, decision.award.AwardIndex, map[string]any{"table_id": decision.stone[0], "item_num": decision.stone[1], "to_stone": true, "is_partner": false}); err != nil {
				return nil, err
			}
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
		if decision.award.ReplyKey != "" {
			reply[decision.award.ReplyKey] = wire
			continue
		}
		wire["is_partner"] = true
		wire["to_stone"] = false
		wire["item_num"] = int64(1)
		if err := fillAwardRow(reply, decision.award.AwardIndex, wire); err != nil {
			return nil, err
		}
	}
	return extra, nil
}

func fillAwardRow(reply map[string]any, index int, row map[string]any) error {
	if index < 0 {
		return nil
	}
	awards, ok := reply["awards"].([]any)
	if !ok || index >= len(awards) {
		return d.ErrUnavailable
	}
	awards[index] = row
	return nil
}

// shopFacts reads the roster and backpack facts the shop gates re-check.
func (s Service) shopFacts(c context.Context, sc gen.TimedScope, player identity.PlayerID, catalog d.Catalog) (d.ShopFacts, error) {
	kratosID, err := catalog.MiscInt("lvbu_partner_id")
	if err != nil {
		return d.ShopFacts{}, d.ErrUnavailable
	}
	lvlingqiID, err := catalog.MiscInt("lvlingqi_partner_id")
	if err != nil {
		return d.ShopFacts{}, d.ErrUnavailable
	}
	lilyID, err := s.fengxianHeroID(c, sc, catalog)
	if err != nil {
		return d.ShopFacts{}, err
	}
	heroes, err := s.Roster.ListHeroesTx(c, sc.Tx, player)
	if err != nil {
		return d.ShopFacts{}, err
	}
	facts := d.ShopFacts{}
	kratos, hasKratos := heroByOrigin(heroes, kratosID)
	lvlingqi, hasLvlingqi := heroByOrigin(heroes, lvlingqiID)
	lily, hasLily := heroByOrigin(heroes, lilyID)
	partners := make([]int64, 0, 3)
	if hasKratos {
		partners = append(partners, kratos.PartnerID)
	}
	if hasLvlingqi {
		partners = append(partners, lvlingqi.PartnerID)
	}
	if hasLily {
		partners = append(partners, lily.PartnerID)
	}
	raw, err := s.Awakenings.ListRawAwakeningsTx(c, sc.Tx, player, partners)
	if err != nil {
		return d.ShopFacts{}, err
	}
	if hasKratos {
		facts.KratosStar = kratos.Star
		facts.KratosAwakened = kratos.TableID != kratos.OriginTableID
		facts.KratosFengxianTier = awakenTier(kratos, raw)
	}
	if hasLvlingqi {
		facts.LvlingqiAwakened = lvlingqi.TableID != lvlingqi.OriginTableID
	}
	if hasLily {
		facts.LilyStar = lily.Star
	}
	memoir, _, err := s.Stacks.ReadStackTx(c, sc.Tx, player, memoirUnlockItem)
	if err != nil {
		return d.ShopFacts{}, err
	}
	raisingChild, _, err := s.Stacks.ReadStackTx(c, sc.Tx, player, raisingChildUnlockItem)
	if err != nil {
		return d.ShopFacts{}, err
	}
	facts.MemoirOwned = memoir.Quantity > 0
	facts.RaisingChildOwned = raisingChild.Quantity > 0
	return facts, nil
}

// fengxianHeroID is the hero of the fengxian shop row: the row's show item is
// the hero's acquisition item (row 12 shows 40001232 -> hero 10001232).
func (s Service) fengxianHeroID(c context.Context, sc gen.TimedScope, catalog d.Catalog) (int64, error) {
	itemID, err := catalog.MiscInt("activity_lvbu_shop_fengxian_item_id")
	if err != nil {
		return 0, d.ErrUnavailable
	}
	revision, _ := sc.Operation.Operation().Policies.Get("content")
	template, err := s.Content.HeroAcquisitionByItemTx(c, sc.Tx, revision, itemID)
	if err != nil {
		return 0, err
	}
	return template.OriginTableID, nil
}

// heroGiftItems is the set of client item ids that name a hero rather than a
// stack item (item type -1). eventstore.ContentGifts classifies gifts the same
// way; the generated event catalogue does not repeat the item type.
func (s Service) heroGiftItems(c context.Context, sc gen.TimedScope, catalog d.Catalog) (map[int64]bool, error) {
	revision, _ := sc.Operation.Operation().Policies.Get("content")
	items, err := s.Content.DailyBuyInputsTx(c, sc.Tx, revision)
	if err != nil {
		return nil, err
	}
	out := make(map[int64]bool, 128)
	for id, item := range items.Items {
		if item.Type == heroItemType {
			out[id] = true
		}
	}
	return out, nil
}

func heroByOrigin(heroes []character.Hero, origin int64) (character.Hero, bool) {
	for _, hero := range heroes {
		if hero.OriginTableID == origin {
			return hero, true
		}
	}
	return character.Hero{}, false
}

// awakenTier is the client's awaken selection 0/1/2: twice-awakened reads the
// raw stage COMPLETE, an awakened form is any hero whose table differs from its
// origin.
func awakenTier(hero character.Hero, raw map[int64]character.RawAwakeningBirth) int64 {
	if stage, present := raw[hero.PartnerID]; present && stage.RawStage >= twiceAwakeCompleteRawStage {
		return 2
	}
	if hero.TableID != hero.OriginTableID {
		return 1
	}
	return 0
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

func (s Service) debit(c context.Context, sc gen.TimedScope, player identity.PlayerID, cost d.Cost, balances map[string]int64) error {
	material := i5.MaterialCost{}
	if cost.Crystal > 0 {
		material.Scalars = append(material.Scalars, i5.ScalarMaterialCost{ResourceKey: "crystal", Amount: cost.Crystal})
	}
	if cost.LvbuCoin > 0 {
		material.Scalars = append(material.Scalars, i5.ScalarMaterialCost{ResourceKey: "lvbu_coin", Amount: cost.LvbuCoin})
	}
	for _, item := range cost.Items {
		if item.Amount <= 0 || item.ItemID <= 0 {
			continue
		}
		material.Stacks = append(material.Stacks, i5.StackMaterialCost{ItemID: item.ItemID, Amount: item.Amount})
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
	businessKey := "event:" + strconv.FormatInt(occurrence.ID, 10) + ":" + strconv.FormatInt(int64(a.PlayerID), 10) + ":lvbu:" + mid + ":" + current.ID.String()
	plan := grant.Plan{PlayerID: a.PlayerID, Source: grant.SourceIdentity{Domain: "events", Operation: "lvbu-" + mid, BusinessKey: businessKey, Occurrence: strconv.FormatInt(occurrence.ID, 10), PolicyVersion: d.PolicyID}, Lines: lines}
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
	catalog, err := b.Content.EventLvbuCatalogTx(c, q, revision)
	if err != nil {
		return nil, err
	}
	day := modes.Day(at)
	initial, err := d.Initial(catalog, day)
	if err != nil {
		return nil, err
	}
	state, _, found, err := b.Store.ReadLvbuStateTx(c, q, playerID, occurrence.ID)
	if err != nil {
		return nil, err
	}
	if !found {
		state = initial
	}
	state = d.ResetDaily(state, day)
	return ProjectDetails(state), nil
}

// ProjectDetails renders every T0016 field: pipe strings for booleans, hero
// lists and the selection, a 1-based fourteen-element exchange array.
func ProjectDetails(state d.State) map[string]any {
	awards := make([]string, len(state.IsAwards))
	for index, award := range state.IsAwards {
		awards[index] = strconv.FormatInt(award, 10)
	}
	exchange := make([]any, len(state.ExchangeTimes))
	for index, used := range state.ExchangeTimes {
		exchange[index] = used
	}
	return map[string]any{
		"free_summon_times": state.FreeSummonTimes,
		"lucky_star":        state.LuckyStar,
		"is_awards":         strings.Join(awards, "|"),
		"daily_enter":       state.DailyEnter,
		"exchange_times":    exchange,
		"partner_ids":       d.FormatPipeIDs(state.PartnerIDs),
		"random_ids":        d.FormatPipeIDs(state.RandomIDs),
		"cur_select":        d.FormatPipeIDs(state.CurSelect),
		"campaign_id":       state.CampaignID,
		"event_id":          state.EventID,
		"status":            state.Status,
		"walk":              state.Walk,
		"fengxian_times":    state.FengxianTimes,
		"lvbusp_times":      state.LvbuSPTimes,
		"normal":            state.Normal,
		"super":             state.Super,
		"summon_times":      state.SummonTimes,
		"free_change_times": state.FreeChangeTimes,
	}
}
