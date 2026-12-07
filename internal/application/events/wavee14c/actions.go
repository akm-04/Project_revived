package wavee14c

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	appevents "gxb.local/backend/v2/internal/application/events"
	appi5 "gxb.local/backend/v2/internal/application/i5"
	"gxb.local/backend/v2/internal/application/playerdirectory"
	"gxb.local/backend/v2/internal/domain/events"
	d "gxb.local/backend/v2/internal/domain/events/wavee14c"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/tx"
)

const (
	startFightAction   = "ragnarok-start-fight"
	startFightSchema   = "gxb.events.wavee14c.start_fight.v1"
	fightResultAction  = "ragnarok-fight-result"
	fightResultSchema  = "gxb.events.wavee14c.fight_result.v1"
	firstEnterAction   = "ragnarok-first-enter"
	firstEnterSchema   = "gxb.events.wavee14c.first_enter.v1"
	missionAwardAction = "ragnarok-mission-award"
	missionAwardSchema = "gxb.events.wavee14c.mission_award.v1"
	missionChatAction  = "ragnarok-mission-chat"
	missionChatSchema  = "gxb.events.wavee14c.mission_chat.v1"
	gachaAction        = "ragnarok-gacha"
	gachaSchema        = "gxb.events.wavee14c.gacha.v1"
	exchangeAction     = "ragnarok-exchange"
	exchangeSchema     = "gxb.events.wavee14c.exchange.v1"
	getAwardAction     = "ragnarok-get-award"
	getAwardSchema     = "gxb.events.wavee14c.get_award.v1"
	roomPublicAction   = "ragnarok-room-public"
	roomPublicSchema   = "gxb.events.wavee14c.room_public.v1"
	createRoomAction   = "ragnarok-create-room"
	createRoomSchema   = "gxb.events.wavee14c.create_room.v1"
	joinRoomAction     = "ragnarok-join-room"
	joinRoomSchema     = "gxb.events.wavee14c.join_room.v1"
	quickJoinAction    = "ragnarok-quick-join"
	quickJoinSchema    = "gxb.events.wavee14c.quick_join.v1"
	exitRoomAction     = "ragnarok-exit-room"
	exitRoomSchema     = "gxb.events.wavee14c.exit_room.v1"
	kickMemberAction   = "ragnarok-kick-member"
	kickMemberSchema   = "gxb.events.wavee14c.kick_member.v1"
	inviteFriendAction = "ragnarok-invite-friend"
	inviteFriendSchema = "gxb.events.wavee14c.invite_friend.v1"
	enterSingleAction  = "ragnarok-enter-single"
	enterSingleSchema  = "gxb.events.wavee14c.enter_single.v1"
	startSingleAction  = "ragnarok-start-single"
	startSingleSchema  = "gxb.events.wavee14c.start_single.v1"
	singleResultAction = "ragnarok-single-result"
	singleResultSchema = "gxb.events.wavee14c.single_result.v1"
	endSingleAction    = "ragnarok-end-single"
	endSingleSchema    = "gxb.events.wavee14c.end_single.v1"
	enterTeamAction    = "ragnarok-enter-team"
	enterTeamSchema    = "gxb.events.wavee14c.enter_team.v1"
	startTeamAction    = "ragnarok-start-team"
	startTeamSchema    = "gxb.events.wavee14c.start_team.v1"
	teamResultAction   = "ragnarok-team-result"
	teamResultSchema   = "gxb.events.wavee14c.team_result.v1"
	finishTeamAction   = "ragnarok-finish-team"
	finishTeamSchema   = "gxb.events.wavee14c.finish_team.v1"

	errorFightExist = int64(30005)
)

// StartFight serves MID 2930: it checks the campaign is unlocked and returns
// the empty success the client expects.
func (c *Child) StartFight(ctx context.Context, actor identity.ActorContext, request StartFightRequest, op operation.Context) (map[string]any, error) {
	if !c.ready() || !actor.PlayerID.Valid() || !actor.LogicalServerID.Valid() {
		return nil, appevents.ErrUnavailable
	}
	if err := d.ValidateFormation(request.Formation); err != nil {
		return nil, ruleError(err)
	}
	if _, found := d.CampaignFor(request.CampaignID); !found {
		return nil, appevents.ErrClaimMalformed
	}
	return c.run(ctx, actor, op, startFightAction, startFightSchema, request,
		func(ctx context.Context, scope appevents.MutationScope) (json.RawMessage, error) {
			return c.startFightBody(ctx, scope, request)
		})
}

func (c *Child) startFightBody(ctx context.Context, scope appevents.MutationScope, request StartFightRequest) (json.RawMessage, error) {
	if err := requireRunning(scope); err != nil {
		return nil, err
	}
	state, stored, err := c.loadState(ctx, scope.Tx, scope.Actor.PlayerID, scope.Occurrence.ID)
	if err != nil {
		return nil, err
	}
	campaign, _ := d.CampaignFor(request.CampaignID)
	if campaign.LastCampaignID != 0 {
		lastKey := strconv.FormatInt(campaign.LastCampaignID, 10)
		if state.CampaignStars[lastKey] <= 0 {
			return nil, refused("the previous campaign is not cleared")
		}
	}
	if err := c.saveState(ctx, scope, state, stored); err != nil {
		return nil, err
	}
	return json.RawMessage(`{}`), nil
}

// FightResult serves MID 2931: it records the highest star and grants the
// campaign's first-clear drop once.
func (c *Child) FightResult(ctx context.Context, actor identity.ActorContext, request FightResultRequest, op operation.Context) (map[string]any, error) {
	if !c.ready() || !actor.PlayerID.Valid() || !actor.LogicalServerID.Valid() {
		return nil, appevents.ErrUnavailable
	}
	if request.Star < 0 || request.Star > 3 {
		return nil, appevents.ErrClaimMalformed
	}
	if len(request.PartnerIDs) > 0 {
		if err := d.ValidateFormation(request.PartnerIDs); err != nil {
			return nil, ruleError(err)
		}
	}
	if _, found := d.CampaignFor(request.CampaignID); !found {
		return nil, appevents.ErrClaimMalformed
	}
	return c.run(ctx, actor, op, fightResultAction, fightResultSchema, request,
		func(ctx context.Context, scope appevents.MutationScope) (json.RawMessage, error) {
			return c.fightResultBody(ctx, scope, request)
		})
}

func (c *Child) fightResultBody(ctx context.Context, scope appevents.MutationScope, request FightResultRequest) (json.RawMessage, error) {
	if err := requireRunning(scope); err != nil {
		return nil, err
	}
	state, stored, err := c.loadState(ctx, scope.Tx, scope.Actor.PlayerID, scope.Occurrence.ID)
	if err != nil {
		return nil, err
	}
	campaign, _ := d.CampaignFor(request.CampaignID)
	if campaign.LastCampaignID != 0 && state.CampaignStars[strconv.FormatInt(campaign.LastCampaignID, 10)] <= 0 {
		return nil, refused("the previous campaign is not cleared")
	}
	key := strconv.FormatInt(campaign.CampaignID, 10)
	previous := state.CampaignStars[key]
	if request.Star > previous {
		state.CampaignStars[key] = request.Star
	}
	items := []any{}
	if previous == 0 && request.Star > 0 {
		line := events.RewardLine{Kind: events.RewardKindItem, ItemID: campaign.FirstItemID, Amount: campaign.FirstNum}
		businessKey := fmt.Sprintf("events:e14c:%d:%d:campaign:%d", scope.Occurrence.ID, int64(scope.Actor.PlayerID), campaign.CampaignID)
		if _, err := c.Entitlements.Grant.GrantLines(ctx, scope.Tx, scope.Actor, scope.GrantOperation, &scope.Occurrence,
			[]events.RewardLine{line}, scope.ContentRevision, businessKey); err != nil {
			return nil, err
		}
		items = append(items, map[string]any{"item_id": campaign.FirstItemID, "item_num": campaign.FirstNum})
	}
	if err := c.saveState(ctx, scope, state, stored); err != nil {
		return nil, err
	}
	return json.Marshal(map[string]any{"items": items})
}

// FirstEnter serves MID 2932: it clears the story flag.
func (c *Child) FirstEnter(ctx context.Context, actor identity.ActorContext, op operation.Context) (map[string]any, error) {
	if !c.ready() || !actor.PlayerID.Valid() || !actor.LogicalServerID.Valid() {
		return nil, appevents.ErrUnavailable
	}
	return c.run(ctx, actor, op, firstEnterAction, firstEnterSchema, map[string]any{},
		func(ctx context.Context, scope appevents.MutationScope) (json.RawMessage, error) {
			if err := requireRunning(scope); err != nil {
				return nil, err
			}
			state, stored, err := c.loadState(ctx, scope.Tx, scope.Actor.PlayerID, scope.Occurrence.ID)
			if err != nil {
				return nil, err
			}
			state.FirstEnter = true
			if err := c.saveState(ctx, scope, state, stored); err != nil {
				return nil, err
			}
			return json.RawMessage(`{}`), nil
		})
}

// MissionAward serves MID 2934: it grants the mission gift once every mission
// reaches its current level threshold and advances the levels.
func (c *Child) MissionAward(ctx context.Context, actor identity.ActorContext, op operation.Context) (map[string]any, error) {
	if !c.ready() || !actor.PlayerID.Valid() || !actor.LogicalServerID.Valid() {
		return nil, appevents.ErrUnavailable
	}
	return c.run(ctx, actor, op, missionAwardAction, missionAwardSchema, map[string]any{},
		func(ctx context.Context, scope appevents.MutationScope) (json.RawMessage, error) {
			if err := requireRunning(scope); err != nil {
				return nil, err
			}
			state, stored, err := c.loadState(ctx, scope.Tx, scope.Actor.PlayerID, scope.Occurrence.ID)
			if err != nil {
				return nil, err
			}
			if err := c.hydrateMissions(ctx, scope.Tx, scope.Actor.PlayerID, scope.Occurrence, scope.TimedOperation.DecisionAt(), &state); err != nil {
				return nil, err
			}
			if !state.MissionAwardReady() {
				return nil, refused("the missions are not complete")
			}
			awards, err := c.grantGift(ctx, scope, d.MissionGiftID,
				fmt.Sprintf("events:e14c:%d:%d:mission", scope.Occurrence.ID, int64(scope.Actor.PlayerID)))
			if err != nil {
				return nil, err
			}
			state.MissionClaimed = true
			state.AdvanceMissions()
			if err := c.saveState(ctx, scope, state, stored); err != nil {
				return nil, err
			}
			return json.Marshal(map[string]any{"awards": awards})
		})
}

// MissionChat serves MID 2935: the stock client sends no text, so the only
// recorded fact is one chat mission step.
func (c *Child) MissionChat(ctx context.Context, actor identity.ActorContext, op operation.Context) (map[string]any, error) {
	if !c.ready() || !actor.PlayerID.Valid() || !actor.LogicalServerID.Valid() {
		return nil, appevents.ErrUnavailable
	}
	return c.run(ctx, actor, op, missionChatAction, missionChatSchema, map[string]any{},
		func(ctx context.Context, scope appevents.MutationScope) (json.RawMessage, error) {
			if err := requireRunning(scope); err != nil {
				return nil, err
			}
			state, stored, err := c.loadState(ctx, scope.Tx, scope.Actor.PlayerID, scope.Occurrence.ID)
			if err != nil {
				return nil, err
			}
			key := strconv.FormatInt(1, 10)
			state.MissionCounts[key]++
			state.MissionClaimed = false
			if err := c.saveState(ctx, scope, state, stored); err != nil {
				return nil, err
			}
			return json.RawMessage(`{}`), nil
		})
}

// Gacha serves MID 2936: one or ten pulls, a ticket first and crystal for any
// missing ticket at the stock 100-crystal price.
func (c *Child) Gacha(ctx context.Context, actor identity.ActorContext, times int64, op operation.Context) (map[string]any, error) {
	if !c.ready() || !actor.PlayerID.Valid() || !actor.LogicalServerID.Valid() {
		return nil, appevents.ErrUnavailable
	}
	if times != 1 && times != 10 {
		return nil, appevents.ErrClaimMalformed
	}
	return c.run(ctx, actor, op, gachaAction, gachaSchema, map[string]int64{"times": times},
		func(ctx context.Context, scope appevents.MutationScope) (json.RawMessage, error) {
			return c.gachaBody(ctx, scope, times)
		})
}

func (c *Child) gachaBody(ctx context.Context, scope appevents.MutationScope, times int64) (json.RawMessage, error) {
	if err := requireRunning(scope); err != nil {
		return nil, err
	}
	state, stored, err := c.loadState(ctx, scope.Tx, scope.Actor.PlayerID, scope.Occurrence.ID)
	if err != nil {
		return nil, err
	}
	tickets := int64(0)
	stack, found, err := c.Stacks.ReadStackTx(ctx, scope.Tx, scope.Actor.PlayerID, d.GachaTicketItemID)
	if err != nil {
		return nil, err
	}
	if found && stack.Quantity > 0 {
		tickets = min(stack.Quantity, times)
	}
	crystals := (times - tickets) * d.GachaCrystalCost
	sequence := state.GachaSequence
	lines := make([]events.RewardLine, 0, times)
	for pull := int64(0); pull < times; pull++ {
		row := d.GachaRowForSeed(d.GachaSeed(scope.Occurrence.ID, int64(scope.Actor.PlayerID), sequence, pull))
		lines = append(lines, events.RewardLine{Kind: events.RewardKindItem, ItemID: row.ItemID, Amount: row.Num})
	}
	state.GachaSequence = sequence + times
	if err := c.saveState(ctx, scope, state, stored); err != nil {
		return nil, err
	}
	cost := appi5.MaterialCost{}
	if tickets > 0 {
		cost.Stacks = append(cost.Stacks, appi5.StackMaterialCost{ItemID: d.GachaTicketItemID, Amount: tickets})
	}
	if crystals > 0 {
		cost.Scalars = append(cost.Scalars, appi5.ScalarMaterialCost{ResourceKey: "crystal", Amount: crystals})
	}
	if _, err := c.Costs.DebitMaterialCostTx(ctx, scope.Tx, scope.Actor.PlayerID, cost, scope.GrantOperation); err != nil {
		return nil, err
	}
	businessKey := fmt.Sprintf("events:e14c:%d:%d:gacha:%d", scope.Occurrence.ID, int64(scope.Actor.PlayerID), sequence)
	awards, err := c.Entitlements.Grant.GrantLines(ctx, scope.Tx, scope.Actor, scope.GrantOperation, &scope.Occurrence, lines, scope.ContentRevision, businessKey)
	if err != nil {
		return nil, err
	}
	return json.Marshal(map[string]any{"awards": awards})
}

// Exchange serves MID 2938: a gacha-shop purchase paid in the shop2 coin.
func (c *Child) Exchange(ctx context.Context, actor identity.ActorContext, request ExchangeRequest, op operation.Context) (map[string]any, error) {
	if !c.ready() || !actor.PlayerID.Valid() || !actor.LogicalServerID.Valid() {
		return nil, appevents.ErrUnavailable
	}
	if request.ID <= 0 || request.Num <= 0 || request.Num > d.MaxPurchaseNum {
		return nil, appevents.ErrClaimMalformed
	}
	if _, found := d.GachaShopFor(request.ID); !found {
		return nil, appevents.ErrClaimMalformed
	}
	return c.run(ctx, actor, op, exchangeAction, exchangeSchema, request,
		func(ctx context.Context, scope appevents.MutationScope) (json.RawMessage, error) {
			return c.shopBody(ctx, scope, request.ID, request.Num, true)
		})
}

// GetAward serves MID 2946: a boss-shop purchase paid in the shop coin.
func (c *Child) GetAward(ctx context.Context, actor identity.ActorContext, request GetAwardRequest, op operation.Context) (map[string]any, error) {
	if !c.ready() || !actor.PlayerID.Valid() || !actor.LogicalServerID.Valid() {
		return nil, appevents.ErrUnavailable
	}
	if request.Index <= 0 || request.Num <= 0 || request.Num > d.MaxPurchaseNum {
		return nil, appevents.ErrClaimMalformed
	}
	if _, found := d.ShopFor(request.Index); !found {
		return nil, appevents.ErrClaimMalformed
	}
	return c.run(ctx, actor, op, getAwardAction, getAwardSchema, request,
		func(ctx context.Context, scope appevents.MutationScope) (json.RawMessage, error) {
			return c.shopBody(ctx, scope, request.Index, request.Num, false)
		})
}

func (c *Child) shopBody(ctx context.Context, scope appevents.MutationScope, index, num int64, gachaShop bool) (json.RawMessage, error) {
	if err := requireRunning(scope); err != nil {
		return nil, err
	}
	row, found := d.GachaShopFor(index)
	coin := d.GachaShopCoinItemID
	if !gachaShop {
		row, found = d.ShopFor(index)
		coin = d.ShopCoinItemID
	}
	if !found {
		return nil, appevents.ErrClaimMalformed
	}
	state, stored, err := c.loadState(ctx, scope.Tx, scope.Actor.PlayerID, scope.Occurrence.ID)
	if err != nil {
		return nil, err
	}
	counts := &state.ShopTimes
	if gachaShop {
		counts = &state.GachaShopTimes
	}
	slot := int(index - 1)
	if row.LimitNum >= 0 && (*counts)[slot]+num > row.LimitNum {
		return nil, refused("the purchase limit is reached")
	}
	lines := []events.RewardLine{shopRewardLine(row)}
	if !row.HeroItem {
		lines[0].Amount = num * row.Num
	}
	cost := appi5.MaterialCost{Stacks: []appi5.StackMaterialCost{{ItemID: coin, Amount: num * row.Price}}}
	if _, err := c.Costs.DebitMaterialCostTx(ctx, scope.Tx, scope.Actor.PlayerID, cost, scope.GrantOperation); err != nil {
		return nil, err
	}
	businessKey := fmt.Sprintf("events:e14c:%d:%d:shop:%v:%d:%d:%s", scope.Occurrence.ID, int64(scope.Actor.PlayerID), gachaShop, index, num, scope.TimedOperation.Operation().ID.String())
	awards, err := c.Entitlements.Grant.GrantLines(ctx, scope.Tx, scope.Actor, scope.GrantOperation, &scope.Occurrence, lines, scope.ContentRevision, businessKey)
	if err != nil {
		return nil, err
	}
	(*counts)[slot] += num
	if err := c.saveState(ctx, scope, state, stored); err != nil {
		return nil, err
	}
	return json.Marshal(map[string]any{"awards": awards, "exchange_times": append([]int64(nil), *counts...)})
}

// SetRoomPublic serves MID 2940: only the owner toggles the public flag.
func (c *Child) SetRoomPublic(ctx context.Context, actor identity.ActorContext, request RoomRequest, op operation.Context) (map[string]any, error) {
	if !c.ready() || !actor.PlayerID.Valid() || !actor.LogicalServerID.Valid() {
		return nil, appevents.ErrUnavailable
	}
	if request.IsPublic != 0 && request.IsPublic != 1 {
		return nil, appevents.ErrClaimMalformed
	}
	return c.run(ctx, actor, op, roomPublicAction, roomPublicSchema, request,
		func(ctx context.Context, scope appevents.MutationScope) (json.RawMessage, error) {
			if err := requireRunning(scope); err != nil {
				return nil, err
			}
			room, record, err := c.findPlayerRoom(ctx, scope.Tx, scope.Occurrence.ID, scope.Actor.PlayerID)
			if err != nil {
				return nil, err
			}
			if room == nil || record == nil {
				return nil, refused("the player is not in a room")
			}
			if room.Owner != int64(scope.Actor.PlayerID) {
				return nil, refused("only the owner changes the room type")
			}
			room.IsPublic = request.IsPublic == 1
			if err := c.saveRoom(ctx, scope, record, room.Normalize()); err != nil {
				return nil, err
			}
			return json.Marshal(map[string]any{"is_public": request.IsPublic})
		})
}

// CreateRoom serves MID 2951.
func (c *Child) CreateRoom(ctx context.Context, actor identity.ActorContext, op operation.Context) (map[string]any, error) {
	if !c.ready() || !actor.PlayerID.Valid() || !actor.LogicalServerID.Valid() {
		return nil, appevents.ErrUnavailable
	}
	return c.run(ctx, actor, op, createRoomAction, createRoomSchema, map[string]any{},
		func(ctx context.Context, scope appevents.MutationScope) (json.RawMessage, error) {
			return c.createRoomBody(ctx, scope)
		})
}

func (c *Child) createRoomBody(ctx context.Context, scope appevents.MutationScope) (json.RawMessage, error) {
	if err := requireRunning(scope); err != nil {
		return nil, err
	}
	if existing, _, err := c.findPlayerRoom(ctx, scope.Tx, scope.Occurrence.ID, scope.Actor.PlayerID); err != nil {
		return nil, err
	} else if existing != nil {
		return c.roomReply(ctx, scope.Tx, *existing)
	}
	roomID, err := c.Board.WaveE14CNextRoomIDTx(ctx, scope.Tx, scope.Occurrence.ID, d.RoomPeriod)
	if err != nil {
		return nil, err
	}
	room := d.NewRoom(roomID, int64(scope.Actor.PlayerID))
	if _, err := room.AddMember(int64(scope.Actor.PlayerID)); err != nil {
		return nil, ruleError(err)
	}
	if err := c.insertRoom(ctx, scope, room); err != nil {
		return nil, err
	}
	return c.roomReply(ctx, scope.Tx, room)
}

// JoinRoom serves MID 2952.
func (c *Child) JoinRoom(ctx context.Context, actor identity.ActorContext, request RoomRequest, op operation.Context) (map[string]any, error) {
	if !c.ready() || !actor.PlayerID.Valid() || !actor.LogicalServerID.Valid() {
		return nil, appevents.ErrUnavailable
	}
	if request.RoomID <= 0 {
		return nil, appevents.ErrClaimMalformed
	}
	return c.run(ctx, actor, op, joinRoomAction, joinRoomSchema, request,
		func(ctx context.Context, scope appevents.MutationScope) (json.RawMessage, error) {
			return c.joinRoomBody(ctx, scope, request.RoomID)
		})
}

// QuickJoinRoom serves MID 2941.
func (c *Child) QuickJoinRoom(ctx context.Context, actor identity.ActorContext, op operation.Context) (map[string]any, error) {
	if !c.ready() || !actor.PlayerID.Valid() || !actor.LogicalServerID.Valid() {
		return nil, appevents.ErrUnavailable
	}
	return c.run(ctx, actor, op, quickJoinAction, quickJoinSchema, map[string]any{},
		func(ctx context.Context, scope appevents.MutationScope) (json.RawMessage, error) {
			return c.quickJoinBody(ctx, scope)
		})
}

func (c *Child) joinRoomBody(ctx context.Context, scope appevents.MutationScope, roomID int64) (json.RawMessage, error) {
	if err := requireRunning(scope); err != nil {
		return nil, err
	}
	if existing, _, err := c.findPlayerRoom(ctx, scope.Tx, scope.Occurrence.ID, scope.Actor.PlayerID); err != nil {
		return nil, err
	} else if existing != nil {
		if existing.RoomID == roomID {
			return c.roomReply(ctx, scope.Tx, *existing)
		}
		return nil, refused("the player is already in a room")
	}
	room, record, err := c.loadRoom(ctx, scope.Tx, scope.Occurrence.ID, roomID)
	if err != nil {
		return nil, err
	}
	if room == nil || record == nil || room.Finished {
		return nil, refused("the room does not exist")
	}
	joined, err := room.AddMember(int64(scope.Actor.PlayerID))
	if err != nil {
		return nil, ruleError(err)
	}
	if err := c.saveRoom(ctx, scope, record, joined); err != nil {
		return nil, err
	}
	return c.roomReply(ctx, scope.Tx, joined)
}

func (c *Child) quickJoinBody(ctx context.Context, scope appevents.MutationScope) (json.RawMessage, error) {
	if err := requireRunning(scope); err != nil {
		return nil, err
	}
	if existing, _, err := c.findPlayerRoom(ctx, scope.Tx, scope.Occurrence.ID, scope.Actor.PlayerID); err != nil {
		return nil, err
	} else if existing != nil {
		return c.roomReply(ctx, scope.Tx, *existing)
	}
	records, err := c.Board.WaveE14CRoomsTx(ctx, scope.Tx, scope.Occurrence.ID, d.RoomPeriod, d.RoomScanLimit)
	if err != nil {
		return nil, err
	}
	for _, record := range records {
		var room d.Room
		if err := json.Unmarshal(record.Body, &room); err != nil {
			continue
		}
		room = room.Normalize()
		if room.RoomID <= 0 || room.Finished || !room.IsPublic || room.Full() || room.HasMember(int64(scope.Actor.PlayerID)) {
			continue
		}
		joined, err := room.AddMember(int64(scope.Actor.PlayerID))
		if err != nil {
			return nil, ruleError(err)
		}
		if err := c.saveRoom(ctx, scope, &record, joined); err != nil {
			return nil, err
		}
		return c.roomReply(ctx, scope.Tx, joined)
	}
	return c.createRoomBody(ctx, scope)
}

// ExitRoom serves MID 2953.
func (c *Child) ExitRoom(ctx context.Context, actor identity.ActorContext, op operation.Context) (map[string]any, error) {
	if !c.ready() || !actor.PlayerID.Valid() || !actor.LogicalServerID.Valid() {
		return nil, appevents.ErrUnavailable
	}
	return c.run(ctx, actor, op, exitRoomAction, exitRoomSchema, map[string]any{},
		func(ctx context.Context, scope appevents.MutationScope) (json.RawMessage, error) {
			if err := requireRunning(scope); err != nil {
				return nil, err
			}
			room, record, err := c.findPlayerRoom(ctx, scope.Tx, scope.Occurrence.ID, scope.Actor.PlayerID)
			if err != nil {
				return nil, err
			}
			if room != nil && record != nil {
				updated := room.RemoveMember(int64(scope.Actor.PlayerID))
				if err := c.saveRoom(ctx, scope, record, updated); err != nil {
					return nil, err
				}
			}
			return json.RawMessage(`{}`), nil
		})
}

// KickMember serves MID 2954.
func (c *Child) KickMember(ctx context.Context, actor identity.ActorContext, request FriendRequest, op operation.Context) (map[string]any, error) {
	if !c.ready() || !actor.PlayerID.Valid() || !actor.LogicalServerID.Valid() {
		return nil, appevents.ErrUnavailable
	}
	if request.PlayerID <= 0 {
		return nil, appevents.ErrClaimMalformed
	}
	return c.run(ctx, actor, op, kickMemberAction, kickMemberSchema, request,
		func(ctx context.Context, scope appevents.MutationScope) (json.RawMessage, error) {
			if err := requireRunning(scope); err != nil {
				return nil, err
			}
			room, record, err := c.findPlayerRoom(ctx, scope.Tx, scope.Occurrence.ID, scope.Actor.PlayerID)
			if err != nil {
				return nil, err
			}
			if room == nil || record == nil {
				return nil, refused("the player is not in a room")
			}
			if room.Owner != int64(scope.Actor.PlayerID) {
				return nil, refused("only the owner kicks members")
			}
			if !room.HasMember(request.PlayerID) {
				return nil, refused("the target is not a member")
			}
			updated := room.RemoveMember(request.PlayerID)
			if err := c.saveRoom(ctx, scope, record, updated); err != nil {
				return nil, err
			}
			return json.RawMessage(`{}`), nil
		})
}

// InviteFriend serves MID 2955. The invite notice push has no owner in this
// wave; the room membership itself is unchanged.
func (c *Child) InviteFriend(ctx context.Context, actor identity.ActorContext, request FriendRequest, op operation.Context) (map[string]any, error) {
	if !c.ready() || !actor.PlayerID.Valid() || !actor.LogicalServerID.Valid() {
		return nil, appevents.ErrUnavailable
	}
	if request.PlayerID <= 0 {
		return nil, appevents.ErrClaimMalformed
	}
	return c.run(ctx, actor, op, inviteFriendAction, inviteFriendSchema, request,
		func(ctx context.Context, scope appevents.MutationScope) (json.RawMessage, error) {
			if err := requireRunning(scope); err != nil {
				return nil, err
			}
			room, _, err := c.findPlayerRoom(ctx, scope.Tx, scope.Occurrence.ID, scope.Actor.PlayerID)
			if err != nil {
				return nil, err
			}
			if room == nil {
				return nil, refused("the player is not in a room")
			}
			return json.RawMessage(`{}`), nil
		})
}

// EnterSingleFight serves MID 2947.
func (c *Child) EnterSingleFight(ctx context.Context, actor identity.ActorContext, op operation.Context) (map[string]any, error) {
	if !c.ready() || !actor.PlayerID.Valid() || !actor.LogicalServerID.Valid() {
		return nil, appevents.ErrUnavailable
	}
	return c.run(ctx, actor, op, enterSingleAction, enterSingleSchema, map[string]any{},
		func(ctx context.Context, scope appevents.MutationScope) (json.RawMessage, error) {
			return c.enterSingleBody(ctx, scope)
		})
}

func (c *Child) enterSingleBody(ctx context.Context, scope appevents.MutationScope) (json.RawMessage, error) {
	if err := requireRunning(scope); err != nil {
		return nil, err
	}
	state, stored, err := c.loadState(ctx, scope.Tx, scope.Actor.PlayerID, scope.Occurrence.ID)
	if err != nil {
		return nil, err
	}
	now := scope.TimedOperation.DecisionAt().Unix()
	expired := state.Single.Started && now-state.Single.StartTime >= d.BossTimeLimit
	if !state.Single.Started || expired || state.Single.Finished {
		if err := c.debitItem(ctx, scope, d.BossTicketItemID, 1); err != nil {
			return nil, err
		}
		state.Single = d.SingleState{Started: true, StartTime: now}
		state.Single.MonsterDamage = make([]int64, d.SingleMonsterCount)
		state.Single.MonsterDead = make([]bool, d.SingleMonsterCount)
		if err := c.saveState(ctx, scope, state, stored); err != nil {
			return nil, err
		}
	}
	return json.Marshal(map[string]any{
		"single_start_time": state.Single.StartTime,
		"moster_status":     singleMonsters(state.Single),
		"hero_status":       deadHeroes(state.Single),
	})
}

// StartSingleFight serves MID 2948.
func (c *Child) StartSingleFight(ctx context.Context, actor identity.ActorContext, request PosRequest, op operation.Context) (map[string]any, error) {
	if !c.ready() || !actor.PlayerID.Valid() || !actor.LogicalServerID.Valid() {
		return nil, appevents.ErrUnavailable
	}
	if err := d.ValidateFormation(request.Formation); err != nil {
		return nil, ruleError(err)
	}
	if request.Position < 1 || request.Position > d.SingleMonsterCount {
		return nil, appevents.ErrClaimMalformed
	}
	return c.run(ctx, actor, op, startSingleAction, startSingleSchema, request,
		func(ctx context.Context, scope appevents.MutationScope) (json.RawMessage, error) {
			if err := requireRunning(scope); err != nil {
				return nil, err
			}
			state, stored, err := c.loadState(ctx, scope.Tx, scope.Actor.PlayerID, scope.Occurrence.ID)
			if err != nil {
				return nil, err
			}
			if !state.Single.Started || state.Single.Finished {
				return nil, refused("the encounter is not open")
			}
			if state.Single.MonsterDead[request.Position-1] {
				return nil, refused("the monster is already defeated")
			}
			state.Single.Position = request.Position
			state.Single.ActivePosition = request.Position
			state.Single.Heroes = append([]int64(nil), request.Formation...)
			if err := c.saveState(ctx, scope, state, stored); err != nil {
				return nil, err
			}
			return json.RawMessage(`{}`), nil
		})
}

// SingleFightResult serves MID 2949.
func (c *Child) SingleFightResult(ctx context.Context, actor identity.ActorContext, request PosRequest, op operation.Context) (map[string]any, error) {
	if !c.ready() || !actor.PlayerID.Valid() || !actor.LogicalServerID.Valid() {
		return nil, appevents.ErrUnavailable
	}
	if request.Damage < 0 {
		return nil, appevents.ErrClaimMalformed
	}
	if request.Position < 1 || request.Position > d.SingleMonsterCount {
		return nil, appevents.ErrClaimMalformed
	}
	if len(request.Formation) > 0 {
		if err := d.ValidateFormation(request.Formation); err != nil {
			return nil, ruleError(err)
		}
	}
	return c.run(ctx, actor, op, singleResultAction, singleResultSchema, request,
		func(ctx context.Context, scope appevents.MutationScope) (json.RawMessage, error) {
			return c.singleResultBody(ctx, scope, request)
		})
}

func (c *Child) singleResultBody(ctx context.Context, scope appevents.MutationScope, request PosRequest) (json.RawMessage, error) {
	if err := requireRunning(scope); err != nil {
		return nil, err
	}
	state, stored, err := c.loadState(ctx, scope.Tx, scope.Actor.PlayerID, scope.Occurrence.ID)
	if err != nil {
		return nil, err
	}
	if !state.Single.Started || state.Single.Finished {
		return singleExistReply(state.Single)
	}
	if state.Single.ActivePosition != request.Position {
		return nil, refused("start the battle before reporting its result")
	}
	position := int(request.Position - 1)
	if state.Single.MonsterDead[position] {
		return singleExistReply(state.Single)
	}
	capped := request.Damage
	if remaining := d.BossKillDamage - state.Single.MonsterDamage[position]; capped > remaining {
		capped = remaining
	}
	if capped < 0 {
		capped = 0
	}
	state.Single.MonsterDamage[position] += capped
	state.Single.Damage += capped
	state.Single.ActivePosition = 0
	if state.Single.MonsterDamage[position] >= d.BossKillDamage {
		state.Single.MonsterDead[position] = true
	}
	state.Single.Position = request.Position
	if len(request.Formation) > 0 {
		state.Single.Heroes = append([]int64(nil), request.Formation...)
	}
	state.Single.DeadHeroes = deadHeroIDs(request.Formation, request.HeroStatus)
	elapsed := scope.TimedOperation.DecisionAt().Unix() - state.Single.StartTime
	passed := allDead(state.Single.MonsterDead)
	finished := passed || elapsed >= d.BossTimeLimit
	state.Single.Passed = state.Single.Passed || passed
	state.Single.Finished = finished
	damageScore, timeScore, aliveScore, totalScore, carryScore := settlementScores(state.Single.Damage, elapsed, int64(len(state.Single.DeadHeroes)))
	awards := []map[string]any{}
	if passed && !state.Single.Awarded {
		giftID, found := d.BossAwardGift(totalScore)
		if found {
			granted, err := c.grantGift(ctx, scope, giftID,
				fmt.Sprintf("events:e14c:%d:%d:single:%d", scope.Occurrence.ID, int64(scope.Actor.PlayerID), state.Single.StartTime))
			if err != nil {
				return nil, err
			}
			awards = granted
		}
		state.Single.Awarded = true
		if err := c.saveBoardFor(ctx, scope, scope.Actor.PlayerID, d.ScorePeriod, totalScore); err != nil {
			return nil, err
		}
	}
	if err := c.saveState(ctx, scope, state, stored); err != nil {
		return nil, err
	}
	reply := map[string]any{
		"error_code":     int64(0),
		"monster_status": singleMonsters(state.Single),
		"hero_status":    deadHeroes(state.Single),
		"is_finish":      flag(finished),
		"is_pass":        flag(state.Single.Passed),
	}
	if state.Single.Passed {
		reply["damage_score"] = damageScore
		reply["time_score"] = timeScore
		reply["alive_score"] = aliveScore
		reply["total_score"] = totalScore
		reply["carry_score"] = carryScore
		reply["awards"] = awards
	}
	return json.Marshal(reply)
}

// EndSingleFight serves MID 2950, the stock 420-second timer.
func (c *Child) EndSingleFight(ctx context.Context, actor identity.ActorContext, op operation.Context) (map[string]any, error) {
	if !c.ready() || !actor.PlayerID.Valid() || !actor.LogicalServerID.Valid() {
		return nil, appevents.ErrUnavailable
	}
	return c.run(ctx, actor, op, endSingleAction, endSingleSchema, map[string]any{},
		func(ctx context.Context, scope appevents.MutationScope) (json.RawMessage, error) {
			if err := requireRunning(scope); err != nil {
				return nil, err
			}
			state, stored, err := c.loadState(ctx, scope.Tx, scope.Actor.PlayerID, scope.Occurrence.ID)
			if err != nil {
				return nil, err
			}
			if state.Single.Started {
				state.Single.Finished = true
				elapsed := scope.TimedOperation.DecisionAt().Unix() - state.Single.StartTime
				_, _, _, totalScore, _ := settlementScores(state.Single.Damage, elapsed, int64(len(state.Single.DeadHeroes)))
				if state.Single.Passed && !state.Single.Awarded {
					giftID, found := d.BossAwardGift(totalScore)
					if found {
						if _, err := c.grantGift(ctx, scope, giftID,
							fmt.Sprintf("events:e14c:%d:%d:single-end:%d", scope.Occurrence.ID, int64(scope.Actor.PlayerID), state.Single.StartTime)); err != nil {
							return nil, err
						}
					}
					state.Single.Awarded = true
				}
				if state.Single.Passed {
					if err := c.saveBoardFor(ctx, scope, scope.Actor.PlayerID, d.ScorePeriod, totalScore); err != nil {
						return nil, err
					}
				}
				if err := c.saveState(ctx, scope, state, stored); err != nil {
					return nil, err
				}
			}
			return json.Marshal(map[string]any{"is_finish": int64(1), "is_pass": flag(state.Single.Passed)})
		})
}

func singleExistReply(state d.SingleState) (json.RawMessage, error) {
	return json.Marshal(map[string]any{
		"error_code":     errorFightExist,
		"monster_status": singleMonsters(state),
		"hero_status":    deadHeroes(state),
		"is_finish":      flag(state.Finished),
		"is_pass":        flag(state.Passed),
	})
}

// EnterTeamFight serves MID 2956: the owner starts the fight of a full room.
func (c *Child) EnterTeamFight(ctx context.Context, actor identity.ActorContext, op operation.Context) (map[string]any, error) {
	if !c.ready() || !actor.PlayerID.Valid() || !actor.LogicalServerID.Valid() {
		return nil, appevents.ErrUnavailable
	}
	return c.run(ctx, actor, op, enterTeamAction, enterTeamSchema, map[string]any{},
		func(ctx context.Context, scope appevents.MutationScope) (json.RawMessage, error) {
			if err := requireRunning(scope); err != nil {
				return nil, err
			}
			room, record, err := c.findPlayerRoom(ctx, scope.Tx, scope.Occurrence.ID, scope.Actor.PlayerID)
			if err != nil {
				return nil, err
			}
			if room == nil || record == nil {
				return nil, refused("the player is not in a room")
			}
			if room.Owner != int64(scope.Actor.PlayerID) {
				return nil, refused("only the owner starts the team fight")
			}
			if !room.Full() {
				return nil, refused("the room is not full")
			}
			if room.Started {
				return json.RawMessage(`{}`), nil
			}
			if err := c.debitItem(ctx, scope, d.BossTicketItemID, 1); err != nil {
				return nil, err
			}
			room.Started = true
			room.StartTime = scope.TimedOperation.DecisionAt().Unix()
			room.Positions = append([]int64(nil), room.Members...)
			room.Formations = map[string]string{}
			room.Damage = make([]int64, d.TeamMonsterCount)
			room.Finished = false
			if err := c.saveRoom(ctx, scope, record, room.Normalize()); err != nil {
				return nil, err
			}
			if c.RoomNotices != nil {
				c.RoomNotices.EmitRoomNotice(ctx, scope.Occurrence.ID, room.RoomID, FunctionEnterTeamFight)
			}
			return json.RawMessage(`{}`), nil
		})
}

// StartTeamFight serves MID 2957.
func (c *Child) StartTeamFight(ctx context.Context, actor identity.ActorContext, request PosRequest, op operation.Context) (map[string]any, error) {
	if !c.ready() || !actor.PlayerID.Valid() || !actor.LogicalServerID.Valid() {
		return nil, appevents.ErrUnavailable
	}
	if err := d.ValidateFormation(request.Formation); err != nil {
		return nil, ruleError(err)
	}
	if request.Position < 1 || request.Position > d.TeamMonsterCount {
		return nil, appevents.ErrClaimMalformed
	}
	return c.run(ctx, actor, op, startTeamAction, startTeamSchema, request,
		func(ctx context.Context, scope appevents.MutationScope) (json.RawMessage, error) {
			if err := requireRunning(scope); err != nil {
				return nil, err
			}
			room, record, err := c.findPlayerRoom(ctx, scope.Tx, scope.Occurrence.ID, scope.Actor.PlayerID)
			if err != nil {
				return nil, err
			}
			if room == nil || record == nil || !room.Started {
				return nil, refused("the team fight is not open")
			}
			slot, found := room.MemberSlot(int64(scope.Actor.PlayerID))
			if !found {
				return nil, refused("the player is not a member")
			}
			room.Formations[strconv.FormatInt(slot, 10)] = formationString(request.Formation)
			if len(room.Damage) < d.TeamMonsterCount {
				room.Damage = make([]int64, d.TeamMonsterCount)
			}
			if err := c.saveRoom(ctx, scope, record, room.Normalize()); err != nil {
				return nil, err
			}
			if c.RoomNotices != nil {
				c.RoomNotices.EmitRoomNotice(ctx, scope.Occurrence.ID, room.RoomID, FunctionEnterTeamFight)
			}
			return json.RawMessage(`{}`), nil
		})
}

// TeamFightResult serves MID 2958.
func (c *Child) TeamFightResult(ctx context.Context, actor identity.ActorContext, request PosRequest, op operation.Context) (map[string]any, error) {
	if !c.ready() || !actor.PlayerID.Valid() || !actor.LogicalServerID.Valid() {
		return nil, appevents.ErrUnavailable
	}
	if request.Damage < 0 {
		return nil, appevents.ErrClaimMalformed
	}
	if len(request.Formation) > 0 {
		if err := d.ValidateFormation(request.Formation); err != nil {
			return nil, ruleError(err)
		}
	}
	return c.run(ctx, actor, op, teamResultAction, teamResultSchema, request,
		func(ctx context.Context, scope appevents.MutationScope) (json.RawMessage, error) {
			if err := requireRunning(scope); err != nil {
				return nil, err
			}
			room, record, err := c.findPlayerRoom(ctx, scope.Tx, scope.Occurrence.ID, scope.Actor.PlayerID)
			if err != nil {
				return nil, err
			}
			if room == nil || record == nil || !room.Started || room.Finished {
				return json.Marshal(map[string]any{"error_code": errorFightExist})
			}
			slot, found := room.MemberSlot(int64(scope.Actor.PlayerID))
			if !found {
				return nil, refused("the player is not a member")
			}
			room.Damage[slot-1] += request.Damage
			if err := c.saveRoom(ctx, scope, record, room.Normalize()); err != nil {
				return nil, err
			}
			if c.RoomNotices != nil {
				c.RoomNotices.EmitRoomNotice(ctx, scope.Occurrence.ID, room.RoomID, FunctionTeamFightResult)
			}
			return json.Marshal(map[string]any{"error_code": int64(0)})
		})
}

// FinishTeamFight serves MID 2959: it settles every member once.
func (c *Child) FinishTeamFight(ctx context.Context, actor identity.ActorContext, op operation.Context) (map[string]any, error) {
	if !c.ready() || !actor.PlayerID.Valid() || !actor.LogicalServerID.Valid() {
		return nil, appevents.ErrUnavailable
	}
	return c.run(ctx, actor, op, finishTeamAction, finishTeamSchema, map[string]any{},
		func(ctx context.Context, scope appevents.MutationScope) (json.RawMessage, error) {
			return c.finishTeamBody(ctx, scope)
		})
}

func (c *Child) finishTeamBody(ctx context.Context, scope appevents.MutationScope) (json.RawMessage, error) {
	if err := requireRunning(scope); err != nil {
		return nil, err
	}
	room, record, err := c.findPlayerRoom(ctx, scope.Tx, scope.Occurrence.ID, scope.Actor.PlayerID)
	if err != nil {
		return nil, err
	}
	if room == nil || record == nil {
		return nil, refused("the player is not in a room")
	}
	if room.Owner != int64(scope.Actor.PlayerID) {
		return nil, refused("only the owner finishes the team fight")
	}
	if !room.Started {
		return nil, refused("the team fight is not open")
	}
	if room.Finished {
		return json.RawMessage(`{}`), nil
	}
	elapsed := scope.TimedOperation.DecisionAt().Unix() - room.StartTime
	allDefeated := len(room.Damage) >= d.TeamMonsterCount
	for i := 0; i < d.TeamMonsterCount && allDefeated; i++ {
		if room.Damage[i] < d.BossKillDamage {
			allDefeated = false
		}
	}
	if !allDefeated && elapsed < d.BossTimeLimit {
		return nil, refused("the team fight has not reached the time limit or defeated all bosses")
	}
	if allDefeated {
		for index, member := range room.Members {
			damage := int64(0)
			if index < len(room.Damage) {
				damage = room.Damage[index]
			}
			if damage <= 0 {
				continue
			}
			_, _, _, totalScore, _ := settlementScores(damage, elapsed, 0)
			giftID, found := d.BossAwardGift(totalScore)
			if !found {
				continue
			}
			memberActor := identity.ActorContext{LogicalServerID: scope.Actor.LogicalServerID, PlayerID: identity.PlayerID(member)}
			gift, _ := d.GiftFor(giftID)
			if _, err := c.Entitlements.Grant.GrantLines(ctx, scope.Tx, memberActor, scope.GrantOperation, &scope.Occurrence,
				grantLines(gift), scope.ContentRevision,
				fmt.Sprintf("events:e14c:%d:%d:team:%d", scope.Occurrence.ID, member, room.StartTime)); err != nil {
				return nil, err
			}
			if err := c.saveBoardFor(ctx, scope, identity.PlayerID(member), d.CarryPeriod, totalScore); err != nil {
				return nil, err
			}
		}
	}
	room.Finished = true
	if err := c.saveRoom(ctx, scope, record, room.Normalize()); err != nil {
		return nil, err
	}
	if c.RoomNotices != nil {
		c.RoomNotices.EmitRoomNotice(ctx, scope.Occurrence.ID, room.RoomID, FunctionFinishTeamFight)
	}
	return json.RawMessage(`{}`), nil
}

func (c *Child) loadRoom(ctx context.Context, q tx.Queryer, occurrenceID, roomID int64) (*d.Room, *RoomRecord, error) {
	record, err := c.Board.WaveE14CRoomTx(ctx, q, occurrenceID, d.RoomPeriod, roomID)
	if err != nil {
		return nil, nil, err
	}
	if record == nil {
		return nil, nil, nil
	}
	var room d.Room
	if err := json.Unmarshal(record.Body, &room); err != nil {
		return nil, nil, err
	}
	room = room.Normalize()
	if room.RoomID <= 0 {
		return nil, nil, nil
	}
	return &room, record, nil
}

func (c *Child) findPlayerRoom(ctx context.Context, q tx.Queryer, occurrenceID int64, playerID identity.PlayerID) (*d.Room, *RoomRecord, error) {
	record, err := c.Board.WaveE14CPlayerRoomTx(ctx, q, occurrenceID, d.RoomPeriod, int64(playerID))
	if err != nil {
		return nil, nil, err
	}
	if record == nil {
		return nil, nil, nil
	}
	var room d.Room
	if err := json.Unmarshal(record.Body, &room); err != nil {
		return nil, nil, err
	}
	room = room.Normalize()
	if room.RoomID <= 0 || room.Finished {
		return nil, nil, nil
	}
	return &room, record, nil
}

func (c *Child) insertRoom(ctx context.Context, scope appevents.MutationScope, room d.Room) error {
	body, err := json.Marshal(room.Normalize())
	if err != nil {
		return err
	}
	_, _, err = c.Claims.InsertClaimTx(ctx, scope.Tx, appevents.Claim{
		PlayerID: room.Owner, OccurrenceID: scope.Occurrence.ID, Tier: room.RoomID,
		Period: d.RoomPeriod, Choice: 1, ClaimedAt: scope.TimedOperation.DecisionAt().UTC(),
		GrantReceipt: fmt.Sprintf("events:e14c:%d:room:%d", scope.Occurrence.ID, room.RoomID),
		AwardBody:    body, PayloadVersion: 1,
	})
	return err
}

func (c *Child) saveRoom(ctx context.Context, scope appevents.MutationScope, record *RoomRecord, room d.Room) error {
	if record == nil {
		return c.insertRoom(ctx, scope, room)
	}
	body, err := json.Marshal(room.Normalize())
	if err != nil {
		return err
	}
	return c.Claims.UpdateClaimReplyTx(ctx, scope.Tx, appevents.Claim{
		PlayerID: record.OwnerID, OccurrenceID: scope.Occurrence.ID, Tier: record.RoomID,
		Period: d.RoomPeriod, Choice: 1, ClaimedAt: scope.TimedOperation.DecisionAt().UTC(),
		GrantReceipt: fmt.Sprintf("events:e14c:%d:room:%d", scope.Occurrence.ID, record.RoomID),
		AwardBody:    body, PayloadVersion: 1,
	}, body)
}

func (c *Child) roomReply(ctx context.Context, q tx.Queryer, room d.Room) (json.RawMessage, error) {
	profiles := map[identity.PlayerID]playerdirectory.Profile{}
	if len(room.Members) > 0 {
		players := make([]identity.PlayerID, 0, len(room.Members))
		for _, member := range room.Members {
			players = append(players, identity.PlayerID(member))
		}
		loaded, err := c.Profiles.ProfilesTx(ctx, q, players)
		if err != nil {
			return nil, err
		}
		profiles = loaded
	}
	return json.Marshal(map[string]any{"room_info": roomBody(room, profiles)})
}

func (c *Child) saveBoardFor(ctx context.Context, scope appevents.MutationScope, playerID identity.PlayerID, period string, score int64) error {
	if score <= 0 || !playerID.Valid() {
		return nil
	}
	_, _, err := c.Claims.InsertClaimTx(ctx, scope.Tx, appevents.Claim{
		PlayerID: int64(playerID), OccurrenceID: scope.Occurrence.ID, Tier: score,
		Period: period, Choice: 1, ClaimedAt: scope.TimedOperation.DecisionAt().UTC(),
		GrantReceipt: fmt.Sprintf("events:e14c:%d:%d:%s:%d", scope.Occurrence.ID, int64(playerID), period, score),
		AwardBody:    json.RawMessage(`{}`), PayloadVersion: 1,
	})
	return err
}

func singleMonsters(state d.SingleState) []any {
	rows := make([]any, d.SingleMonsterCount)
	for index := range rows {
		dead := false
		if index < len(state.MonsterDead) {
			dead = state.MonsterDead[index]
		}
		damage := int64(0)
		if index < len(state.MonsterDamage) {
			damage = state.MonsterDamage[index]
		}
		rows[index] = map[string]any{
			"monster_id": d.SingleMonsterIDs[index],
			"damage":     damage,
			"is_dead":    flag(dead),
		}
	}
	return rows
}

func deadHeroes(state d.SingleState) map[string]any {
	out := make(map[string]any, len(state.DeadHeroes))
	for _, heroID := range state.DeadHeroes {
		out[strconv.FormatInt(heroID, 10)] = int64(1)
	}
	return out
}

func deadHeroIDs(formation []int64, heroStatus string) []int64 {
	flags := strings.Split(heroStatus, "|")
	dead := make([]int64, 0, len(flags))
	for index, flagText := range flags {
		if strings.TrimSpace(flagText) != "1" || index >= len(formation) {
			continue
		}
		dead = append(dead, formation[index])
	}
	return dead
}

func allDead(dead []bool) bool {
	if len(dead) < d.SingleMonsterCount {
		return false
	}
	for index := 0; index < d.SingleMonsterCount; index++ {
		if !dead[index] {
			return false
		}
	}
	return true
}

func formationString(formation []int64) string {
	parts := make([]string, 0, len(formation))
	for _, id := range formation {
		parts = append(parts, strconv.FormatInt(id, 10))
	}
	return strings.Join(parts, "|")
}

// settlementScores applies the misc coefficients: damage x0.01, remaining time
// x300, each dead hero -2000 and carry x0.3 (misc.lua 8746-8775). The exact
// combination is not in the client; this is the documented reconstruction.
func settlementScores(damage, elapsed, dead int64) (damageScore, timeScore, aliveScore, totalScore, carryScore int64) {
	if damage < 0 {
		damage = 0
	}
	damageScore = damage / 100
	remaining := d.BossTimeLimit - elapsed
	if remaining < 0 {
		remaining = 0
	}
	timeScore = remaining * 300
	aliveScore = -2000 * dead
	totalScore = damageScore + timeScore + aliveScore
	if totalScore < 0 {
		totalScore = 0
	}
	carryScore = totalScore * 3 / 10
	return
}
