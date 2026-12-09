package stockruntime

import (
	"context"

	appevents "gxb.local/backend/v2/internal/application/events"
	app "gxb.local/backend/v2/internal/application/events/wavee12a"
	rt "gxb.local/backend/v2/internal/application/realtimeauth"
	"gxb.local/backend/v2/internal/domain/economy"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/protocol/httpedge"
)

const (
	// AnniGiveGiftsMID is MID 2407 ANNI_GIVE_GIFTS
	// (TwoYearsGiveAlertWindow.lua:140).
	AnniGiveGiftsMID uint16 = 2407
	// GiveFriendLimitMID is MID 2408 GIVE_FRIEND_LIMIT
	// (TwoYearsChooseFriendWindow.lua:62-72).
	GiveFriendLimitMID uint16 = 2408
)

// WaveE12AGiftMIDs is the write surface of activity 1117.
var WaveE12AGiftMIDs = []uint16{AnniGiveGiftsMID}

// WaveE12AFriendLimitMIDs is the read surface, kept on its own dispatcher so
// the system map traces a read-only-only route for it.
var WaveE12AFriendLimitMIDs = []uint16{GiveFriendLimitMID}

// WaveE12AGiftService is the write surface of activity 1117.
type WaveE12AGiftService interface {
	GiveGift(context.Context, identity.ActorContext, app.GiftRequest, operation.Context) (map[string]any, error)
}

// WaveE12AFriendLimitService is the read surface of activity 1117.
type WaveE12AFriendLimitService interface {
	FriendLimit(context.Context, identity.ActorContext, identity.PlayerID, operation.Context) (map[string]any, error)
}

// WaveE12AGiftDispatcher serves MID 2407.
type WaveE12AGiftDispatcher struct {
	Authority rt.GameplayAuthorityPort
	Gifts     WaveE12AGiftService
}

// WaveE12AFriendLimitDispatcher serves MID 2408.
type WaveE12AFriendLimitDispatcher struct {
	Authority rt.GameplayAuthorityPort
	Gifts     WaveE12AFriendLimitService
}

func (d WaveE12AGiftDispatcher) Dispatch(c context.Context, req httpedge.DispatchRequest) httpedge.Response {
	actor, fail := (HeroDispatcher{Authority: d.Authority}).actor(c, req)
	if fail != nil {
		return *fail
	}
	request, ok := anniGiftRequest(req.Envelope.Params)
	if !ok || d.Gifts == nil {
		return failureFromRows(waveE12AFailureRows, appevents.ErrClaimMalformed)
	}
	body, err := d.Gifts.GiveGift(c, actor, request, req.Envelope.Operation)
	if err != nil {
		return failureFromRows(waveE12AFailureRows, err)
	}
	if body == nil {
		body = map[string]any{}
	}
	return okI5(body)
}

func (d WaveE12AFriendLimitDispatcher) Dispatch(c context.Context, req httpedge.DispatchRequest) httpedge.Response {
	actor, fail := (HeroDispatcher{Authority: d.Authority}).actor(c, req)
	if fail != nil {
		return *fail
	}
	target, ok := topFloorInteger(req.Envelope.Params, "player_id", true)
	if !ok || target <= 0 || !onlyStockGameplayParams(req.Envelope.Params, "player_id") || d.Gifts == nil {
		return failureFromRows(waveE12AFailureRows, appevents.ErrClaimMalformed)
	}
	body, err := d.Gifts.FriendLimit(c, actor, identity.PlayerID(target), req.Envelope.Operation)
	if err != nil {
		return failureFromRows(waveE12AFailureRows, err)
	}
	if body == nil {
		body = map[string]any{}
	}
	return okI5(body)
}

func anniGiftRequest(params map[string]any) (app.GiftRequest, bool) {
	target, targetOK := topFloorInteger(params, "player_id", true)
	itemID, itemOK := topFloorInteger(params, "item_id", true)
	itemNum, countOK := topFloorInteger(params, "item_num", true)
	message, messageOK := params["msg"].(string)
	if !messageOK && params["msg"] != nil {
		return app.GiftRequest{}, false
	}
	if !targetOK || !itemOK || !countOK || target <= 0 || itemID <= 0 || itemNum < 1 ||
		!onlyStockGameplayParams(params, "player_id", "item_id", "item_num", "msg") {
		return app.GiftRequest{}, false
	}
	return app.GiftRequest{PlayerID: target, ItemID: itemID, ItemNum: itemNum, Msg: message}, true
}

var waveE12AFailureRows = []failureRow{
	{match: appevents.ErrClaimMalformed, class: failureMalformed, detail: "wave_e12a_invalid_parameter"},
	{match: appevents.ErrClaimRejected, class: failureRefusal, code: unprovenRefusalCode},
	{match: economy.ErrInsufficientBalance, class: failureRefusal, balance: true},
	{match: appevents.ErrUnavailable, class: failureUnavailable},
}
