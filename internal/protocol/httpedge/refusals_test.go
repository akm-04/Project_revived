package httpedge

import (
	"context"
	"testing"
	"time"
)

type recordingRefusals struct{ at []time.Time }

func (recorder *recordingRefusals) ObserveAdmissionRefusal(at time.Time) {
	recorder.at = append(recorder.at, at)
}

func TestAdmissionRefusalIsObservedWithoutChangingTheRefusal(t *testing.T) {
	refusals := &recordingRefusals{}
	handler := queueTestHandler(t, mustAdmission(t, 4), fixedQueueWait(2*time.Second), time.Second, func(context.Context, DispatchRequest) Response {
		t.Fatal("a refused request reached the dispatcher")
		return Response{}
	})
	handler.Refusals = refusals
	assertCodedTransient(t, post(handler, `{"mid":18}`))
	if len(refusals.at) != 1 {
		t.Fatalf("observed refusals=%d want 1", len(refusals.at))
	}
	if refusals.at[0].IsZero() {
		t.Fatal("observed refusal has no timestamp")
	}
}

func TestNoObserverLeavesTheRefusalUnchanged(t *testing.T) {
	handler := queueTestHandler(t, mustAdmission(t, 4), fixedQueueWait(2*time.Second), time.Second, func(context.Context, DispatchRequest) Response {
		t.Fatal("a refused request reached the dispatcher")
		return Response{}
	})
	assertCodedTransient(t, post(handler, `{"mid":18}`))
}
