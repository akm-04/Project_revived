package stockruntime

import (
	"context"

	appevents "gxb.local/backend/v2/internal/application/events"
	app "gxb.local/backend/v2/internal/application/events/moonwheel"
	rt "gxb.local/backend/v2/internal/application/realtimeauth"
	"gxb.local/backend/v2/internal/domain/economy"
	d "gxb.local/backend/v2/internal/domain/events/moonwheel"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/protocol/httpedge"
)

// MoonWheelMIDs are the event 1090 wire surfaces this dispatcher serves:
// MID 1554 SQUARE_TURNTABLE_RAFFLE (I11A_EVENTS_WAVE_E6_V1 section 1.1).
var MoonWheelMIDs = []uint16{1554}

// MoonWheelPort is event 1090's summon command.
type MoonWheelPort interface {
	Summon(context.Context, identity.ActorContext, app.SummonRequest, operation.Context) (map[string]any, error)
}

// MoonWheelDispatcher serves the Lucky Wheel-Moon summon.
type MoonWheelDispatcher struct {
	Authority rt.GameplayAuthorityPort
	Service   MoonWheelPort
}

func (o MoonWheelDispatcher) Dispatch(ctx context.Context, req httpedge.DispatchRequest) httpedge.Response {
	a, fail := (HeroDispatcher{Authority: o.Authority}).actor(ctx, req)
	if fail != nil {
		return *fail
	}
	if o.Service == nil {
		return failureReply(defect(nil))
	}
	p := req.Envelope.Params
	summonType, typeOK := topFloorInteger(p, "summon_type", true)
	summonIndex, indexOK := topFloorInteger(p, "summon_index", true)
	if !typeOK || !indexOK || !onlyStockGameplayParams(p, "summon_type", "summon_index") {
		return failureReply(malformed("moonwheel_invalid_parameter"))
	}
	body, err := o.Service.Summon(ctx, a, app.SummonRequest{SummonType: summonType, SummonIndex: summonIndex}, req.Envelope.Operation)
	if err != nil {
		return failMoonWheel(err)
	}
	if body == nil {
		body = map[string]any{}
	}
	return okI5(body)
}

var moonWheelFailureRows = []failureRow{
	{match: d.ErrInvalid, class: failureMalformed, detail: "moonwheel_invalid_parameter"},
	{match: appevents.ErrClaimMalformed, class: failureMalformed, detail: "moonwheel_invalid_parameter"},
	{match: appevents.ErrClaimRejected, class: failureRefusal, code: unprovenRefusalCode},
	{match: economy.ErrInsufficientBalance, class: failureRefusal, balance: true},
	{match: appevents.ErrUnavailable, class: failureUnavailable},
}

func failMoonWheel(err error) httpedge.Response {
	return failureFromRows(moonWheelFailureRows, err)
}
