package stockruntime

import (
	"context"

	appevents "gxb.local/backend/v2/internal/application/events"
	app "gxb.local/backend/v2/internal/application/events/wavee11g"
	rt "gxb.local/backend/v2/internal/application/realtimeauth"
	"gxb.local/backend/v2/internal/domain/economy"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/protocol/httpedge"
)

const (
	// SendRedEnvelopeMID is MID 235 SEND_RED_ENVELOPE
	// (SendEnvelopeWindow.lua:38).
	SendRedEnvelopeMID uint16 = 235
	// GrabRedEnvelopeMID is MID 236 GRAB_RED_ENVELOPE
	// (RedEnvelopeWindow.lua:184).
	GrabRedEnvelopeMID uint16 = 236
	// LoadRedEnvelopeInfoMID is MID 237 LOAD_RED_ENVELOPE_INFO
	// (RedEnvelope.lua:24).
	LoadRedEnvelopeInfoMID uint16 = 237
	// LoadRedEnvelopeLogMID is MID 238 LOAD_RED_ENVELOPE_LOG
	// (RedEnvelope.lua:66).
	LoadRedEnvelopeLogMID uint16 = 238
	// SendGiftPacketsMID is MID 249 SEND_GIFT_PACKETS
	// (SendPacketWindow.lua:44).
	SendGiftPacketsMID uint16 = 249
	// GrabGiftPacketsMID is MID 250 GRAB_GIFT_PACKETS
	// (LuckyPacketWindow.lua:127).
	GrabGiftPacketsMID uint16 = 250
	// LoadGiftPacketsInfoMID is MID 251 LOAD_GIFT_PACKETS_INFO
	// (SakuraLuckyPacket.lua:24).
	LoadGiftPacketsInfoMID uint16 = 251
	// LoadGiftPacketsLogMID is MID 252 LOAD_GIFT_PACKETS_LOG
	// (SakuraLuckyPacket.lua:63).
	LoadGiftPacketsLogMID uint16 = 252
	// RedPacketsRankMID is MID 1795 RED_PACKETS_RANK
	// (RedEnvelope.lua:75).
	RedPacketsRankMID uint16 = 1795
)

// WaveE11GWriteMIDs are the send and grab surfaces of activities 1036/1051.
var WaveE11GWriteMIDs = []uint16{SendRedEnvelopeMID, GrabRedEnvelopeMID, SendGiftPacketsMID, GrabGiftPacketsMID}

// WaveE11GReadMIDs are the info and log surfaces, kept on their own
// dispatcher so each traces a read-only-only route.
var WaveE11GReadMIDs = []uint16{LoadRedEnvelopeInfoMID, LoadRedEnvelopeLogMID, LoadGiftPacketsInfoMID, LoadGiftPacketsLogMID}

// WaveE11GRankMIDs is the 1795 board surface.
var WaveE11GRankMIDs = []uint16{RedPacketsRankMID}

// WaveE11GWritePort is the write surface of one packet activity.
type WaveE11GWritePort interface {
	Send(context.Context, identity.ActorContext, app.SendRequest, operation.Context) (map[string]any, error)
	Grab(context.Context, identity.ActorContext, int64, operation.Context) (map[string]any, error)
}

// WaveE11GReadPort is the read surface of one packet activity.
type WaveE11GReadPort interface {
	Read(context.Context, identity.ActorContext, app.ReadRequest, operation.Context) (map[string]any, error)
}

// WaveE11GWriteDispatcher serves MIDs 235, 236, 249 and 250.
type WaveE11GWriteDispatcher struct {
	Authority rt.GameplayAuthorityPort
	Red       WaveE11GWritePort
	Sakura    WaveE11GWritePort
}

// WaveE11GReadDispatcher serves MIDs 237, 238, 251 and 252.
type WaveE11GReadDispatcher struct {
	Authority rt.GameplayAuthorityPort
	Red       WaveE11GReadPort
	Sakura    WaveE11GReadPort
}

// WaveE11GRankDispatcher serves MID 1795.
type WaveE11GRankDispatcher struct {
	Authority rt.GameplayAuthorityPort
	Service   WaveE11GReadPort
}

func (d WaveE11GWriteDispatcher) Dispatch(c context.Context, req httpedge.DispatchRequest) httpedge.Response {
	actor, fail := (HeroDispatcher{Authority: d.Authority}).actor(c, req)
	if fail != nil {
		return *fail
	}
	params := req.Envelope.Params
	switch req.Envelope.MID {
	case SendRedEnvelopeMID, SendGiftPacketsMID:
		sakura := req.Envelope.MID == SendGiftPacketsMID
		request, ok := waveE11GSendRequest(params, sakura)
		service := d.Red
		if sakura {
			service = d.Sakura
		}
		if !ok || service == nil {
			return failureFromRows(waveE11GFailureRows, appevents.ErrClaimMalformed)
		}
		body, err := service.Send(c, actor, request, req.Envelope.Operation)
		if err != nil {
			return failureFromRows(waveE11GFailureRows, err)
		}
		return okI5(nonNilBody(body))
	case GrabRedEnvelopeMID, GrabGiftPacketsMID:
		packetID, ok := topFloorInteger(params, "packet_id", true)
		service := d.Red
		if req.Envelope.MID == GrabGiftPacketsMID {
			service = d.Sakura
		}
		if !ok || packetID <= 0 || !onlyStockGameplayParams(params, "packet_id") || service == nil {
			return failureFromRows(waveE11GFailureRows, appevents.ErrClaimMalformed)
		}
		body, err := service.Grab(c, actor, packetID, req.Envelope.Operation)
		if err != nil {
			return failureFromRows(waveE11GFailureRows, err)
		}
		return okI5(nonNilBody(body))
	default:
		return failureFromRows(waveE11GFailureRows, appevents.ErrClaimMalformed)
	}
}

func (d WaveE11GReadDispatcher) Dispatch(c context.Context, req httpedge.DispatchRequest) httpedge.Response {
	actor, fail := (HeroDispatcher{Authority: d.Authority}).actor(c, req)
	if fail != nil {
		return *fail
	}
	var service WaveE11GReadPort
	request := app.ReadRequest{}
	switch req.Envelope.MID {
	case LoadRedEnvelopeInfoMID:
		service, request.Kind = d.Red, app.ReadDetails
	case LoadGiftPacketsInfoMID:
		service, request.Kind = d.Sakura, app.ReadDetails
	case LoadRedEnvelopeLogMID, LoadGiftPacketsLogMID:
		request.Kind = app.ReadLog
		service = d.Red
		if req.Envelope.MID == LoadGiftPacketsLogMID {
			service = d.Sakura
		}
		packetID, ok := topFloorInteger(req.Envelope.Params, "packet_id", true)
		if !ok || packetID <= 0 || !onlyStockGameplayParams(req.Envelope.Params, "packet_id") {
			return failureFromRows(waveE11GFailureRows, appevents.ErrClaimMalformed)
		}
		request.PacketID = packetID
	}
	if service == nil || (request.Kind == app.ReadDetails && !onlyStockGameplayParams(req.Envelope.Params)) {
		return failureFromRows(waveE11GFailureRows, appevents.ErrClaimMalformed)
	}
	body, err := service.Read(c, actor, request, req.Envelope.Operation)
	if err != nil {
		return failureFromRows(waveE11GFailureRows, err)
	}
	return okI5(nonNilBody(body))
}

func (d WaveE11GRankDispatcher) Dispatch(c context.Context, req httpedge.DispatchRequest) httpedge.Response {
	actor, fail := (HeroDispatcher{Authority: d.Authority}).actor(c, req)
	if fail != nil {
		return *fail
	}
	if d.Service == nil || !onlyStockGameplayParams(req.Envelope.Params) {
		return failureFromRows(waveE11GFailureRows, appevents.ErrClaimMalformed)
	}
	body, err := d.Service.Read(c, actor, app.ReadRequest{Kind: app.ReadRank}, req.Envelope.Operation)
	if err != nil {
		return failureFromRows(waveE11GFailureRows, err)
	}
	return okI5(nonNilBody(body))
}

func waveE11GSendRequest(params map[string]any, sakura bool) (app.SendRequest, bool) {
	tier, tierOK := topFloorInteger(params, "id", true)
	content, contentOK := params["content"].(string)
	if !tierOK || tier <= 0 || !contentOK {
		return app.SendRequest{}, false
	}
	if sakura {
		if !onlyStockGameplayParams(params, "id", "content") {
			return app.SendRequest{}, false
		}
		return app.SendRequest{Tier: tier, Number: 1, Content: content}, true
	}
	number, numberOK := topFloorInteger(params, "num", true)
	if !numberOK || number <= 0 || !onlyStockGameplayParams(params, "id", "num", "content") {
		return app.SendRequest{}, false
	}
	return app.SendRequest{Tier: tier, Number: number, Content: content}, true
}

var waveE11GFailureRows = []failureRow{
	{match: appevents.ErrClaimMalformed, class: failureMalformed, detail: "wave_e11g_invalid_parameter"},
	{match: appevents.ErrClaimRejected, class: failureRefusal, code: unprovenRefusalCode},
	{match: economy.ErrInsufficientBalance, class: failureRefusal, balance: true},
	{match: appevents.ErrUnavailable, class: failureUnavailable},
}
