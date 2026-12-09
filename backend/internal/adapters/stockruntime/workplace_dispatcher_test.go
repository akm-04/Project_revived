package stockruntime

import (
	"context"
	"encoding/json"
	"fmt"
	app "gxb.local/backend/v2/internal/application/workplace"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/receipt"
	"net/http"
	"testing"
)

type workplaceProbe struct {
	WorkplacePort
	calls      int
	buySPCalls int
}

func (p *workplaceProbe) Dispatch(_ context.Context, _ identity.ActorContext, q app.Dispatch, _ operation.Context) (map[string]any, error) {
	p.calls++
	return map[string]any{"partners": q.Partners}, nil
}

func (p *workplaceProbe) BuySP(context.Context, identity.ActorContext, operation.Context) (map[string]any, error) {
	p.buySPCalls++
	return map[string]any{"sp": int64(60), "sp_last_refresh_time": int64(0), "refresh_sp_times": int64(1)}, nil
}
func TestWorkplaceOwnedIdentityBoundary(t *testing.T) {
	p := &workplaceProbe{}
	d := WorkplaceDispatcher{Authority: httpAuthority{actorForHTTP(t)}, Service: p}
	for _, tc := range []struct {
		name   string
		ids    any
		status int
	}{
		{"owned_ids", []any{json.Number("12000"), int64(9007199254740991)}, 200},
		{"duplicate", []any{12000, 12000}, 400},
		{"zero", []any{0}, 400},
		{"fraction", []any{1.5}, 400},
		{"too_large", []any{json.Number("9007199254740992")}, 400},
		{"string", []any{"12000"}, 400},
		{"empty", []any{}, 400},
		{"map", map[string]any{}, 400},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := d.Dispatch(context.Background(), heroReq(t, 531, map[string]any{"partners": tc.ids, "team_id": 2, "treasure_type": 2001, "sp_num": 10}))
			if r.HTTPStatus != tc.status {
				t.Fatal(r)
			}
		})
	}
	if p.calls != 1 {
		t.Fatal("bad identities reached owner", p.calls)
	}
	if workplaceFailure(&receipt.ConflictError{}).HTTPStatus != http.StatusConflict {
		t.Fatal("receipt conflict must be D5's stale-state refusal")
	}
}

func TestWorkplaceBuySPRoutesMID529(t *testing.T) {
	p := &workplaceProbe{}
	d := WorkplaceDispatcher{Authority: httpAuthority{actorForHTTP(t)}, Service: p}
	ok := d.Dispatch(context.Background(), heroReq(t, 529, map[string]any{}))
	if ok.HTTPStatus != http.StatusOK || p.buySPCalls != 1 || fmt.Sprint(ok.Body["refresh_sp_times"]) != "1" {
		t.Fatalf("empty body must reach BuySP: %v calls=%d", ok, p.buySPCalls)
	}
	if bad := d.Dispatch(context.Background(), heroReq(t, 529, map[string]any{"sp_num": 10})); bad.HTTPStatus != http.StatusBadRequest {
		t.Fatal("529 rejects params the stock sender never sends", bad)
	}
	if p.buySPCalls != 1 {
		t.Fatal("rejected body reached the owner")
	}
}
