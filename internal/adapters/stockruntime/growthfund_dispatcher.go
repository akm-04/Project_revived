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

// GrowthFundMIDs are the event 1004 wire surfaces this dispatcher serves:
// MID 232 BUY_FUND (I11A_EVENTS_WAVE_E1_V1 section 2.2).
var GrowthFundMIDs = []uint16{232}

// GrowthFundPort is event 1004's crystal purchase command.
type GrowthFundPort interface {
	Buy(context.Context, identity.ActorContext, operation.Context) (map[string]any, error)
}

// GrowthFundDispatcher serves MID 232. The stock client sends an empty request
// and reads only the error code (Activities.lua:96-101, Activity1004.lua:86).
type GrowthFundDispatcher struct {
	Authority rt.GameplayAuthorityPort
	Service   GrowthFundPort
}

func (d GrowthFundDispatcher) Dispatch(ctx context.Context, req httpedge.DispatchRequest) httpedge.Response {
	a, fail := (HeroDispatcher{Authority: d.Authority}).actor(ctx, req)
	if fail != nil {
		return *fail
	}
	if d.Service == nil {
		return failureReply(defect(nil))
	}
	if !onlyStockGameplayParams(req.Envelope.Params) {
		return failureReply(malformed("growthfund_invalid_parameter"))
	}
	body, err := d.Service.Buy(ctx, a, req.Envelope.Operation)
	if err != nil {
		return failureFromRows(growthFundFailureRows, err)
	}
	if body == nil {
		body = map[string]any{}
	}
	return okI5(body)
}

var growthFundFailureRows = []failureRow{
	{match: appevents.ErrClaimMalformed, class: failureMalformed, detail: "growthfund_invalid_parameter"},
	{match: appevents.ErrClaimRejected, class: failureRefusal, code: unprovenRefusalCode},
	{match: economy.ErrInsufficientBalance, class: failureRefusal, balance: true},
	{match: appevents.ErrUnavailable, class: failureUnavailable},
}
