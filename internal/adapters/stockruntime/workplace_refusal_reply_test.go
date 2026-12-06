package stockruntime

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	app "gxb.local/backend/v2/internal/application/workplace"
	"gxb.local/backend/v2/internal/domain/identity"
	d "gxb.local/backend/v2/internal/domain/workplace"
	"gxb.local/backend/v2/internal/foundation/operation"
)

type workplaceRefusalProbe struct {
	WorkplacePort
	err error
}

func (p workplaceRefusalProbe) Dispatch(context.Context, identity.ActorContext, app.Dispatch, operation.Context) (map[string]any, error) {
	return nil, p.err
}

// TestWorkplaceRefusalCauseKeepsReplyBytes proves a wrapped refusal still
// answers the stock 409/35028 body byte for byte while the journal cause names
// the failed check.
func TestWorkplaceRefusalCauseKeepsReplyBytes(t *testing.T) {
	request := heroReq(t, 531, map[string]any{"partners": []any{10024}, "team_id": 1, "treasure_type": 2001, "sp_num": 10})
	bare := WorkplaceDispatcher{Authority: httpAuthority{actorForHTTP(t)}, Service: workplaceRefusalProbe{err: d.ErrRefused}}.Dispatch(context.Background(), request)
	wrapped := WorkplaceDispatcher{Authority: httpAuthority{actorForHTTP(t)}, Service: workplaceRefusalProbe{err: fmt.Errorf("%w: partner 10024 busy in slot 3", d.ErrRefused)}}.Dispatch(context.Background(), request)
	if bare.HTTPStatus != http.StatusConflict || wrapped.HTTPStatus != http.StatusConflict {
		t.Fatalf("status bare=%d wrapped=%d", bare.HTTPStatus, wrapped.HTTPStatus)
	}
	bareBody, err := json.Marshal(bare.Body)
	if err != nil {
		t.Fatal(err)
	}
	wrappedBody, err := json.Marshal(wrapped.Body)
	if err != nil {
		t.Fatal(err)
	}
	if string(bareBody) != string(wrappedBody) {
		t.Fatalf("wrapping changed the reply: bare=%s wrapped=%s", bareBody, wrappedBody)
	}
	if string(wrappedBody) != `{"error_code":35028,"error_msg":""}` {
		t.Fatalf("refusal body changed: %s", wrappedBody)
	}
	if wrapped.Cause == nil || !strings.Contains(wrapped.Cause.Error(), "partner 10024 busy in slot 3") {
		t.Fatalf("journal cause lost the failed check: %v", wrapped.Cause)
	}
}
