package stockruntime

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	appevents "gxb.local/backend/v2/internal/application/events"
	d "gxb.local/backend/v2/internal/domain/events/academymarket"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/protocol/replyconformance"
)

type academyMarketFake struct {
	slotID  int64
	num     int64
	coupons int64
	calls   map[uint16]int
	err     error
}

func (f *academyMarketFake) record() {
	if f.calls == nil {
		f.calls = map[uint16]int{}
	}
}

func (f *academyMarketFake) reply() (map[string]any, error) {
	if f.err != nil {
		return nil, f.err
	}
	return map[string]any{"cart_info": map[string]any{}, "item_states": d.ItemStates(nil, nil)}, nil
}

func (f *academyMarketFake) GetCart(context.Context, identity.ActorContext, operation.Context) (map[string]any, error) {
	f.record()
	f.calls[MarketGetCartMID]++
	return f.reply()
}

func (f *academyMarketFake) AddToCart(_ context.Context, _ identity.ActorContext, slotID, num int64, _ operation.Context) (map[string]any, error) {
	f.record()
	f.calls[MarketAddToCartMID]++
	f.slotID, f.num = slotID, num
	return f.reply()
}

func (f *academyMarketFake) RemoveFromCart(_ context.Context, _ identity.ActorContext, slotID, num int64, _ operation.Context) (map[string]any, error) {
	f.record()
	f.calls[MarketDeleteItemMID]++
	f.slotID, f.num = slotID, num
	return f.reply()
}

func (f *academyMarketFake) ClearCart(context.Context, identity.ActorContext, operation.Context) (map[string]any, error) {
	f.record()
	f.calls[MarketClearCartMID]++
	return f.reply()
}

func (f *academyMarketFake) PayBill(_ context.Context, _ identity.ActorContext, couponNum int64, _ operation.Context) (map[string]any, error) {
	f.record()
	f.calls[MarketPayTheBillMID]++
	f.coupons = couponNum
	return f.reply()
}

func TestAcademyMarketDispatcherCartMIDs(t *testing.T) {
	now := time.Unix(1_700_000_100, 0).UTC()
	service := &academyMarketFake{}
	dispatcher := AcademyMarketDispatcher{Authority: httpAuthority{actorForHTTP(t)}, Service: service}
	got := dispatcher.Dispatch(context.Background(), i5Req(MarketGetCartMID, map[string]any{}, now))
	if got.HTTPStatus != 200 {
		t.Fatalf("get cart = %+v", got)
	}
	replyconformance.Check(t, MarketGetCartMID, got.Body)
	added := dispatcher.Dispatch(context.Background(), i5Req(MarketAddToCartMID,
		map[string]any{"slot_id": json.Number("13"), "num": json.Number("2")}, now))
	if added.HTTPStatus != 200 || service.slotID != 13 || service.num != 2 {
		t.Fatalf("add = %+v %+v", added, service)
	}
	dispatcher.Dispatch(context.Background(), i5Req(MarketDeleteItemMID,
		map[string]any{"slot_id": json.Number("13"), "num": json.Number("1")}, now))
	if cleared := dispatcher.Dispatch(context.Background(), i5Req(MarketClearCartMID, map[string]any{}, now)); cleared.HTTPStatus != 200 {
		t.Fatalf("clear = %+v", cleared)
	}
	if service.calls[MarketGetCartMID] != 1 || service.calls[MarketAddToCartMID] != 1 ||
		service.calls[MarketDeleteItemMID] != 1 || service.calls[MarketClearCartMID] != 1 {
		t.Fatalf("calls = %+v", service.calls)
	}
}

func TestAcademyMarketDispatcherPayBill(t *testing.T) {
	now := time.Unix(1_700_000_100, 0).UTC()
	service := &academyMarketFake{}
	dispatcher := AcademyMarketDispatcher{Authority: httpAuthority{actorForHTTP(t)}, Service: service}
	empty := dispatcher.Dispatch(context.Background(), i5Req(MarketPayTheBillMID, map[string]any{}, now))
	if empty.HTTPStatus != 200 || service.coupons != 0 {
		t.Fatalf("empty = %+v coupons=%d", empty, service.coupons)
	}
	coupons := dispatcher.Dispatch(context.Background(), i5Req(MarketPayTheBillMID, map[string]any{
		"coupon_ids":  []any{json.Number("50001754")},
		"coupon_nums": []any{json.Number("3")},
	}, now))
	if coupons.HTTPStatus != 200 || service.coupons != 3 {
		t.Fatalf("coupons = %+v coupons=%d", coupons, service.coupons)
	}
}

func TestAcademyMarketDispatcherRefusesMalformed(t *testing.T) {
	now := time.Unix(1_700_000_100, 0).UTC()
	service := &academyMarketFake{}
	dispatcher := AcademyMarketDispatcher{Authority: httpAuthority{actorForHTTP(t)}, Service: service}
	cases := []struct {
		name   string
		mid    uint16
		params map[string]any
	}{
		{"cart extra", MarketGetCartMID, map[string]any{"slot_id": json.Number("1")}},
		{"add missing num", MarketAddToCartMID, map[string]any{"slot_id": json.Number("1")}},
		{"add extra", MarketAddToCartMID, map[string]any{"slot_id": json.Number("1"), "num": json.Number("1"), "other": json.Number("1")}},
		{"pay wrong coupon", MarketPayTheBillMID, map[string]any{"coupon_ids": []any{json.Number("1")}, "coupon_nums": []any{json.Number("1")}}},
		{"pay length mismatch", MarketPayTheBillMID, map[string]any{"coupon_ids": []any{json.Number("50001754")}, "coupon_nums": []any{json.Number("1"), json.Number("2")}}},
		{"pay too many", MarketPayTheBillMID, map[string]any{"coupon_ids": []any{json.Number("50001754")}, "coupon_nums": []any{json.Number("6")}}},
	}
	for _, test := range cases {
		got := dispatcher.Dispatch(context.Background(), i5Req(test.mid, test.params, now))
		if got.HTTPStatus != 400 {
			t.Fatalf("%s = %+v", test.name, got)
		}
	}
}

func TestAcademyMarketDispatcherFailureMapping(t *testing.T) {
	now := time.Unix(1_700_000_100, 0).UTC()
	cases := map[error]int{
		appevents.ErrClaimRejected:  409,
		appevents.ErrClaimMalformed: 400,
		appevents.ErrUnavailable:    503,
	}
	for err, status := range cases {
		service := &academyMarketFake{err: err}
		dispatcher := AcademyMarketDispatcher{Authority: httpAuthority{actorForHTTP(t)}, Service: service}
		got := dispatcher.Dispatch(context.Background(), i5Req(MarketGetCartMID, map[string]any{}, now))
		if got.HTTPStatus != status {
			t.Fatalf("%v = %+v, want %d", err, got, status)
		}
	}
}
