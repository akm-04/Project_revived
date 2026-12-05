package stockruntime

import (
	"context"

	appevents "gxb.local/backend/v2/internal/application/events"
	app "gxb.local/backend/v2/internal/application/events/solarwheel"
	rt "gxb.local/backend/v2/internal/application/realtimeauth"
	"gxb.local/backend/v2/internal/domain/economy"
	d "gxb.local/backend/v2/internal/domain/events/solarwheel"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/protocol/httpedge"
)

// SolarWheelMIDs are the event 1100 wire surfaces this dispatcher serves:
// MID 1555 SQUARE_TURNTABLEC_RAFFLE (I11A_EVENTS_X33_FAMILIES_V1 section 5).
var SolarWheelMIDs = []uint16{1555}

// SolarWheelPort is event 1100's summon command.
type SolarWheelPort interface {
	Summon(context.Context, identity.ActorContext, app.SummonRequest, operation.Context) (map[string]any, error)
}

// SolarWheelDispatcher serves the Lucky Wheel-Solar summon.
type SolarWheelDispatcher struct {
	Authority rt.GameplayAuthorityPort
	Service   SolarWheelPort
}

func (o SolarWheelDispatcher) Dispatch(ctx context.Context, req httpedge.DispatchRequest) httpedge.Response {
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
		return failureReply(malformed("solarwheel_invalid_parameter"))
	}
	body, err := o.Service.Summon(ctx, a, app.SummonRequest{SummonType: summonType, SummonIndex: summonIndex}, req.Envelope.Operation)
	if err != nil {
		return failSolarWheel(err)
	}
	if body == nil {
		body = map[string]any{}
	}
	return okI5(body)
}

var solarWheelFailureRows = []failureRow{
	{match: d.ErrInvalid, class: failureMalformed, detail: "solarwheel_invalid_parameter"},
	{match: appevents.ErrClaimMalformed, class: failureMalformed, detail: "solarwheel_invalid_parameter"},
	{match: appevents.ErrClaimRejected, class: failureRefusal, code: unprovenRefusalCode},
	{match: economy.ErrInsufficientBalance, class: failureRefusal, balance: true},
	{match: appevents.ErrUnavailable, class: failureUnavailable},
}

func failSolarWheel(err error) httpedge.Response {
	return failureFromRows(solarWheelFailureRows, err)
}
