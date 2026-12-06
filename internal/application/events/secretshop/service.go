// Package secretshop applies event 1180's Secret Shop
// (I11A_EVENTS_WAVE_E5_V1 section 1.2) as an EA-17 MINIGAME module: the exact
// MID 229 details, MID 2752 buy, MID 2753 refresh and MID 2759 mission claim,
// and the settlement/purge arm. Every mutation runs through the shared
// MutationRunner and ChoiceGrant/Entitlements seams.
package secretshop

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"time"

	appevents "gxb.local/backend/v2/internal/application/events"
	appi5 "gxb.local/backend/v2/internal/application/i5"
	"gxb.local/backend/v2/internal/domain/events"
	d "gxb.local/backend/v2/internal/domain/events/secretshop"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/domain/modes"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/tx"
)

const (
	buyAction     = "discount_shop_buy"
	refreshAction = "discount_shop_refresh"
	taskAction    = "discount_shop_task"
	buySchema     = "gxb.events.secretshop.buy.v1"
	refreshSchema = "gxb.events.secretshop.refresh.v1"
	taskSchema    = "gxb.events.secretshop.task.v1"
	// MissionPeriod is the claim-ledger period of one claimed mission row.
	MissionPeriod = "task"
)

// Store is the event 1180 state port.
type Store interface {
	ReadSecretShopStateTx(context.Context, tx.Queryer, int64, identity.PlayerID) (d.State, bool, error)
	LockSecretShopStateTx(context.Context, tx.Tx, int64, identity.PlayerID, d.State, time.Time) (d.State, error)
	SaveSecretShopStateTx(context.Context, tx.Tx, int64, identity.PlayerID, d.State, time.Time) error
	PurgeSecretShopSettledTx(context.Context, tx.Tx, time.Time, int) (int64, error)
}

// Claims reads the mission rows of the shared claim ledger.
type Claims interface {
	ClaimsForPlayerTx(context.Context, tx.Queryer, int64, int64, int) ([]appevents.Claim, error)
}

// Gifts expands one mission gift row of the caller-pinned revision.
type Gifts interface {
	GiftTxAtRevision(context.Context, tx.Queryer, string, int64) ([]events.RewardLine, bool, error)
}

// Child is the event 1180 module. Mutations is a pointer so composition can
// attach the shared runner after the module list exists.
type Child struct {
	Store        Store
	Claims       Claims
	Gifts        Gifts
	Costs        appi5.TxMaterialCostDebiter
	Grant        appevents.ChoiceGrant
	Entitlements appevents.Entitlements
	Mutations    *appevents.MutationRunner
}

func (c *Child) detailsReady() bool {
	return c != nil && c.Store != nil && c.Claims != nil
}

func (c *Child) mutationReady() bool {
	return c.detailsReady() && c.Mutations != nil
}

func (c *Child) buyReady() bool {
	return c.mutationReady() && c.Grant.Exchange != nil && c.Grant.Grants != nil
}

func (c *Child) taskReady() bool {
	return c.mutationReady() && c.Gifts != nil && c.Entitlements.Claims != nil && c.Entitlements.Grant.Grants != nil
}

// DetailsTx builds the stock MID 229 object from indexed reads. A player with
// no state row sees the deterministic initial shop without a write.
func (c *Child) DetailsTx(ctx context.Context, q tx.Queryer, playerID identity.PlayerID, occurrence events.Occurrence, at time.Time) (map[string]any, error) {
	if !c.detailsReady() || q == nil || !playerID.Valid() || occurrence.ID <= 0 || at.IsZero() || occurrence.ActivityID != d.ActivityID {
		return nil, d.ErrInvalid
	}
	state, found, err := c.Store.ReadSecretShopStateTx(ctx, q, occurrence.ID, playerID)
	if err != nil {
		return nil, err
	}
	if !found {
		state, err = d.InitialState(occurrence.ID, int64(playerID), at)
		if err != nil {
			return nil, err
		}
	}
	state, err = d.Rollover(state, occurrence.ID, int64(playerID), modes.Day(at))
	if err != nil {
		return nil, err
	}
	claims, err := c.Claims.ClaimsForPlayerTx(ctx, q, int64(playerID), occurrence.ID, appevents.MaxClaimsLimit)
	if err != nil {
		return nil, err
	}
	return d.Details(state, claimedMissions(claims)), nil
}

// CheckCatalogueTx is the pinned-catalogue gate: every buy-count mission gift
// must exist in the occurrence's pinned content revision.
func (c *Child) CheckCatalogueTx(ctx context.Context, q tx.Queryer, activityID int64, revision string) error {
	if c == nil || c.Gifts == nil || q == nil || activityID != d.ActivityID || revision == "" {
		return appevents.ErrCatalogueMissing
	}
	for _, mission := range d.Missions() {
		lines, expanded, err := c.Gifts.GiftTxAtRevision(ctx, q, revision, mission.GiftID)
		if err != nil {
			return err
		}
		if !expanded || len(lines) == 0 {
			return appevents.ErrCatalogueMissing
		}
	}
	return nil
}

// BuyRequest is the parsed MID 2752 request.
type BuyRequest struct {
	SlotID  int64
	Cost    int64
	ItemID  int64
	UseItem int64
}

// Buy settles one slot through the shared runtime: lock the shop row, apply the
// price and slot rule, then debit and grant in one transaction.
func (c *Child) Buy(ctx context.Context, actor identity.ActorContext, request BuyRequest, op operation.Context) (map[string]any, error) {
	if !c.buyReady() || request.SlotID <= 0 || request.ItemID <= 0 || request.Cost < 0 {
		return nil, appevents.ErrClaimMalformed
	}
	parameters, err := json.Marshal(map[string]any{"id": request.SlotID, "cost": request.Cost, "item_id": request.ItemID, "use_item": request.UseItem})
	if err != nil {
		return nil, err
	}
	mutation := appevents.MutationRequest{ActivityID: d.ActivityID, Action: buyAction, Parameters: parameters,
		ResultSchema: buySchema, PolicyVersion: d.PolicyID}
	raw, err := c.Mutations.Run(ctx, actor, op, mutation, func(ctx context.Context, scope appevents.MutationScope) (json.RawMessage, error) {
		if err := c.running(scope); err != nil {
			return nil, err
		}
		at := scope.TimedOperation.DecisionAt()
		day := modes.Day(at)
		initial, err := d.InitialState(scope.Occurrence.ID, int64(scope.Actor.PlayerID), at)
		if err != nil {
			return nil, err
		}
		state, err := c.Store.LockSecretShopStateTx(ctx, scope.Tx, scope.Occurrence.ID, scope.Actor.PlayerID, initial, at)
		if err != nil {
			return nil, err
		}
		state, err = d.Rollover(state, scope.Occurrence.ID, int64(scope.Actor.PlayerID), day)
		if err != nil {
			return nil, claimError(err)
		}
		purchase, err := d.Buy(state, request.SlotID, request.ItemID, request.Cost, request.UseItem)
		if err != nil {
			return nil, claimError(err)
		}
		var cost appi5.MaterialCost
		if purchase.TicketCost > 0 {
			cost = appi5.MaterialCost{Stacks: []appi5.StackMaterialCost{{ItemID: d.TicketItemID, Amount: purchase.TicketCost}}}
		} else if purchase.CrystalCost > 0 {
			cost = appi5.MaterialCost{Scalars: []appi5.ScalarMaterialCost{{ResourceKey: "crystal", Amount: purchase.CrystalCost}}}
		}
		lines := []events.RewardLine{{Kind: events.RewardKindItem, ItemID: purchase.AwardItemID, Amount: purchase.AwardNum}}
		awards, err := c.Grant.SettlePurchaseTx(ctx, scope.Tx, scope.Actor, scope.GrantOperation, &scope.Occurrence, lines, cost,
			scope.ContentRevision, purchaseKey(scope.Occurrence.ID, int64(scope.Actor.PlayerID), day, request.SlotID, state.RefreshTimes), false)
		if err != nil {
			return nil, err
		}
		if err := c.Store.SaveSecretShopStateTx(ctx, scope.Tx, scope.Occurrence.ID, scope.Actor.PlayerID, purchase.State, at); err != nil {
			return nil, err
		}
		return json.Marshal(map[string]any{
			"awards": awards, "item_info": slotVector(purchase.State), "buy_count": purchase.State.BuyCount,
		})
	})
	if err != nil {
		return nil, err
	}
	return decodeReply(raw, d.ErrUnavailable)
}

// Refresh settles MID 2753: debit the curve price, advance the counter and
// generate the next deterministic shop.
func (c *Child) Refresh(ctx context.Context, actor identity.ActorContext, op operation.Context) (map[string]any, error) {
	if !c.mutationReady() || c.Costs == nil {
		return nil, appevents.ErrUnavailable
	}
	mutation := appevents.MutationRequest{ActivityID: d.ActivityID, Action: refreshAction, Parameters: json.RawMessage("{}"),
		ResultSchema: refreshSchema, PolicyVersion: d.PolicyID}
	raw, err := c.Mutations.Run(ctx, actor, op, mutation, func(ctx context.Context, scope appevents.MutationScope) (json.RawMessage, error) {
		if err := c.running(scope); err != nil {
			return nil, err
		}
		at := scope.TimedOperation.DecisionAt()
		initial, err := d.InitialState(scope.Occurrence.ID, int64(scope.Actor.PlayerID), at)
		if err != nil {
			return nil, err
		}
		state, err := c.Store.LockSecretShopStateTx(ctx, scope.Tx, scope.Occurrence.ID, scope.Actor.PlayerID, initial, at)
		if err != nil {
			return nil, err
		}
		state, err = d.Rollover(state, scope.Occurrence.ID, int64(scope.Actor.PlayerID), modes.Day(at))
		if err != nil {
			return nil, claimError(err)
		}
		next, price, err := d.Refresh(state, scope.Occurrence.ID, int64(scope.Actor.PlayerID))
		if err != nil {
			return nil, claimError(err)
		}
		if price > 0 {
			cost := appi5.MaterialCost{Scalars: []appi5.ScalarMaterialCost{{ResourceKey: "crystal", Amount: price}}}
			if _, err := c.Costs.DebitMaterialCostTx(ctx, scope.Tx, scope.Actor.PlayerID, cost, scope.GrantOperation); err != nil {
				return nil, err
			}
		}
		if err := c.Store.SaveSecretShopStateTx(ctx, scope.Tx, scope.Occurrence.ID, scope.Actor.PlayerID, next, at); err != nil {
			return nil, err
		}
		return json.Marshal(map[string]any{
			"refresh_times": next.RefreshTimes, "item_info": slotVector(next), "buy_count": next.BuyCount,
		})
	})
	if err != nil {
		return nil, err
	}
	return decodeReply(raw, d.ErrUnavailable)
}

// ClaimMission settles MID 2759: reserve the mission row, expand its gift at
// the pinned revision and grant it atomically.
func (c *Child) ClaimMission(ctx context.Context, actor identity.ActorContext, missionID int64, op operation.Context) (map[string]any, error) {
	if !c.taskReady() || missionID <= 0 {
		return nil, appevents.ErrClaimMalformed
	}
	mission, found := d.Mission(missionID)
	if !found {
		return nil, appevents.ErrClaimMalformed
	}
	parameters, err := json.Marshal(map[string]any{"mission_id": missionID})
	if err != nil {
		return nil, err
	}
	mutation := appevents.MutationRequest{ActivityID: d.ActivityID, Action: taskAction, Parameters: parameters,
		ResultSchema: taskSchema, PolicyVersion: d.PolicyID}
	raw, err := c.Mutations.Run(ctx, actor, op, mutation, func(ctx context.Context, scope appevents.MutationScope) (json.RawMessage, error) {
		if err := c.running(scope); err != nil {
			return nil, err
		}
		at := scope.TimedOperation.DecisionAt()
		initial, err := d.InitialState(scope.Occurrence.ID, int64(scope.Actor.PlayerID), at)
		if err != nil {
			return nil, err
		}
		state, err := c.Store.LockSecretShopStateTx(ctx, scope.Tx, scope.Occurrence.ID, scope.Actor.PlayerID, initial, at)
		if err != nil {
			return nil, err
		}
		if state.BuyCount < mission.Threshold {
			return nil, appevents.ErrClaimRejected
		}
		result, err := c.Entitlements.ClaimTx(ctx, scope,
			appevents.Entitlement{RowID: mission.ID, Period: MissionPeriod, Choice: 1},
			func(ctx context.Context, read appevents.RewardReadScope) ([]events.RewardLine, error) {
				lines, expanded, err := c.Gifts.GiftTxAtRevision(ctx, read.Query, read.ContentRevision, mission.GiftID)
				if err != nil {
					return nil, err
				}
				if !expanded {
					return nil, appevents.ErrCatalogueMissing
				}
				return lines, nil
			})
		if err != nil {
			return nil, err
		}
		return json.Marshal(map[string]any{"awards": result.Awards})
	})
	if err != nil {
		return nil, err
	}
	return decodeReply(raw, d.ErrUnavailable)
}

func (c *Child) running(scope appevents.MutationScope) error {
	at := scope.TimedOperation.DecisionAt()
	if scope.Occurrence.ID <= 0 || scope.Occurrence.ActivityID != d.ActivityID ||
		scope.Occurrence.State(at) != events.PhaseRunning || scope.Definition.Body.Archetype != events.ArchetypeMinigame {
		return appevents.ErrClaimRejected
	}
	return nil
}

func claimedMissions(claims []appevents.Claim) map[int64]struct{} {
	out := make(map[int64]struct{}, len(claims))
	for _, claim := range claims {
		if claim.Period != MissionPeriod {
			continue
		}
		if _, found := d.Mission(claim.Tier); found {
			out[claim.Tier] = struct{}{}
		}
	}
	return out
}

func slotVector(state d.State) []d.ItemInfo {
	if len(state.ItemInfo) == 0 {
		return []d.ItemInfo{}
	}
	return state.ItemInfo
}

// purchaseKey includes the game day: the daily restock clears the slot flags,
// so the same slot at the same refresh index is a new purchase on a new day and
// must not replay the previous day's grant.
func purchaseKey(occurrenceID, playerID, day, slotID, refreshTimes int64) string {
	return "wavee5:secret:" + strconv.FormatInt(occurrenceID, 10) + ":" + strconv.FormatInt(playerID, 10) + ":" +
		strconv.FormatInt(day, 10) + ":" + strconv.FormatInt(slotID, 10) + ":" + strconv.FormatInt(refreshTimes, 10)
}

func claimError(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, d.ErrRefused):
		return appevents.ErrClaimRejected
	case errors.Is(err, d.ErrInvalid):
		return appevents.ErrClaimMalformed
	default:
		return err
	}
}

func decodeReply(raw json.RawMessage, fallback error) (map[string]any, error) {
	var body map[string]any
	if err := json.Unmarshal(raw, &body); err != nil {
		return nil, fallback
	}
	return body, nil
}

// SettleMinigameTx settles nothing: the shop inventory simply expires with the
// occurrence.
func (c *Child) SettleMinigameTx(ctx context.Context, t tx.Tx, occurrence events.Occurrence, at time.Time) error {
	if !c.detailsReady() || t == nil || occurrence.ID <= 0 || at.IsZero() || occurrence.ActivityID != d.ActivityID {
		return d.ErrInvalid
	}
	return nil
}

// PurgeMinigameTx deletes one bounded batch of shop rows 15 days after their
// occurrence settled.
func (c *Child) PurgeMinigameTx(ctx context.Context, t tx.Tx, settledBefore time.Time, limit int) (int64, error) {
	if !c.detailsReady() || t == nil || settledBefore.IsZero() || limit <= 0 {
		return 0, d.ErrInvalid
	}
	return c.Store.PurgeSecretShopSettledTx(ctx, t, settledBefore, limit)
}

var (
	_ appevents.ActivityDetailBuilder = (*Child)(nil)
	_ appevents.MinigameChild         = (*Child)(nil)
	_ appevents.CatalogueReadiness    = (*Child)(nil)
)
