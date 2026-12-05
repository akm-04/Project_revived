package stockruntime

import (
	"context"

	appevents "gxb.local/backend/v2/internal/application/events"
	rt "gxb.local/backend/v2/internal/application/realtimeauth"
	d "gxb.local/backend/v2/internal/domain/events/smallmonthcard"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/protocol/httpedge"
)

// WaterMushroomMIDs are event 1097's wire surfaces this dispatcher serves:
// MID 1888 WATER_MUSHROOM (I11A_EVENTS_WAVE_E4_V1 section 1.1).
var WaterMushroomMIDs = []uint16{1888}

// WaterMushroomPort is event 1097's one-water-per-day command.
type WaterMushroomPort interface {
	Water(context.Context, identity.ActorContext, operation.Context) (map[string]any, error)
}

// WaterMushroomDispatcher serves MID 1888. The stock client sends an empty
// request and assigns the reply itself to its details object
// (Activity1097.lua:51-69), so the body is the details map, not a wrapper.
type WaterMushroomDispatcher struct {
	Authority rt.GameplayAuthorityPort
	Service   WaterMushroomPort
}

func (d WaterMushroomDispatcher) Dispatch(ctx context.Context, req httpedge.DispatchRequest) httpedge.Response {
	a, fail := (HeroDispatcher{Authority: d.Authority}).actor(ctx, req)
	if fail != nil {
		return *fail
	}
	if d.Service == nil {
		return failureReply(defect(nil))
	}
	if !onlyStockGameplayParams(req.Envelope.Params) {
		return failureReply(malformed("water_mushroom_invalid_parameter"))
	}
	body, err := d.Service.Water(ctx, a, req.Envelope.Operation)
	if err != nil {
		return failureFromRows(waterMushroomFailureRows, err)
	}
	if body == nil {
		body = map[string]any{}
	}
	return okI5(body)
}

var waterMushroomFailureRows = []failureRow{
	{match: d.ErrInvalid, class: failureMalformed, detail: "water_mushroom_invalid_parameter"},
	{match: appevents.ErrClaimMalformed, class: failureMalformed, detail: "water_mushroom_invalid_parameter"},
	{match: appevents.ErrClaimRejected, class: failureRefusal, code: unprovenRefusalCode},
	{match: appevents.ErrUnavailable, class: failureUnavailable},
}
