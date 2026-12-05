package stockruntime

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	appevents "gxb.local/backend/v2/internal/application/events"
	app "gxb.local/backend/v2/internal/application/events/secretshop"
	d "gxb.local/backend/v2/internal/domain/events/secretshop"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/protocol/replyconformance"
)

type secretShopFake struct {
	buy     app.BuyRequest
	mission int64
	refresh int
	err     error
}

func (f *secretShopFake) Buy(_ context.Context, _ identity.ActorContext, request app.BuyRequest, _ operation.Context) (map[string]any, error) {
	f.buy = request
	if f.err != nil {
		return nil, f.err
	}
	return map[string]any{"awards": []any{}, "item_info": []any{}, "buy_count": int64(1)}, nil
}

func (f *secretShopFake) Refresh(context.Context, identity.ActorContext, operation.Context) (map[string]any, error) {
	f.refresh++
	if f.err != nil {
		return nil, f.err
	}
	return map[string]any{"refresh_times": int64(1), "item_info": []any{}, "buy_count": int64(0)}, nil
}

func (f *secretShopFake) ClaimMission(_ context.Context, _ identity.ActorContext, missionID int64, _ operation.Context) (map[string]any, error) {
	f.mission = missionID
	if f.err != nil {
		return nil, f.err
	}
	return map[string]any{"awards": []any{}}, nil
}

func TestSecretShopDispatcherBuy(t *testing.T) {
	now := time.Unix(1_700_000_100, 0).UTC()
	service := &secretShopFake{}
	dispatcher := SecretShopDispatcher{Authority: httpAuthority{actorForHTTP(t)}, Service: service}
	got := dispatcher.Dispatch(context.Background(), i5Req(DiscountShopBuyMID,
		map[string]any{"id": json.Number("3"), "cost": json.Number("450"), "item_id": json.Number("50005021"), "use_item": json.Number("1")}, now))
	if got.HTTPStatus != 200 {
		t.Fatalf("%+v", got)
	}
	if service.buy.SlotID != 3 || service.buy.Cost != 450 || service.buy.ItemID != 50005021 || service.buy.UseItem != 1 {
		t.Fatalf("request = %+v", service.buy)
	}
	replyconformance.Check(t, DiscountShopBuyMID, got.Body)
}

func TestSecretShopDispatcherRefreshAndTask(t *testing.T) {
	now := time.Unix(1_700_000_100, 0).UTC()
	service := &secretShopFake{}
	dispatcher := SecretShopDispatcher{Authority: httpAuthority{actorForHTTP(t)}, Service: service}
	refreshed := dispatcher.Dispatch(context.Background(), i5Req(DiscountShopRefreshMID, map[string]any{}, now))
	if refreshed.HTTPStatus != 200 || service.refresh != 1 {
		t.Fatalf("refresh = %+v calls=%d", refreshed, service.refresh)
	}
	replyconformance.Check(t, DiscountShopRefreshMID, refreshed.Body)
	tasked := dispatcher.Dispatch(context.Background(), i5Req(DiscountShopTaskMID, map[string]any{"mission_id": json.Number("10003")}, now))
	if tasked.HTTPStatus != 200 || service.mission != 10003 {
		t.Fatalf("task = %+v mission=%d", tasked, service.mission)
	}
	replyconformance.Check(t, DiscountShopTaskMID, tasked.Body)
}

func TestSecretShopDispatcherRefusesMalformed(t *testing.T) {
	now := time.Unix(1_700_000_100, 0).UTC()
	service := &secretShopFake{}
	dispatcher := SecretShopDispatcher{Authority: httpAuthority{actorForHTTP(t)}, Service: service}
	cases := []struct {
		name   string
		mid    uint16
		params map[string]any
	}{
		{"buy missing cost", DiscountShopBuyMID, map[string]any{"id": json.Number("1"), "item_id": json.Number("2")}},
		{"buy extra param", DiscountShopBuyMID, map[string]any{"id": json.Number("1"), "cost": json.Number("2"), "item_id": json.Number("3"), "other": json.Number("1")}},
		{"refresh extra param", DiscountShopRefreshMID, map[string]any{"other": json.Number("1")}},
		{"task missing", DiscountShopTaskMID, map[string]any{}},
	}
	for _, test := range cases {
		got := dispatcher.Dispatch(context.Background(), i5Req(test.mid, test.params, now))
		if got.HTTPStatus != 400 {
			t.Fatalf("%s = %+v", test.name, got)
		}
	}
}

func TestSecretShopDispatcherFailureMapping(t *testing.T) {
	now := time.Unix(1_700_000_100, 0).UTC()
	cases := []struct {
		err    error
		status int
	}{
		{appevents.ErrClaimRejected, 409},
		{appevents.ErrClaimMalformed, 400},
		{appevents.ErrUnavailable, 503},
		{d.ErrRefused, 409},
	}
	for _, test := range cases {
		service := &secretShopFake{err: test.err}
		dispatcher := SecretShopDispatcher{Authority: httpAuthority{actorForHTTP(t)}, Service: service}
		got := dispatcher.Dispatch(context.Background(), i5Req(DiscountShopRefreshMID, map[string]any{}, now))
		if got.HTTPStatus != test.status {
			t.Fatalf("%v = %+v, want %d", test.err, got, test.status)
		}
	}
	service := &secretShopFake{err: errors.New("boom")}
	dispatcher := SecretShopDispatcher{Authority: httpAuthority{actorForHTTP(t)}, Service: service}
	if got := dispatcher.Dispatch(context.Background(), i5Req(DiscountShopRefreshMID, map[string]any{}, now)); got.HTTPStatus == 200 {
		t.Fatalf("unclassified error = %+v", got)
	}
}
