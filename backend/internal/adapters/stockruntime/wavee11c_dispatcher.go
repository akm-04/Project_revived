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
	// SnowBallBuyMID is MID 2466 ACTIVITY_BUY_SNOW_BALL (SnowBall.lua:38).
	SnowBallBuyMID uint16 = 2466
	// SnowBallRankMID is MID 2467 GET_SNOW_BALL_RANK (SnowBall.lua:55).
	SnowBallRankMID uint16 = 2467
	// DaCallMID is MID 2544 ACTIVITY_DA_CALL (Activity1129.lua:327).
	DaCallMID uint16 = 2544
	// PartyStarAwardMID is MID 2572 ACTIVITY_PARTY_STAR_AWARD
	// (Activity1152.lua:189).
	PartyStarAwardMID uint16 = 2572
)

// WaveE11CPort is the three Wave E11C application surfaces.
type WaveE11CPort interface {
	BuySnowBall(context.Context, identity.ActorContext, operation.Context) (map[string]any, error)
	SnowBallRank(context.Context, identity.ActorContext, operation.Context) (map[string]any, error)
	Call(context.Context, identity.ActorContext, operation.Context) (map[string]any, error)
	StarAward(context.Context, identity.ActorContext, int64, operation.Context) (map[string]any, error)
}

// WaveE11CDispatcher serves MIDs 2466, 2467, 2544 and 2572, each bound to its
// own activity's child. The MID switch stays in Dispatch so the system map can
// classify each registered MID's own route.
type WaveE11CDispatcher struct {
	Authority rt.GameplayAuthorityPort
	Snow      WaveE11CPort
	Support   WaveE11CPort
	Party     WaveE11CPort
}

func (d WaveE11CDispatcher) Dispatch(c context.Context, req httpedge.DispatchRequest) httpedge.Response {
	actor, fail := (HeroDispatcher{Authority: d.Authority}).actor(c, req)
	if fail != nil {
		return *fail
	}
	params := req.Envelope.Params
	switch req.Envelope.MID {
	case SnowBallBuyMID:
		if d.Snow == nil || !onlyStockGameplayParams(params) {
			return waveE11CReply(nil, appevents.ErrClaimMalformed)
		}
		return waveE11CReply(d.Snow.BuySnowBall(c, actor, req.Envelope.Operation))
	case SnowBallRankMID:
		if d.Snow == nil || !onlyStockGameplayParams(params) {
			return waveE11CReply(nil, appevents.ErrClaimMalformed)
		}
		return waveE11CReply(d.Snow.SnowBallRank(c, actor, req.Envelope.Operation))
	case DaCallMID:
		if d.Support == nil || !onlyStockGameplayParams(params) {
			return waveE11CReply(nil, appevents.ErrClaimMalformed)
		}
		return waveE11CReply(d.Support.Call(c, actor, req.Envelope.Operation))
	case PartyStarAwardMID:
		awardID, ok := topFloorInteger(params, "award_id", true)
		if d.Party == nil || !ok || awardID <= 0 || !onlyStockGameplayParams(params, "award_id") {
			return waveE11CReply(nil, appevents.ErrClaimMalformed)
		}
		return waveE11CReply(d.Party.StarAward(c, actor, awardID, req.Envelope.Operation))
	default:
		return waveE11CReply(nil, appevents.ErrClaimMalformed)
	}
}

func waveE11CReply(body map[string]any, err error) httpedge.Response {
	if err != nil {
		return failureFromRows(waveE11CFailureRows, err)
	}
	if body == nil {
		body = map[string]any{}
	}
	return okI5(body)
}

var waveE11CFailureRows = []failureRow{
	{match: appevents.ErrClaimMalformed, class: failureMalformed, detail: "wave_e11c_invalid_parameter"},
	{match: appevents.ErrClaimRejected, class: failureRefusal, code: unprovenRefusalCode},
	{match: economy.ErrInsufficientBalance, class: failureRefusal, balance: true},
	{match: appevents.ErrUnavailable, class: failureUnavailable},
}
