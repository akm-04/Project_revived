package stockruntime

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	appevents "gxb.local/backend/v2/internal/application/events"
	"gxb.local/backend/v2/internal/domain/economy"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/protocol/replyconformance"
)

type flipGiftFake struct {
	calls       int
	summonType  int64
	summonIndex int64
	err         error
}

func (f *flipGiftFake) Summon(_ context.Context, _ identity.ActorContext, summonType, summonIndex int64, _ operation.Context) (map[string]any, error) {
	f.calls++
	f.summonType = summonType
	f.summonIndex = summonIndex
	if f.err != nil {
		return nil, f.err
	}
	return map[string]any{
		"awards":      []map[string]any{},
		"record_info": map[string]any{"cur_num": int64(0), "record": int64(0)},
	}, nil
}

func TestFlipGiftDispatcherRoutes(t *testing.T) {
	now := time.Unix(1_700_000_100, 0).UTC()
	consume := &flipGiftFake{}
	charge := &flipGiftFake{}
	dispatcher := FlipGiftDispatcher{Authority: httpAuthority{actorForHTTP(t)}, Consume: consume, Charge: charge}
	body := map[string]any{"summon_type": json.Number("29"), "summon_index": json.Number("3")}
	got := dispatcher.Dispatch(context.Background(), i5Req(ConsumeGiftSummonMID, body, now))
	if got.HTTPStatus != 200 || consume.calls != 1 || charge.calls != 0 ||
		consume.summonType != 29 || consume.summonIndex != 3 {
		t.Fatalf("consume = %+v consume=%+v charge=%+v", got, consume, charge)
	}
	replyconformance.Check(t, ConsumeGiftSummonMID, got.Body)
	body = map[string]any{"summon_type": json.Number("30"), "summon_index": json.Number("2")}
	got = dispatcher.Dispatch(context.Background(), i5Req(ChargeGiftSummonMID, body, now))
	if got.HTTPStatus != 200 || charge.calls != 1 || charge.summonType != 30 || charge.summonIndex != 2 {
		t.Fatalf("charge = %+v charge=%+v", got, charge)
	}
	replyconformance.Check(t, ChargeGiftSummonMID, got.Body)
}

func TestFlipGiftDispatcherRefusesMalformed(t *testing.T) {
	now := time.Unix(1_700_000_100, 0).UTC()
	dispatcher := FlipGiftDispatcher{Authority: httpAuthority{actorForHTTP(t)}, Consume: &flipGiftFake{}, Charge: &flipGiftFake{}}
	cases := []struct {
		name   string
		mid    uint16
		params map[string]any
	}{
		{"missing index", ConsumeGiftSummonMID, map[string]any{"summon_type": json.Number("29")}},
		{"missing type", ConsumeGiftSummonMID, map[string]any{"summon_index": json.Number("1")}},
		{"extra param", ChargeGiftSummonMID, map[string]any{"summon_type": json.Number("30"), "summon_index": json.Number("1"), "other": json.Number("1")}},
		{"unknown mid", 2500, map[string]any{"summon_type": json.Number("29"), "summon_index": json.Number("1")}},
	}
	for _, test := range cases {
		got := dispatcher.Dispatch(context.Background(), i5Req(test.mid, test.params, now))
		if got.HTTPStatus != 400 {
			t.Fatalf("%s = %+v", test.name, got)
		}
	}
}

func TestFlipGiftDispatcherFailureMapping(t *testing.T) {
	now := time.Unix(1_700_000_100, 0).UTC()
	cases := map[error]int{
		appevents.ErrClaimMalformed:    400,
		appevents.ErrClaimRejected:     409,
		economy.ErrInsufficientBalance: 409,
		appevents.ErrUnavailable:       503,
	}
	for err, status := range cases {
		service := &flipGiftFake{err: err}
		dispatcher := FlipGiftDispatcher{Authority: httpAuthority{actorForHTTP(t)}, Consume: service, Charge: service}
		got := dispatcher.Dispatch(context.Background(), i5Req(ConsumeGiftSummonMID, map[string]any{
			"summon_type": json.Number("29"), "summon_index": json.Number("1"),
		}, now))
		if got.HTTPStatus != status {
			t.Fatalf("%v = %+v, want %d", err, got, status)
		}
	}
}
