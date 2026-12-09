package stockruntime

import (
	"context"
	"testing"
	"time"

	"gxb.local/backend/v2/internal/domain/identity"
	d "gxb.local/backend/v2/internal/domain/itemsenergy"
	"gxb.local/backend/v2/internal/foundation/operation"
)

type heroSellAwardFake struct {
	calls  int
	giftID int64
	body   map[string]any
	err    error
}

func (f *heroSellAwardFake) HeroSellAward(_ context.Context, _ identity.ActorContext, giftID int64, _ operation.Context) (map[string]any, error) {
	f.calls++
	f.giftID = giftID
	return f.body, f.err
}

func TestHeroSellAwardDispatcherWire(t *testing.T) {
	now := time.Now().UTC()
	fake := &heroSellAwardFake{body: map[string]any{"awards": []any{map[string]any{"table_id": int64(50001004), "item_num": int64(5)}}}}
	dispatcher := HeroSellAwardDispatcher{Authority: httpAuthority{actor: actorForHTTP(t)}, Service: fake}
	response := dispatcher.Dispatch(context.Background(), itemsEnergyRequest(1051, map[string]any{"gift_id": int64(90001077)}, now))
	if response.HTTPStatus != 200 || fake.calls != 1 || fake.giftID != 90001077 || response.Body["awards"] == nil {
		t.Fatalf("MID 1051 route: %+v calls=%d gift=%d", response, fake.calls, fake.giftID)
	}
	for _, params := range []map[string]any{
		{},
		{"gift_id": int64(0)},
		{"gift_id": int64(-1)},
		{"gift_id": int64(90001077), "item_id": int64(1)},
	} {
		bad := dispatcher.Dispatch(context.Background(), itemsEnergyRequest(1051, params, now))
		if bad.HTTPStatus != 400 {
			t.Fatalf("params %v answered %d %#v", params, bad.HTTPStatus, bad.Body)
		}
	}
	if fake.calls != 1 {
		t.Fatalf("malformed request reached the owner: %d", fake.calls)
	}
}

func TestHeroSellAwardDispatcherRefusals(t *testing.T) {
	now := time.Now().UTC()
	cases := []struct {
		err    error
		status int
	}{
		{d.ErrRefused, 409},
		{d.ErrStaleState, 409},
		{d.ErrUnavailable, 503},
	}
	for _, cell := range cases {
		fake := &heroSellAwardFake{err: cell.err}
		dispatcher := HeroSellAwardDispatcher{Authority: httpAuthority{actor: actorForHTTP(t)}, Service: fake}
		response := dispatcher.Dispatch(context.Background(), itemsEnergyRequest(1051, map[string]any{"gift_id": int64(90001077)}, now))
		if response.HTTPStatus != cell.status {
			t.Fatalf("%v answered %d %#v", cell.err, response.HTTPStatus, response.Body)
		}
	}
}

func TestHeroSellAwardDispatcherNilServiceIsDefect(t *testing.T) {
	dispatcher := HeroSellAwardDispatcher{Authority: httpAuthority{actor: actorForHTTP(t)}}
	response := dispatcher.Dispatch(context.Background(), itemsEnergyRequest(1051, map[string]any{"gift_id": int64(1)}, time.Now().UTC()))
	if response.HTTPStatus != 500 {
		t.Fatalf("nil owner answered %d %#v", response.HTTPStatus, response.Body)
	}
}
