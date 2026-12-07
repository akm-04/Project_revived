// Package wavee13c applies the Wave E13C lotteries on the shared event
// foundation: activity 1116 Happy Lottery (MIDs 2208-2211) and activity 1148
// Consume Lottery (MIDs 2224-2228). Every mutation runs through the shared
// MutationRunner; number picks, the round state and the settled-round markers
// live in the shared claim ledger, so the wave adds no migration.
package wavee13c

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"time"

	appevents "gxb.local/backend/v2/internal/application/events"
	appi5 "gxb.local/backend/v2/internal/application/i5"
	"gxb.local/backend/v2/internal/application/playerdirectory"
	"gxb.local/backend/v2/internal/domain/economy"
	"gxb.local/backend/v2/internal/domain/events"
	d "gxb.local/backend/v2/internal/domain/events/wavee13c"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/domain/mail"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/tx"
)

const (
	selectAction     = "lottery-select"
	selectSchema     = "gxb.events.wavee13c.select.v1"
	autoAction       = "lottery-auto"
	autoSchema       = "gxb.events.wavee13c.auto.v1"
	buyAction        = "lottery-buy"
	buySchema        = "gxb.events.wavee13c.buy.v1"
	lotteryMailKind  = "EVENT_LOTTERY"
	lotteryMailTitle = "Lottery reward"
	lotteryMailBody  = "A lottery round you won is attached."
)

// Claims is the shared claim-ledger surface the picks, the state row and the
// settled-round markers use.
type Claims interface {
	RecentClaimsTx(context.Context, tx.Queryer, int64, int64, string, int) ([]appevents.Claim, error)
	OccurrencePeriodClaimsTx(context.Context, tx.Queryer, int64, string, int) ([]appevents.Claim, error)
	InsertClaimTx(context.Context, tx.Tx, appevents.Claim) (appevents.Claim, bool, error)
	UpdateClaimReplyTx(context.Context, tx.Tx, appevents.Claim, json.RawMessage) error
}

// Stacks reads the player's ticket stacks.
type Stacks interface {
	ListStacksTx(context.Context, tx.Queryer, identity.PlayerID) ([]economy.StackState, error)
}

// Charges reads the round window's charged diamonds (1116 only).
type Charges interface {
	PlayerChargeTx(context.Context, tx.Queryer, identity.PlayerID, time.Time, time.Time) (int64, error)
}

// Directory reads the canonical player profiles the lottery tips render.
type Directory interface {
	ProfilesTx(context.Context, tx.Queryer, []identity.PlayerID) (map[identity.PlayerID]playerdirectory.Profile, error)
}

// Occurrences reads the running occurrence of one compiled activity.
type Occurrences interface {
	ActiveOccurrenceTx(context.Context, tx.Queryer, int64, int64, time.Time) (*events.Occurrence, error)
}

// Clock reads authoritative time for the read routes.
type Clock interface {
	Now(context.Context) (time.Time, error)
}

// Catalogue proves the reward items resolve from the pinned content revision.
type Catalogue interface {
	CheckRewardsTxAtRevision(context.Context, tx.Queryer, string, []events.RewardLine) error
}

// Costs debits the 2228 crystal price and the ticket stacks.
type Costs interface {
	DebitMaterialCostTx(context.Context, tx.Tx, identity.PlayerID, appi5.MaterialCost, operation.Context) (appi5.MaterialDebitResult, error)
}

// Mail delivers one round prize by system mail.
type Mail interface {
	DeliverTx(context.Context, tx.Tx, appi5.SettlementMailRequest) (mail.Record, bool, error)
}

// Child is one lottery activity. Mutations is a pointer so composition can
// attach the shared runner after the module list exists.
type Child struct {
	ActivityID   int64
	Claims       Claims
	Stacks       Stacks
	Charges      Charges
	Directory    Directory
	Occurrences  Occurrences
	Clock        Clock
	Catalogue    Catalogue
	Costs        Costs
	Mail         Mail
	Entitlements appevents.Entitlements
	Reads        tx.Runner
	Mutations    *appevents.MutationRunner
}

func (c *Child) detailsReady() bool {
	if c == nil || c.Claims == nil || c.Stacks == nil || c.Directory == nil {
		return false
	}
	return c.ActivityID != d.ActivityHappyID || c.Charges != nil
}

func (c *Child) readReady() bool {
	return c.detailsReady() && c.Occurrences != nil && c.Clock != nil && c.Reads.DB != nil
}

func (c *Child) mutationReady() bool {
	base := c.detailsReady() && c.Occurrences != nil && c.Costs != nil && c.Mail != nil && c.Mutations != nil
	if c.ActivityID != d.ActivityConsumeID {
		return base
	}
	return base && c.Entitlements.Claims != nil && c.Entitlements.Grant.Grants != nil
}

// CheckCatalogueTx proves every gift line, the ticket item and the shop rows
// resolve from the pinned revision.
func (c *Child) CheckCatalogueTx(ctx context.Context, q tx.Queryer, activityID int64, revision string) error {
	if c == nil || q == nil || activityID != c.ActivityID || revision == "" || c.Catalogue == nil {
		return appevents.ErrCatalogueMissing
	}
	lines := make([]events.RewardLine, 0)
	for _, giftID := range d.CatalogueGiftIDs(activityID) {
		reward, found := d.RewardLines(giftID)
		if !found {
			return appevents.ErrCatalogueMissing
		}
		lines = append(lines, reward...)
	}
	lines = append(lines, events.RewardLine{Kind: events.RewardKindItem, ItemID: d.TicketItem(activityID), Amount: 1})
	if activityID == d.ActivityConsumeID {
		for _, row := range d.ConsumeShop {
			lines = append(lines, events.RewardLine{Kind: shopRewardKind(row), ItemID: row.ItemID, Amount: row.Num})
		}
	}
	if err := c.Catalogue.CheckRewardsTxAtRevision(ctx, q, revision, lines); err != nil {
		if errors.Is(err, economy.ErrUnknownResource) {
			return appevents.ErrCatalogueMissing
		}
		return err
	}
	return nil
}

// DetailsTx builds the MID 229/234 details object from indexed reads only.
func (c *Child) DetailsTx(ctx context.Context, q tx.Queryer, playerID identity.PlayerID, occurrence events.Occurrence, at time.Time) (map[string]any, error) {
	if !c.detailsReady() || q == nil || !playerID.Valid() || occurrence.ID <= 0 || at.IsZero() ||
		occurrence.ActivityID != c.ActivityID {
		return nil, appevents.ErrUnavailable
	}
	day := c.roundDay(occurrence, at)
	state, err := c.loadState(ctx, q, playerID, occurrence.ID)
	if err != nil {
		return nil, err
	}
	state = state.OnDay(day)
	selected, err := c.playerPicks(ctx, q, playerID, occurrence.ID, day)
	if err != nil {
		return nil, err
	}
	total, err := c.totalPicks(ctx, q, occurrence.ID, day)
	if err != nil {
		return nil, err
	}
	credit, err := c.credit(ctx, q, playerID, state, occurrence, day, at)
	if err != nil {
		return nil, err
	}
	oldAward, err := c.previousAward(ctx, q, occurrence, day)
	if err != nil {
		return nil, err
	}
	canSelect := int64(len(selected)) + credit.Total()
	return d.Details(day, selected, total, canSelect, state.ExtraTimes, state.Point, state.BuyTimes,
		d.AwardTime(occurrence.StartsAt, day), oldAward), nil
}

// ExactDetailsTx pins the details projection to the occurrence's exact
// definition revision and content; an absent content pin is refused.
func (c *Child) ExactDetailsTx(ctx context.Context, q tx.Queryer, playerID identity.PlayerID, occurrence events.Occurrence, definition appevents.DefinitionRecord, at time.Time) (map[string]any, error) {
	if definition.ContentRevision == "" {
		return nil, appevents.ErrCatalogueMissing
	}
	if err := c.CheckCatalogueTx(ctx, q, occurrence.ActivityID, definition.ContentRevision); err != nil {
		return nil, err
	}
	return c.DetailsTx(ctx, q, playerID, occurrence, at)
}

// SelectNumber serves MID 2208/2224: claim one number of the current round.
func (c *Child) SelectNumber(ctx context.Context, actor identity.ActorContext, number int64, op operation.Context) (map[string]any, error) {
	if !c.mutationReady() || !actor.PlayerID.Valid() || !actor.LogicalServerID.Valid() {
		return nil, appevents.ErrUnavailable
	}
	if number < 1 {
		return nil, appevents.ErrClaimMalformed
	}
	parameters, _ := json.Marshal(map[string]int64{"num": number})
	return c.run(ctx, actor, op, appevents.MutationRequest{
		ActivityID: c.ActivityID, Action: selectAction, Parameters: parameters,
		ResultSchema: selectSchema, PolicyVersion: d.PolicyID,
	}, func(ctx context.Context, scope appevents.MutationScope) (json.RawMessage, error) {
		if err := c.selectTx(ctx, scope, number); err != nil {
			return nil, err
		}
		return json.Marshal(map[string]any{})
	})
}

// AutoSelect serves MID 2209/2225: claim count numbers deterministically, or
// every remaining selection for 2209 when count is zero.
func (c *Child) AutoSelect(ctx context.Context, actor identity.ActorContext, count int64, op operation.Context) (map[string]any, error) {
	if !c.mutationReady() || !actor.PlayerID.Valid() || !actor.LogicalServerID.Valid() || count < 0 {
		return nil, appevents.ErrUnavailable
	}
	parameters, _ := json.Marshal(map[string]int64{"num": count})
	return c.run(ctx, actor, op, appevents.MutationRequest{
		ActivityID: c.ActivityID, Action: autoAction, Parameters: parameters,
		ResultSchema: autoSchema, PolicyVersion: d.PolicyID,
	}, func(ctx context.Context, scope appevents.MutationScope) (json.RawMessage, error) {
		numbers, err := c.autoSelectTx(ctx, scope, count)
		if err != nil {
			return nil, err
		}
		return json.Marshal(map[string]any{"nums": numbers})
	})
}

// BuyItem serves MID 2228: buy count ticket selections for 188 diamonds each
// and add 10 shop points each. The client assigns the reply straight to
// details.base_info (LotteryBuyConsumeWindow.lua:79-83).
func (c *Child) BuyItem(ctx context.Context, actor identity.ActorContext, count int64, op operation.Context) (map[string]any, error) {
	if !c.mutationReady() || !actor.PlayerID.Valid() || !actor.LogicalServerID.Valid() || c.ActivityID != d.ActivityConsumeID {
		return nil, appevents.ErrUnavailable
	}
	if err := d.ValidateShopCount(count); err != nil {
		return nil, ruleError(err)
	}
	parameters, _ := json.Marshal(map[string]int64{"num": count})
	return c.run(ctx, actor, op, appevents.MutationRequest{
		ActivityID: c.ActivityID, Action: buyAction, Parameters: parameters,
		ResultSchema: buySchema, PolicyVersion: d.PolicyID,
	}, func(ctx context.Context, scope appevents.MutationScope) (json.RawMessage, error) {
		base, err := c.buyItemTx(ctx, scope, count)
		if err != nil {
			return nil, err
		}
		return json.Marshal(base)
	})
}

// ClaimRewardTx serves MID 231 for 1148's point shop
// (LotteryChangeConsumeWindow.lua:190-215).
func (c *Child) ClaimRewardTx(ctx context.Context, scope appevents.MutationScope, request appevents.RewardRequest) (appevents.ClaimResult, error) {
	if c == nil || c.ActivityID != d.ActivityConsumeID || !c.mutationReady() || !request.HasAward ||
		request.Choice != 0 || len(request.ChoiceIDs) > 0 {
		return appevents.ClaimResult{}, appevents.ErrClaimMalformed
	}
	row, found := shopRow(request.AwardID)
	if !found {
		return appevents.ClaimResult{}, appevents.ErrClaimMalformed
	}
	if err := c.active(scope); err != nil {
		return appevents.ClaimResult{}, err
	}
	day := c.roundDay(scope.Occurrence, scope.TimedOperation.DecisionAt())
	state, stored, foundState, err := c.loadStateRow(ctx, scope.Tx, scope.Actor.PlayerID, scope.Occurrence.ID)
	if err != nil {
		return appevents.ClaimResult{}, err
	}
	state = state.OnDay(day)
	bought := int64(0)
	if row.ID-1 < int64(len(state.BuyTimes)) {
		bought = state.BuyTimes[row.ID-1]
	}
	if err := d.CheckBuyLimit(row, bought); err != nil {
		return appevents.ClaimResult{}, ruleError(err)
	}
	if err := d.CheckPoints(state.Point, row.Pt); err != nil {
		return appevents.ClaimResult{}, ruleError(err)
	}
	state.Point -= row.Pt
	state.BuyTimes[row.ID-1] = bought + 1
	if err := c.saveState(ctx, scope, state, stored, foundState); err != nil {
		return appevents.ClaimResult{}, err
	}
	entitlement := appevents.Entitlement{RowID: row.ID, Choice: 1,
		Period: fmt.Sprintf("shop:%d:%d", row.ID, bought+1)}
	result, err := c.Entitlements.ClaimTx(ctx, scope, entitlement,
		func(context.Context, appevents.RewardReadScope) ([]events.RewardLine, error) {
			return []events.RewardLine{{Kind: shopRewardKind(row), ItemID: row.ItemID, Amount: row.Num}}, nil
		})
	if err != nil {
		return appevents.ClaimResult{}, err
	}
	base, err := c.baseInfo(ctx, scope.Tx, scope.Actor.PlayerID, scope.Occurrence, day, scope.TimedOperation.DecisionAt())
	if err != nil {
		return appevents.ClaimResult{}, err
	}
	return appevents.ClaimResult{Awards: result.Awards, BaseInfo: base}, nil
}

// AwardInfos serves MID 2210/2226: the completed rounds' winning numbers and
// major winner. It reads only.
func (c *Child) AwardInfos(ctx context.Context, actor identity.ActorContext, op operation.Context) (any, error) {
	if !c.readReady() || !actor.PlayerID.Valid() || !actor.LogicalServerID.Valid() {
		return nil, appevents.ErrUnavailable
	}
	at, err := c.Clock.Now(ctx)
	if err != nil {
		return nil, err
	}
	entries := make([]map[string]any, 0)
	_, err = c.Reads.Run(ctx, op, appi5.DefaultProfile(), tx.Options{Isolation: tx.RepeatableRead, ReadOnly: true},
		tx.RetryPolicy{MaxAttempts: 1}, nil, func(ctx context.Context, scope tx.Scope) error {
			occurrence, err := c.Occurrences.ActiveOccurrenceTx(ctx, scope.Tx, int64(actor.LogicalServerID), c.ActivityID, at)
			if err != nil {
				return err
			}
			if occurrence == nil {
				return refused("the activity is not running")
			}
			day := c.roundDay(*occurrence, at)
			for roundDay := int64(1); roundDay < day; roundDay++ {
				if roundDay > c.roundDays(*occurrence) {
					break
				}
				entry, err := c.awardEntry(ctx, scope.Tx, *occurrence, roundDay)
				if err != nil {
					return err
				}
				entries = append(entries, entry)
			}
			return nil
		})
	if err != nil {
		return nil, err
	}
	return entries, nil
}

// PlayerInfoByNum serves MID 2211/2227: the profile that claimed one number in
// the current round. It reads only.
func (c *Child) PlayerInfoByNum(ctx context.Context, actor identity.ActorContext, number int64, op operation.Context) (map[string]any, error) {
	if !c.readReady() || !actor.PlayerID.Valid() || !actor.LogicalServerID.Valid() || number < 1 {
		return nil, appevents.ErrUnavailable
	}
	at, err := c.Clock.Now(ctx)
	if err != nil {
		return nil, err
	}
	var info map[string]any
	_, err = c.Reads.Run(ctx, op, appi5.DefaultProfile(), tx.Options{Isolation: tx.RepeatableRead, ReadOnly: true},
		tx.RetryPolicy{MaxAttempts: 1}, nil, func(ctx context.Context, scope tx.Scope) error {
			occurrence, err := c.Occurrences.ActiveOccurrenceTx(ctx, scope.Tx, int64(actor.LogicalServerID), c.ActivityID, at)
			if err != nil {
				return err
			}
			if occurrence == nil {
				return refused("the activity is not running")
			}
			day := c.roundDay(*occurrence, at)
			claims, err := c.Claims.OccurrencePeriodClaimsTx(ctx, scope.Tx, occurrence.ID, pickPeriod(day), d.MaxPickPage)
			if err != nil {
				return err
			}
			winner := int64(0)
			for _, claim := range claims {
				if claim.Tier == number {
					winner = claim.PlayerID
					break
				}
			}
			if winner == 0 {
				return refused("the number is not claimed")
			}
			profiles, err := c.Directory.ProfilesTx(ctx, scope.Tx, []identity.PlayerID{identity.PlayerID(winner)})
			if err != nil {
				return err
			}
			profile, found := profiles[identity.PlayerID(winner)]
			if !found {
				return refused("the player is gone")
			}
			info = profileWire(profile)
			return nil
		})
	if err != nil {
		return nil, err
	}
	return map[string]any{"player_info": info}, nil
}

// SettleMinigameTx settles every unpaid round for every participant when the
// occurrence closes, so players who did not perform another write—including
// final-round winners—still receive their reward mail.
func (c *Child) SettleMinigameTx(ctx context.Context, dbTx tx.Tx, occurrence events.Occurrence, at time.Time) error {
	if c == nil || c.Claims == nil || c.Mail == nil {
		return nil
	}
	totalRounds := c.roundDays(occurrence)
	for roundDay := int64(1); roundDay <= totalRounds; roundDay++ {
		claims, err := c.Claims.OccurrencePeriodClaimsTx(ctx, dbTx, occurrence.ID, pickPeriod(roundDay), d.MaxPickPage)
		if err != nil {
			return err
		}
		if len(claims) == 0 {
			continue
		}
		byPlayer := make(map[int64][]int64)
		for _, claim := range claims {
			if claim.PlayerID <= 0 || claim.Tier <= 0 {
				continue
			}
			byPlayer[claim.PlayerID] = append(byPlayer[claim.PlayerID], claim.Tier)
		}
		players := make([]int64, 0, len(byPlayer))
		for playerID := range byPlayer {
			players = append(players, playerID)
		}
		sort.Slice(players, func(i, j int) bool { return players[i] < players[j] })
		for _, playerID := range players {
			picks := byPlayer[playerID]
			sort.Slice(picks, func(i, j int) bool { return picks[i] < picks[j] })
			if err := c.settlePlayerRoundIfUnpaid(ctx, dbTx, occurrence, identity.PlayerID(playerID), roundDay, picks, at); err != nil {
				return err
			}
		}
	}
	return nil
}

// PurgeMinigameTx keeps the claim ledger: I11A_EVENTS_V1 ruling 13 keeps claims
// forever, so there is nothing to purge.
func (c *Child) PurgeMinigameTx(context.Context, tx.Tx, time.Time, int) (int64, error) {
	return 0, nil
}

// HappyModule is activity 1116's EA-17 registration.
func HappyModule(child *Child) appevents.Module {
	return appevents.Module{ActivityID: d.ActivityHappyID, Archetype: events.ArchetypeExchange, Details: child, Catalogue: child}
}

// ConsumeModule is activity 1148's EA-17 registration: details, the point shop
// through MID 231 and the MINIGAME settlement child.
func ConsumeModule(child *Child) appevents.Module {
	return appevents.Module{ActivityID: d.ActivityConsumeID, Archetype: events.ArchetypeMinigame, Details: child, Minigame: child, Catalogue: child, TransactionalClaims: child}
}

var (
	_ appevents.CatalogueReadiness         = (*Child)(nil)
	_ appevents.ActivityDetailBuilder      = (*Child)(nil)
	_ appevents.ExactActivityDetailBuilder = (*Child)(nil)
	_ appevents.TransactionalClaims        = (*Child)(nil)
	_ appevents.MinigameChild              = (*Child)(nil)
)

// run executes one family action through the shared mutation runner and
// decodes its snapshot into the wire reply.
func (c *Child) run(ctx context.Context, actor identity.ActorContext, op operation.Context, request appevents.MutationRequest, body appevents.MutationBody) (map[string]any, error) {
	raw, err := c.Mutations.Run(ctx, actor, op, request, body)
	if err != nil {
		return nil, err
	}
	var reply map[string]any
	if err := json.Unmarshal(raw, &reply); err != nil {
		return nil, err
	}
	return reply, nil
}
