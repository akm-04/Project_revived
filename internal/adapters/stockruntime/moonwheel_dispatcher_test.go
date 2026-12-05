package stockruntime

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	appevents "gxb.local/backend/v2/internal/application/events"
	app "gxb.local/backend/v2/internal/application/events/moonwheel"
	d "gxb.local/backend/v2/internal/domain/events/moonwheel"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/protocol/replyconformance"
)

type moonWheelFake struct {
	request app.SummonRequest
	calls   int
	err     error
}

func (f *moonWheelFake) Summon(_ context.Context, _ identity.ActorContext, request app.SummonRequest, _ operation.Context) (map[string]any, error) {
	f.calls++
	f.request = request
	if f.err != nil {
		return nil, f.err
	}
	return map[string]any{
		"awards":            []any{},
		"free_summon_times": int64(0),
		"lucky_star":        int64(0),
		"normal":            int64(200),
		"summon_times":      int64(1),
		"super":             int64(0),
	}, nil
}

func TestMoonWheelDispatcherSummon(t *testing.T) {
	now := time.Unix(1_700_000_100, 0).UTC()
	service := &moonWheelFake{}
	dispatcher := MoonWheelDispatcher{Authority: httpAuthority{actorForHTTP(t)}, Service: service}
	got := dispatcher.Dispatch(context.Background(), i5Req(1554, map[string]any{
		"summon_type": json.Number("23"), "summon_index": json.Number("2"),
	}, now))
	if got.HTTPStatus != 200 {
		t.Fatalf("summon = %+v", got)
	}
	replyconformance.Check(t, 1554, got.Body)
	if service.calls != 1 || service.request.SummonType != 23 || service.request.SummonIndex != 2 {
		t.Fatalf("request = %+v calls=%d", service.request, service.calls)
	}
}

func TestMoonWheelDispatcherRefusesMalformed(t *testing.T) {
	now := time.Unix(1_700_000_100, 0).UTC()
	service := &moonWheelFake{}
	dispatcher := MoonWheelDispatcher{Authority: httpAuthority{actorForHTTP(t)}, Service: service}
	cases := []struct {
		name   string
		params map[string]any
	}{
		{"missing index", map[string]any{"summon_type": json.Number("23")}},
		{"missing type", map[string]any{"summon_index": json.Number("2")}},
		{"extra parameter", map[string]any{"summon_type": json.Number("23"), "summon_index": json.Number("2"), "other": json.Number("1")}},
		{"non integer", map[string]any{"summon_type": "23", "summon_index": json.Number("2")}},
	}
	for _, test := range cases {
		got := dispatcher.Dispatch(context.Background(), i5Req(1554, test.params, now))
		if got.HTTPStatus != 400 {
			t.Fatalf("%s = %+v", test.name, got)
		}
	}
	if service.calls != 0 {
		t.Fatalf("malformed request reached the service %d times", service.calls)
	}
}

func TestMoonWheelDispatcherFailureMapping(t *testing.T) {
	now := time.Unix(1_700_000_100, 0).UTC()
	cases := map[error]int{
		d.ErrInvalid:                400,
		appevents.ErrClaimMalformed: 400,
		appevents.ErrClaimRejected:  409,
		appevents.ErrUnavailable:    503,
	}
	for err, status := range cases {
		service := &moonWheelFake{err: err}
		dispatcher := MoonWheelDispatcher{Authority: httpAuthority{actorForHTTP(t)}, Service: service}
		got := dispatcher.Dispatch(context.Background(), i5Req(1554, map[string]any{
			"summon_type": json.Number("23"), "summon_index": json.Number("3"),
		}, now))
		if got.HTTPStatus != status {
			t.Fatalf("%v = %+v, want %d", err, got, status)
		}
	}
}
