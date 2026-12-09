package stockruntime

import (
	"context"
	"net/http"

	app "gxb.local/backend/v2/internal/application/auction"
	rt "gxb.local/backend/v2/internal/application/realtimeauth"
	d "gxb.local/backend/v2/internal/domain/auction"
	"gxb.local/backend/v2/internal/domain/economy"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/protocol/httpedge"
)

// AuctionMIDs are the I10B stock auction routes (mid.lua:752-754).
var AuctionMIDs = []uint16{2336, 2337, 2338}

type AuctionPort interface {
	GetInfo(context.Context, identity.ActorContext, app.InfoRequest, operation.Context) (map[string]any, error)
	GetLog(context.Context, identity.ActorContext, app.LogRequest, operation.Context) (map[string]any, error)
	Bid(context.Context, identity.ActorContext, app.BidRequest, operation.Context) (map[string]any, error)
}

// AuctionDispatcher answers MID 2336 (auction info), 2337 (bid log) and 2338
// (bid).
type AuctionDispatcher struct {
	Authority rt.GameplayAuthorityPort
	Service   AuctionPort
}

func (o AuctionDispatcher) Dispatch(ctx context.Context, req httpedge.DispatchRequest) httpedge.Response {
	a, fail := (HeroDispatcher{Authority: o.Authority}).actor(ctx, req)
	if fail != nil {
		return *fail
	}
	if o.Service == nil {
		return failureReply(defect(nil))
	}
	p, op := req.Envelope.Params, req.Envelope.Operation
	switch req.Envelope.MID {
	case 2336:
		if !onlyStockGameplayParams(p, "auction_type") {
			return auctionMalformed()
		}
		auctionType, err := requiredInt64(p, "auction_type")
		if err != nil || !d.AuctionType(auctionType).Valid() {
			return auctionMalformed()
		}
		body, err := o.Service.GetInfo(ctx, a, app.InfoRequest{AuctionType: d.AuctionType(auctionType)}, op)
		return auctionReply(body, err)
	case 2337:
		if !onlyStockGameplayParams(p, "auction_type", "auction_pos") {
			return auctionMalformed()
		}
		auctionType, err := requiredInt64(p, "auction_type")
		if err != nil || !d.AuctionType(auctionType).Valid() {
			return auctionMalformed()
		}
		position, err := requiredInt64(p, "auction_pos")
		if err != nil || position < 1 || position > d.MaxPositions {
			return auctionMalformed()
		}
		body, err := o.Service.GetLog(ctx, a, app.LogRequest{AuctionType: d.AuctionType(auctionType), Position: position}, op)
		return auctionReply(body, err)
	case 2338:
		if !onlyStockGameplayParams(p, "auction_type", "auction_pos", "price") {
			return auctionMalformed()
		}
		auctionType, err := requiredInt64(p, "auction_type")
		if err != nil || !d.AuctionType(auctionType).Valid() {
			return auctionMalformed()
		}
		position, err := requiredInt64(p, "auction_pos")
		if err != nil || position < 1 || position > d.MaxPositions {
			return auctionMalformed()
		}
		price, err := requiredInt64(p, "price")
		if err != nil || price <= 0 {
			return auctionMalformed()
		}
		body, err := o.Service.Bid(ctx, a, app.BidRequest{AuctionType: d.AuctionType(auctionType), Position: position, Price: price}, op)
		return auctionReply(body, err)
	}
	return failureReply(refusal(unprovenRefusalCode))
}

func auctionMalformed() httpedge.Response {
	return failureReply(malformed("auction_invalid_parameter"))
}

var auctionFailureRows = []failureRow{
	{match: d.ErrInvalid, class: failureMalformed, detail: "auction_invalid_parameter"},
	{match: d.ErrRefused, class: failureRefusal, code: unprovenRefusalCode},
	{match: d.ErrNotOpen, class: failureRefusal, code: unprovenRefusalCode},
	{match: d.ErrEnded, class: failureRefusal, code: unprovenRefusalCode},
	{match: d.ErrBidTooLow, class: failureRefusal, code: unprovenRefusalCode},
	{match: d.ErrNotDue, class: failureRefusal, code: unprovenRefusalCode},
	{match: d.ErrPositionBusy, class: failureRefusal, code: unprovenRefusalCode},
	{match: economy.ErrInsufficientBalance, class: failureRefusal, balance: true},
	{match: d.ErrUnavailable, class: failureUnavailable},
}

func auctionReply(body map[string]any, err error) httpedge.Response {
	if err == nil {
		return okI5(body)
	}
	response := failureFromRows(auctionFailureRows, err)
	if response.HTTPStatus == http.StatusConflict && response.Body != nil {
		response.Body["error_msg"] = ""
	}
	return response
}
