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
	// DecodePickMID is MID 2688 DECODE_PICK_NUM (Activity1171.lua:40).
	DecodePickMID uint16 = 2688
	// DecodeRandomMID is MID 2689 DECODE_RANDOM_NUM (Activity1171.lua:59).
	DecodeRandomMID uint16 = 2689
	// DecodeBuyScoreMID is MID 2690 DECODE_BUY_SCORE (Activity1171.lua:77).
	DecodeBuyScoreMID uint16 = 2690
	// ScratchShuffleMID is MID 1040 SHUFFLE_SCRATCH_CARD (ScratchCard.lua:17).
	ScratchShuffleMID uint16 = 1040
	// ScratchChangeGroupMID is MID 1041 CHANGE_CARDS_GROUP (ScratchCard.lua:27).
	ScratchChangeGroupMID uint16 = 1041
	// ScratchBuyCoinsMID is MID 1042 BUY_LUCKY_COINS (ScratchCard.lua:37).
	ScratchBuyCoinsMID uint16 = 1042
	// ScratchAutoMID is MID 1043 CHANGE_AUTO_STATUS (ScratchCard.lua:47).
	ScratchAutoMID uint16 = 1043
)

// WaveE11DDecodePort is the 1171 application surface.
type WaveE11DDecodePort interface {
	Pick(context.Context, identity.ActorContext, int64, operation.Context) (map[string]any, error)
	Random(context.Context, identity.ActorContext, operation.Context) (map[string]any, error)
	BuyScore(context.Context, identity.ActorContext, operation.Context) (map[string]any, error)
}

// WaveE11DScratchPort is the 1055 application surface.
type WaveE11DScratchPort interface {
	Shuffle(context.Context, identity.ActorContext, operation.Context) (map[string]any, error)
	ChangeGroup(context.Context, identity.ActorContext, operation.Context) (map[string]any, error)
	BuyLuckyCoins(context.Context, identity.ActorContext, int64, operation.Context) (map[string]any, error)
	ChangeAuto(context.Context, identity.ActorContext, operation.Context) (map[string]any, error)
}

// WaveE11DDispatcher serves the seven dedicated Wave E11D MIDs. Each field is
// bound to its own activity's child.
type WaveE11DDispatcher struct {
	Authority rt.GameplayAuthorityPort
	Decode    WaveE11DDecodePort
	Scratch   WaveE11DScratchPort
}

func (d WaveE11DDispatcher) Dispatch(c context.Context, req httpedge.DispatchRequest) httpedge.Response {
	actor, fail := (HeroDispatcher{Authority: d.Authority}).actor(c, req)
	if fail != nil {
		return *fail
	}
	body, err := d.dispatch(c, actor, req)
	if err != nil {
		return d.fail(err)
	}
	if body == nil {
		body = map[string]any{}
	}
	return okI5(body)
}

func (d WaveE11DDispatcher) dispatch(c context.Context, actor identity.ActorContext, req httpedge.DispatchRequest) (map[string]any, error) {
	params := req.Envelope.Params
	switch req.Envelope.MID {
	case DecodePickMID:
		number, ok := topFloorInteger(params, "num", true)
		if d.Decode == nil || !ok || number < 2 || number > 35 || !onlyStockGameplayParams(params, "num") {
			return nil, appevents.ErrClaimMalformed
		}
		return d.Decode.Pick(c, actor, number, req.Envelope.Operation)
	case DecodeRandomMID:
		if d.Decode == nil || !onlyStockGameplayParams(params) {
			return nil, appevents.ErrClaimMalformed
		}
		return d.Decode.Random(c, actor, req.Envelope.Operation)
	case DecodeBuyScoreMID:
		if d.Decode == nil || !onlyStockGameplayParams(params) {
			return nil, appevents.ErrClaimMalformed
		}
		return d.Decode.BuyScore(c, actor, req.Envelope.Operation)
	case ScratchShuffleMID:
		if d.Scratch == nil || !onlyStockGameplayParams(params) {
			return nil, appevents.ErrClaimMalformed
		}
		return d.Scratch.Shuffle(c, actor, req.Envelope.Operation)
	case ScratchChangeGroupMID:
		if d.Scratch == nil || !onlyStockGameplayParams(params) {
			return nil, appevents.ErrClaimMalformed
		}
		return d.Scratch.ChangeGroup(c, actor, req.Envelope.Operation)
	case ScratchBuyCoinsMID:
		optionID, ok := topFloorInteger(params, "id", true)
		if d.Scratch == nil || !ok || optionID <= 0 || !onlyStockGameplayParams(params, "id") {
			return nil, appevents.ErrClaimMalformed
		}
		return d.Scratch.BuyLuckyCoins(c, actor, optionID, req.Envelope.Operation)
	case ScratchAutoMID:
		if d.Scratch == nil || !onlyStockGameplayParams(params) {
			return nil, appevents.ErrClaimMalformed
		}
		return d.Scratch.ChangeAuto(c, actor, req.Envelope.Operation)
	default:
		return nil, appevents.ErrClaimMalformed
	}
}

func (d WaveE11DDispatcher) fail(err error) httpedge.Response {
	return failureFromRows(waveE11DFailureRows, err)
}

var waveE11DFailureRows = []failureRow{
	{match: appevents.ErrClaimMalformed, class: failureMalformed, detail: "wave_e11d_invalid_parameter"},
	{match: appevents.ErrClaimRejected, class: failureRefusal, code: unprovenRefusalCode},
	{match: economy.ErrInsufficientBalance, class: failureRefusal, balance: true},
	{match: appevents.ErrUnavailable, class: failureUnavailable},
}
