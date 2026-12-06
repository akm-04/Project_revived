package stockruntime

import (
	"context"

	appevents "gxb.local/backend/v2/internal/application/events"
	app "gxb.local/backend/v2/internal/application/events/wavee11f"
	rt "gxb.local/backend/v2/internal/application/realtimeauth"
	"gxb.local/backend/v2/internal/domain/economy"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/protocol/httpedge"
)

const (
	// GiftPushNewMID is MID 2993 GIFT_PUSH_NEW (GiftPush.lua:294-298).
	GiftPushNewMID uint16 = 2993
	// GiftPushConditionCountMID is MID 2994 GIFT_PUSH_CONDITION_COUNT
	// (GiftPush.lua:351-358).
	GiftPushConditionCountMID uint16 = 2994
	// GiftPushInfoMID is MID 2995 GIFT_PUSH_INFO (GiftPush.lua:80-88).
	GiftPushInfoMID uint16 = 2995
	// GiftPushNewClickMID is MID 2996 GIFT_PUSH_NEW_CLICK (GiftPush.lua:323-327).
	GiftPushNewClickMID uint16 = 2996
	// TutorInfoMID is MID 2755 TUTOR_INFO (Tutor.lua:29-32).
	TutorInfoMID uint16 = 2755
	// TutorEndCampaignMID is MID 2757 TUTOR_END_CAMPAIGN (Tutor.lua:43-47).
	TutorEndCampaignMID uint16 = 2757
	// TutorResetHeroMID is MID 2758 TUTOR_RESET_HERO (Tutor.lua:59-63).
	TutorResetHeroMID uint16 = 2758
)

// WaveE11FWriteMIDs are the five surfaces that reach a transaction.
var WaveE11FWriteMIDs = []uint16{GiftPushNewMID, GiftPushConditionCountMID, GiftPushNewClickMID, TutorEndCampaignMID, TutorResetHeroMID}

// WaveE11FReadMIDs are the two read-only surfaces, kept on their own
// dispatcher so the system map traces a read-only route for each.
var WaveE11FReadMIDs = []uint16{GiftPushInfoMID, TutorInfoMID}

// WaveE11FGiftPushPort is the 1222 write surface.
type WaveE11FGiftPushPort interface {
	Push(context.Context, identity.ActorContext, int64, operation.Context) (map[string]any, error)
	PushClick(context.Context, identity.ActorContext, int64, operation.Context) (map[string]any, error)
	ConditionCount(context.Context, identity.ActorContext, int64, int64, operation.Context) (map[string]any, error)
}

// WaveE11FTutorPort is the 1184 write surface.
type WaveE11FTutorPort interface {
	TutorEnd(context.Context, identity.ActorContext, app.TutorEndRequest, operation.Context) (map[string]any, error)
	TutorReset(context.Context, identity.ActorContext, int64, int64, operation.Context) (map[string]any, error)
}

// WaveE11FGiftPushReadPort is the 1222 read surface.
type WaveE11FGiftPushReadPort interface {
	GiftPushInfo(context.Context, identity.ActorContext, operation.Context) (map[string]any, error)
}

// WaveE11FTutorReadPort is the 1184 read surface.
type WaveE11FTutorReadPort interface {
	TutorInfo(context.Context, identity.ActorContext, operation.Context) (map[string]any, error)
}

// WaveE11FDispatcher serves MIDs 2993, 2994, 2996, 2757 and 2758.
type WaveE11FDispatcher struct {
	Authority rt.GameplayAuthorityPort
	GiftPush  WaveE11FGiftPushPort
	Tutor     WaveE11FTutorPort
}

// WaveE11FReadDispatcher serves MIDs 2995 and 2755.
type WaveE11FReadDispatcher struct {
	Authority rt.GameplayAuthorityPort
	GiftPush  WaveE11FGiftPushReadPort
	Tutor     WaveE11FTutorReadPort
}

func (d WaveE11FDispatcher) Dispatch(c context.Context, req httpedge.DispatchRequest) httpedge.Response {
	actor, fail := (HeroDispatcher{Authority: d.Authority}).actor(c, req)
	if fail != nil {
		return *fail
	}
	body, err := d.dispatch(c, actor, req)
	if err != nil {
		return failureFromRows(waveE11FFailureRows, err)
	}
	if body == nil {
		body = map[string]any{}
	}
	return okI5(body)
}

func (d WaveE11FDispatcher) dispatch(c context.Context, actor identity.ActorContext, req httpedge.DispatchRequest) (map[string]any, error) {
	params := req.Envelope.Params
	switch req.Envelope.MID {
	case GiftPushNewMID:
		chargeID, ok := topFloorInteger(params, "gift_id", true)
		if d.GiftPush == nil || !ok || chargeID <= 0 || !onlyStockGameplayParams(params, "gift_id") {
			return nil, appevents.ErrClaimMalformed
		}
		return d.GiftPush.Push(c, actor, chargeID, req.Envelope.Operation)
	case GiftPushNewClickMID:
		chargeID, ok := topFloorInteger(params, "gift_id", true)
		if d.GiftPush == nil || !ok || chargeID <= 0 || !onlyStockGameplayParams(params, "gift_id") {
			return nil, appevents.ErrClaimMalformed
		}
		return d.GiftPush.PushClick(c, actor, chargeID, req.Envelope.Operation)
	case GiftPushConditionCountMID:
		condition, conditionOK := topFloorInteger(params, "condition", true)
		count, countOK := topFloorInteger(params, "count", true)
		if d.GiftPush == nil || !conditionOK || !countOK || condition <= 0 || count <= 0 ||
			!onlyStockGameplayParams(params, "condition", "count") {
			return nil, appevents.ErrClaimMalformed
		}
		return d.GiftPush.ConditionCount(c, actor, condition, count, req.Envelope.Operation)
	case TutorEndCampaignMID:
		request, ok := tutorEndRequest(params)
		if d.Tutor == nil || !ok {
			return nil, appevents.ErrClaimMalformed
		}
		return d.Tutor.TutorEnd(c, actor, request, req.Envelope.Operation)
	case TutorResetHeroMID:
		campaignID, campaignOK := topFloorInteger(params, "campaign_id", true)
		mode, modeOK := topFloorInteger(params, "mode", true)
		if d.Tutor == nil || !campaignOK || !modeOK || campaignID <= 0 ||
			!onlyStockGameplayParams(params, "campaign_id", "mode") {
			return nil, appevents.ErrClaimMalformed
		}
		return d.Tutor.TutorReset(c, actor, campaignID, mode, req.Envelope.Operation)
	default:
		return nil, appevents.ErrClaimMalformed
	}
}

func (d WaveE11FReadDispatcher) Dispatch(c context.Context, req httpedge.DispatchRequest) httpedge.Response {
	actor, fail := (HeroDispatcher{Authority: d.Authority}).actor(c, req)
	if fail != nil {
		return *fail
	}
	body, err := d.dispatch(c, actor, req)
	if err != nil {
		return failureFromRows(waveE11FFailureRows, err)
	}
	if body == nil {
		body = map[string]any{}
	}
	return okI5(body)
}

func (d WaveE11FReadDispatcher) dispatch(c context.Context, actor identity.ActorContext, req httpedge.DispatchRequest) (map[string]any, error) {
	if !onlyStockGameplayParams(req.Envelope.Params) {
		return nil, appevents.ErrClaimMalformed
	}
	switch req.Envelope.MID {
	case GiftPushInfoMID:
		if d.GiftPush == nil {
			return nil, appevents.ErrClaimMalformed
		}
		return d.GiftPush.GiftPushInfo(c, actor, req.Envelope.Operation)
	case TutorInfoMID:
		if d.Tutor == nil {
			return nil, appevents.ErrClaimMalformed
		}
		return d.Tutor.TutorInfo(c, actor, req.Envelope.Operation)
	default:
		return nil, appevents.ErrClaimMalformed
	}
}

// tutorEndRequest reads the stock TUTOR_END_CAMPAIGN body. The battle report
// fields are optional because only campaign_id, star and mode decide the
// result; they are still carried into the receipt fingerprint.
func tutorEndRequest(params map[string]any) (app.TutorEndRequest, bool) {
	campaignID, campaignOK := topFloorInteger(params, "campaign_id", true)
	star, starOK := topFloorInteger(params, "star", true)
	mode, modeOK := topFloorInteger(params, "mode", true)
	aliveNum, aliveOK := topFloorInteger(params, "alive_num", false)
	heroIDs, heroErr := int64List(params, "hero_ids")
	heroStars, starErr := int64List(params, "hero_stars")
	if !campaignOK || !starOK || !modeOK || !aliveOK || campaignID <= 0 || star < 0 || mode <= 0 {
		return app.TutorEndRequest{}, false
	}
	if heroErr != nil || starErr != nil {
		return app.TutorEndRequest{}, false
	}
	if !onlyStockGameplayParams(params, "campaign_id", "star", "alive_num", "hero_ids", "hero_stars", "mode") {
		return app.TutorEndRequest{}, false
	}
	return app.TutorEndRequest{
		CampaignID: campaignID, Star: star, AliveNum: aliveNum,
		HeroIDs: heroIDs, HeroStars: heroStars, Mode: mode,
	}, true
}

var waveE11FFailureRows = []failureRow{
	{match: appevents.ErrClaimMalformed, class: failureMalformed, detail: "wave_e11f_invalid_parameter"},
	{match: appevents.ErrClaimRejected, class: failureRefusal, code: unprovenRefusalCode},
	{match: economy.ErrInsufficientBalance, class: failureRefusal, balance: true},
	{match: appevents.ErrUnavailable, class: failureUnavailable},
}
