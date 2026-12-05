package stockruntime

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"
	"time"

	appevents "gxb.local/backend/v2/internal/application/events"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/protocol/replyconformance"
)

type stoneExchangeWireFake struct {
	rowID, amount int64
	calls         int
	err           error
}

func (f *stoneExchangeWireFake) Buy(_ context.Context, _ identity.ActorContext, _ operation.Context, rowID, amount int64) (map[string]any, error) {
	f.calls++
	f.rowID, f.amount = rowID, amount
	if f.err != nil {
		return nil, f.err
	}
	return map[string]any{"awards": []any{map[string]any{"table_id": int64(40001001), "item_num": amount}}}, nil
}

func TestStoneExchangeWireRoutesAndRejectsMalformed(t *testing.T) {
	fake := &stoneExchangeWireFake{}
	dispatcher := StoneExchangeDispatcher{Authority: httpAuthority{actorForHTTP(t)}, Service: fake}
	now := time.Unix(703, 0).UTC()
	got := dispatcher.Dispatch(context.Background(), i5Req(3033, map[string]any{"id": json.Number("1"), "time": json.Number("2")}, now))
	if got.HTTPStatus != 200 || fake.calls != 1 || fake.rowID != 1 || fake.amount != 2 {
		t.Fatalf("dispatch = %+v fake=%+v", got, fake)
	}
	replyconformance.Check(t, 3033, got.Body)

	for _, params := range []map[string]any{
		{"id": json.Number("1")},
		{"time": json.Number("2")},
		{"id": json.Number("1"), "time": json.Number("0")},
		{"id": json.Number("0"), "time": json.Number("2")},
		{"id": json.Number("1"), "time": json.Number("1.5")},
		{"id": json.Number("1"), "time": json.Number("2"), "extra": json.Number("1")},
	} {
		before := fake.calls
		response := dispatcher.Dispatch(context.Background(), i5Req(3033, params, now))
		if response.HTTPStatus == 200 || fake.calls != before {
			t.Fatalf("malformed reached owner: %+v %+v", params, response)
		}
	}
}

func TestStoneExchangeWireRefusal(t *testing.T) {
	fake := &stoneExchangeWireFake{err: fmt.Errorf("%w: limit", appevents.ErrClaimRejected)}
	dispatcher := StoneExchangeDispatcher{Authority: httpAuthority{actorForHTTP(t)}, Service: fake}
	got := dispatcher.Dispatch(context.Background(), i5Req(3033, map[string]any{"id": json.Number("1"), "time": json.Number("2")}, time.Unix(703, 0)))
	if got.HTTPStatus != 409 {
		t.Fatalf("refusal = %+v", got)
	}

	unavailable := StoneExchangeDispatcher{Authority: httpAuthority{actorForHTTP(t)}}
	if got := unavailable.Dispatch(context.Background(), i5Req(3033, map[string]any{"id": json.Number("1"), "time": json.Number("2")}, time.Unix(703, 0))); got.HTTPStatus != 500 {
		t.Fatalf("nil service = %+v", got)
	}
}
