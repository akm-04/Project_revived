package stockruntime

import (
	"context"

	appevents "gxb.local/backend/v2/internal/application/events"
	rt "gxb.local/backend/v2/internal/application/realtimeauth"
	"gxb.local/backend/v2/internal/domain/economy"
	domainwavee11h "gxb.local/backend/v2/internal/domain/events/wavee11h"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/protocol/httpedge"
)

const (
	// SakuraWishesAwardMID is MID 3035 ACTIVITY_1151_AWARD
	// (SakuraWishes.lua:24-75).
	SakuraWishesAwardMID uint16 = 3035
	// SakuraWishesSuperMID is MID 2569 SAKURA_WISHES_SUPER_BONUS
	// (SakuraWishes.lua:77-85).
	SakuraWishesSuperMID uint16 = 2569
	// ChestUS2AwardMID is MID 3003 CHEST_US2_AWARD (SakuraWishes2.lua:20-99).
	ChestUS2AwardMID uint16 = 3003
	// SakuraWishes2SuperMID is MID 2848 SAKURA_WISHES2_SUPER_BONUS
	// (SakuraWishes2.lua:101-109).
	SakuraWishes2SuperMID uint16 = 2848
)

// WaveE11HPort is the two Sakura Wishes application surfaces.
type WaveE11HPort interface {
	Summon(context.Context, identity.ActorContext, int64, int64, operation.Context) (map[string]any, error)
	SuperBonus(context.Context, identity.ActorContext, int64, operation.Context) (map[string]any, error)
}

// WaveE11HDispatcher serves MIDs 3035, 2569, 3003 and 2848. Each field is
// bound to its own activity's child.
type WaveE11HDispatcher struct {
	Authority rt.GameplayAuthorityPort
	Sakura    WaveE11HPort
	Sakura2   WaveE11HPort
}

func (d WaveE11HDispatcher) Dispatch(c context.Context, req httpedge.DispatchRequest) httpedge.Response {
	actor, fail := (HeroDispatcher{Authority: d.Authority}).actor(c, req)
	if fail != nil {
		return *fail
	}
	params := req.Envelope.Params
	switch req.Envelope.MID {
	case SakuraWishesAwardMID:
		awardID, ok := topFloorInteger(params, "award_id", true)
		if d.Sakura == nil || !ok || awardID <= 0 || !onlyStockGameplayParams(params, "award_id") {
			return waveE11HReply(nil, appevents.ErrClaimMalformed)
		}
		return waveE11HReply(d.Sakura.Summon(c, actor, domainwavee11h.Activity1151ID, awardID, req.Envelope.Operation))
	case SakuraWishesSuperMID:
		if d.Sakura == nil || !onlyStockGameplayParams(params) {
			return waveE11HReply(nil, appevents.ErrClaimMalformed)
		}
		return waveE11HReply(d.Sakura.SuperBonus(c, actor, domainwavee11h.Activity1151ID, req.Envelope.Operation))
	case ChestUS2AwardMID:
		activityID, activityOK := topFloorInteger(params, "activity_id", true)
		awardID, awardOK := topFloorInteger(params, "award_id", true)
		if d.Sakura2 == nil || !activityOK || !awardOK || activityID != domainwavee11h.Activity1198ID || awardID <= 0 ||
			!onlyStockGameplayParams(params, "activity_id", "award_id") {
			return waveE11HReply(nil, appevents.ErrClaimMalformed)
		}
		return waveE11HReply(d.Sakura2.Summon(c, actor, activityID, awardID, req.Envelope.Operation))
	case SakuraWishes2SuperMID:
		if d.Sakura2 == nil || !onlyStockGameplayParams(params) {
			return waveE11HReply(nil, appevents.ErrClaimMalformed)
		}
		return waveE11HReply(d.Sakura2.SuperBonus(c, actor, domainwavee11h.Activity1198ID, req.Envelope.Operation))
	default:
		return waveE11HReply(nil, appevents.ErrClaimMalformed)
	}
}

func waveE11HReply(body map[string]any, err error) httpedge.Response {
	if err != nil {
		return failureFromRows(waveE11HFailureRows, err)
	}
	if body == nil {
		body = map[string]any{}
	}
	return okI5(body)
}

var waveE11HFailureRows = []failureRow{
	{match: appevents.ErrClaimMalformed, class: failureMalformed, detail: "wave_e11h_invalid_parameter"},
	{match: appevents.ErrClaimRejected, class: failureRefusal, code: unprovenRefusalCode},
	{match: economy.ErrInsufficientBalance, class: failureRefusal, balance: true},
	{match: appevents.ErrUnavailable, class: failureUnavailable},
}
