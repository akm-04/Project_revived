package httpedge

import (
	"bytes"
	"context"
	"log"
	"net/http"
	"strings"
	"testing"
	"time"

	"gxb.local/backend/v2/internal/foundation/observability"
)

// T0080: the stock edge keeps a per-row latency in the request journal but wrote
// no line naming a slow MID. One line per request over 200 ms, on both the
// journalled and the journal-less composition.
func TestSlowRequestLogsMidAndDuration(t *testing.T) {
	cases := []struct {
		name    string
		journal observability.RequestJournal
	}{
		{name: "without journal"},
		{name: "with journal", journal: &capturedJournal{}},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			var captured bytes.Buffer
			previous := log.Writer()
			log.SetOutput(&captured)
			defer log.SetOutput(previous)
			handler := journalHandler(t, testCase.journal, func(context.Context, DispatchRequest) Response {
				time.Sleep(250 * time.Millisecond)
				return Response{HTTPStatus: http.StatusOK, Body: map[string]any{"error_code": 0}}
			})
			post(handler, "{\"mid\":18}")
			if !strings.Contains(captured.String(), "slow_request mid=18 duration_ms=") {
				t.Fatalf("slow request was not logged: %q", captured.String())
			}
		})
	}
}

func TestFastRequestLogsNoSlowLine(t *testing.T) {
	var captured bytes.Buffer
	previous := log.Writer()
	log.SetOutput(&captured)
	defer log.SetOutput(previous)
	handler := journalHandler(t, nil, func(context.Context, DispatchRequest) Response {
		return Response{HTTPStatus: http.StatusOK, Body: map[string]any{"error_code": 0}}
	})
	post(handler, "{\"mid\":18}")
	if strings.Contains(captured.String(), "slow_request") {
		t.Fatalf("a fast request logged a slow line: %q", captured.String())
	}
}
