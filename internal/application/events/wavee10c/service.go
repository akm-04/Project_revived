// Package wavee10c applies the three Wave E10C activities on the shared event
// foundation: 1106 and 1206 are the two Zhanghe chest windows (dedicated MIDs
// 3104/3108) and 1137 Alice Candy Box (dedicated MID 2548). Every mutation runs
// through the shared MutationRunner, so the operation receipt, the exact
// definition revision and the pinned catalogue answer a replay before any rule
// runs. 1137 keeps its daily redemptions in the shared claim ledger.
package wavee10c

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"time"

	appevents "gxb.local/backend/v2/internal/application/events"
	appi5 "gxb.local/backend/v2/internal/application/i5"
	"gxb.local/backend/v2/internal/domain/events"
	d "gxb.local/backend/v2/internal/domain/events/wavee10c"
	"gxb.local/backend/v2/internal/domain/grant"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/domain/modes"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/tx"
)

const (
	drawAction = "draw"
	drawSchema = "gxb.events.wavee10c.draw.v1"
	boxAction  = "alice-box"
	boxSchema  = "gxb.events.wavee10c.alice_box.v1"
)

// Claims reads the shared claim ledger counts of one occurrence and period.
type Claims interface {
	PlayerPeriodClaimCountsTx(context.Context, tx.Queryer, int64, int64, string, int) (map[int64]int64, error)
}

// Gifts expands one gift row of the caller-pinned content revision.
type Gifts interface {
	GiftTxAtRevision(context.Context, tx.Queryer, string, int64) ([]events.RewardLine, bool, error)
}

// Charges reads the player's paid qualifying diamonds in a window.
type Charges interface {
	PlayerChargeTx(context.Context, tx.Queryer, identity.PlayerID, time.Time, time.Time) (int64, error)
}

// Privileges reads the canonical VIP snapshot.
type Privileges interface {
	SnapshotTx(context.Context, tx.Queryer, identity.PlayerID, time.Time) (appi5.PrivilegeSnapshot, error)
}

// Child is one Wave E10C activity. Mutations is a pointer so composition can
// attach the shared runner after the module list exists.
type Child struct {
	ActivityID   int64
	Claims       Claims
	Gifts        Gifts
	Charges      Charges
	Privileges   Privileges
	Costs        appi5.TxMaterialCostDebiter
	Entitlements appevents.Entitlements
	Mutations    *appevents.MutationRunner
}

func chestActivity(activityID int64) bool {
	return activityID == d.Activity1106ID || activityID == d.Activity1206ID
}

func (c *Child) detailsReady() bool {
	if c == nil {
		return false
	}
	if chestActivity(c.ActivityID) {
		return true
	}
	return c.ActivityID == d.Activity1137ID && c.Claims != nil && c.Charges != nil
}

func (c *Child) claimReady() bool {
	if c == nil || !c.detailsReady() || c.Entitlements.Claims == nil || c.Entitlements.Grant.Grants == nil || c.Mutations == nil {
		return false
	}
	if chestActivity(c.ActivityID) {
		return c.Privileges != nil && c.Costs != nil && c.Entitlements.Grant.Exchange != nil
	}
	return c.Gifts != nil
}

// DetailsTx builds the MID 229 details object from indexed reads only.
func (c *Child) DetailsTx(ctx context.Context, q tx.Queryer, playerID identity.PlayerID, occurrence events.Occurrence, at time.Time) (map[string]any, error) {
	if !c.detailsReady() || q == nil || !playerID.Valid() || occurrence.ID <= 0 || at.IsZero() ||
		occurrence.ActivityID != c.ActivityID {
		return nil, appevents.ErrUnavailable
	}
	if chestActivity(c.ActivityID) {
		// Neither Zhanghe window reads a details field; it only needs an object.
		return map[string]any{}, nil
	}
	_, redemptions, err := c.todayClaims(ctx, q, playerID, occurrence, at)
	if err != nil {
		return nil, err
	}
	points, err := c.aliceBoxPoints(ctx, q, playerID, occurrence, at, redemptions)
	if err != nil {
		return nil, err
	}
	return d.AliceBoxDetails(points, redemptions), nil
}

// ExactDetailsTx pins the details projection to the occurrence's exact
// definition revision and content.
func (c *Child) ExactDetailsTx(ctx context.Context, q tx.Queryer, playerID identity.PlayerID, occurrence events.Occurrence, definition appevents.DefinitionRecord, at time.Time) (map[string]any, error) {
	if definition.ContentRevision == "" {
		return nil, appevents.ErrCatalogueMissing
	}
	if err := c.CheckCatalogueTx(ctx, q, occurrence.ActivityID, definition.ContentRevision); err != nil {
		return nil, err
	}
	return c.DetailsTx(ctx, q, playerID, occurrence, at)
}

// CheckCatalogueTx is the pinned-catalogue gate. The chest hero ids come from
// compiled tables, so a non-empty deploy revision is their whole gate; 1137's
// three gifts must expand from the caller's exact content revision.
func (c *Child) CheckCatalogueTx(ctx context.Context, q tx.Queryer, activityID int64, revision string) error {
	if c == nil || q == nil || activityID != c.ActivityID || revision == "" {
		return appevents.ErrCatalogueMissing
	}
	if chestActivity(activityID) {
		return nil
	}
	if c.Gifts == nil {
		return appevents.ErrUnavailable
	}
	for _, giftID := range d.AliceBoxGiftIDs() {
		lines, found, err := c.Gifts.GiftTxAtRevision(ctx, q, revision, giftID)
		if err != nil {
			return err
		}
		if !found || len(lines) == 0 {
			return appevents.ErrCatalogueMissing
		}
	}
	return nil
}

// Award serves MIDs 3104/3108 (chest draw) and 2548 (Alice box redemption).
// The client body of all three is {activity_id, award_id}.
func (c *Child) Award(ctx context.Context, actor identity.ActorContext, activityID, awardID int64, op operation.Context) (map[string]any, error) {
	if c == nil || activityID != c.ActivityID {
		return nil, appevents.ErrUnavailable
	}
	if _, known := d.VIPRequirement(awardID); !known {
		return nil, appevents.ErrClaimMalformed
	}
	if !c.claimReady() {
		return nil, appevents.ErrUnavailable
	}
	if chestActivity(c.ActivityID) {
		return c.draw(ctx, actor, awardID, op)
	}
	return c.claimAliceBox(ctx, actor, awardID, op)
}

type awardRequest struct {
	ActivityID int64 `json:"activity_id"`
	AwardID    int64 `json:"award_id"`
}

func (c *Child) draw(ctx context.Context, actor identity.ActorContext, awardID int64, op operation.Context) (map[string]any, error) {
	parameters, err := json.Marshal(awardRequest{ActivityID: c.ActivityID, AwardID: awardID})
	if err != nil {
		return nil, err
	}
	raw, err := c.Mutations.Run(ctx, actor, op, appevents.MutationRequest{
		ActivityID: c.ActivityID, Action: drawAction, Parameters: parameters, ResultSchema: drawSchema, PolicyVersion: d.PolicyID,
	}, func(ctx context.Context, scope appevents.MutationScope) (json.RawMessage, error) {
		return c.drawBody(ctx, scope, awardID)
	})
	if err != nil {
		return nil, err
	}
	var reply map[string]any
	if err := json.Unmarshal(raw, &reply); err != nil {
		return nil, err
	}
	return reply, nil
}

func (c *Child) drawBody(ctx context.Context, scope appevents.MutationScope, awardID int64) (json.RawMessage, error) {
	at := scope.TimedOperation.DecisionAt()
	if !scope.Occurrence.Active(at) {
		return nil, refused("the activity is not running")
	}
	requiredLevel, _ := d.VIPRequirement(awardID)
	privileges, err := c.Privileges.SnapshotTx(ctx, scope.Tx, scope.Actor.PlayerID, at)
	if err != nil {
		return nil, err
	}
	if privileges.VIPLevel < requiredLevel {
		return nil, refused("the VIP level requirement is not met")
	}
	pool, known := d.BoxPool(c.ActivityID, awardID)
	if !known {
		return nil, appevents.ErrClaimMalformed
	}
	drawContext := scope.TimedOperation.Operation()
	hero, err := d.PickHero(pool, drawValue(drawContext, "events.wavee10c.hero/v1", 0))
	if err != nil {
		return nil, ruleError(err)
	}
	// The Golden Chest has no bonus card; the VIP chests show one (rule 3).
	card := int64(0)
	if awardID != d.ChestTierCount {
		card = d.MagicCard(drawValue(drawContext, "events.wavee10c.card/v1", 0))
	}
	lines := []events.RewardLine{{Kind: events.RewardKindHero, ItemID: hero.HeroID, Amount: 1}}
	if scrolls := d.BonusScrolls(card); scrolls > 0 {
		lines = append(lines, events.RewardLine{Kind: events.RewardKindItem, ItemID: d.ScrollItem(hero.HeroID), Amount: scrolls})
	}
	// Roster first, then the i5 debit, so a new hero never lands below the
	// debit lock (the 1086 composition in the events core).
	awards, fungible, err := c.Entitlements.Grant.ResolveLinesTx(ctx, scope.Tx, scope.Actor, scope.GrantOperation, lines, scope.ContentRevision)
	if err != nil {
		return nil, err
	}
	cost, err := chestCost(c.ActivityID, awardID)
	if err != nil {
		return nil, err
	}
	// A fresh hero has no fungible line, so its debit follows the roster lock
	// (rank 400 -> 700/722). A scroll or duplicate-hero line settles debit and
	// grant in one i5 union whose locks close in ascending item order, so the
	// ticket and the bonus scroll are never taken in separate transactions.
	if len(fungible) == 0 {
		if _, err := c.Costs.DebitMaterialCostTx(ctx, scope.Tx, scope.Actor.PlayerID, cost, scope.GrantOperation); err != nil {
			return nil, err
		}
		return json.Marshal(map[string]any{"awards": awards, "multiple": card})
	}
	exchange := c.Entitlements.Grant.Exchange
	if exchange == nil {
		return nil, appevents.ErrUnavailable
	}
	prepared, err := exchange.PrepareMaterialExchangeGrantTx(ctx, scope.Tx, scope.Actor, appi5.MaterialExchangeRequest{
		Cost: cost,
		Restoration: grant.Plan{
			PlayerID: scope.Actor.PlayerID,
			Source: grant.SourceIdentity{
				Domain: "events", Operation: "draw", BusinessKey: claimBusinessKey(scope, "draw", awardID),
				Occurrence: strconv.FormatInt(scope.Occurrence.ID, 10), PolicyVersion: appevents.ClaimPolicyVersion,
			},
			Lines: fungible,
		},
	}, scope.GrantOperation)
	if err != nil {
		return nil, err
	}
	if _, err := exchange.ApplyMaterialExchangeTx(ctx, scope.Tx, prepared); err != nil {
		return nil, err
	}
	return json.Marshal(map[string]any{"awards": awards, "multiple": card})
}

func chestCost(activityID, awardID int64) (appi5.MaterialCost, error) {
	crystal, tickets, ok := d.BoxCost(activityID, awardID)
	if !ok {
		return appi5.MaterialCost{}, appevents.ErrClaimMalformed
	}
	cost := appi5.MaterialCost{}
	if crystal > 0 {
		cost.Scalars = []appi5.ScalarMaterialCost{{ResourceKey: "crystal", Amount: crystal}}
	}
	if tickets > 0 {
		cost.Stacks = []appi5.StackMaterialCost{{ItemID: d.TicketItemID, Amount: tickets}}
	}
	return cost, nil
}

func (c *Child) claimAliceBox(ctx context.Context, actor identity.ActorContext, awardID int64, op operation.Context) (map[string]any, error) {
	parameters, err := json.Marshal(awardRequest{ActivityID: c.ActivityID, AwardID: awardID})
	if err != nil {
		return nil, err
	}
	raw, err := c.Mutations.Run(ctx, actor, op, appevents.MutationRequest{
		ActivityID: c.ActivityID, Action: boxAction, Parameters: parameters, ResultSchema: boxSchema, PolicyVersion: d.PolicyID,
	}, func(ctx context.Context, scope appevents.MutationScope) (json.RawMessage, error) {
		return c.aliceBoxBody(ctx, scope, awardID)
	})
	if err != nil {
		return nil, err
	}
	var reply map[string]any
	if err := json.Unmarshal(raw, &reply); err != nil {
		return nil, err
	}
	return reply, nil
}

func (c *Child) aliceBoxBody(ctx context.Context, scope appevents.MutationScope, awardID int64) (json.RawMessage, error) {
	row, found := d.AliceBoxRowOf(awardID)
	if !found {
		return nil, appevents.ErrClaimMalformed
	}
	at := scope.TimedOperation.DecisionAt()
	if at.IsZero() {
		return nil, refused("the activity is not running")
	}
	total, redemptions, err := c.todayClaims(ctx, scope.Tx, scope.Actor.PlayerID, scope.Occurrence, at)
	if err != nil {
		return nil, err
	}
	points, err := c.aliceBoxPoints(ctx, scope.Tx, scope.Actor.PlayerID, scope.Occurrence, at, redemptions)
	if err != nil {
		return nil, err
	}
	if err := d.AliceBoxClaimAllowed(row, redemptions[row.ID], points); err != nil {
		return nil, ruleError(err)
	}
	stored, inserted, err := c.reserveClaim(ctx, scope, total+1, appevents.GameDayPeriod(at), int(row.ID))
	if err != nil {
		return nil, err
	}
	if !inserted {
		awards, err := storedAwards(stored)
		if err != nil {
			return nil, err
		}
		return c.aliceBoxReply(ctx, scope, awards, at)
	}
	if !scope.Occurrence.Active(at) {
		return nil, refused("the activity is not running")
	}
	lines, found, err := c.Gifts.GiftTxAtRevision(ctx, scope.Tx, scope.ContentRevision, row.GiftID)
	if err != nil {
		return nil, err
	}
	if !found || len(lines) == 0 {
		return nil, appevents.ErrCatalogueMissing
	}
	awards, err := c.Entitlements.Grant.GrantLines(ctx, scope.Tx, scope.Actor, scope.GrantOperation, &scope.Occurrence,
		lines, scope.ContentRevision, claimBusinessKey(scope, "alice-box", row.ID))
	if err != nil {
		return nil, err
	}
	if err := c.finishClaim(ctx, scope, stored, awards); err != nil {
		return nil, err
	}
	return c.aliceBoxReply(ctx, scope, awards, at)
}

func (c *Child) aliceBoxReply(ctx context.Context, scope appevents.MutationScope, awards []map[string]any, at time.Time) (json.RawMessage, error) {
	_, redemptions, err := c.todayClaims(ctx, scope.Tx, scope.Actor.PlayerID, scope.Occurrence, at)
	if err != nil {
		return nil, err
	}
	points, err := c.aliceBoxPoints(ctx, scope.Tx, scope.Actor.PlayerID, scope.Occurrence, at, redemptions)
	if err != nil {
		return nil, err
	}
	if awards == nil {
		awards = []map[string]any{}
	}
	return json.Marshal(map[string]any{"awards": awards, "base_info": d.AliceBoxDetails(points, redemptions)["base_info"]})
}

// todayClaims counts the claims stored under the decision day's period and per
// tier. The period-filtered aggregate never walks the player's earlier claim
// history, so a long history cannot truncate today's rows at a page boundary.
func (c *Child) todayClaims(ctx context.Context, q tx.Queryer, playerID identity.PlayerID, occurrence events.Occurrence, at time.Time) (int64, map[int64]int64, error) {
	counts, err := c.Claims.PlayerPeriodClaimCountsTx(ctx, q, int64(playerID), occurrence.ID,
		appevents.GameDayPeriod(at), int(d.AliceBoxDailySlots()))
	if err != nil {
		return 0, nil, err
	}
	total := int64(0)
	byTier := make(map[int64]int64, len(counts))
	for choice, count := range counts {
		total += count
		byTier[choice] = count
	}
	return total, byTier, nil
}

func (c *Child) aliceBoxPoints(ctx context.Context, q tx.Queryer, playerID identity.PlayerID, occurrence events.Occurrence, at time.Time, redemptions map[int64]int64) (int64, error) {
	from := modes.DayBegins(modes.Day(at))
	if occurrence.StartsAt.After(from) {
		from = occurrence.StartsAt
	}
	to := cappedEnd(occurrence, at)
	if !to.After(from) {
		return d.AliceBoxPoints(0, redemptions), nil
	}
	recharged, err := c.Charges.PlayerChargeTx(ctx, q, playerID, from, to)
	if err != nil {
		return 0, err
	}
	return d.AliceBoxPoints(recharged, redemptions), nil
}

// reserveClaim inserts one new claim row with no body yet. An existing row is
// returned so a replay answers its stored awards before the activity's Active
// check.
func (c *Child) reserveClaim(ctx context.Context, scope appevents.MutationScope, tier int64, period string, choice int) (appevents.Claim, bool, error) {
	claim := appevents.Claim{
		PlayerID: int64(scope.Actor.PlayerID), OccurrenceID: scope.Occurrence.ID, Tier: tier,
		Period: period, Choice: choice, ClaimedAt: scope.TimedOperation.DecisionAt().UTC(),
		GrantReceipt: claimBusinessKey(scope, "alice-box", tier),
	}
	return c.Entitlements.Claims.InsertClaimTx(ctx, scope.Tx, claim)
}

func (c *Child) finishClaim(ctx context.Context, scope appevents.MutationScope, claim appevents.Claim, awards []map[string]any) error {
	if awards == nil {
		awards = []map[string]any{}
	}
	body, err := json.Marshal(map[string]any{"awards": awards})
	if err != nil {
		return err
	}
	claim.PayloadVersion = 1
	return c.Entitlements.Claims.UpdateClaimReplyTx(ctx, scope.Tx, claim, body)
}

func storedAwards(claim appevents.Claim) ([]map[string]any, error) {
	var body struct {
		Awards []map[string]any `json:"awards"`
	}
	if err := json.Unmarshal(claim.AwardBody, &body); err != nil {
		return nil, err
	}
	return body.Awards, nil
}

func cappedEnd(occurrence events.Occurrence, at time.Time) time.Time {
	if occurrence.EndsAt != nil && occurrence.EndsAt.Before(at) {
		return *occurrence.EndsAt
	}
	return at
}

func claimBusinessKey(scope appevents.MutationScope, label string, key int64) string {
	return fmt.Sprintf("event:%d:%d:%s:%d:%s", scope.Occurrence.ID, int64(scope.Actor.PlayerID), label, key,
		scope.TimedOperation.Operation().ID.String())
}

func drawValue(operationContext operation.Context, label string, ordinal uint64) uint64 {
	derived := operationContext.Derive(label, ordinal)
	return binary.BigEndian.Uint64(derived[:8])
}

func ruleError(err error) error {
	switch {
	case errors.Is(err, d.ErrInvalid):
		return appevents.ErrClaimMalformed
	case errors.Is(err, d.ErrRefused):
		return fmt.Errorf("%w: %v", appevents.ErrClaimRejected, err)
	default:
		return err
	}
}

func refused(reason string) error {
	return fmt.Errorf("%w: %s", appevents.ErrClaimRejected, reason)
}

// SettleMinigameTx settles nothing: every chest and box grants at once.
func (c *Child) SettleMinigameTx(ctx context.Context, t tx.Tx, occurrence events.Occurrence, at time.Time) error {
	if c == nil || !c.detailsReady() || t == nil || occurrence.ID <= 0 || at.IsZero() || occurrence.ActivityID != c.ActivityID {
		return appevents.ErrUnavailable
	}
	return nil
}

// PurgeMinigameTx deletes nothing: the activities keep no state table.
func (c *Child) PurgeMinigameTx(context.Context, tx.Tx, time.Time, int) (int64, error) {
	return 0, nil
}

// Module is one activity's EA-17 registration.
func Module(child *Child) appevents.Module {
	return appevents.Module{
		ActivityID: child.ActivityID,
		Archetype:  events.ArchetypeMinigame,
		Details:    child,
		Minigame:   child,
		Catalogue:  child,
	}
}

var (
	_ appevents.ActivityDetailBuilder      = (*Child)(nil)
	_ appevents.ExactActivityDetailBuilder = (*Child)(nil)
	_ appevents.MinigameChild              = (*Child)(nil)
	_ appevents.CatalogueReadiness         = (*Child)(nil)
)
