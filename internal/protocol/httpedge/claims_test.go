package httpedge

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"
)

func TestIntegerRegionClaimReachesTheEnvelope(t *testing.T) {
	for _, payload := range []string{`{"mid":18,"token":"bearer","region":1}`, `{"mid":18,"token":"bearer","region":"1"}`} {
		var region int64
		handler := journalHandler(t, nil, func(_ context.Context, req DispatchRequest) Response {
			region = req.Envelope.Claims.Region
			return Response{HTTPStatus: http.StatusOK, Body: map[string]any{}}
		})
		if code := post(handler, payload).Code; code != http.StatusOK {
			t.Fatalf("payload=%s status=%d want 200", payload, code)
		}
		if region != 1 {
			t.Fatalf("payload=%s region=%d want 1", payload, region)
		}
	}
}

func TestInvalidRegionClaimIsMalformed(t *testing.T) {
	for _, payload := range []string{
		`{"mid":18,"token":"bearer","region":1.5}`,
		`{"mid":18,"token":"bearer","region":"1.5"}`,
		`{"mid":18,"token":"bearer","region":true}`,
		`{"mid":18,"token":"bearer","region":[]}`,
		`{"mid":18,"token":"bearer","region":{}}`,
	} {
		handler := journalHandler(t, nil, func(context.Context, DispatchRequest) Response {
			t.Fatal("an invalid region claim reached the dispatcher")
			return Response{}
		})
		recorder := post(handler, payload)
		if recorder.Code != http.StatusBadRequest {
			t.Fatalf("payload=%s status=%d body=%s want 400", payload, recorder.Code, recorder.Body)
		}
		var body map[string]any
		if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
			t.Fatal(err)
		}
		if body["error_code"] != float64(edgeRefusalCode) || body["error"] != "bad_request" {
			t.Fatalf("payload=%s body=%#v", payload, body)
		}
	}
}
