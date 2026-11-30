package stockruntime

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/domain/objective"
	"gxb.local/backend/v2/internal/foundation/operation"
)

type awakeningWishWireFake struct {
	calls  int
	action string
	id     int64
	kind   int64
	err    error
}

func (f *awakeningWishWireFake) ReadAwakening(context.Context, identity.ActorContext, operation.Context) (map[string]any, error) {
	f.calls++
	return map[string]any{"mission_list": []any{}}, nil
}

func (f *awakeningWishWireFake) ChangeAwakening(_ context.Context, _ identity.ActorContext, action string, id, kind int64, _ operation.Context) (map[string]any, error) {
	f.calls++
	f.action, f.id, f.kind = action, id, kind
	if f.err != nil {
		return nil, f.err
	}
	return map[string]any{"item_id": int64(50001321), "item_num": int64(1)}, nil
}

func (f *awakeningWishWireFake) ClaimAwakening(_ context.Context, _ identity.ActorContext, id int64, _ operation.Context) (map[string]any, bool, error) {
	f.calls++
	return map[string]any{"awakening_claim": id}, id == 1001001, nil
}

func TestAwakeningWishRefusalMapsToD5Conflict(t *testing.T) {
	fake := &awakeningWishWireFake{err: objective.ErrAwakeningRefused}
	dispatcher := I5Dispatcher{Authority: httpAuthority{actorForHTTP(t)}, Service: &i5WireFake{}, Awakening: fake}
	response := dispatcher.Dispatch(context.Background(), i5Req(171, map[string]any{"item_num": json.Number("1")}, time.Unix(703, 0).UTC()))
	if response.HTTPStatus != http.StatusConflict {
		t.Fatalf("status = %d, want %d: %+v", response.HTTPStatus, http.StatusConflict, response)
	}
	if response.Body["error_code"] != int64(35028) || response.Body["error_msg"] != "" {
		t.Fatalf("refusal body = %#v, want error_code 35028 and empty error_msg", response.Body)
	}
	if len(response.Body) != 2 {
		t.Fatalf("refusal body = %#v, want only error_code and error_msg", response.Body)
	}
	for _, field := range []string{"item_id", "item_num", "error"} {
		if _, present := response.Body[field]; present {
			t.Fatalf("refusal body carries %q: %#v", field, response.Body)
		}
	}
	if fake.calls != 1 || fake.action != "wish" || fake.id != 0 || fake.kind != 0 {
		t.Fatalf("owner call = %d %q %d %d, want one wish(0,0)", fake.calls, fake.action, fake.id, fake.kind)
	}
}

func TestAwakeningWishRejectsMissingAndExtraFields(t *testing.T) {
	cases := []struct {
		name   string
		params map[string]any
	}{
		{name: "missing item_num"},
		{name: "extra field", params: map[string]any{"item_num": json.Number("1"), "mission_id": json.Number("1041001")}},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			fake := &awakeningWishWireFake{}
			dispatcher := I5Dispatcher{Authority: httpAuthority{actorForHTTP(t)}, Service: &i5WireFake{}, Awakening: fake}
			response := dispatcher.Dispatch(context.Background(), i5Req(171, testCase.params, time.Unix(703, 0).UTC()))
			if response.HTTPStatus != http.StatusBadRequest {
				t.Fatalf("status = %d, want %d: %+v", response.HTTPStatus, http.StatusBadRequest, response)
			}
			if response.Body["error"] != "i5_invalid_parameter" {
				t.Fatalf("malformed body = %#v", response.Body)
			}
			if fake.calls != 0 {
				t.Fatalf("malformed request reached owner %d times", fake.calls)
			}
		})
	}
}
