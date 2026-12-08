package stockruntime

import (
	"context"
	"errors"
	"net/http"
	"testing"
	"time"

	appcombat "gxb.local/backend/v2/internal/application/combat"
	d "gxb.local/backend/v2/internal/domain/combat"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/protocol/httpedge"
	"gxb.local/backend/v2/internal/protocol/replyconformance"
	"gxb.local/backend/v2/internal/protocol/wire"
)

// MID 9903 is the harness's own OTA wire, but it still crosses the production
// dispatcher: the tests prove the account gate and every refusal class the
// stock 9901 dispatcher has, not only the decoder's own table.

type clientBenchFakeService struct {
	state    appcombat.ClientUploadState
	err      error
	mismatch bool
	chunkErr error
	calls    int
	got      d.BenchUpload
	chunks   []d.BenchReportChunk
}

func (service *clientBenchFakeService) RecordForActor(_ context.Context, _ identity.ActorContext, upload d.BenchUpload) (appcombat.ClientUploadState, error) {
	service.calls++
	service.got = upload
	return service.state, service.err
}

func (service *clientBenchFakeService) ReportDiffForActor(_ context.Context, _ identity.ActorContext, _ d.BenchUpload) (d.BenchReportDiff, bool) {
	return d.BenchReportDiff{}, service.mismatch
}

func (service *clientBenchFakeService) RecordMismatchForActor(_ context.Context, _ identity.ActorContext, _ d.BenchUpload) (bool, error) {
	return service.mismatch, nil
}

func (service *clientBenchFakeService) RecordReportChunkForActor(_ context.Context, _ identity.ActorContext, chunk d.BenchReportChunk) error {
	service.chunks = append(service.chunks, chunk)
	return service.chunkErr
}

func clientBenchTestActor(t *testing.T) identity.ActorContext {
	t.Helper()
	account, err := identity.AccountIDFrom(clientBattleTestUUID(t, "bbbbbbbb-2222-4222-8222-bbbbbbbbbbbb"))
	if err != nil {
		t.Fatal(err)
	}
	contextID, err := identity.ContextIDFrom(clientBattleTestUUID(t, "cccccccc-3333-4333-8333-cccccccccccc"))
	if err != nil {
		t.Fatal(err)
	}
	return identity.ActorContext{AccountID: account, PlayerID: 77, ContextID: contextID, LogicalServerID: 3}
}

func clientBenchDispatch(dispatcher ClientBenchUploadDispatcher, payload []byte, token string) httpedge.Response {
	return dispatcher.Dispatch(context.Background(), httpedge.DispatchRequest{
		Envelope:   wire.RequestEnvelope{MID: 9903, ReceivedAt: time.Now().UTC(), Claims: wire.CredentialClaims{Token: token, Region: 3}},
		RawPayload: payload,
	})
}

func TestClientBenchUploadDispatcherDecodesAndAcknowledges(t *testing.T) {
	service := &clientBenchFakeService{state: appcombat.ClientUploadStored}
	dispatcher := ClientBenchUploadDispatcher{Authority: clientBattleFakeAuthority{actor: clientBenchTestActor(t)}, Service: service}
	response := clientBenchDispatch(dispatcher, clientBenchUploadedPayload(t, nil), "bearer")
	if response.HTTPStatus != http.StatusOK || response.Body["state"] != "STORED" {
		t.Fatalf("response=%d %#v", response.HTTPStatus, response.Body)
	}
	replyconformance.Check(t, 9903, response.Body)
	if service.calls != 1 || service.got.BenchID != clientBenchTestID || service.got.JobIndex != 7 {
		t.Fatalf("service got %+v after %d calls", service.got, service.calls)
	}
}

func TestClientBenchUploadDispatcherRefusals(t *testing.T) {
	actor := clientBenchTestActor(t)
	cases := []struct {
		name   string
		err    error
		status int
		symbol string
	}{
		{"foreign account", d.ErrBenchForbidden, http.StatusForbidden, clientBenchForbidden},
		{"unknown run", d.ErrBenchUnknownRun, http.StatusConflict, clientBenchUnknown},
		{"unknown job", d.ErrBenchJobUnknown, http.StatusBadRequest, clientBenchInvalid},
		{"invalid request", d.ErrBenchInvalidRequest, http.StatusBadRequest, clientBenchInvalid},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			service := &clientBenchFakeService{err: testCase.err}
			dispatcher := ClientBenchUploadDispatcher{Authority: clientBattleFakeAuthority{actor: actor}, Service: service}
			response := clientBenchDispatch(dispatcher, clientBenchUploadedPayload(t, nil), "bearer")
			if response.HTTPStatus != testCase.status {
				t.Fatalf("status=%d want=%d body=%#v", response.HTTPStatus, testCase.status, response.Body)
			}
			if response.Body["error"] != testCase.symbol || response.Body["error_code"] != unprovenRefusalCode || response.Body["error_msg"] != "" {
				t.Fatalf("body=%#v", response.Body)
			}
			if !errors.Is(response.Cause, testCase.err) {
				t.Fatalf("refusal cause=%v want %v", response.Cause, testCase.err)
			}
		})
	}
}

func TestClientBenchUploadDispatcherRejectsADecodeFailure(t *testing.T) {
	service := &clientBenchFakeService{state: appcombat.ClientUploadStored}
	dispatcher := ClientBenchUploadDispatcher{Authority: clientBattleFakeAuthority{actor: clientBenchTestActor(t)}, Service: service}
	response := clientBenchDispatch(dispatcher, []byte(`{"mid":9903,"bench_id":123}`), "bearer")
	if response.HTTPStatus != http.StatusBadRequest || response.Body["error"] != clientBenchInvalid {
		t.Fatalf("response=%d %#v", response.HTTPStatus, response.Body)
	}
	if service.calls != 0 {
		t.Fatal("the service saw an invalid upload")
	}
}

func TestClientBenchUploadDispatcherAuthAndCollaborators(t *testing.T) {
	actor := clientBenchTestActor(t)
	service := &clientBenchFakeService{state: appcombat.ClientUploadStored}
	payload := clientBenchUploadedPayload(t, nil)

	noToken := clientBenchDispatch(ClientBenchUploadDispatcher{Authority: clientBattleFakeAuthority{actor: actor}, Service: service}, payload, "")
	if noToken.HTTPStatus != http.StatusUnauthorized || noToken.Body["error_code"] != sessionFailureCode {
		t.Fatalf("empty token response=%d %#v", noToken.HTTPStatus, noToken.Body)
	}
	noService := clientBenchDispatch(ClientBenchUploadDispatcher{Authority: clientBattleFakeAuthority{actor: actor}}, payload, "bearer")
	if noService.HTTPStatus != http.StatusInternalServerError {
		t.Fatalf("nil service response=%d %#v", noService.HTTPStatus, noService.Body)
	}
	unknownState := &clientBenchFakeService{state: ""}
	badState := clientBenchDispatch(ClientBenchUploadDispatcher{Authority: clientBattleFakeAuthority{actor: actor}, Service: unknownState}, payload, "bearer")
	if badState.HTTPStatus != http.StatusInternalServerError {
		t.Fatalf("empty state response=%d %#v", badState.HTTPStatus, badState.Body)
	}
}

func TestClientBenchUploadServiceErrorsAreNotRefusals(t *testing.T) {
	service := &clientBenchFakeService{err: errors.New("database down")}
	dispatcher := ClientBenchUploadDispatcher{Authority: clientBattleFakeAuthority{actor: clientBenchTestActor(t)}, Service: service}
	response := clientBenchDispatch(dispatcher, clientBenchUploadedPayload(t, nil), "bearer")
	if response.HTTPStatus != http.StatusInternalServerError || response.Body["error_code"] != unprovenRefusalCode {
		t.Fatalf("response=%d %#v", response.HTTPStatus, response.Body)
	}
}

func TestClientBenchUploadDispatcherRequestsTheReportOnMismatch(t *testing.T) {
	service := &clientBenchFakeService{state: appcombat.ClientUploadStored, mismatch: true}
	dispatcher := ClientBenchUploadDispatcher{Authority: clientBattleFakeAuthority{actor: clientBenchTestActor(t)}, Service: service}
	response := clientBenchDispatch(dispatcher, clientBenchUploadedPayload(t, nil), "bearer")
	if response.HTTPStatus != http.StatusOK || response.Body["state"] != "STORED" {
		t.Fatalf("response=%d %#v", response.HTTPStatus, response.Body)
	}
	requested, ok := response.Body["report_requested"].([]int)
	if !ok || len(requested) != 1 || requested[0] != 7 {
		t.Fatalf("report_requested %#v", response.Body["report_requested"])
	}
	replyconformance.Check(t, 9903, response.Body)
}

func TestClientBenchUploadDispatcherStoresAReportChunk(t *testing.T) {
	service := &clientBenchFakeService{state: appcombat.ClientUploadStored}
	dispatcher := ClientBenchUploadDispatcher{Authority: clientBattleFakeAuthority{actor: clientBenchTestActor(t)}, Service: service}
	response := clientBenchDispatch(dispatcher, clientBenchReportPayload(t, nil), "bearer")
	if response.HTTPStatus != http.StatusOK || response.Body["state"] != "STORED" {
		t.Fatalf("response=%d %#v", response.HTTPStatus, response.Body)
	}
	if len(service.chunks) != 1 || service.chunks[0].JobIndex != 7 || service.calls != 0 {
		t.Fatalf("chunks %+v result calls %d", service.chunks, service.calls)
	}
	replyconformance.Check(t, 9903, response.Body)
	malformed := clientBenchDispatch(dispatcher, clientBenchReportPayload(t, func(fields map[string]any) { fields["report_data"] = "" }), "bearer")
	if malformed.HTTPStatus != http.StatusBadRequest || malformed.Body["error"] != clientBenchInvalid {
		t.Fatalf("malformed report response=%d %#v", malformed.HTTPStatus, malformed.Body)
	}
}
