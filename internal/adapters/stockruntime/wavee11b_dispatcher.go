package stockruntime

import (
	"context"

	appevents "gxb.local/backend/v2/internal/application/events"
	app "gxb.local/backend/v2/internal/application/events/wavee11b"
	rt "gxb.local/backend/v2/internal/application/realtimeauth"
	"gxb.local/backend/v2/internal/domain/economy"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/protocol/httpedge"
)

const (
	// ValentineGiveGiftMID is MID 2549 VALENTINE_GIVE_GIFT
	// (ValentineGiveGiftAlertWindow.lua:79).
	ValentineGiveGiftMID uint16 = 2549
	// ValentineGiftRankMID is MID 2550 VALENTINE_GIFT_RANK
	// (Activity1142.lua:101).
	ValentineGiftRankMID uint16 = 2550
	// NewWhiteDayGiftMID is MID 2551 NEW_WHITE_DAY_GIFT
	// (Valentine2GiveGiftAlertWindow.lua:79).
	NewWhiteDayGiftMID uint16 = 2551
	// NewWhiteDayRankMID is MID 2552 NEW_WHITE_DAY_RANK
	// (Activity1153.lua:84).
	NewWhiteDayRankMID uint16 = 2552
)

// WaveE11BGiftMIDs are the two write surfaces of activities 1142 and 1153.
var WaveE11BGiftMIDs = []uint16{ValentineGiveGiftMID, NewWhiteDayGiftMID}

// WaveE11BRankMIDs are the two read surfaces, kept on their own dispatcher so
// the system map traces a read-only-only route for each.
var WaveE11BRankMIDs = []uint16{ValentineGiftRankMID, NewWhiteDayRankMID}

// WaveE11BGiftService is the write surface of one gift activity.
type WaveE11BGiftService interface {
	GiveGift(context.Context, identity.ActorContext, app.GiftRequest, operation.Context) (map[string]any, error)
}

// WaveE11BRankService is the read surface of one gift activity.
type WaveE11BRankService interface {
	Rank(context.Context, identity.ActorContext, operation.Context) (map[string]any, error)
}

// WaveE11BGiftDispatcher serves MIDs 2549 and 2551.
type WaveE11BGiftDispatcher struct {
	Authority rt.GameplayAuthorityPort
	Valentine WaveE11BGiftService
	WhiteDay  WaveE11BGiftService
}

// WaveE11BRankDispatcher serves MIDs 2550 and 2552.
type WaveE11BRankDispatcher struct {
	Authority rt.GameplayAuthorityPort
	Valentine WaveE11BRankService
	WhiteDay  WaveE11BRankService
}

func (d WaveE11BGiftDispatcher) Dispatch(c context.Context, req httpedge.DispatchRequest) httpedge.Response {
	actor, fail := (HeroDispatcher{Authority: d.Authority}).actor(c, req)
	if fail != nil {
		return *fail
	}
	request, ok := giftRequest(req.Envelope.Params)
	if !ok {
		return failureFromRows(waveE11BFailureRows, appevents.ErrClaimMalformed)
	}
	var service WaveE11BGiftService
	switch req.Envelope.MID {
	case ValentineGiveGiftMID:
		service = d.Valentine
	case NewWhiteDayGiftMID:
		service = d.WhiteDay
	}
	if service == nil {
		return failureFromRows(waveE11BFailureRows, appevents.ErrClaimMalformed)
	}
	body, err := service.GiveGift(c, actor, request, req.Envelope.Operation)
	if err != nil {
		return failureFromRows(waveE11BFailureRows, err)
	}
	if body == nil {
		body = map[string]any{}
	}
	return okI5(body)
}

func (d WaveE11BRankDispatcher) Dispatch(c context.Context, req httpedge.DispatchRequest) httpedge.Response {
	actor, fail := (HeroDispatcher{Authority: d.Authority}).actor(c, req)
	if fail != nil {
		return *fail
	}
	if !onlyStockGameplayParams(req.Envelope.Params) {
		return failureFromRows(waveE11BFailureRows, appevents.ErrClaimMalformed)
	}
	var service WaveE11BRankService
	switch req.Envelope.MID {
	case ValentineGiftRankMID:
		service = d.Valentine
	case NewWhiteDayRankMID:
		service = d.WhiteDay
	}
	if service == nil {
		return failureFromRows(waveE11BFailureRows, appevents.ErrClaimMalformed)
	}
	body, err := service.Rank(c, actor, req.Envelope.Operation)
	if err != nil {
		return failureFromRows(waveE11BFailureRows, err)
	}
	if body == nil {
		body = map[string]any{}
	}
	return okI5(body)
}

func giftRequest(params map[string]any) (app.GiftRequest, bool) {
	target, targetOK := topFloorInteger(params, "player_id", true)
	index, indexOK := topFloorInteger(params, "gift_index", true)
	message, messageOK := params["msg"].(string)
	if !messageOK && params["msg"] != nil {
		return app.GiftRequest{}, false
	}
	if !targetOK || !indexOK || target <= 0 || index <= 0 ||
		!onlyStockGameplayParams(params, "player_id", "gift_index", "msg") {
		return app.GiftRequest{}, false
	}
	return app.GiftRequest{PlayerID: target, GiftIndex: index, Msg: message}, true
}

var waveE11BFailureRows = []failureRow{
	{match: appevents.ErrClaimMalformed, class: failureMalformed, detail: "wave_e11b_invalid_parameter"},
	{match: appevents.ErrClaimRejected, class: failureRefusal, code: unprovenRefusalCode},
	{match: economy.ErrInsufficientBalance, class: failureRefusal, balance: true},
	{match: appevents.ErrUnavailable, class: failureUnavailable},
}
