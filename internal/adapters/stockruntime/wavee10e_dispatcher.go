package stockruntime

import (
	"context"

	appevents "gxb.local/backend/v2/internal/application/events"
	app "gxb.local/backend/v2/internal/application/events/wavee10e"
	rt "gxb.local/backend/v2/internal/application/realtimeauth"
	"gxb.local/backend/v2/internal/domain/economy"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/protocol/httpedge"
)

const (
	// LoveLetterRaffleMID is MID 2725 LOVE_LETTER_RAFFLE.
	LoveLetterRaffleMID uint16 = 2725
	// LoveLetterChangeMID is MID 2726 LOVE_LETTER_CHANGE.
	LoveLetterChangeMID uint16 = 2726
	// LoveLetterGuaranteeMID is MID 2727 LOVE_LETTER_GUARANTEE.
	LoveLetterGuaranteeMID uint16 = 2727
	// SakuraComposeItemMID is MID 2562 SAKURA2018_COMPOSE_ITEM.
	SakuraComposeItemMID uint16 = 2562
)

// WaveE10EMIDs are the dedicated wire surfaces of activities 1183 and 1144.
var WaveE10EMIDs = []uint16{LoveLetterRaffleMID, LoveLetterChangeMID, LoveLetterGuaranteeMID, SakuraComposeItemMID}

// WaveE10EPort is the application surface of the two activities.
type WaveE10EPort interface {
	Raffle(context.Context, identity.ActorContext, app.RaffleRequest, operation.Context) (map[string]any, error)
	Change(context.Context, identity.ActorContext, app.ChangeRequest, operation.Context) (map[string]any, error)
	Guarantee(context.Context, identity.ActorContext, operation.Context) (map[string]any, error)
	Compose(context.Context, identity.ActorContext, int64, operation.Context) (map[string]any, error)
}

// WaveE10EDispatcher serves MIDs 2725, 2726, 2727 and 2562.
type WaveE10EDispatcher struct {
	Authority rt.GameplayAuthorityPort
	Service   WaveE10EPort
}

func (d WaveE10EDispatcher) Dispatch(c context.Context, req httpedge.DispatchRequest) httpedge.Response {
	actor, fail := (HeroDispatcher{Authority: d.Authority}).actor(c, req)
	if fail != nil {
		return *fail
	}
	if d.Service == nil {
		return failureReply(defect(nil))
	}
	params := req.Envelope.Params
	bad := failureReply(malformed("wave_e10e_invalid_parameter"))
	var body map[string]any
	var err error
	switch req.Envelope.MID {
	case LoveLetterRaffleMID:
		times, timesOK := topFloorInteger(params, "times", true)
		raffleType, typeOK := topFloorInteger(params, "raffle_type", true)
		if !timesOK || !typeOK || !onlyStockGameplayParams(params, "times", "raffle_type") {
			return bad
		}
		body, err = d.Service.Raffle(c, actor, app.RaffleRequest{Times: times, RaffleType: raffleType}, req.Envelope.Operation)
	case LoveLetterChangeMID:
		costItem, costOK := topFloorInteger(params, "cost_item", true)
		getItem, getOK := topFloorInteger(params, "get_item", true)
		num, numOK := topFloorInteger(params, "num", true)
		if !costOK || !getOK || !numOK || !onlyStockGameplayParams(params, "cost_item", "get_item", "num") {
			return bad
		}
		body, err = d.Service.Change(c, actor, app.ChangeRequest{CostItem: costItem, GetItem: getItem, Num: num}, req.Envelope.Operation)
	case LoveLetterGuaranteeMID:
		if !onlyStockGameplayParams(params) {
			return bad
		}
		body, err = d.Service.Guarantee(c, actor, req.Envelope.Operation)
	case SakuraComposeItemMID:
		itemID, itemOK := topFloorInteger(params, "item_id", true)
		if !itemOK || itemID <= 0 || !onlyStockGameplayParams(params, "item_id") {
			return bad
		}
		body, err = d.Service.Compose(c, actor, itemID, req.Envelope.Operation)
	default:
		return bad
	}
	if err != nil {
		return failWaveE10E(err)
	}
	if body == nil {
		body = map[string]any{}
	}
	return okI5(body)
}

var waveE10EFailureRows = []failureRow{
	{match: appevents.ErrClaimMalformed, class: failureMalformed, detail: "wave_e10e_invalid_parameter"},
	{match: appevents.ErrClaimRejected, class: failureRefusal, code: unprovenRefusalCode},
	{match: economy.ErrInsufficientBalance, class: failureRefusal, balance: true},
	{match: appevents.ErrUnavailable, class: failureUnavailable},
}

func failWaveE10E(err error) httpedge.Response {
	return failureFromRows(waveE10EFailureRows, err)
}
