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
	// LukangSummonMID is MID 2976 LUKANG_SUMMON (Activity1207.lua:56).
	LukangSummonMID uint16 = 2976
	// LukangExtraMID is MID 2977 LUKANG_EXTRA (Activity1207.lua:99).
	LukangExtraMID uint16 = 2977
	// Activity1220SummonMID is MID 2992 ACTIVITY_1220_SUMMON
	// (Activity1220.lua:108).
	Activity1220SummonMID uint16 = 2992
	// ActivityContractTicketMID is MID 3004 ACTIVITY_CONTRACT_BUG_TICKET
	// (ActivityContractBuyTicketWindow.lua:196).
	ActivityContractTicketMID uint16 = 3004
	// ActivityContractSummonMID is MID 3005 ACTIVITY_CONTRACT_SUMMON
	// (Activity1223.lua:136, :198).
	ActivityContractSummonMID uint16 = 3005
)

// WaveE10DLukangPort is the 1207 application surface.
type WaveE10DLukangPort interface {
	Summon(context.Context, identity.ActorContext, operation.Context) (map[string]any, error)
	Extra(context.Context, identity.ActorContext, int64, operation.Context) (map[string]any, error)
}

// WaveE10DTreasurePort is the 1220 application surface.
type WaveE10DTreasurePort interface {
	Treasure(context.Context, identity.ActorContext, int64, int64, operation.Context) (map[string]any, error)
}

// WaveE10DContractPort is the 1223 application surface.
type WaveE10DContractPort interface {
	BuyTicket(context.Context, identity.ActorContext, int64, operation.Context) (map[string]any, error)
	ContractSummon(context.Context, identity.ActorContext, int64, operation.Context) (map[string]any, error)
}

// WaveE10DDispatcher serves MIDs 2976, 2977, 2992, 3004 and 3005. Each field
// is bound to its own activity's child.
type WaveE10DDispatcher struct {
	Authority rt.GameplayAuthorityPort
	Lukang    WaveE10DLukangPort
	Treasure  WaveE10DTreasurePort
	Contract  WaveE10DContractPort
}

func (d WaveE10DDispatcher) Dispatch(c context.Context, req httpedge.DispatchRequest) httpedge.Response {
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

func (d WaveE10DDispatcher) dispatch(c context.Context, actor identity.ActorContext, req httpedge.DispatchRequest) (map[string]any, error) {
	params := req.Envelope.Params
	switch req.Envelope.MID {
	case LukangSummonMID:
		if d.Lukang == nil || !onlyStockGameplayParams(params) {
			return nil, appevents.ErrClaimMalformed
		}
		return d.Lukang.Summon(c, actor, req.Envelope.Operation)
	case LukangExtraMID:
		extraID, ok := topFloorInteger(params, "id", true)
		if d.Lukang == nil || !ok || extraID <= 0 || !onlyStockGameplayParams(params, "id") {
			return nil, appevents.ErrClaimMalformed
		}
		return d.Lukang.Extra(c, actor, extraID, req.Envelope.Operation)
	case Activity1220SummonMID:
		times, timesOK := topFloorInteger(params, "times", true)
		subType, subTypeOK := topFloorInteger(params, "sub_type", true)
		if d.Treasure == nil || !timesOK || !subTypeOK || !onlyStockGameplayParams(params, "times", "sub_type") {
			return nil, appevents.ErrClaimMalformed
		}
		return d.Treasure.Treasure(c, actor, times, subType, req.Envelope.Operation)
	case ActivityContractTicketMID:
		num, ok := topFloorInteger(params, "num", true)
		if d.Contract == nil || !ok || num <= 0 || !onlyStockGameplayParams(params, "num") {
			return nil, appevents.ErrClaimMalformed
		}
		return d.Contract.BuyTicket(c, actor, num, req.Envelope.Operation)
	case ActivityContractSummonMID:
		summonID, ok := topFloorInteger(params, "id", true)
		if d.Contract == nil || !ok || summonID < 1 || summonID > 2 || !onlyStockGameplayParams(params, "id") {
			return nil, appevents.ErrClaimMalformed
		}
		return d.Contract.ContractSummon(c, actor, summonID, req.Envelope.Operation)
	default:
		return nil, appevents.ErrClaimMalformed
	}
}

func (d WaveE10DDispatcher) fail(err error) httpedge.Response {
	return failureFromRows(waveE10DFailureRows, err)
}

var waveE10DFailureRows = []failureRow{
	{match: appevents.ErrClaimMalformed, class: failureMalformed, detail: "wave_e10d_invalid_parameter"},
	{match: appevents.ErrClaimRejected, class: failureRefusal, code: unprovenRefusalCode},
	{match: economy.ErrInsufficientBalance, class: failureRefusal, balance: true},
	{match: appevents.ErrUnavailable, class: failureUnavailable},
}
