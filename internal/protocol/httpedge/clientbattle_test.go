package httpedge

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"testing"

	"gxb.local/backend/v2/internal/foundation/clientbattle"
)

func TestHandlerCarriesEveryRawBattleHeaderValue(t *testing.T) {
	var carried clientbattle.Request
	seen := false
	router := NewRouter()
	if err := router.Register(18, DispatcherFunc(func(ctx context.Context, _ DispatchRequest) Response {
		carried, seen = clientbattle.FromContext(ctx)
		return Response{HTTPStatus: http.StatusOK, Body: map[string]any{"regions": []any{}}}
	})); err != nil {
		t.Fatal(err)
	}
	handler := conformanceHandler(t, router, &countingMetrics{}, nil)

	request := httptest.NewRequest(http.MethodPost, "/", strings.NewReader("payload="+url.QueryEscape(`{"mid":18}`)))
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	request.Header.Add(clientbattle.HeaderName, "GXB_CLIENT_ENGINE_V1;first")
	request.Header.Add(clientbattle.HeaderName, "GXB_CLIENT_ENGINE_V2;second")
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)

	if response.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", response.Code)
	}
	if !seen {
		t.Fatal("the dispatcher received no battle carriage")
	}
	want := []string{"GXB_CLIENT_ENGINE_V1;first", "GXB_CLIENT_ENGINE_V2;second"}
	if !reflect.DeepEqual(carried.HeaderValues, want) {
		t.Fatalf("header values = %#v, want %#v", carried.HeaderValues, want)
	}
	if carried.DeviceID != "" {
		t.Fatalf("device id = %q, want empty: the stock edge attributes no device", carried.DeviceID)
	}
}

func TestHandlerCarriesAnEmptyDeclarationWhenNoHeaderIsSent(t *testing.T) {
	var carried clientbattle.Request
	seen := false
	router := NewRouter()
	if err := router.Register(18, DispatcherFunc(func(ctx context.Context, _ DispatchRequest) Response {
		carried, seen = clientbattle.FromContext(ctx)
		return Response{HTTPStatus: http.StatusOK, Body: map[string]any{"regions": []any{}}}
	})); err != nil {
		t.Fatal(err)
	}
	handler := conformanceHandler(t, router, &countingMetrics{}, nil)
	post(handler, `{"mid":18}`)

	if !seen {
		t.Fatal("the dispatcher received no battle carriage")
	}
	if len(carried.HeaderValues) != 0 {
		t.Fatalf("header values = %#v, want none", carried.HeaderValues)
	}
}
