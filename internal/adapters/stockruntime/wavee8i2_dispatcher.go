package stockruntime

import (
	"context"

	appevents "gxb.local/backend/v2/internal/application/events"
	app "gxb.local/backend/v2/internal/application/events/wavee8i2"
	rt "gxb.local/backend/v2/internal/application/realtimeauth"
	"gxb.local/backend/v2/internal/domain/economy"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/protocol/httpedge"
)

const (
	// HotSpring1124AwardMID is MID 3105 ACTIVITY_1124_AWARD.
	HotSpring1124AwardMID uint16 = 3105
	// HotSpring1231AwardMID is MID 3109 ACTIVITY_1231_AWARD.
	HotSpring1231AwardMID uint16 = 3109
	// BuyFundNewMID is MID 2052 BUY_FUND_NEW.
	BuyFundNewMID uint16 = 2052
)

// WaveE8I2MIDs are the dedicated wire surfaces of activities 1124, 1231 and
// 1128.
var WaveE8I2MIDs = []uint16{HotSpring1124AwardMID, HotSpring1231AwardMID, BuyFundNewMID}

// HotSpringAwardPort is the hot-spring award command.
type HotSpringAwardPort interface {
	ClaimAward(context.Context, identity.ActorContext, app.AwardRequest, operation.Context) (map[string]any, error)
}

// HotSpringAwardDispatcher serves MID 3105/3109. The client sends activity_id
// and award_id and reads only awards (Activity1124.lua:211-239,
// Activity1231.lua:212-240).
type HotSpringAwardDispatcher struct {
	Authority rt.GameplayAuthorityPort
	Service   HotSpringAwardPort
}

func (d HotSpringAwardDispatcher) Dispatch(ctx context.Context, req httpedge.DispatchRequest) httpedge.Response {
	actor, fail := (HeroDispatcher{Authority: d.Authority}).actor(ctx, req)
	if fail != nil {
		return *fail
	}
	if d.Service == nil {
		return failureReply(defect(nil))
	}
	p := req.Envelope.Params
	activityID, activityOK := topFloorInteger(p, "activity_id", true)
	awardID, awardOK := topFloorInteger(p, "award_id", true)
	if !activityOK || !awardOK || activityID <= 0 || awardID <= 0 || !onlyStockGameplayParams(p, "activity_id", "award_id") {
		return failureReply(malformed("wave_e8i2_invalid_parameter"))
	}
	body, err := d.Service.ClaimAward(ctx, actor, app.AwardRequest{ActivityID: activityID, AwardID: awardID}, req.Envelope.Operation)
	if err != nil {
		return failWaveE8I2(err)
	}
	if body == nil {
		body = map[string]any{}
	}
	return okI5(body)
}

// BuyFundNewPort is the event 1128 crystal purchase command.
type BuyFundNewPort interface {
	Buy(context.Context, identity.ActorContext, int64, operation.Context) (map[string]any, error)
}

// BuyFundNewDispatcher serves MID 2052. The client sends fund_id and reads only
// the error code (Activity1128.lua:119-128).
type BuyFundNewDispatcher struct {
	Authority rt.GameplayAuthorityPort
	Service   BuyFundNewPort
}

func (d BuyFundNewDispatcher) Dispatch(ctx context.Context, req httpedge.DispatchRequest) httpedge.Response {
	actor, fail := (HeroDispatcher{Authority: d.Authority}).actor(ctx, req)
	if fail != nil {
		return *fail
	}
	if d.Service == nil {
		return failureReply(defect(nil))
	}
	p := req.Envelope.Params
	fundID, ok := topFloorInteger(p, "fund_id", true)
	if !ok || fundID <= 0 || !onlyStockGameplayParams(p, "fund_id") {
		return failureReply(malformed("wave_e8i2_invalid_parameter"))
	}
	body, err := d.Service.Buy(ctx, actor, fundID, req.Envelope.Operation)
	if err != nil {
		return failWaveE8I2(err)
	}
	if body == nil {
		body = map[string]any{}
	}
	return okI5(body)
}

var waveE8I2FailureRows = []failureRow{
	{match: appevents.ErrClaimMalformed, class: failureMalformed, detail: "wave_e8i2_invalid_parameter"},
	{match: appevents.ErrClaimRejected, class: failureRefusal, code: unprovenRefusalCode},
	{match: economy.ErrInsufficientBalance, class: failureRefusal, balance: true},
	{match: appevents.ErrUnavailable, class: failureUnavailable},
}

func failWaveE8I2(err error) httpedge.Response {
	return failureFromRows(waveE8I2FailureRows, err)
}
