package events

import (
	"context"
	"errors"
	"fmt"
	"log"
	"time"

	appi5 "gxb.local/backend/v2/internal/application/i5"
	"gxb.local/backend/v2/internal/application/operator"
	"gxb.local/backend/v2/internal/domain/events"
	"gxb.local/backend/v2/internal/domain/grant"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/domain/mail"
	"gxb.local/backend/v2/internal/foundation/clock"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/policy"
	"gxb.local/backend/v2/internal/foundation/receipt"
	"gxb.local/backend/v2/internal/foundation/tx"
)

// Bounds of one maintenance step (EA-9: bounded batches).
const (
	DefaultServerPageSize        = 100
	DefaultSettlementOccurrences = 50
	DefaultSettlementPlayers     = 200
	// SettlementRankPage is one ranked settlement page. Each page is a bounded
	// read and every recipient on it settles in its own transaction.
	SettlementRankPage         = 100
	DefaultGlobalGroupPageSize = 100
	// MinigamePurgeAfter is the EA-16 ruling 13 progress CLEAR window.
	MinigamePurgeAfter = 15 * 24 * time.Hour
	MinigamePurgeBatch = 500
	// FactPurgeBatch bounds one event fact retention delete (FB2).
	FactPurgeBatch = 500
)

// MinigameChild is one built MINIGAME child keyed by activity id (EA-16). The
// settlement job calls it for its own occurrences and purges its progress rows
// once the occurrence has been settled past the CLEAR window.
type MinigameChild interface {
	SettleMinigameTx(context.Context, tx.Tx, events.Occurrence, time.Time) error
	PurgeMinigameTx(context.Context, tx.Tx, time.Time, int) (int64, error)
}

// SettlementMailSourceKind is the i5 source kind of an unclaimed tier mail.
// The source key is occurrence:player:tier, which is also the claim receipt.
const SettlementMailSourceKind = "EVENT_SETTLEMENT"

// SettlementPolicyVersion records which contract settles a tier.
const SettlementPolicyVersion = "I11A_EVENTS_V1"

const (
	settlementMailTitle   = "Event reward"
	settlementMailSender  = "Event"
	settlementMailBody    = "An event reward you did not claim is attached."
	cycleOccurrenceSource = "CYCLE"
)

// PlayerRef is one player of a server with the directory level settlement reads.
type PlayerRef struct {
	PlayerID identity.PlayerID
	Level    int64
}

// ServerSource enumerates logical servers with players (the I4 owner adapter).
type ServerSource interface {
	ListLogicalServersAfterTx(context.Context, tx.Queryer, identity.LogicalServerID, int) ([]identity.LogicalServerID, error)
}

// PlayerSource enumerates one server's players in bounded pages (I4 owner adapter).
type PlayerSource interface {
	PlayersOfServerAfterTx(context.Context, tx.Queryer, identity.LogicalServerID, identity.PlayerID, int) ([]PlayerRef, error)
}

// Mailer is the i5 settlement mail seam. The recycle step reserves the
// rank-610 mail namespace before its i5 debit in the same player transaction.
type Mailer interface {
	LockRecipientsTx(context.Context, tx.Tx, []identity.PlayerID) error
	DeliverTx(context.Context, tx.Tx, appi5.SettlementMailRequest) (mail.Record, bool, error)
}

// Jobs runs the two events maintenance steps (E4). It owns no state: every
// write goes through the events store inside an owner transaction.
type Jobs struct {
	Runner       tx.Runner
	Operations   operation.Factory
	Store        Store
	Coverage     Coverage
	Hooks        HookRegistry
	Clock        clock.Clock
	DefaultCycle events.Cycle
	Servers      ServerSource
	Players      PlayerSource
	Mail         Mailer
	Content      ContentRevision
	ClaimGrant   ChoiceGrant
	// Modules are the built events; a MINIGAME occurrence settles through
	// its module's child and a removed module settles as nothing (EA-17).
	Modules Modules
	// Directory enumerates every registered logical server for the global
	// group join (EA-15 item 4), not only servers that already hold players.
	Directory ServerDirectory
	// Recycles is the generated post-end item redemption catalogue (T0058).
	// Its zero value has no rules, so existing Jobs literals stay unchanged.
	Recycles RecycleCatalog
	// Stacks, Debits and Receipts are the shared i5/receipt seams the recycle
	// step uses inside the caller's transaction.
	Stacks   StackReader
	Debits   StackDebiter
	Receipts receipt.Store
	// FactPurger is the optional event fact retention delete (FB2); nil keeps
	// existing Jobs literals unchanged.
	FactPurger FactPurger
	// Notices is the publication auto-notice recompute (T0080); every tick
	// refreshes the time-derived RUNNING/SCHEDULED notice window.
	Notices NoticeReconciler

	OccurrenceBatch int
	PlayerPage      int
}

func (jobs Jobs) serverPageSize() int { return DefaultServerPageSize }

func (jobs Jobs) occurrenceBatch() int {
	if jobs.OccurrenceBatch > 0 {
		return jobs.OccurrenceBatch
	}
	return DefaultSettlementOccurrences
}

func (jobs Jobs) playerPage() int {
	if jobs.PlayerPage > 0 {
		return jobs.PlayerPage
	}
	return DefaultSettlementPlayers
}

func (jobs Jobs) cycleReady() error {
	if jobs.Runner.DB == nil || jobs.Store == nil || jobs.Coverage == nil || jobs.Clock == nil || jobs.Servers == nil || jobs.DefaultCycle.Anchor.IsZero() {
		return ErrUnavailable
	}
	return nil
}

func (jobs Jobs) settleReady() error {
	if jobs.Runner.DB == nil || jobs.Store == nil || jobs.Clock == nil || jobs.Players == nil || jobs.Mail == nil {
		return ErrUnavailable
	}
	return nil
}

func jobReadProfile(name string) tx.Profile {
	return tx.Profile{Name: name, AcquireTimeout: 500 * time.Millisecond, LockTimeout: 500 * time.Millisecond, StatementTimeout: 1500 * time.Millisecond, TransactionTimeout: 2 * time.Second, CleanupTimeout: 500 * time.Millisecond, ReconcileTimeout: 500 * time.Millisecond, OperationTimeout: 3 * time.Second}
}

func jobWriteProfile(name string) tx.Profile {
	return tx.Profile{Name: name, AcquireTimeout: 500 * time.Millisecond, LockTimeout: 2 * time.Second, StatementTimeout: 5 * time.Second, TransactionTimeout: 10 * time.Second, CleanupTimeout: 500 * time.Millisecond, ReconcileTimeout: 500 * time.Millisecond, OperationTimeout: 15 * time.Second}
}

func (jobs Jobs) read(ctx context.Context, op operation.Context, name string, body tx.Body) error {
	_, err := jobs.Runner.Run(ctx, op, jobReadProfile(name), tx.Options{Isolation: tx.RepeatableRead, ReadOnly: true}, tx.RetryPolicy{MaxAttempts: 1}, nil, body)
	return err
}

func (jobs Jobs) write(ctx context.Context, op operation.Context, name string, body tx.Body) error {
	_, err := jobs.Runner.Run(ctx, op, jobWriteProfile(name), tx.Options{Isolation: tx.Serializable}, tx.RetryPolicy{MaxAttempts: 3, RetryDefiniteAbort: true}, nil, body)
	return err
}

// NoticeReconciler is the auto-notice refresh the maintenance tick runs.
type NoticeReconciler interface {
	ReconcileNotices(context.Context) error
}

func (jobs Jobs) newOperation() (operation.Context, error) {
	if jobs.Operations.Clock == nil {
		return operation.Context{}, ErrUnavailable
	}
	return jobs.Operations.New(policy.Set{})
}

// MaterialiseCycle walks every server with players in bounded pages and keeps
// its next look-ahead cycle slots materialised (ruling 8). It also reconciles
// the global groups first, so a server created since the last tick joins every
// running or scheduled global event (EA-15 item 4).
func (jobs Jobs) MaterialiseCycle(ctx context.Context) error {
	if err := jobs.materialiseCycle(ctx); err != nil {
		return err
	}
	if jobs.Notices == nil {
		return nil
	}
	return jobs.Notices.ReconcileNotices(ctx)
}

func (jobs Jobs) materialiseCycle(ctx context.Context) error {
	if err := jobs.cycleReady(); err != nil {
		return err
	}
	if err := jobs.ReconcileGlobalGroups(ctx); err != nil {
		return err
	}
	op, err := jobs.newOperation()
	if err != nil {
		return err
	}
	after := identity.LogicalServerID(0)
	for {
		page, err := jobs.serversAfter(ctx, op, after)
		if err != nil {
			return err
		}
		if len(page) == 0 {
			return nil
		}
		for _, server := range page {
			if err := jobs.MaterialiseServer(ctx, op, server); err != nil {
				return err
			}
		}
		if len(page) < jobs.serverPageSize() {
			return nil
		}
		after = page[len(page)-1]
	}
}

// ReconcileGlobalGroups joins every SCHEDULED or RUNNING group to each current
// logical server that lacks its occurrence (EA-15 item 4). A server blocked by
// its own overlapping occurrence is skipped, never overwritten; the join is
// idempotent through the unique (global_group_id, logical_server_id) law.
func (jobs Jobs) ReconcileGlobalGroups(ctx context.Context) error {
	if jobs.Runner.DB == nil || jobs.Store == nil || jobs.Clock == nil || jobs.Directory == nil {
		return ErrUnavailable
	}
	op, err := jobs.newOperation()
	if err != nil {
		return err
	}
	at := jobs.Clock.Now().UTC()
	servers, err := jobs.directoryServers(ctx, op)
	if err != nil {
		return err
	}
	if len(servers) == 0 {
		return nil
	}
	after := int64(0)
	for {
		groups, err := jobs.joinableGroupsAfter(ctx, op, at, after, DefaultGlobalGroupPageSize)
		if err != nil {
			return err
		}
		if len(groups) == 0 {
			return nil
		}
		for _, group := range groups {
			if err := jobs.reconcileGroup(ctx, op, group, servers, at); err != nil {
				return err
			}
			after = group.ID
		}
		if len(groups) < DefaultGlobalGroupPageSize {
			return nil
		}
	}
}

func (jobs Jobs) directoryServers(ctx context.Context, op operation.Context) ([]int64, error) {
	var servers []operator.OperatorServer
	err := jobs.read(ctx, op, "events-global-servers", func(ctx context.Context, scope tx.Scope) error {
		loaded, err := jobs.Directory.OperatorServersTx(ctx, scope.Tx)
		if err == nil {
			servers = loaded
		}
		return err
	})
	if err != nil {
		return nil, err
	}
	ids := make([]int64, 0, len(servers))
	for _, server := range servers {
		ids = append(ids, server.ServerID)
	}
	return ids, nil
}

func (jobs Jobs) joinableGroupsAfter(ctx context.Context, op operation.Context, at time.Time, after int64, limit int) ([]GlobalGroup, error) {
	var groups []GlobalGroup
	err := jobs.read(ctx, op, "events-global-groups", func(ctx context.Context, scope tx.Scope) error {
		loaded, err := jobs.Store.ListJoinableGroupsAfterTx(ctx, scope.Tx, at, after, limit)
		if err == nil {
			groups = loaded
		}
		return err
	})
	return groups, err
}

func (jobs Jobs) reconcileGroup(ctx context.Context, op operation.Context, group GlobalGroup, servers []int64, at time.Time) error {
	return jobs.write(ctx, op, "events-global-join", func(ctx context.Context, scope tx.Scope) error {
		locked, err := jobs.Store.LockGlobalGroupTx(ctx, scope.Tx, group.ID)
		if err != nil {
			return err
		}
		if locked == nil || !locked.Joinable(at) {
			return nil
		}
		joined, err := jobs.Store.LockGroupOccurrencesTx(ctx, scope.Tx, locked.ID)
		if err != nil {
			return err
		}
		present := make(map[int64]struct{}, len(joined))
		for _, occurrence := range joined {
			present[occurrence.LogicalServerID] = struct{}{}
		}
		for _, server := range servers {
			if _, exists := present[server]; exists {
				continue
			}
			if err := jobs.joinServer(ctx, scope.Tx, *locked, server, at); err != nil {
				return err
			}
		}
		return nil
	})
}

func (jobs Jobs) joinServer(ctx context.Context, transaction tx.Tx, group GlobalGroup, server int64, at time.Time) error {
	definition, err := jobs.Store.DefinitionTx(ctx, transaction, group.ActivityID, group.DefinitionRevision)
	if err != nil {
		return err
	}
	if definition == nil {
		return nil
	}
	readiness, err := evaluateDefinitionReadiness(ctx, transaction, *definition, jobs.Modules, jobs.Hooks, jobs.Coverage)
	if err != nil {
		return err
	}
	if readiness.State != ReadinessReady {
		return nil
	}
	settings, err := jobs.Store.EnsureSettingsTx(ctx, transaction, server, at)
	if err != nil {
		if errors.Is(err, ErrServerUnknown) {
			return nil
		}
		return err
	}
	var claimUntil *time.Time
	if group.EndsAt != nil {
		end := *group.EndsAt
		until := end.Add(claimWindowFor(definition.Body, settings))
		claimUntil = &until
	}
	overlaps, err := jobs.Store.OverlapsTx(ctx, transaction, server, group.ActivityID, group.StartsAt, claimUntil, 0)
	if err != nil {
		return err
	}
	if overlaps {
		return nil
	}
	groupID := group.ID
	occurrence := events.Occurrence{
		LogicalServerID: server, ActivityID: group.ActivityID, DefinitionRevision: group.DefinitionRevision,
		StartsAt: group.StartsAt, Source: "OPERATOR", Revision: 1, GlobalGroupID: &groupID,
		CreatedByCommand: group.CreatedByCommand, CreatedAt: at,
	}
	if group.EndsAt != nil {
		end := *group.EndsAt
		occurrence.EndsAt = &end
		occurrence.ClaimUntil = claimUntil
	}
	_, _, err = jobs.Store.InsertGroupOccurrenceTx(ctx, transaction, occurrence, group.CreatedByCommand, at)
	return err
}

func (jobs Jobs) serversAfter(ctx context.Context, op operation.Context, after identity.LogicalServerID) ([]identity.LogicalServerID, error) {
	var page []identity.LogicalServerID
	err := jobs.read(ctx, op, "events-cycle-servers", func(ctx context.Context, scope tx.Scope) error {
		loaded, err := jobs.Servers.ListLogicalServersAfterTx(ctx, scope.Tx, after, jobs.serverPageSize())
		if err == nil {
			page = loaded
		}
		return err
	})
	return page, err
}

// MaterialiseServer materialises one server's next cycle slots. Existing rows
// (a cancelled slot included), overlaps and gate failures are skipped, never
// shifted (ruling 8, E4 plan).
func (jobs Jobs) MaterialiseServer(ctx context.Context, op operation.Context, server identity.LogicalServerID) error {
	if jobs.Store == nil || jobs.Clock == nil || jobs.Coverage == nil || server <= 0 {
		return ErrUnavailable
	}
	at := jobs.Clock.Now().UTC()
	return jobs.write(ctx, op, "events-cycle-materialise", func(ctx context.Context, scope tx.Scope) error {
		settings, err := jobs.Store.EnsureSettingsTx(ctx, scope.Tx, int64(server), at)
		if err != nil {
			if errors.Is(err, ErrServerUnknown) {
				return nil
			}
			return err
		}
		if settings.Mode != CycleModeAuto || settings.Lookahead <= 0 {
			return nil
		}
		cycle := jobs.DefaultCycle
		if settings.CycleRevision > 0 && len(settings.CycleBody) > 0 {
			parsed, err := events.ParseCycle(settings.CycleBody)
			if err != nil {
				return err
			}
			cycle = parsed
		}
		for _, slot := range cycle.NextSlots(at, settings.Lookahead, settings.ClaimWindow) {
			if err := jobs.materialiseSlot(ctx, scope.Tx, int64(server), slot, settings, at); err != nil {
				return err
			}
		}
		return nil
	})
}

func (jobs Jobs) materialiseSlot(ctx context.Context, transaction tx.Tx, server int64, slot events.Slot, settings Settings, at time.Time) error {
	definition, err := jobs.Store.LatestDefinitionTx(ctx, transaction, slot.ActivityID)
	if err != nil {
		return err
	}
	if definition == nil {
		return nil
	}
	slot.ClaimUntil = slot.EndsAt.Add(claimWindowFor(definition.Body, settings))
	readiness, err := evaluateDefinitionReadiness(ctx, transaction, *definition, jobs.Modules, jobs.Hooks, jobs.Coverage)
	if err != nil {
		return err
	}
	if readiness.State != ReadinessReady {
		return nil
	}
	taken, err := jobs.Store.CycleSlotTakenTx(ctx, transaction, server, slot.StartsAt)
	if err != nil {
		return err
	}
	if taken {
		return nil
	}
	overlaps, err := jobs.Store.OverlapsTx(ctx, transaction, server, slot.ActivityID, slot.StartsAt, &slot.ClaimUntil, 0)
	if err != nil {
		return err
	}
	if overlaps {
		return nil
	}
	occurrence := events.Occurrence{
		LogicalServerID: server, ActivityID: slot.ActivityID, DefinitionRevision: definition.Revision,
		StartsAt: slot.StartsAt, EndsAt: &slot.EndsAt, ClaimUntil: &slot.ClaimUntil,
		Source: cycleOccurrenceSource, Revision: 1, CreatedAt: at,
	}
	_, err = jobs.Store.InsertCycleOccurrenceTx(ctx, transaction, occurrence, at)
	return err
}

// SettleDue archives occurrences whose claim window closed: a TIERED_CLAIM
// delivers every eligible unclaimed tier once (mail, or the MID 231 grant when
// the tier holds a hero), then the occurrence is marked settled (EA-9, E4c). A
// permanent occurrence has no claim window and never settles.
func (jobs Jobs) SettleDue(ctx context.Context) error {
	if err := jobs.settleReady(); err != nil {
		return err
	}
	if err := jobs.purgeMinigames(ctx); err != nil {
		return err
	}
	if err := jobs.purgePlayerFacts(ctx); err != nil {
		return err
	}
	op, err := jobs.newOperation()
	if err != nil {
		return err
	}
	at := jobs.Clock.Now().UTC()
	after, settled := int64(0), 0
	batch := jobs.occurrenceBatch()
	for settled < batch {
		remaining := batch - settled
		page, err := jobs.dueAfter(ctx, op, at, after, remaining)
		if err != nil {
			return err
		}
		if len(page) == 0 {
			return nil
		}
		for _, occurrence := range page {
			if err := jobs.SettleOccurrence(ctx, op, occurrence, at); err != nil {
				return err
			}
			after = occurrence.ID
			settled++
			if settled == batch {
				return nil
			}
		}
		if len(page) < remaining {
			return nil
		}
	}
	return nil
}

func (jobs Jobs) dueAfter(ctx context.Context, op operation.Context, at time.Time, after int64, limit int) ([]events.Occurrence, error) {
	var page []events.Occurrence
	err := jobs.read(ctx, op, "events-settlement-due", func(ctx context.Context, scope tx.Scope) error {
		loaded, err := jobs.Store.DueOccurrencesAfterTx(ctx, scope.Tx, at, after, limit)
		if err == nil {
			page = loaded
		}
		return err
	})
	return page, err
}

// SettleOccurrence settles one already-due occurrence. It is idempotent: the
// claim ledger and the i5 mail source key make a re-run mail nothing.
func (jobs Jobs) SettleOccurrence(ctx context.Context, op operation.Context, occurrence events.Occurrence, at time.Time) error {
	if occurrence.Permanent() || occurrence.CancelledAt != nil || occurrence.SettledAt != nil || occurrence.ClaimUntil == nil || occurrence.ClaimUntil.After(at) {
		return nil
	}
	var definition *DefinitionRecord
	err := jobs.read(ctx, op, "events-settlement-definition", func(ctx context.Context, scope tx.Scope) error {
		loaded, err := jobs.Store.DefinitionTx(ctx, scope.Tx, occurrence.ActivityID, occurrence.DefinitionRevision)
		if err == nil {
			definition = loaded
		}
		return err
	})
	if err != nil {
		return err
	}
	if definition == nil {
		return fmt.Errorf("events: settlement occurrence %d has no definition %d/%d", occurrence.ID, occurrence.ActivityID, occurrence.DefinitionRevision)
	}
	recycleRule, inCatalog := jobs.Recycles.Rule(occurrence.ActivityID)
	clear, recycle := currencyCarryoverAction(definition.Body.CurrencyCarryover, inCatalog)
	op, revision, err := jobs.settlementRevision(ctx, op, definition.Body, recycle || clear)
	if err != nil {
		return err
	}
	switch definition.Body.Archetype {
	case events.ArchetypeTieredClaim:
		if err := jobs.settleTiers(ctx, op, occurrence, definition.Body, revision, at); err != nil {
			return err
		}
	case events.ArchetypeMinigame:
		if err := jobs.settleMinigame(ctx, op, occurrence, at); err != nil {
			return err
		}
	}
	if clear {
		if err := jobs.clearCurrency(ctx, op, occurrence, definition.Body.CurrencyItemIDs); err != nil {
			return err
		}
	} else if recycle {
		if err := jobs.recycleLeftovers(ctx, op, occurrence, recycleRule, at); err != nil {
			return err
		}
	}
	return jobs.settleMark(ctx, op, occurrence.ID, at)
}

// currencyCarryoverAction is CPO-24's per-definition switch. An empty policy
// keeps T0058's recycle contract (and its existing tests); explicit KEEP opts
// out of both recycling and clearing; CLEAR wipes the named currency instead of
// converting it.
func currencyCarryoverAction(carryover events.CurrencyCarryover, catalogHasRule bool) (clear, recycle bool) {
	switch carryover {
	case events.CurrencyCarryoverClear:
		return true, false
	case events.CurrencyCarryoverKeep:
		return false, false
	default:
		return false, catalogHasRule
	}
}

// settlementRevision pins the active content revision once for the occurrence
// when a tier holds a hero or a stack debit applies, the same rule MID 231
// follows (D02). The recycle and currency-clear debits require a pinned revision.
func (jobs Jobs) settlementRevision(ctx context.Context, op operation.Context, definition events.Definition, pinContent bool) (operation.Context, string, error) {
	heroTier := definitionHasHeroTier(definition)
	if !heroTier && !pinContent {
		return op, "", nil
	}
	if jobs.Content == nil || heroTier && !jobs.ClaimGrant.ready() {
		return op, "", ErrUnavailable
	}
	revision := ""
	err := jobs.read(ctx, op, "events-settlement-content", func(txCtx context.Context, scope tx.Scope) error {
		var err error
		op, revision, err = PinContentRevision(txCtx, op, jobs.Content, scope.Tx)
		return err
	})
	return op, revision, err
}

func (jobs Jobs) settleTiers(ctx context.Context, op operation.Context, occurrence events.Occurrence, definition events.Definition, revision string, at time.Time) error {
	server := identity.LogicalServerID(occurrence.LogicalServerID)
	after := identity.PlayerID(0)
	pageSize := jobs.playerPage()
	for {
		players, err := jobs.playersAfter(ctx, op, server, after, pageSize)
		if err != nil {
			return err
		}
		if len(players) == 0 {
			return nil
		}
		if err := jobs.deliverTierPage(ctx, op, occurrence, definition, players, revision, at); err != nil {
			return err
		}
		after = players[len(players)-1].PlayerID
		if len(players) < pageSize {
			return nil
		}
	}
}

func (jobs Jobs) playersAfter(ctx context.Context, op operation.Context, server identity.LogicalServerID, after identity.PlayerID, limit int) ([]PlayerRef, error) {
	var page []PlayerRef
	err := jobs.read(ctx, op, "events-settlement-players", func(ctx context.Context, scope tx.Scope) error {
		loaded, err := jobs.Players.PlayersOfServerAfterTx(ctx, scope.Tx, server, after, limit)
		if err == nil {
			page = loaded
		}
		return err
	})
	return page, err
}

// deliverTierPage settles one player page tuple by tuple. Each
// (occurrence, player, tier) runs in its own transaction: the page read stays
// lock-free and no transaction mixes two players or two tiers, so settlement
// never acquires a rank below a lock it already holds (EVENTS_SETTLEMENT_OVERFLOW_V1
// ruling 2).
func (jobs Jobs) deliverTierPage(ctx context.Context, op operation.Context, occurrence events.Occurrence, definition events.Definition, players []PlayerRef, revision string, at time.Time) error {
	for _, player := range players {
		for _, tier := range definition.Tiers {
			if player.Level < tier.Requirement.Value {
				continue
			}
			err := jobs.deliverTierTuple(ctx, op, occurrence, player, tier, revision, at)
			if err == nil {
				continue
			}
			var refusal *tierRefusal
			if !errors.As(err, &refusal) {
				return err
			}
			// The refused tuple rolled back on its own, so only its ledger row
			// is written and the occurrence still settles (E4c).
			if err := jobs.recordRefusal(ctx, op, refusal, at); err != nil {
				return err
			}
		}
	}
	return nil
}

// deliverTierTuple is the single-tuple transaction: claim-ledger guard, reward
// delivery and the durable effect commit or roll back together. A retry is
// safe because the claim row and the mail/grant source identities are unique.
func (jobs Jobs) deliverTierTuple(ctx context.Context, op operation.Context, occurrence events.Occurrence, player PlayerRef, tier events.Tier, revision string, at time.Time) error {
	return jobs.write(ctx, op, "events-settlement-tier", func(txCtx context.Context, scope tx.Scope) error {
		return jobs.deliverTier(txCtx, scope.Tx, occurrence, player, tier, op, revision, at)
	})
}

func (jobs Jobs) deliverTier(ctx context.Context, transaction tx.Tx, occurrence events.Occurrence, player PlayerRef, tier events.Tier, op operation.Context, revision string, at time.Time) error {
	claimed, err := jobs.Store.HasClaimTx(ctx, transaction, int64(player.PlayerID), occurrence.ID, tier.ID)
	if err != nil {
		return err
	}
	if claimed {
		return nil
	}
	if tierHasHero(tier) {
		return jobs.deliverHeroTier(ctx, transaction, occurrence, player, tier, op, revision, at)
	}
	lines, err := choiceGrantLines(tier)
	if err != nil {
		return tierRefused(occurrence.ID, player.PlayerID, tier.ID, err)
	}
	key := settlementSourceKey(occurrence.ID, player.PlayerID, tier.ID)
	// The rank-610 mail namespace is taken before the claim insert: a tuple never
	// writes a claim row below a lock it depends on (EVENTS_SETTLEMENT_OVERFLOW_V1
	// ruling 3; D01 prepare-before-write). DeliverTx re-enters the same lock.
	if err := jobs.Mail.LockRecipientsTx(ctx, transaction, []identity.PlayerID{player.PlayerID}); err != nil {
		return err
	}
	claim := Claim{PlayerID: int64(player.PlayerID), OccurrenceID: occurrence.ID, Tier: tier.ID, Period: ClaimPeriodPermanent, Choice: 1, ClaimedAt: at.UTC(), GrantReceipt: key}
	if _, inserted, err := jobs.Store.InsertClaimTx(ctx, transaction, claim); err != nil {
		return err
	} else if !inserted {
		return nil
	}
	_, _, err = jobs.Mail.DeliverTx(ctx, transaction, appi5.SettlementMailRequest{
		Recipient: player.PlayerID, SourceKind: SettlementMailSourceKind, SourceKey: key,
		Title: settlementMailTitle, Sender: settlementMailSender, Body: settlementMailBody,
		PolicyVersion: SettlementPolicyVersion, Lines: lines, At: at.UTC(),
	})
	return err
}

// deliverHeroTier settles a tier whose choice holds a hero by the MID 231 grant,
// because system mail cannot carry one. Locks close in ruling 3 order before the
// claim write: HeroRoot (400) -> characterhero hero write -> i5 mail/economy
// locks (610/700/722, taken inside the grant) -> claim. The grant's business key
// makes the tier at-most-once, so the claim row follows the grant and a raced
// claim insert rolls the whole tuple back (D01, D11).
func (jobs Jobs) deliverHeroTier(ctx context.Context, transaction tx.Tx, occurrence events.Occurrence, player PlayerRef, tier events.Tier, op operation.Context, revision string, at time.Time) error {
	actor := identity.ActorContext{LogicalServerID: identity.LogicalServerID(occurrence.LogicalServerID), PlayerID: player.PlayerID}
	// Earned settlement fragments are never forfeited to a full stack: the
	// excess waits in GRANT_OVERFLOW mail (EVENTS_SETTLEMENT_OVERFLOW_V1 ruling 4).
	if _, err := jobs.ClaimGrant.GrantWithOptions(ctx, transaction, actor, op, &occurrence, tier, 1, revision, appi5.GrantTxOptions{AllowOverflowMail: true}); err != nil {
		if errors.Is(err, ErrClaimRejected) || appi5.IsPermanentGrantRefusal(err) {
			return tierRefused(occurrence.ID, player.PlayerID, tier.ID, err)
		}
		return err
	}
	claim := Claim{
		PlayerID: int64(player.PlayerID), OccurrenceID: occurrence.ID, Tier: tier.ID,
		Period: ClaimPeriodPermanent, Choice: 1, ClaimedAt: at.UTC(),
		GrantReceipt: claimBusinessKey(occurrence.ID, int64(player.PlayerID), tier.ID),
	}
	if _, inserted, err := jobs.Store.InsertClaimTx(ctx, transaction, claim); err != nil {
		return err
	} else if !inserted {
		// A concurrent tuple committed this claim after the read-only guard at
		// deliverTier; its grant owns the business key, so this transaction must
		// not commit a second effect. Retry re-reads the claim and skips.
		return tx.MarkDefiniteAbort(errSettlementClaimRaced)
	}
	return nil
}

// errSettlementClaimRaced aborts a tuple whose claim row a concurrent tuple
// already committed; the retry finds the claim and skips it.
var errSettlementClaimRaced = errors.New("events: settlement claim raced a concurrent tuple")

// tierRefusal is a permanently ungrantable (player, tier) of one occurrence.
// The page transaction is aborted; settleTiers records the refusal and retries.
type tierRefusal struct {
	occurrenceID int64
	playerID     identity.PlayerID
	tierID       int64
	reason       error
}

func (r *tierRefusal) Error() string {
	return fmt.Sprintf("events: settlement refused occurrence %d player %d tier %d: %v", r.occurrenceID, int64(r.playerID), r.tierID, r.reason)
}

func tierRefused(occurrenceID int64, playerID identity.PlayerID, tierID int64, reason error) error {
	return &tierRefusal{occurrenceID: occurrenceID, playerID: playerID, tierID: tierID, reason: reason}
}

// settlementRefusedReceipt marks a claim row whose tier was refused; it keeps
// the any-period guard and the occurrence settles (E4c).
const settlementRefusedReceipt = "refused"

func (jobs Jobs) recordRefusal(ctx context.Context, op operation.Context, refusal *tierRefusal, at time.Time) error {
	return jobs.write(ctx, op, "events-settlement-refused", func(txCtx context.Context, scope tx.Scope) error {
		_, _, err := jobs.Store.InsertClaimTx(txCtx, scope.Tx, Claim{
			PlayerID: int64(refusal.playerID), OccurrenceID: refusal.occurrenceID, Tier: refusal.tierID,
			Period: ClaimPeriodPermanent, Choice: 1, ClaimedAt: at.UTC(), GrantReceipt: settlementRefusedReceipt,
		})
		return err
	})
}

func tierHasHero(tier events.Tier) bool {
	return len(tier.Choices) > 0 && hasHeroLine(tier.Choices[0].Lines)
}

func definitionHasHeroTier(definition events.Definition) bool {
	for _, tier := range definition.Tiers {
		if tierHasHero(tier) {
			return true
		}
	}
	return false
}

func choiceGrantLines(tier events.Tier) ([]grant.Line, error) {
	if len(tier.Choices) == 0 {
		return nil, fmt.Errorf("events: tier %d has no choice", tier.ID)
	}
	choice := tier.Choices[0]
	if choice.GiftID != 0 || len(choice.Lines) == 0 {
		return nil, fmt.Errorf("events: tier %d choice was not expanded at deploy", tier.ID)
	}
	lines := make([]grant.Line, 0, len(choice.Lines))
	for _, line := range choice.Lines {
		switch line.Kind {
		case "item":
			lines = append(lines, grant.Line{Kind: grant.StackItem, ItemID: line.ItemID, Amount: line.Amount})
		case "currency":
			lines = append(lines, grant.Line{Kind: grant.ScalarCurrency, ResourceKey: line.ResourceKey, Amount: line.Amount})
		default:
			return nil, fmt.Errorf("events: tier %d has unknown reward kind %q", tier.ID, line.Kind)
		}
	}
	return lines, nil
}

func settlementSourceKey(occurrenceID int64, playerID identity.PlayerID, tier int64) string {
	return fmt.Sprintf("%d:%d:%d", occurrenceID, int64(playerID), tier)
}

// settleMinigame calls the built child settler of the occurrence's activity.
// Event 1083 settles nothing before L3: the child only proves it exists. A
// module removed from the composition root settles as nothing, so a stale
// occurrence never wedges the job (EA-17 section 6). The child's own settlement
// runs in its own transaction; ranked rewards follow tuple by tuple.
func (jobs Jobs) settleMinigame(ctx context.Context, op operation.Context, occurrence events.Occurrence, at time.Time) error {
	child := jobs.Modules.Minigame(occurrence.ActivityID)
	if child == nil {
		log.Printf("events: settlement occurrence %d activity %d has no MINIGAME module; nothing to settle", occurrence.ID, occurrence.ActivityID)
		return nil
	}
	if err := jobs.write(ctx, op, "events-settlement-minigame", func(ctx context.Context, scope tx.Scope) error {
		return child.SettleMinigameTx(ctx, scope.Tx, occurrence, at)
	}); err != nil {
		return err
	}
	ranked, ok := child.(RankedSettler)
	if !ok {
		return nil
	}
	return jobs.settleRanked(ctx, op, occurrence, ranked, at)
}

// settleRanked walks every eligible ranked recipient in bounded pages and
// delivers one recipient per transaction. No transaction mixes two players, so
// a transient failure aborts only its recipient and leaves the occurrence
// unsettled for the next run (EVENTS_SETTLEMENT_OVERFLOW_V1 ruling 2). The
// source key of each mail keeps a rerun idempotent.
func (jobs Jobs) settleRanked(ctx context.Context, op operation.Context, occurrence events.Occurrence, ranked RankedSettler, at time.Time) error {
	after := int64(0)
	for {
		var page []RankEntry
		err := jobs.read(ctx, op, "events-settlement-ranked-page", func(ctx context.Context, scope tx.Scope) error {
			loaded, err := ranked.RankedPageTx(ctx, scope.Tx, occurrence, after, SettlementRankPage)
			page = loaded
			return err
		})
		if err != nil {
			return err
		}
		if len(page) == 0 {
			return nil
		}
		for _, entry := range page {
			recipient := entry
			err := jobs.write(ctx, op, "events-settlement-ranked-recipient", func(ctx context.Context, scope tx.Scope) error {
				return ranked.SettleRankedRecipientTx(ctx, scope.Tx, occurrence, recipient, at)
			})
			if err != nil {
				return err
			}
		}
		after = page[len(page)-1].Rank
		if len(page) < SettlementRankPage {
			return nil
		}
	}
}

// purgeMinigames deletes one bounded batch of each child's progress rows whose
// occurrence settled before the 15-day CLEAR window (EA-16 ruling 13). A
// removed module keeps its progress rows until it returns (EA-17 section 6).
func (jobs Jobs) purgeMinigames(ctx context.Context) error {
	activities := jobs.Modules.MinigameIDs()
	if len(activities) == 0 {
		return nil
	}
	if jobs.Clock == nil {
		return ErrUnavailable
	}
	op, err := jobs.newOperation()
	if err != nil {
		return err
	}
	cutoff := jobs.Clock.Now().UTC().Add(-MinigamePurgeAfter)
	for _, activityID := range activities {
		child := jobs.Modules.Minigame(activityID)
		if child == nil {
			continue
		}
		if err := jobs.write(ctx, op, "events-minigame-purge", func(ctx context.Context, scope tx.Scope) error {
			// H5: a closed occurrence with an unfinished battle run keeps its
			// rows until the run settles; every other child still purges.
			if gate, gated := child.(PendingBattlePurgeGate); gated {
				blocked, err := gate.PurgeBlockedTx(ctx, scope.Tx, cutoff)
				if err != nil {
					return err
				}
				if blocked {
					return nil
				}
			}
			_, err := child.PurgeMinigameTx(ctx, scope.Tx, cutoff, MinigamePurgeBatch)
			return err
		}); err != nil {
			return err
		}
	}
	return nil
}

// purgePlayerFacts deletes one bounded batch of facts past the same 15-day
// retention ceiling the minigame progress uses (FB2).
func (jobs Jobs) purgePlayerFacts(ctx context.Context) error {
	if jobs.FactPurger == nil {
		return nil
	}
	if jobs.Clock == nil {
		return ErrUnavailable
	}
	op, err := jobs.newOperation()
	if err != nil {
		return err
	}
	cutoff := jobs.Clock.Now().UTC().Add(-MinigamePurgeAfter)
	return jobs.write(ctx, op, "events-player-facts-purge", func(ctx context.Context, scope tx.Scope) error {
		_, err := jobs.FactPurger.PurgeEventPlayerFactsBeforeTx(ctx, scope.Tx, cutoff, FactPurgeBatch)
		return err
	})
}

func (jobs Jobs) settleMark(ctx context.Context, op operation.Context, occurrenceID int64, at time.Time) error {
	return jobs.write(ctx, op, "events-settlement-mark", func(ctx context.Context, scope tx.Scope) error {
		if _, err := jobs.Store.MarkSettledTx(ctx, scope.Tx, occurrenceID, at); err != nil {
			return err
		}
		return nil
	})
}
