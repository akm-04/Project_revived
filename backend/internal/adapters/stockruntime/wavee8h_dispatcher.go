package stockruntime

import (
	"context"

	appevents "gxb.local/backend/v2/internal/application/events"
	rt "gxb.local/backend/v2/internal/application/realtimeauth"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/protocol/httpedge"
)

// RecallPlayerSureMID is MID 2730 RECALL_PLAYER_SURE.
const RecallPlayerSureMID uint16 = 2730

// WaveE8HMIDs are the dedicated wire surfaces of activity 1178.
var WaveE8HMIDs = []uint16{RecallPlayerSureMID}

// WaveE8HPort is the application surface of the returning-player event.
type WaveE8HPort interface {
	ConfirmRecall(context.Context, identity.ActorContext, int64, operation.Context) (map[string]any, error)
}

// WaveE8HDispatcher serves MID 2730.
type WaveE8HDispatcher struct {
	Authority rt.GameplayAuthorityPort
	Service   WaveE8HPort
}

func (d WaveE8HDispatcher) Dispatch(c context.Context, req httpedge.DispatchRequest) httpedge.Response {
	actor, fail := (HeroDispatcher{Authority: d.Authority}).actor(c, req)
	if fail != nil {
		return *fail
	}
	if d.Service == nil {
		return failureReply(defect(nil))
	}
	if req.Envelope.MID != RecallPlayerSureMID {
		return failureReply(malformed("wave_e8h_invalid_parameter"))
	}
	summoner, ok := topFloorInteger(req.Envelope.Params, "recalled_player", true)
	if !ok || summoner <= 0 || !onlyStockGameplayParams(req.Envelope.Params, "recalled_player") {
		return failureReply(malformed("wave_e8h_invalid_parameter"))
	}
	body, err := d.Service.ConfirmRecall(c, actor, summoner, req.Envelope.Operation)
	if err != nil {
		return failWaveE8H(err)
	}
	if body == nil {
		body = map[string]any{}
	}
	return okI5(body)
}

var waveE8HFailureRows = []failureRow{
	{match: appevents.ErrClaimMalformed, class: failureMalformed, detail: "wave_e8h_invalid_parameter"},
	{match: appevents.ErrClaimRejected, class: failureRefusal, code: unprovenRefusalCode},
	{match: appevents.ErrUnavailable, class: failureUnavailable},
}

func failWaveE8H(err error) httpedge.Response {
	return failureFromRows(waveE8HFailureRows, err)
}
