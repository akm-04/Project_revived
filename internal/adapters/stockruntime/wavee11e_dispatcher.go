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
	// StarTreasureInfoMID is MID 1296 STAR_TREASURE_INFO (StarTreasure.lua:22).
	StarTreasureInfoMID uint16 = 1296
	// StarTreasureNextMID is MID 1297 STAR_TREASURE_NEXT (StarTreasure.lua:55).
	StarTreasureNextMID uint16 = 1297
	// StarTreasureBuyMID is MID 1298 STAR_TREASURE_BUY (StarTreasure.lua:98).
	StarTreasureBuyMID uint16 = 1298
	// StarTreasureRestartMID is MID 1299 STAR_TREASURE_RESTART
	// (StarTreasure.lua:88).
	StarTreasureRestartMID uint16 = 1299
	// StarTreasureRecordMID is MID 1300 STAR_TREASURE_RECORD
	// (StarTreasure.lua:133).
	StarTreasureRecordMID uint16 = 1300

	// StickBlessBuyMID is MID 2542 STICK_BLESS_BUY (StickBless.lua:140).
	StickBlessBuyMID uint16 = 2542
	// StickBlessWordMID is MID 2545 STICK_BLESS_WORD (StickBless.lua:59).
	StickBlessWordMID uint16 = 2545
	// StickBlessBanMID is MID 2546 STICK_BLESS_BAN (StickBless.lua:83).
	StickBlessBanMID uint16 = 2546
	// StickBlessResetMID is MID 2547 STICK_BLESS_RESET (StickBless.lua:104).
	StickBlessResetMID uint16 = 2547
	// StickBlessRankMID is MID 2553 STICK_BLESS_RANK (StickBless.lua:95).
	StickBlessRankMID uint16 = 2553
)

// WaveE11EMIDs are the dedicated wire surfaces of activities 1070 and 1138.
var WaveE11EMIDs = []uint16{
	StarTreasureInfoMID, StarTreasureNextMID, StarTreasureBuyMID, StarTreasureRestartMID, StarTreasureRecordMID,
	StickBlessBuyMID, StickBlessWordMID, StickBlessBanMID, StickBlessResetMID, StickBlessRankMID,
}

// WaveE11EStarPort is activity 1070's application surface.
type WaveE11EStarPort interface {
	Info(context.Context, identity.ActorContext, operation.Context) (map[string]any, error)
	Next(context.Context, identity.ActorContext, int64, operation.Context) (map[string]any, error)
	Buy(context.Context, identity.ActorContext, int64, operation.Context) (map[string]any, error)
	Restart(context.Context, identity.ActorContext, operation.Context) (map[string]any, error)
	Record(context.Context, identity.ActorContext, int64, operation.Context) (map[string]any, error)
}

// WaveE11EStickPort is activity 1138's application surface.
type WaveE11EStickPort interface {
	Buy(context.Context, identity.ActorContext, operation.Context) (map[string]any, error)
	Word(context.Context, identity.ActorContext, int64, operation.Context) (map[string]any, error)
	Ban(context.Context, identity.ActorContext, int64, operation.Context) (map[string]any, error)
	Reset(context.Context, identity.ActorContext, operation.Context) (map[string]any, error)
	Rank(context.Context, identity.ActorContext, operation.Context) (map[string]any, error)
}

// WaveE11EDispatcher serves the ten MIDs of activities 1070 and 1138. Each
// field is bound to its own activity's child.
type WaveE11EDispatcher struct {
	Authority rt.GameplayAuthorityPort
	Star      WaveE11EStarPort
	Stick     WaveE11EStickPort
}

func (d WaveE11EDispatcher) Dispatch(ctx context.Context, req httpedge.DispatchRequest) httpedge.Response {
	actor, fail := (HeroDispatcher{Authority: d.Authority}).actor(ctx, req)
	if fail != nil {
		return *fail
	}
	params := req.Envelope.Params
	var body map[string]any
	var err error
	// The switch stays in Dispatch so the system map attributes each MID to its
	// own route; a shared helper would attribute the mutations to the three read
	// MIDs too and hide their read-only-only trace (C1-3a).
	switch req.Envelope.MID {
	case StarTreasureInfoMID:
		if d.Star == nil || !onlyStockGameplayParams(params) {
			return failureReply(malformed("wave_e11e_invalid_parameter"))
		}
		body, err = d.Star.Info(ctx, actor, req.Envelope.Operation)
	case StarTreasureNextMID:
		location, ok := topFloorInteger(params, "location", true)
		if d.Star == nil || !ok || location < 1 || !onlyStockGameplayParams(params, "location") {
			return failureReply(malformed("wave_e11e_invalid_parameter"))
		}
		body, err = d.Star.Next(ctx, actor, location, req.Envelope.Operation)
	case StarTreasureBuyMID:
		id, ok := topFloorInteger(params, "id", true)
		if d.Star == nil || !ok || id < 1 || !onlyStockGameplayParams(params, "id") {
			return failureReply(malformed("wave_e11e_invalid_parameter"))
		}
		body, err = d.Star.Buy(ctx, actor, id, req.Envelope.Operation)
	case StarTreasureRestartMID:
		if d.Star == nil || !onlyStockGameplayParams(params) {
			return failureReply(malformed("wave_e11e_invalid_parameter"))
		}
		body, err = d.Star.Restart(ctx, actor, req.Envelope.Operation)
	case StarTreasureRecordMID:
		floor, ok := topFloorInteger(params, "floor", false)
		if d.Star == nil || !ok || floor < 0 || !onlyStockGameplayParams(params, "floor") {
			return failureReply(malformed("wave_e11e_invalid_parameter"))
		}
		body, err = d.Star.Record(ctx, actor, floor, req.Envelope.Operation)
	case StickBlessBuyMID:
		if d.Stick == nil || !onlyStockGameplayParams(params) {
			return failureReply(malformed("wave_e11e_invalid_parameter"))
		}
		body, err = d.Stick.Buy(ctx, actor, req.Envelope.Operation)
	case StickBlessWordMID:
		times, ok := topFloorInteger(params, "times", true)
		if d.Stick == nil || !ok || times < 1 || !onlyStockGameplayParams(params, "times") {
			return failureReply(malformed("wave_e11e_invalid_parameter"))
		}
		body, err = d.Stick.Word(ctx, actor, times, req.Envelope.Operation)
	case StickBlessBanMID:
		index, ok := topFloorInteger(params, "idx", true)
		if d.Stick == nil || !ok || index < 1 || !onlyStockGameplayParams(params, "idx") {
			return failureReply(malformed("wave_e11e_invalid_parameter"))
		}
		body, err = d.Stick.Ban(ctx, actor, index, req.Envelope.Operation)
	case StickBlessResetMID:
		if d.Stick == nil || !onlyStockGameplayParams(params) {
			return failureReply(malformed("wave_e11e_invalid_parameter"))
		}
		body, err = d.Stick.Reset(ctx, actor, req.Envelope.Operation)
	case StickBlessRankMID:
		if d.Stick == nil || !onlyStockGameplayParams(params) {
			return failureReply(malformed("wave_e11e_invalid_parameter"))
		}
		body, err = d.Stick.Rank(ctx, actor, req.Envelope.Operation)
	default:
		return failureReply(malformed("wave_e11e_invalid_parameter"))
	}
	if err != nil {
		return failureFromRows(waveE11EFailureRows, err)
	}
	if body == nil {
		body = map[string]any{}
	}
	return okI5(body)
}

var waveE11EFailureRows = []failureRow{
	{match: appevents.ErrClaimMalformed, class: failureMalformed, detail: "wave_e11e_invalid_parameter"},
	{match: appevents.ErrClaimRejected, class: failureRefusal, code: unprovenRefusalCode},
	{match: economy.ErrInsufficientBalance, class: failureRefusal, balance: true},
	{match: appevents.ErrUnavailable, class: failureUnavailable},
}
