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
	// LoadJigsawInfoMID is MID 1168 Load_Jigsaw_Info (Jigsaw.lua:17).
	LoadJigsawInfoMID uint16 = 1168
	// PutJigsawMID is MID 1169 Put_Jigsaw (Jigsaw.lua:38).
	PutJigsawMID uint16 = 1169
	// LoadJigsaw2InfoMID is MID 1173 LOAD_JIGSAW2_INFO (Jigsaw2.lua:17).
	LoadJigsaw2InfoMID uint16 = 1173
	// PutJigsaw2MID is MID 1174 PUT_JIGSAW2 (Jigsaw2.lua:36).
	PutJigsaw2MID uint16 = 1174
)

// WaveE10GPutMIDs are the two jigsaw placement MIDs.
var WaveE10GPutMIDs = []uint16{PutJigsawMID, PutJigsaw2MID}

// WaveE10GLoadDispatcher serves one jigsaw window's load MID by delegating to
// the MID 234 activity lookup. Events is the module whose activity id it reads.
type WaveE10GLoadDispatcher struct {
	Activity ActivityDispatcher
	Events   appevents.Module
}

func (d WaveE10GLoadDispatcher) Dispatch(c context.Context, req httpedge.DispatchRequest) httpedge.Response {
	if d.Events.ActivityID <= 0 || d.Events.Details == nil {
		return failureReply(defect(nil))
	}
	req.Envelope.MID = 234
	req.Envelope.Params = map[string]any{"activity_id": d.Events.ActivityID}
	return d.Activity.Dispatch(c, req)
}

// WaveE10GPutPort is one jigsaw activity's placement command.
type WaveE10GPutPort interface {
	Put(context.Context, identity.ActorContext, int64, int64, operation.Context) (map[string]any, error)
}

// WaveE10GPutDispatcher serves MID 1169/1174 with the stock {jigsaw_id} body.
type WaveE10GPutDispatcher struct {
	Authority rt.GameplayAuthorityPort
	Service   WaveE10GPutPort
}

func (d WaveE10GPutDispatcher) Dispatch(c context.Context, req httpedge.DispatchRequest) httpedge.Response {
	actor, fail := (HeroDispatcher{Authority: d.Authority}).actor(c, req)
	if fail != nil {
		return *fail
	}
	if d.Service == nil {
		return failureReply(defect(nil))
	}
	activityID, known := waveE10GPutActivity(req.Envelope.MID)
	if !known {
		return failureReply(malformed("wave_e10g_invalid_parameter"))
	}
	jigsawID, ok := topFloorInteger(req.Envelope.Params, "jigsaw_id", true)
	if !ok || jigsawID <= 0 || !onlyStockGameplayParams(req.Envelope.Params, "jigsaw_id") {
		return failureReply(malformed("wave_e10g_invalid_parameter"))
	}
	body, err := d.Service.Put(c, actor, activityID, jigsawID, req.Envelope.Operation)
	if err != nil {
		return failWaveE10G(err)
	}
	if body == nil {
		body = map[string]any{}
	}
	return okI5(body)
}

func waveE10GPutActivity(mid uint16) (int64, bool) {
	switch mid {
	case PutJigsawMID:
		return 1064, true
	case PutJigsaw2MID:
		return 1186, true
	default:
		return 0, false
	}
}

var waveE10GFailureRows = []failureRow{
	{match: appevents.ErrClaimMalformed, class: failureMalformed, detail: "wave_e10g_invalid_parameter"},
	{match: appevents.ErrClaimRejected, class: failureRefusal, code: unprovenRefusalCode},
	{match: appevents.ErrUnavailable, class: failureUnavailable},
}

func failWaveE10G(err error) httpedge.Response {
	return failureFromRows(waveE10GFailureRows, err)
}
