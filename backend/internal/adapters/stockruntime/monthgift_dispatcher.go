package stockruntime

import (
	"context"

	appevents "gxb.local/backend/v2/internal/application/events"
	rt "gxb.local/backend/v2/internal/application/realtimeauth"
	"gxb.local/backend/v2/internal/domain/economy"
	d "gxb.local/backend/v2/internal/domain/events/monthgift"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/protocol/httpedge"
)

// MonthGiftMIDs are the event 1228 wire surfaces this dispatcher serves:
// MID 3032 ACTIVITY_MONTH_FUND_AWARD (I11A_EVENTS_WAVE_E2_V1 section 2.4).
var MonthGiftMIDs = []uint16{3032}

// MonthGiftPort is event 1228's weekly claim command.
type MonthGiftPort interface {
	Claim(context.Context, identity.ActorContext, operation.Context) (map[string]any, error)
}

// MonthGiftDispatcher serves MID 3032. The stock client sends an empty request
// and reads only the awards array (Activity1228.lua:77-80).
type MonthGiftDispatcher struct {
	Authority rt.GameplayAuthorityPort
	Service   MonthGiftPort
}

func (d MonthGiftDispatcher) Dispatch(ctx context.Context, req httpedge.DispatchRequest) httpedge.Response {
	a, fail := (HeroDispatcher{Authority: d.Authority}).actor(ctx, req)
	if fail != nil {
		return *fail
	}
	if d.Service == nil {
		return failureReply(defect(nil))
	}
	if !onlyStockGameplayParams(req.Envelope.Params) {
		return failureReply(malformed("monthgift_invalid_parameter"))
	}
	body, err := d.Service.Claim(ctx, a, req.Envelope.Operation)
	if err != nil {
		return failureFromRows(monthGiftFailureRows, err)
	}
	if body == nil {
		body = map[string]any{}
	}
	return okI5(body)
}

var monthGiftFailureRows = []failureRow{
	{match: d.ErrInvalid, class: failureMalformed, detail: "monthgift_invalid_parameter"},
	{match: appevents.ErrClaimMalformed, class: failureMalformed, detail: "monthgift_invalid_parameter"},
	{match: appevents.ErrClaimRejected, class: failureRefusal, code: unprovenRefusalCode},
	{match: economy.ErrInsufficientBalance, class: failureRefusal, balance: true},
	{match: appevents.ErrUnavailable, class: failureUnavailable},
}
