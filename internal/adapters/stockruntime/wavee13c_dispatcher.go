package stockruntime

import (
	"context"

	appevents "gxb.local/backend/v2/internal/application/events"
	rt "gxb.local/backend/v2/internal/application/realtimeauth"
	"gxb.local/backend/v2/internal/domain/economy"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/protocol/httpedge"
)

const (
	// LotterySelectNumMID is MID 2208 LOTTERY_SELECT_NUM (LotteryNumberWindow.lua:199).
	LotterySelectNumMID uint16 = 2208
	// LotteryAutoSelectNumsMID is MID 2209 LOTTERY_AUTO_SELECT_NUMS (Activity1116.lua:177).
	LotteryAutoSelectNumsMID uint16 = 2209
	// LotteryGetAwardInfosMID is MID 2210 LOTTERY_GET_AWARD_INFOS (Activity1116.lua:289).
	LotteryGetAwardInfosMID uint16 = 2210
	// LotteryGetPlayerInfoByNumMID is MID 2211 LOTTERY_GET_PLAYER_INFO_BY_NUM (LotteryNumberWindow.lua:175).
	LotteryGetPlayerInfoByNumMID uint16 = 2211
	// LotteryConsumeSelectNumMID is MID 2224 LOTTERY_CONSUME_SELECT_NUM (LotteryNumberConsumeWindow.lua:199).
	LotteryConsumeSelectNumMID uint16 = 2224
	// LotteryConsumeAutoSelectNumsMID is MID 2225 LOTTERY_CONSUME_AUTO_SELECT_NUMS (Activity1148.lua:202).
	LotteryConsumeAutoSelectNumsMID uint16 = 2225
	// LotteryConsumeGetAwardInfosMID is MID 2226 LOTTERY_CONSUME_GET_AWARD_INFOS (Activity1148.lua).
	LotteryConsumeGetAwardInfosMID uint16 = 2226
	// LotteryConsumeGetPlayerInfoByNumMID is MID 2227 LOTTERY_CONSUME_GET_PLAYER_INFO_BY_NUM (LotteryNumberConsumeWindow.lua:175).
	LotteryConsumeGetPlayerInfoByNumMID uint16 = 2227
	// LotteryConsumeBuyItemMID is MID 2228 LOTTERY_CONSUME_BUY_ITEM (LotteryBuyConsumeWindow.lua:68).
	LotteryConsumeBuyItemMID uint16 = 2228
)

// WaveE13CWriteMIDs is the write surface of the two lotteries.
var WaveE13CWriteMIDs = []uint16{
	LotterySelectNumMID, LotteryAutoSelectNumsMID, LotteryConsumeSelectNumMID,
	LotteryConsumeAutoSelectNumsMID, LotteryConsumeBuyItemMID,
}

// WaveE13CReadMIDs is the read-only surface, kept on its own dispatcher so the
// system map traces a read-only-only route for it.
var WaveE13CReadMIDs = []uint16{
	LotteryGetAwardInfosMID, LotteryGetPlayerInfoByNumMID,
	LotteryConsumeGetAwardInfosMID, LotteryConsumeGetPlayerInfoByNumMID,
}

// WaveE13CPort is one lottery activity's application surface.
type WaveE13CPort interface {
	SelectNumber(context.Context, identity.ActorContext, int64, operation.Context) (map[string]any, error)
	AutoSelect(context.Context, identity.ActorContext, int64, operation.Context) (map[string]any, error)
	AwardInfos(context.Context, identity.ActorContext, operation.Context) (any, error)
	PlayerInfoByNum(context.Context, identity.ActorContext, int64, operation.Context) (map[string]any, error)
}

// WaveE13CBuyPort is the consume lottery's ticket purchase.
type WaveE13CBuyPort interface {
	BuyItem(context.Context, identity.ActorContext, int64, operation.Context) (map[string]any, error)
}

// WaveE13CWriteDispatcher serves the five write MIDs.
type WaveE13CWriteDispatcher struct {
	Authority rt.GameplayAuthorityPort
	Happy     WaveE13CPort
	Consume   WaveE13CPort
	Buy       WaveE13CBuyPort
}

// WaveE13CReadDispatcher serves the four read-only MIDs.
type WaveE13CReadDispatcher struct {
	Authority rt.GameplayAuthorityPort
	Happy     WaveE13CPort
	Consume   WaveE13CPort
}

func (d WaveE13CWriteDispatcher) Dispatch(c context.Context, req httpedge.DispatchRequest) httpedge.Response {
	actor, fail := (HeroDispatcher{Authority: d.Authority}).actor(c, req)
	if fail != nil {
		return *fail
	}
	body, err := d.dispatch(c, actor, req)
	if err != nil {
		return failureFromRows(waveE13CFailureRows, err)
	}
	if body == nil {
		body = map[string]any{}
	}
	return okI5(body)
}

func (d WaveE13CWriteDispatcher) dispatch(c context.Context, actor identity.ActorContext, req httpedge.DispatchRequest) (map[string]any, error) {
	params := req.Envelope.Params
	switch req.Envelope.MID {
	case LotterySelectNumMID:
		number, ok := lotteryNumber(params, d.Happy)
		if !ok {
			return nil, appevents.ErrClaimMalformed
		}
		return d.Happy.SelectNumber(c, actor, number, req.Envelope.Operation)
	case LotteryAutoSelectNumsMID:
		if d.Happy == nil || !onlyStockGameplayParams(params) {
			return nil, appevents.ErrClaimMalformed
		}
		return d.Happy.AutoSelect(c, actor, 0, req.Envelope.Operation)
	case LotteryConsumeSelectNumMID:
		number, ok := lotteryNumber(params, d.Consume)
		if !ok {
			return nil, appevents.ErrClaimMalformed
		}
		return d.Consume.SelectNumber(c, actor, number, req.Envelope.Operation)
	case LotteryConsumeAutoSelectNumsMID:
		count, ok := lotteryCount(params, d.Consume != nil)
		if !ok {
			return nil, appevents.ErrClaimMalformed
		}
		return d.Consume.AutoSelect(c, actor, count, req.Envelope.Operation)
	case LotteryConsumeBuyItemMID:
		count, ok := lotteryCount(params, d.Buy != nil)
		if !ok {
			return nil, appevents.ErrClaimMalformed
		}
		return d.Buy.BuyItem(c, actor, count, req.Envelope.Operation)
	default:
		return nil, appevents.ErrClaimMalformed
	}
}

func (d WaveE13CReadDispatcher) Dispatch(c context.Context, req httpedge.DispatchRequest) httpedge.Response {
	actor, fail := (HeroDispatcher{Authority: d.Authority}).actor(c, req)
	if fail != nil {
		return *fail
	}
	body, err := d.dispatch(c, actor, req)
	if err != nil {
		return failureFromRows(waveE13CFailureRows, err)
	}
	return httpedge.Response{HTTPStatus: 200, JSON: body}
}

func (d WaveE13CReadDispatcher) dispatch(c context.Context, actor identity.ActorContext, req httpedge.DispatchRequest) (any, error) {
	params := req.Envelope.Params
	switch req.Envelope.MID {
	case LotteryGetAwardInfosMID:
		if d.Happy == nil || !onlyStockGameplayParams(params) {
			return nil, appevents.ErrClaimMalformed
		}
		return d.Happy.AwardInfos(c, actor, req.Envelope.Operation)
	case LotteryGetPlayerInfoByNumMID:
		number, ok := lotteryNumber(params, d.Happy)
		if !ok {
			return nil, appevents.ErrClaimMalformed
		}
		return d.Happy.PlayerInfoByNum(c, actor, number, req.Envelope.Operation)
	case LotteryConsumeGetAwardInfosMID:
		if d.Consume == nil || !onlyStockGameplayParams(params) {
			return nil, appevents.ErrClaimMalformed
		}
		return d.Consume.AwardInfos(c, actor, req.Envelope.Operation)
	case LotteryConsumeGetPlayerInfoByNumMID:
		number, ok := lotteryNumber(params, d.Consume)
		if !ok {
			return nil, appevents.ErrClaimMalformed
		}
		return d.Consume.PlayerInfoByNum(c, actor, number, req.Envelope.Operation)
	default:
		return nil, appevents.ErrClaimMalformed
	}
}

func lotteryNumber(params map[string]any, port WaveE13CPort) (int64, bool) {
	number, ok := topFloorInteger(params, "num", true)
	if !ok || port == nil || number < 1 || !onlyStockGameplayParams(params, "num") {
		return 0, false
	}
	return number, true
}

func lotteryCount(params map[string]any, present bool) (int64, bool) {
	count, ok := topFloorInteger(params, "num", true)
	if !ok || !present || count < 1 || !onlyStockGameplayParams(params, "num") {
		return 0, false
	}
	return count, true
}

var waveE13CFailureRows = []failureRow{
	{match: appevents.ErrClaimMalformed, class: failureMalformed, detail: "wave_e13c_invalid_parameter"},
	{match: appevents.ErrClaimRejected, class: failureRefusal, code: unprovenRefusalCode},
	{match: economy.ErrInsufficientBalance, class: failureRefusal, balance: true},
	{match: appevents.ErrUnavailable, class: failureUnavailable},
}
