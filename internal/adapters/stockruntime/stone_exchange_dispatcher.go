package stockruntime

import (
	"context"

	appevents "gxb.local/backend/v2/internal/application/events"
	rt "gxb.local/backend/v2/internal/application/realtimeauth"
	"gxb.local/backend/v2/internal/domain/economy"
	stoneexchange "gxb.local/backend/v2/internal/domain/events/stoneexchange"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/protocol/httpedge"
)

// StoneExchangeMIDs are the event 1229 wire surfaces this dispatcher serves:
// MID 3033 ACTIVITY_STONE_EXCHANGE_BUY (I11A_EVENTS_WAVE_E5_V1 section 1.1).
var StoneExchangeMIDs = []uint16{3033}

// StoneExchangePort is event 1229's contract-stone purchase command.
type StoneExchangePort interface {
	Buy(context.Context, identity.ActorContext, operation.Context, int64, int64) (map[string]any, error)
}

// StoneExchangeDispatcher serves MID 3033. The stock client sends {id, time}
// and reads only the awards array (ActivityDeExchangeWindow.lua:255-262).
type StoneExchangeDispatcher struct {
	Authority rt.GameplayAuthorityPort
	Service   StoneExchangePort
}

func (dispatcher StoneExchangeDispatcher) Dispatch(ctx context.Context, req httpedge.DispatchRequest) httpedge.Response {
	a, fail := (HeroDispatcher{Authority: dispatcher.Authority}).actor(ctx, req)
	if fail != nil {
		return *fail
	}
	if dispatcher.Service == nil {
		return failureReply(defect(nil))
	}
	if !onlyStockGameplayParams(req.Envelope.Params, "id", "time") {
		return failureReply(malformed("stone_exchange_invalid_parameter"))
	}
	rowID, err := requiredInt64(req.Envelope.Params, "id")
	if err != nil {
		return failureReply(malformed("stone_exchange_invalid_parameter"))
	}
	amount, err := requiredInt64(req.Envelope.Params, "time")
	if err != nil {
		return failureReply(malformed("stone_exchange_invalid_parameter"))
	}
	if rowID <= 0 || amount <= 0 {
		return failureReply(malformed("stone_exchange_invalid_parameter"))
	}
	body, err := dispatcher.Service.Buy(ctx, a, req.Envelope.Operation, rowID, amount)
	if err != nil {
		return failureFromRows(stoneExchangeFailureRows, err)
	}
	if body == nil {
		body = map[string]any{}
	}
	return okI5(body)
}

var stoneExchangeFailureRows = []failureRow{
	{match: stoneexchange.ErrInvalid, class: failureMalformed, detail: "stone_exchange_invalid_parameter"},
	{match: appevents.ErrClaimMalformed, class: failureMalformed, detail: "stone_exchange_invalid_parameter"},
	{match: appevents.ErrClaimRejected, class: failureRefusal, code: unprovenRefusalCode},
	{match: economy.ErrInsufficientBalance, class: failureRefusal, balance: true},
	{match: appevents.ErrUnavailable, class: failureUnavailable},
}
