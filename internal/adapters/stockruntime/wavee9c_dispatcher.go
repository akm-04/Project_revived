package stockruntime

import (
	"context"

	appevents "gxb.local/backend/v2/internal/application/events"
	rt "gxb.local/backend/v2/internal/application/realtimeauth"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/protocol/httpedge"
)

const (
	// ExchangeFusionItemMID is MID 1330 EXCHANGE_FUSION_ITEM.
	ExchangeFusionItemMID uint16 = 1330
	// ActivityConsumeExchangeMID is MID 2656 ACTIVITY_CONSUME_EXCHANGE.
	ActivityConsumeExchangeMID uint16 = 2656
)

// WaveE9CMIDs are the dedicated wire surfaces of activities 1076 and 1168.
var WaveE9CMIDs = []uint16{ExchangeFusionItemMID, ActivityConsumeExchangeMID}

// WaveE9CPort is the application surface of the two activities.
type WaveE9CPort interface {
	ExchangeFusion(context.Context, identity.ActorContext, int64, operation.Context) (map[string]any, error)
	ExchangeConsume(context.Context, identity.ActorContext, int64, operation.Context) (map[string]any, error)
}

// WaveE9CDispatcher serves MIDs 1330 and 2656.
type WaveE9CDispatcher struct {
	Authority rt.GameplayAuthorityPort
	Service   WaveE9CPort
}

func (d WaveE9CDispatcher) Dispatch(c context.Context, req httpedge.DispatchRequest) httpedge.Response {
	actor, fail := (HeroDispatcher{Authority: d.Authority}).actor(c, req)
	if fail != nil {
		return *fail
	}
	if d.Service == nil {
		return failureReply(defect(nil))
	}
	switch req.Envelope.MID {
	case ExchangeFusionItemMID:
		fusionID, ok := topFloorInteger(req.Envelope.Params, "fusion_id", true)
		if !ok || fusionID <= 0 || !onlyStockGameplayParams(req.Envelope.Params, "fusion_id") {
			return failureReply(malformed("wave_e9c_invalid_parameter"))
		}
		details, err := d.Service.ExchangeFusion(c, actor, fusionID, req.Envelope.Operation)
		if err != nil {
			return failWaveE9C(err)
		}
		if details == nil {
			details = map[string]any{}
		}
		return okI5(map[string]any{"details": details})
	case ActivityConsumeExchangeMID:
		rowID, ok := topFloorInteger(req.Envelope.Params, "id", true)
		if !ok || rowID <= 0 || !onlyStockGameplayParams(req.Envelope.Params, "id") {
			return failureReply(malformed("wave_e9c_invalid_parameter"))
		}
		body, err := d.Service.ExchangeConsume(c, actor, rowID, req.Envelope.Operation)
		if err != nil {
			return failWaveE9C(err)
		}
		if body == nil {
			body = map[string]any{}
		}
		return okI5(body)
	default:
		return failureReply(malformed("wave_e9c_invalid_parameter"))
	}
}

var waveE9CFailureRows = []failureRow{
	{match: appevents.ErrClaimMalformed, class: failureMalformed, detail: "wave_e9c_invalid_parameter"},
	{match: appevents.ErrClaimRejected, class: failureRefusal, code: unprovenRefusalCode},
	{match: appevents.ErrUnavailable, class: failureUnavailable},
}

func failWaveE9C(err error) httpedge.Response {
	return failureFromRows(waveE9CFailureRows, err)
}
