package stockruntime

import (
	"context"

	appevents "gxb.local/backend/v2/internal/application/events"
	rt "gxb.local/backend/v2/internal/application/realtimeauth"
	"gxb.local/backend/v2/internal/domain/economy"
	fishing "gxb.local/backend/v2/internal/domain/events/wavee13b"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/protocol/httpedge"
)

const (
	// FishingGetInfoMID is MID 3009 ACTIVITY_FISHING_GET_INFO
	// (Activity1226.lua:30).
	FishingGetInfoMID uint16 = 3009
	// FishingStartMID is MID 3016 ACTIVITY_FISHING_START
	// (ActivityFishingMainWindow.lua:433).
	FishingStartMID uint16 = 3016
	// FishingEndMID is MID 3017 ACTIVITY_FISHING_END
	// (ActivityFishingMainWindow.lua:507).
	FishingEndMID uint16 = 3017
	// FishingChangeRodMID is MID 3018 ACTIVITY_FISHING_CHANGE_ROD
	// (ActivityFishingMainWindow.lua:130).
	FishingChangeRodMID uint16 = 3018
	// FishingChangeHookMID is MID 3019 ACTIVITY_FISHING_CHANGE_HOOK
	// (ActivityFishingMainWindow.lua:131).
	FishingChangeHookMID uint16 = 3019
	// FishingChangeBaitMID is MID 3020 ACTIVITY_FISHING_CHANGE_BAIT
	// (ActivityFishingMainWindow.lua:132).
	FishingChangeBaitMID uint16 = 3020
	// FishingBuyItemMID is MID 3021 ACTIVITY_FISHING_BUY_ITEM
	// (ActivityFishingShopDetailWindow.lua:222).
	FishingBuyItemMID uint16 = 3021
	// FishingCollectInfoMID is MID 3022 ACTIVITY_FISHING_COLLECT_INFO
	// (ActivityFishingMainWindow.lua:289).
	FishingCollectInfoMID uint16 = 3022
	// FishingCollectAwardMID is MID 3023 ACTIVITY_FISHING_COLLECT_AWARD
	// (ActivityFishingBookWindow.lua:114).
	FishingCollectAwardMID uint16 = 3023
)

// WaveE13BFishingPort is the 1226 application surface.
type WaveE13BFishingPort interface {
	Info(context.Context, identity.ActorContext, operation.Context) (map[string]any, error)
	Start(context.Context, identity.ActorContext, operation.Context) (map[string]any, error)
	End(context.Context, identity.ActorContext, bool, operation.Context) (map[string]any, error)
	ChangeEquip(context.Context, identity.ActorContext, int64, int64, operation.Context) (map[string]any, error)
	Buy(context.Context, identity.ActorContext, int64, int64, operation.Context) (map[string]any, error)
	CollectInfo(context.Context, identity.ActorContext, operation.Context) (map[string]any, error)
	CollectAward(context.Context, identity.ActorContext, operation.Context) (map[string]any, error)
}

// WaveE13BFishingDispatcher serves the nine dedicated activity 1226 MIDs.
type WaveE13BFishingDispatcher struct {
	Authority rt.GameplayAuthorityPort
	Fishing   WaveE13BFishingPort
}

func (d WaveE13BFishingDispatcher) Dispatch(c context.Context, req httpedge.DispatchRequest) httpedge.Response {
	actor, fail := (HeroDispatcher{Authority: d.Authority}).actor(c, req)
	if fail != nil {
		return *fail
	}
	params := req.Envelope.Params
	if d.Fishing == nil {
		return failureReply(defect(nil))
	}
	switch req.Envelope.MID {
	case FishingGetInfoMID:
		if !onlyStockGameplayParams(params) {
			return waveE13BReply(nil, appevents.ErrClaimMalformed)
		}
		return waveE13BReply(d.Fishing.Info(c, actor, req.Envelope.Operation))
	case FishingStartMID:
		if !onlyStockGameplayParams(params) {
			return waveE13BReply(nil, appevents.ErrClaimMalformed)
		}
		return waveE13BReply(d.Fishing.Start(c, actor, req.Envelope.Operation))
	case FishingEndMID:
		success, ok := topFloorInteger(params, "is_success", true)
		if !ok || (success != 0 && success != 1) || !onlyStockGameplayParams(params, "is_success") {
			return waveE13BReply(nil, appevents.ErrClaimMalformed)
		}
		return waveE13BReply(d.Fishing.End(c, actor, success == 1, req.Envelope.Operation))
	case FishingChangeRodMID, FishingChangeHookMID, FishingChangeBaitMID:
		index, ok := topFloorInteger(params, "id", true)
		if !ok || index < 1 || index > fishing.EquipIndexes || !onlyStockGameplayParams(params, "id") {
			return waveE13BReply(nil, appevents.ErrClaimMalformed)
		}
		kind := fishing.RodEquip
		switch req.Envelope.MID {
		case FishingChangeHookMID:
			kind = fishing.HookEquip
		case FishingChangeBaitMID:
			kind = fishing.BaitEquip
		}
		return waveE13BReply(d.Fishing.ChangeEquip(c, actor, kind, index, req.Envelope.Operation))
	case FishingBuyItemMID:
		rowID, rowOK := topFloorInteger(params, "id", true)
		num, numOK := topFloorInteger(params, "num", true)
		if !rowOK || !numOK || rowID <= 0 || num <= 0 || !onlyStockGameplayParams(params, "id", "num") {
			return waveE13BReply(nil, appevents.ErrClaimMalformed)
		}
		return waveE13BReply(d.Fishing.Buy(c, actor, rowID, num, req.Envelope.Operation))
	case FishingCollectInfoMID:
		if !onlyStockGameplayParams(params) {
			return waveE13BReply(nil, appevents.ErrClaimMalformed)
		}
		return waveE13BReply(d.Fishing.CollectInfo(c, actor, req.Envelope.Operation))
	case FishingCollectAwardMID:
		if !onlyStockGameplayParams(params) {
			return waveE13BReply(nil, appevents.ErrClaimMalformed)
		}
		return waveE13BReply(d.Fishing.CollectAward(c, actor, req.Envelope.Operation))
	default:
		return waveE13BReply(nil, appevents.ErrClaimMalformed)
	}
}

func waveE13BReply(body map[string]any, err error) httpedge.Response {
	if err != nil {
		return failureFromRows(waveE13BFailureRows, err)
	}
	if body == nil {
		body = map[string]any{}
	}
	return okI5(body)
}

var waveE13BFailureRows = []failureRow{
	{match: appevents.ErrClaimMalformed, class: failureMalformed, detail: "wave_e13b_invalid_parameter"},
	{match: appevents.ErrClaimRejected, class: failureRefusal, code: unprovenRefusalCode},
	{match: appevents.ErrCatalogueMissing, class: failureUnavailable},
	{match: economy.ErrInsufficientBalance, class: failureRefusal, balance: true},
	{match: appevents.ErrUnavailable, class: failureUnavailable},
}
