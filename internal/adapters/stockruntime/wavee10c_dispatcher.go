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

const (
	// Activity1106AwardMID is MID 3104 ACTIVITY_1106_AWARD (ZhangheBoxWindow.lua:205).
	Activity1106AwardMID uint16 = 3104
	// Activity1206AwardMID is MID 3108 ACTIVITY_1206_AWARD (NewVipBoxDrawWindow.lua:210).
	Activity1206AwardMID uint16 = 3108
	// ActivityAliceBoxMID is MID 2548 ACTIVITY_ALICE_BOX (Activity1137.lua:88).
	ActivityAliceBoxMID uint16 = 2548
)

// WaveE10CPort is the application surface of the three activities.
type WaveE10CPort interface {
	Award(context.Context, identity.ActorContext, int64, int64, operation.Context) (map[string]any, error)
}

// WaveE10CDispatcher serves MIDs 3104, 3108 and 2548. One instance is bound to
// one activity's child.
type WaveE10CDispatcher struct {
	Authority rt.GameplayAuthorityPort
	Service   WaveE10CPort
}

func (d WaveE10CDispatcher) Dispatch(c context.Context, req httpedge.DispatchRequest) httpedge.Response {
	actor, fail := (HeroDispatcher{Authority: d.Authority}).actor(c, req)
	if fail != nil {
		return *fail
	}
	if d.Service == nil {
		return failureReply(defect(nil))
	}
	expected, known := waveE10CActivityOf(req.Envelope.MID)
	if !known {
		return failureReply(malformed("wave_e10c_invalid_parameter"))
	}
	activityID, ok := topFloorInteger(req.Envelope.Params, "activity_id", true)
	if !ok || activityID != expected {
		return failureReply(malformed("wave_e10c_invalid_parameter"))
	}
	awardID, ok := topFloorInteger(req.Envelope.Params, "award_id", true)
	if !ok || awardID <= 0 || !onlyStockGameplayParams(req.Envelope.Params, "activity_id", "award_id") {
		return failureReply(malformed("wave_e10c_invalid_parameter"))
	}
	body, err := d.Service.Award(c, actor, activityID, awardID, req.Envelope.Operation)
	if err != nil {
		return failWaveE10C(err)
	}
	if body == nil {
		body = map[string]any{}
	}
	return okI5(body)
}

func waveE10CActivityOf(mid uint16) (int64, bool) {
	switch mid {
	case Activity1106AwardMID:
		return 1106, true
	case Activity1206AwardMID:
		return 1206, true
	case ActivityAliceBoxMID:
		return 1137, true
	default:
		return 0, false
	}
}

var waveE10CFailureRows = []failureRow{
	{match: appevents.ErrClaimMalformed, class: failureMalformed, detail: "wave_e10c_invalid_parameter"},
	{match: appevents.ErrClaimRejected, class: failureRefusal, code: unprovenRefusalCode},
	{match: economy.ErrInsufficientBalance, class: failureRefusal, balance: true},
	{match: appevents.ErrUnavailable, class: failureUnavailable},
}

func failWaveE10C(err error) httpedge.Response {
	return failureFromRows(waveE10CFailureRows, err)
}
