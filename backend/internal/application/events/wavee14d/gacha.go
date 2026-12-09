package wavee14d

import (
	"context"
	"encoding/json"

	appevents "gxb.local/backend/v2/internal/application/events"
	appi5 "gxb.local/backend/v2/internal/application/i5"
	"gxb.local/backend/v2/internal/domain/events"
	d "gxb.local/backend/v2/internal/domain/events/wavee14d"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/operation"
)

// GachaLock serves MID 3041: the three optional selections lock the capsule.
func (c *Child) GachaLock(ctx context.Context, actor identity.ActorContext, request LockRequest, op operation.Context) (map[string]any, error) {
	if !c.ready() || !actor.PlayerID.Valid() || !actor.LogicalServerID.Valid() {
		return nil, appevents.ErrUnavailable
	}
	if err := d.ValidateGachaPools(request.Pools); err != nil {
		return nil, ruleError(err)
	}
	return c.run(ctx, actor, op, gachaLockAction, "gacha_lock", mustJSON(map[string]any{"pools": request.Pools}),
		func(ctx context.Context, scope appevents.MutationScope) (json.RawMessage, error) {
			return c.gachaLockBody(ctx, scope, request)
		})
}

func (c *Child) gachaLockBody(ctx context.Context, scope appevents.MutationScope, request LockRequest) (json.RawMessage, error) {
	if err := c.requireRunning(scope); err != nil {
		return nil, err
	}
	state, stored, err := c.loadGacha(ctx, scope.Tx, scope.Actor.PlayerID, scope.Occurrence.ID)
	if err != nil {
		return nil, err
	}
	if state.Locked {
		return nil, refused("the capsule is already locked")
	}
	state.Locked = true
	state.Pools = request.Pools
	state.Drawn = nil
	if err := c.saveBody(ctx, scope, scope.Actor.PlayerID, 1, d.GachaPeriod, "gacha_state", stored, state.Normalize()); err != nil {
		return nil, err
	}
	return json.RawMessage(`{}`), nil
}

// GachaDraw serves MID 3042: one or ten weighted draws from the locked capsule.
func (c *Child) GachaDraw(ctx context.Context, actor identity.ActorContext, drawTime int64, op operation.Context) (map[string]any, error) {
	if !c.ready() || !actor.PlayerID.Valid() || !actor.LogicalServerID.Valid() || (drawTime != 1 && drawTime != 10) {
		return nil, appevents.ErrClaimMalformed
	}
	return c.run(ctx, actor, op, gachaDrawAction, "gacha_draw", mustJSON(map[string]int64{"draw_time": drawTime}),
		func(ctx context.Context, scope appevents.MutationScope) (json.RawMessage, error) {
			return c.gachaDrawBody(ctx, scope, drawTime)
		})
}

func (c *Child) gachaDrawBody(ctx context.Context, scope appevents.MutationScope, drawTime int64) (json.RawMessage, error) {
	if err := c.requireRunning(scope); err != nil {
		return nil, err
	}
	state, stored, err := c.loadGacha(ctx, scope.Tx, scope.Actor.PlayerID, scope.Occurrence.ID)
	if err != nil {
		return nil, err
	}
	if !state.Locked {
		return nil, refused("the capsule is not locked")
	}
	remaining, err := d.GachaRemaining(state)
	if err != nil {
		return nil, ruleError(err)
	}
	if int64(len(remaining)) < drawTime {
		return nil, refused("the capsule does not hold that many rewards")
	}
	if _, err := c.Costs.DebitMaterialCostTx(ctx, scope.Tx, scope.Actor.PlayerID,
		appi5.MaterialCost{Stacks: []appi5.StackMaterialCost{{ItemID: d.GachaDrawCoinItemID, Amount: drawTime}}}, scope.GrantOperation); err != nil {
		return nil, err
	}
	awards := make([]map[string]any, 0, drawTime)
	for draw := int64(0); draw < drawTime; draw++ {
		weights := make([]int64, 0, len(remaining))
		for _, item := range remaining {
			weights = append(weights, item.Weight)
		}
		pick, err := d.WeightedIndex(weights, drawValue(scope.GrantOperation, "events.wavee14d.gacha.draw/v1", uint64(len(state.Drawn))))
		if err != nil {
			return nil, ruleError(err)
		}
		chosen := remaining[pick]
		state.Drawn = append(state.Drawn, chosen.ID)
		remaining = append(remaining[:pick], remaining[pick+1:]...)
		lines, ok := d.GiftLines(chosen.GiftID)
		if !ok {
			return nil, appevents.ErrUnavailable
		}
		granted, err := c.grantLines(ctx, scope, "gacha", chosen.GiftID, lines)
		if err != nil {
			return nil, err
		}
		awards = append(awards, granted...)
	}
	if err := c.saveBody(ctx, scope, scope.Actor.PlayerID, 1, d.GachaPeriod, "gacha_state", stored, state.Normalize()); err != nil {
		return nil, err
	}
	return json.Marshal(map[string]any{"awards": awards})
}

// GachaRefresh serves MID 3043: one reset coin unlocks and clears the capsule.
func (c *Child) GachaRefresh(ctx context.Context, actor identity.ActorContext, op operation.Context) (map[string]any, error) {
	if !c.ready() || !actor.PlayerID.Valid() || !actor.LogicalServerID.Valid() {
		return nil, appevents.ErrUnavailable
	}
	return c.run(ctx, actor, op, gachaRefreshAction, "gacha_refresh", mustJSON(map[string]any{}),
		func(ctx context.Context, scope appevents.MutationScope) (json.RawMessage, error) {
			return c.gachaRefreshBody(ctx, scope)
		})
}

func (c *Child) gachaRefreshBody(ctx context.Context, scope appevents.MutationScope) (json.RawMessage, error) {
	if err := c.requireRunning(scope); err != nil {
		return nil, err
	}
	state, stored, err := c.loadGacha(ctx, scope.Tx, scope.Actor.PlayerID, scope.Occurrence.ID)
	if err != nil {
		return nil, err
	}
	if !state.Locked {
		return nil, refused("the capsule is not locked")
	}
	if _, err := c.Costs.DebitMaterialCostTx(ctx, scope.Tx, scope.Actor.PlayerID,
		appi5.MaterialCost{Stacks: []appi5.StackMaterialCost{{ItemID: d.GachaResetCoinItemID, Amount: 1}}}, scope.GrantOperation); err != nil {
		return nil, err
	}
	reset := d.NewGachaState()
	if err := c.saveBody(ctx, scope, scope.Actor.PlayerID, 1, d.GachaPeriod, "gacha_state", stored, reset); err != nil {
		return nil, err
	}
	return json.RawMessage(`{}`), nil
}

// GachaBuy serves MID 3044: diamonds buy draw coins, one or ten at a time.
func (c *Child) GachaBuy(ctx context.Context, actor identity.ActorContext, num int64, op operation.Context) (map[string]any, error) {
	if !c.ready() || !actor.PlayerID.Valid() || !actor.LogicalServerID.Valid() || (num != 1 && num != 10) {
		return nil, appevents.ErrClaimMalformed
	}
	return c.run(ctx, actor, op, gachaBuyAction, "gacha_buy", mustJSON(map[string]int64{"num": num}),
		func(ctx context.Context, scope appevents.MutationScope) (json.RawMessage, error) {
			return c.gachaBuyBody(ctx, scope, num)
		})
}

func (c *Child) gachaBuyBody(ctx context.Context, scope appevents.MutationScope, num int64) (json.RawMessage, error) {
	if err := c.requireRunning(scope); err != nil {
		return nil, err
	}
	cost := d.GachaCoinPrice * num
	if _, err := c.Costs.DebitMaterialCostTx(ctx, scope.Tx, scope.Actor.PlayerID,
		appi5.MaterialCost{Scalars: []appi5.ScalarMaterialCost{{ResourceKey: "crystal", Amount: cost}}}, scope.GrantOperation); err != nil {
		return nil, err
	}
	if _, err := c.grantLines(ctx, scope, "gacha_coin", num, []events.RewardLine{{Kind: events.RewardKindItem, ItemID: d.GachaDrawCoinItemID, Amount: num}}); err != nil {
		return nil, err
	}
	return json.RawMessage(`{}`), nil
}
