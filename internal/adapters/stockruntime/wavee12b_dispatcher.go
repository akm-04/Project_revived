package stockruntime

import (
	"context"

	appevents "gxb.local/backend/v2/internal/application/events"
	rt "gxb.local/backend/v2/internal/application/realtimeauth"
	"gxb.local/backend/v2/internal/domain/economy"
	domainwavee12b "gxb.local/backend/v2/internal/domain/events/wavee12b"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/protocol/httpedge"
)

const (
	// BalloonDrawPoolMID is MID 3024 BALLOON_DRAW_POOL (Activity1225.lua:216).
	BalloonDrawPoolMID uint16 = 3024
	// BalloonNextPoolMID is MID 3025 BALLOON_NEXT_POOL (Activity1225.lua:151).
	BalloonNextPoolMID uint16 = 3025
	// BalloonRefreshPoolMID is MID 3026 BALLOON_REFRESH_POOL (Activity1225.lua:130).
	BalloonRefreshPoolMID uint16 = 3026
	// BalloonMissionAwardMID is MID 3027 BALLOON_MISSION_AWARD
	// (Activity1225.lua:293).
	BalloonMissionAwardMID uint16 = 3027
	// BalloonBuyMID is MID 3028 BALLOON_BUY (ActivityBalloonBuyDartWindow.lua:200).
	BalloonBuyMID uint16 = 3028
)

// WaveE12BPort is the Happy Balloon Game application surface.
type WaveE12BPort interface {
	Draw(context.Context, identity.ActorContext, int64, operation.Context) (map[string]any, error)
	NextPool(context.Context, identity.ActorContext, operation.Context) (map[string]any, error)
	RefreshPool(context.Context, identity.ActorContext, operation.Context) (map[string]any, error)
	MissionAward(context.Context, identity.ActorContext, operation.Context) (map[string]any, error)
	Buy(context.Context, identity.ActorContext, int64, operation.Context) (map[string]any, error)
}

// WaveE12BDispatcher serves MIDs 3024..3028 for event 1225.
type WaveE12BDispatcher struct {
	Authority rt.GameplayAuthorityPort
	Balloon   WaveE12BPort
}

func (d WaveE12BDispatcher) Dispatch(c context.Context, req httpedge.DispatchRequest) httpedge.Response {
	actor, fail := (HeroDispatcher{Authority: d.Authority}).actor(c, req)
	if fail != nil {
		return *fail
	}
	params := req.Envelope.Params
	switch req.Envelope.MID {
	case BalloonDrawPoolMID:
		pos, ok := topFloorInteger(params, "pos", true)
		if d.Balloon == nil || !ok || pos < 1 || !onlyStockGameplayParams(params, "pos") {
			return waveE12BReply(nil, appevents.ErrClaimMalformed)
		}
		return waveE12BReply(d.Balloon.Draw(c, actor, pos, req.Envelope.Operation))
	case BalloonNextPoolMID:
		if d.Balloon == nil || !onlyStockGameplayParams(params) {
			return waveE12BReply(nil, appevents.ErrClaimMalformed)
		}
		return waveE12BReply(d.Balloon.NextPool(c, actor, req.Envelope.Operation))
	case BalloonRefreshPoolMID:
		if d.Balloon == nil || !onlyStockGameplayParams(params) {
			return waveE12BReply(nil, appevents.ErrClaimMalformed)
		}
		return waveE12BReply(d.Balloon.RefreshPool(c, actor, req.Envelope.Operation))
	case BalloonMissionAwardMID:
		if d.Balloon == nil || !onlyStockGameplayParams(params) {
			return waveE12BReply(nil, appevents.ErrClaimMalformed)
		}
		return waveE12BReply(d.Balloon.MissionAward(c, actor, req.Envelope.Operation))
	case BalloonBuyMID:
		num, ok := topFloorInteger(params, "num", true)
		if d.Balloon == nil || !ok || num < 1 || num > (1<<62)/domainwavee12b.BuyPrice || !onlyStockGameplayParams(params, "num") {
			return waveE12BReply(nil, appevents.ErrClaimMalformed)
		}
		return waveE12BReply(d.Balloon.Buy(c, actor, num, req.Envelope.Operation))
	default:
		return waveE12BReply(nil, appevents.ErrClaimMalformed)
	}
}

func waveE12BReply(body map[string]any, err error) httpedge.Response {
	if err != nil {
		return failureFromRows(waveE12BFailureRows, err)
	}
	if body == nil {
		body = map[string]any{}
	}
	return okI5(body)
}

var waveE12BFailureRows = []failureRow{
	{match: appevents.ErrClaimMalformed, class: failureMalformed, detail: "wave_e12b_invalid_parameter"},
	{match: appevents.ErrClaimRejected, class: failureRefusal, code: unprovenRefusalCode},
	{match: economy.ErrInsufficientBalance, class: failureRefusal, balance: true},
	{match: appevents.ErrUnavailable, class: failureUnavailable},
}
