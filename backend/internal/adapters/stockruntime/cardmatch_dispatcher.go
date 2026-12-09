package stockruntime

import (
	"context"

	appevents "gxb.local/backend/v2/internal/application/events"
	app "gxb.local/backend/v2/internal/application/events/cardmatch"
	rt "gxb.local/backend/v2/internal/application/realtimeauth"
	"gxb.local/backend/v2/internal/domain/economy"
	d "gxb.local/backend/v2/internal/domain/events/cardmatch"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/protocol/httpedge"
)

// CardMatchMIDs are the event 1161 wire surfaces this dispatcher serves:
// MID 2581 CARD_MATCH_FLIP and MID 2580 CARD_MATCH_NEW_TURN
// (I11A_EVENTS_WAVE_E7B_V1 section 2).
var CardMatchMIDs = []uint16{2580, 2581}

// CardMatchPort is event 1161's board command.
type CardMatchPort interface {
	Flip(context.Context, identity.ActorContext, app.FlipRequest, operation.Context) (map[string]any, error)
	NewTurn(context.Context, identity.ActorContext, operation.Context) (map[string]any, error)
}

// CardMatchDispatcher serves the flip and new-turn commands.
type CardMatchDispatcher struct {
	Authority rt.GameplayAuthorityPort
	Service   CardMatchPort
}

func (o CardMatchDispatcher) Dispatch(ctx context.Context, req httpedge.DispatchRequest) httpedge.Response {
	a, fail := (HeroDispatcher{Authority: o.Authority}).actor(ctx, req)
	if fail != nil {
		return *fail
	}
	if o.Service == nil {
		return failureReply(defect(nil))
	}
	p := req.Envelope.Params
	switch req.Envelope.MID {
	case 2581:
		pos, ok := topFloorInteger(p, "pos", true)
		if !ok || !onlyStockGameplayParams(p, "pos") {
			return failureReply(malformed("cardmatch_invalid_parameter"))
		}
		body, err := o.Service.Flip(ctx, a, app.FlipRequest{Pos: pos}, req.Envelope.Operation)
		if err != nil {
			return failCardMatch(err)
		}
		return okI5(nonNilBody(body))
	case 2580:
		if !onlyStockGameplayParams(p) {
			return failureReply(malformed("cardmatch_invalid_parameter"))
		}
		body, err := o.Service.NewTurn(ctx, a, req.Envelope.Operation)
		if err != nil {
			return failCardMatch(err)
		}
		return okI5(nonNilBody(body))
	default:
		return failureReply(malformed("cardmatch_invalid_parameter"))
	}
}

func nonNilBody(body map[string]any) map[string]any {
	if body == nil {
		return map[string]any{}
	}
	return body
}

var cardMatchFailureRows = []failureRow{
	{match: d.ErrInvalid, class: failureMalformed, detail: "cardmatch_invalid_parameter"},
	{match: appevents.ErrClaimMalformed, class: failureMalformed, detail: "cardmatch_invalid_parameter"},
	{match: appevents.ErrClaimRejected, class: failureRefusal, code: unprovenRefusalCode},
	{match: economy.ErrInsufficientBalance, class: failureRefusal, balance: true},
	{match: appevents.ErrUnavailable, class: failureUnavailable},
}

func failCardMatch(err error) httpedge.Response {
	return failureFromRows(cardMatchFailureRows, err)
}
