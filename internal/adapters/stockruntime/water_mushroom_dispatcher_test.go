package stockruntime

import (
	"context"
	"net/http"
	"slices"
	"testing"
	"time"

	appevents "gxb.local/backend/v2/internal/application/events"
	d "gxb.local/backend/v2/internal/domain/events/smallmonthcard"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/protocol/replyconformance"
)

type fakeWaterMushroomPort struct {
	body  map[string]any
	err   error
	calls int
}

func (p *fakeWaterMushroomPort) Water(context.Context, identity.ActorContext, operation.Context) (map[string]any, error) {
	p.calls++
	return p.body, p.err
}

func TestWaterMushroomDispatcherServesTheDetails(t *testing.T) {
	now := time.Unix(100, 0).UTC()
	port := &fakeWaterMushroomPort{body: map[string]any{
		"step": int64(1), "grow_day": int64(1), "day_count": int64(1), "is_login": int64(1), "is_awarded": int64(0),
	}}
	dispatcher := WaterMushroomDispatcher{Authority: httpAuthority{actor: actorForHTTP(t)}, Service: port}
	response := dispatcher.Dispatch(context.Background(), env(1888, nil, now))
	if response.HTTPStatus != http.StatusOK || port.calls != 1 {
		t.Fatalf("status=%d calls=%d body=%#v", response.HTTPStatus, port.calls, response.Body)
	}
	if response.Body["step"] != int64(1) || response.Body["grow_day"] != int64(1) {
		t.Fatalf("body = %#v", response.Body)
	}
	replyconformance.Check(t, 1888, response.Body)
	if slices.Contains(InactiveModeMIDs, 1888) {
		t.Fatal("MID 1888 is still listed as inactive")
	}
}

func TestWaterMushroomDispatcherRefusals(t *testing.T) {
	now := time.Unix(100, 0).UTC()
	refused := &fakeWaterMushroomPort{err: appevents.ErrClaimRejected}
	response := (WaterMushroomDispatcher{Authority: httpAuthority{actor: actorForHTTP(t)}, Service: refused}).
		Dispatch(context.Background(), env(1888, nil, now))
	if response.HTTPStatus != http.StatusConflict || response.Body["error_code"] != unprovenRefusalCode {
		t.Fatalf("status=%d body=%#v", response.HTTPStatus, response.Body)
	}

	invalid := &fakeWaterMushroomPort{err: d.ErrInvalid}
	response = (WaterMushroomDispatcher{Authority: httpAuthority{actor: actorForHTTP(t)}, Service: invalid}).
		Dispatch(context.Background(), env(1888, nil, now))
	if response.HTTPStatus != http.StatusBadRequest {
		t.Fatalf("status=%d body=%#v", response.HTTPStatus, response.Body)
	}

	missing := &fakeWaterMushroomPort{}
	response = (WaterMushroomDispatcher{Authority: httpAuthority{actor: actorForHTTP(t)}}).
		Dispatch(context.Background(), env(1888, nil, now))
	if response.HTTPStatus != http.StatusInternalServerError || missing.calls != 0 {
		t.Fatalf("nil service status=%d body=%#v", response.HTTPStatus, response.Body)
	}

	request := env(1888, nil, now)
	request.Envelope.Params["unexpected"] = int64(1)
	response = (WaterMushroomDispatcher{Authority: httpAuthority{actor: actorForHTTP(t)}, Service: refused}).Dispatch(context.Background(), request)
	if response.HTTPStatus != http.StatusBadRequest {
		t.Fatalf("unexpected param status=%d body=%#v", response.HTTPStatus, response.Body)
	}
}
