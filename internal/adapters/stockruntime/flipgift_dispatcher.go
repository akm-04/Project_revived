package stockruntime

import (
	"context"

	appevents "gxb.local/backend/v2/internal/application/events"
	rt "gxb.local/backend/v2/internal/application/realtimeauth"
	"gxb.local/backend/v2/internal/domain/economy"
	d "gxb.local/backend/v2/internal/domain/events/flipgift"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/protocol/httpedge"
)

const (
	// ConsumeGiftSummonMID is MID 2464 CONSUME_GIFT_SUMMON (event 1121).
	ConsumeGiftSummonMID uint16 = 2464
	// ChargeGiftSummonMID is MID 2465 CHARGE_GIFT_SUMMON (event 1122).
	ChargeGiftSummonMID uint16 = 2465
)

// FlipGiftMIDs are the gift-event wire surfaces this dispatcher serves
// (I11A_EVENTS_WAVE_E6_V1 section 1.2).
var FlipGiftMIDs = []uint16{ConsumeGiftSummonMID, ChargeGiftSummonMID}

// FlipGiftPort is one gift event's summon command.
type FlipGiftPort interface {
	Summon(context.Context, identity.ActorContext, int64, int64, operation.Context) (map[string]any, error)
}

// FlipGiftDispatcher routes MID 2464 to Consume Gift and MID 2465 to Charge
// Gift. Both accept strictly {summon_type, summon_index}.
type FlipGiftDispatcher struct {
	Authority rt.GameplayAuthorityPort
	Consume   FlipGiftPort
	Charge    FlipGiftPort
}

func (o FlipGiftDispatcher) Dispatch(ctx context.Context, req httpedge.DispatchRequest) httpedge.Response {
	a, fail := (HeroDispatcher{Authority: o.Authority}).actor(ctx, req)
	if fail != nil {
		return *fail
	}
	var service FlipGiftPort
	switch req.Envelope.MID {
	case ConsumeGiftSummonMID:
		service = o.Consume
	case ChargeGiftSummonMID:
		service = o.Charge
	default:
		return failureReply(malformed("flipgift_invalid_parameter"))
	}
	if service == nil {
		return failureReply(defect(nil))
	}
	p := req.Envelope.Params
	summonType, typeOK := topFloorInteger(p, "summon_type", true)
	summonIndex, indexOK := topFloorInteger(p, "summon_index", true)
	if !typeOK || !indexOK || !onlyStockGameplayParams(p, "summon_type", "summon_index") {
		return failureReply(malformed("flipgift_invalid_parameter"))
	}
	body, err := service.Summon(ctx, a, summonType, summonIndex, req.Envelope.Operation)
	if err != nil {
		return failFlipGift(err)
	}
	if body == nil {
		body = map[string]any{}
	}
	return okI5(body)
}

var flipGiftFailureRows = []failureRow{
	{match: d.ErrInvalid, class: failureMalformed, detail: "flipgift_invalid_parameter"},
	{match: appevents.ErrClaimMalformed, class: failureMalformed, detail: "flipgift_invalid_parameter"},
	{match: appevents.ErrClaimRejected, class: failureRefusal, code: unprovenRefusalCode},
	{match: economy.ErrInsufficientBalance, class: failureRefusal, balance: true},
	{match: appevents.ErrUnavailable, class: failureUnavailable},
}

func failFlipGift(err error) httpedge.Response {
	return failureFromRows(flipGiftFailureRows, err)
}
