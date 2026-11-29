package stockruntime

import (
	"context"

	app "gxb.local/backend/v2/internal/application/events/lvbu"
	rt "gxb.local/backend/v2/internal/application/realtimeauth"
	"gxb.local/backend/v2/internal/domain/economy"
	d "gxb.local/backend/v2/internal/domain/events/lvbu"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/protocol/httpedge"
)

// LvbuMIDs are the event 1083 MIDs of I11A_EVENT_LVBU_V1 L1 and L2.
var LvbuMIDs = []uint16{1424, 1425, 1426, 1427, 1428, 1429, 1430, 1434, 1435, 1437, 1438, 1536, 3117}

type LvbuPort interface {
	RandomTeam(context.Context, identity.ActorContext, operation.Context) (map[string]any, error)
	SetTeam(context.Context, identity.ActorContext, []int64, operation.Context) (map[string]any, error)
	GoForward(context.Context, identity.ActorContext, app.GoForwardRequest, operation.Context) (map[string]any, error)
	BuyWalk(context.Context, identity.ActorContext, operation.Context) (map[string]any, error)
	Summon(context.Context, identity.ActorContext, app.SummonRequest, operation.Context) (map[string]any, error)
	Repair(context.Context, identity.ActorContext, operation.Context) (map[string]any, error)
	ShopBuy(context.Context, identity.ActorContext, app.ShopRequest, operation.Context) (map[string]any, error)
	ShopExchange(context.Context, identity.ActorContext, app.ExchangeRequest, operation.Context) (map[string]any, error)
	GetCard(context.Context, identity.ActorContext, operation.Context) (map[string]any, error)
	ExchangeLvbuSP(context.Context, identity.ActorContext, app.ShopRequest, operation.Context) (map[string]any, error)
	SetCurrentHero(context.Context, identity.ActorContext, []int64, operation.Context) (map[string]any, error)
	GiveUpTeam(context.Context, identity.ActorContext, operation.Context) (map[string]any, error)
	ShowRule(context.Context, identity.ActorContext, operation.Context) (map[string]any, error)
}

type LvbuDispatcher struct {
	Authority rt.GameplayAuthorityPort
	Service   LvbuPort
}

func (o LvbuDispatcher) Dispatch(ctx context.Context, req httpedge.DispatchRequest) httpedge.Response {
	a, fail := (HeroDispatcher{Authority: o.Authority}).actor(ctx, req)
	if fail != nil {
		return *fail
	}
	if o.Service == nil {
		return failureReply(defect(nil))
	}
	p, op := req.Envelope.Params, req.Envelope.Operation
	bad := failureReply(malformed("lvbu_invalid_parameter"))
	var body map[string]any
	var err error
	switch req.Envelope.MID {
	case 1424:
		if !onlyStockGameplayParams(p) {
			return bad
		}
		body, err = o.Service.RandomTeam(ctx, a, op)
	case 1425, 1434:
		raw, present := p["team_str"]
		if !present || !onlyStockGameplayParams(p, "team_str") {
			return bad
		}
		team, ok := topFloorFormation(raw)
		if !ok {
			return bad
		}
		if req.Envelope.MID == 1425 {
			body, err = o.Service.SetTeam(ctx, a, team, op)
		} else {
			body, err = o.Service.SetCurrentHero(ctx, a, team, op)
		}
	case 1426:
		campaign, campaignOK := topFloorInteger(p, "campaign_id", true)
		event, eventOK := topFloorInteger(p, "event_id", true)
		success, successOK := topFloorInteger(p, "is_succ", true)
		if !campaignOK || !eventOK || !successOK || !onlyStockGameplayParams(p, "campaign_id", "event_id", "is_succ") {
			return bad
		}
		body, err = o.Service.GoForward(ctx, a, app.GoForwardRequest{CampaignID: campaign, EventID: event, IsSucc: success}, op)
	case 1427:
		if !onlyStockGameplayParams(p) {
			return bad
		}
		body, err = o.Service.BuyWalk(ctx, a, op)
	case 1428:
		summonType, typeOK := topFloorInteger(p, "summon_type", true)
		summonIndex, indexOK := topFloorInteger(p, "summon_index", true)
		if !typeOK || !indexOK || !onlyStockGameplayParams(p, "summon_type", "summon_index") {
			return bad
		}
		body, err = o.Service.Summon(ctx, a, app.SummonRequest{SummonType: summonType, SummonIndex: summonIndex}, op)
	case 1429, 1438:
		// LvbuDoorWindow and LvbuEntryWindow send no read field.
		if !onlyStockGameplayParams(p) {
			return bad
		}
		if req.Envelope.MID == 1429 {
			body, err = o.Service.Repair(ctx, a, op)
		} else {
			body, err = o.Service.GetCard(ctx, a, op)
		}
	case 1430, 3117:
		id, idOK := topFloorInteger(p, "id", true)
		num, numOK := topFloorInteger(p, "num", true)
		if !idOK || !numOK || !onlyStockGameplayParams(p, "id", "num") {
			return bad
		}
		if req.Envelope.MID == 1430 {
			body, err = o.Service.ShopBuy(ctx, a, app.ShopRequest{ID: id, Num: num}, op)
		} else {
			body, err = o.Service.ExchangeLvbuSP(ctx, a, app.ShopRequest{ID: id, Num: num}, op)
		}
	case 1435:
		if !onlyStockGameplayParams(p) {
			return bad
		}
		body, err = o.Service.GiveUpTeam(ctx, a, op)
	case 1437:
		id, idOK := topFloorInteger(p, "id", true)
		if !idOK || !onlyStockGameplayParams(p, "id") {
			return bad
		}
		body, err = o.Service.ShopExchange(ctx, a, app.ExchangeRequest{ID: id}, op)
	case 1536:
		// LvbuDoorWindow passes its window params (story_id, is_assist, callback);
		// no field is read from the request or the reply.
		body, err = o.Service.ShowRule(ctx, a, op)
	default:
		return bad
	}
	if err != nil {
		return failLvbu(err)
	}
	if body == nil {
		body = map[string]any{}
	}
	return okI5(body)
}

var lvbuFailureRows = []failureRow{
	{match: economy.ErrInsufficientBalance, class: failureRefusal, balance: true},
	{match: d.ErrInvalid, class: failureMalformed, detail: "lvbu_invalid_parameter"},
	{match: d.ErrRefused, class: failureRefusal, code: unprovenRefusalCode},
}

func failLvbu(err error) httpedge.Response {
	return failureFromRows(lvbuFailureRows, err)
}
