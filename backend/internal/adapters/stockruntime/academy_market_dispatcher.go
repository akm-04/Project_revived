package stockruntime

import (
	"context"

	appevents "gxb.local/backend/v2/internal/application/events"
	rt "gxb.local/backend/v2/internal/application/realtimeauth"
	"gxb.local/backend/v2/internal/domain/economy"
	d "gxb.local/backend/v2/internal/domain/events/academymarket"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/protocol/httpedge"
)

const (
	// MarketGetCartMID is MID 2762 MARKET_GET_CART (event 1185).
	MarketGetCartMID uint16 = 2762
	// MarketAddToCartMID is MID 2763 MARKET_ADD_TO_CART (event 1185).
	MarketAddToCartMID uint16 = 2763
	// MarketClearCartMID is MID 2764 MARKET_CLEAR_CART (event 1185).
	MarketClearCartMID uint16 = 2764
	// MarketPayTheBillMID is MID 2765 MARKET_PAY_THE_BILL (event 1185).
	MarketPayTheBillMID uint16 = 2765
	// MarketDeleteItemMID is MID 2766 MARKET_DELETE_ITEM (event 1185).
	MarketDeleteItemMID uint16 = 2766
)

// AcademyMarketMIDs are the event 1185 wire surfaces this dispatcher serves
// (I11A_EVENTS_WAVE_E5_V1 section 1.2).
var AcademyMarketMIDs = []uint16{MarketGetCartMID, MarketAddToCartMID, MarketClearCartMID, MarketPayTheBillMID, MarketDeleteItemMID}

// AcademyMarketPort is the event 1185 command surface.
type AcademyMarketPort interface {
	GetCart(context.Context, identity.ActorContext, operation.Context) (map[string]any, error)
	AddToCart(context.Context, identity.ActorContext, int64, int64, operation.Context) (map[string]any, error)
	RemoveFromCart(context.Context, identity.ActorContext, int64, int64, operation.Context) (map[string]any, error)
	ClearCart(context.Context, identity.ActorContext, operation.Context) (map[string]any, error)
	PayBill(context.Context, identity.ActorContext, int64, operation.Context) (map[string]any, error)
}

// AcademyMarketDispatcher serves MIDs 2762..2766.
type AcademyMarketDispatcher struct {
	Authority rt.GameplayAuthorityPort
	Service   AcademyMarketPort
}

func (o AcademyMarketDispatcher) Dispatch(ctx context.Context, req httpedge.DispatchRequest) httpedge.Response {
	a, fail := (HeroDispatcher{Authority: o.Authority}).actor(ctx, req)
	if fail != nil {
		return *fail
	}
	p := req.Envelope.Params
	bad := failureReply(malformed("academymarket_invalid_parameter"))
	var body map[string]any
	var err error
	switch req.Envelope.MID {
	case MarketGetCartMID:
		if o.Service == nil || !onlyStockGameplayParams(p) {
			return bad
		}
		body, err = o.Service.GetCart(ctx, a, req.Envelope.Operation)
	case MarketAddToCartMID, MarketDeleteItemMID:
		slotID, okSlot := topFloorInteger(p, "slot_id", true)
		num, okNum := topFloorInteger(p, "num", true)
		if !okSlot || !okNum || o.Service == nil || !onlyStockGameplayParams(p, "slot_id", "num") {
			return bad
		}
		if req.Envelope.MID == MarketAddToCartMID {
			body, err = o.Service.AddToCart(ctx, a, slotID, num, req.Envelope.Operation)
		} else {
			body, err = o.Service.RemoveFromCart(ctx, a, slotID, num, req.Envelope.Operation)
		}
	case MarketClearCartMID:
		if o.Service == nil || !onlyStockGameplayParams(p) {
			return bad
		}
		body, err = o.Service.ClearCart(ctx, a, req.Envelope.Operation)
	case MarketPayTheBillMID:
		coupons, ok := couponNum(p)
		if !ok || o.Service == nil || !onlyStockGameplayParams(p, "coupon_ids", "coupon_nums") {
			return bad
		}
		body, err = o.Service.PayBill(ctx, a, coupons, req.Envelope.Operation)
	default:
		return bad
	}
	if err != nil {
		return failAcademyMarket(err)
	}
	if body == nil {
		body = map[string]any{}
	}
	return okI5(body)
}

// couponNum reads the optional {coupon_ids, coupon_nums} pair. Only the stock
// coupon 50001754 may be sent; the arrays must be the same length and the
// quantities are summed.
func couponNum(params map[string]any) (int64, bool) {
	ids, presentIDs, err := optionalInt64List(params, "coupon_ids")
	if err != nil {
		return 0, false
	}
	nums, presentNums, err := optionalInt64List(params, "coupon_nums")
	if err != nil {
		return 0, false
	}
	if !presentIDs && !presentNums {
		return 0, true
	}
	if !presentIDs || !presentNums || len(ids) != len(nums) {
		return 0, false
	}
	total := int64(0)
	for index, id := range ids {
		if id != d.CouponItemID || nums[index] <= 0 {
			return 0, false
		}
		total += nums[index]
	}
	if total > d.CouponMax {
		return 0, false
	}
	return total, true
}

var academyMarketFailureRows = []failureRow{
	{match: d.ErrInvalid, class: failureMalformed, detail: "academymarket_invalid_parameter"},
	{match: d.ErrRefused, class: failureRefusal, code: unprovenRefusalCode},
	{match: appevents.ErrClaimMalformed, class: failureMalformed, detail: "academymarket_invalid_parameter"},
	{match: appevents.ErrClaimRejected, class: failureRefusal, code: unprovenRefusalCode},
	{match: economy.ErrInsufficientBalance, class: failureRefusal, balance: true},
	{match: appevents.ErrCatalogueMissing, class: failureUnavailable},
	{match: appevents.ErrUnavailable, class: failureUnavailable},
}

func failAcademyMarket(err error) httpedge.Response {
	return failureFromRows(academyMarketFailureRows, err)
}
