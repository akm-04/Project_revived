package stockruntime

import (
	"bytes"
	"compress/zlib"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	appcombat "gxb.local/backend/v2/internal/application/combat"
	d "gxb.local/backend/v2/internal/domain/combat"
	"gxb.local/backend/v2/internal/domain/combat/replayschema"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/ids"
	"gxb.local/backend/v2/internal/protocol/httpedge"
	"gxb.local/backend/v2/internal/protocol/limits"
	"gxb.local/backend/v2/internal/protocol/wire"
)

const (
	clientBattleTestAttempt = "12345678-1234-4234-9234-123456789abc"
	clientBattleTestCorpus  = "abcdef0123456789abcdef0123456789abcdef0123456789abcdef0123456789"
	clientBattleTestABI     = "GXB_CLIENT_ENGINE_V1"
	clientBattleTestReport  = `{"fighter":{"partner_id":1}}`
)

func clientBattleTestActor(t *testing.T) identity.ActorContext {
	t.Helper()
	player := identity.PlayerID(77)
	contextID, err := identity.ContextIDFrom(clientBattleTestUUID(t, "aaaaaaaa-1111-4111-8111-aaaaaaaaaaaa"))
	if err != nil {
		t.Fatal(err)
	}
	return identity.ActorContext{PlayerID: player, ContextID: contextID, LogicalServerID: 3}
}

func clientBattleTestUUID(t *testing.T, text string) ids.UUID {
	t.Helper()
	id, err := ids.ParseUUID(text)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func clientBattleUploadFields() map[string]any {
	return map[string]any{
		"mid": 9901, "token": "bearer", "region": 3, "v_": "1.0", "app_v": "1.0", "platform": 2,
		"attempt_id": clientBattleTestAttempt, "engine_abi": clientBattleTestABI, "corpus_id": clientBattleTestCorpus,
		"engine_ms": 250, "result": "UPLOADED",
		"outcome": map[string]any{"star": 1, "timed_out": false, "frames": 900, "report_error": false},
		"report":  json.RawMessage(clientBattleTestReport), "draws": 7, "reseeds": 1,
	}
}

func clientBattleUploadedPayload(t *testing.T, mutate func(map[string]any)) []byte {
	t.Helper()
	fields := clientBattleUploadFields()
	if mutate != nil {
		mutate(fields)
	}
	raw, err := json.Marshal(fields)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func clientBattleDeclinedPayload(t *testing.T, mutate func(map[string]any)) []byte {
	t.Helper()
	fields := clientBattleUploadFields()
	delete(fields, "outcome")
	delete(fields, "report")
	delete(fields, "draws")
	delete(fields, "reseeds")
	fields["result"] = "DECLINED"
	fields["decline_reason"] = "TIMEOUT"
	if mutate != nil {
		mutate(fields)
	}
	raw, err := json.Marshal(fields)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func TestDecodeClientUploadTaggedUnion(t *testing.T) {
	valid := clientBattleUploadedPayload(t, nil)
	upload, err := decodeClientUpload(valid)
	if err != nil {
		t.Fatalf("valid upload refused: %v", err)
	}
	if upload.Result != appcombat.ClientUploadUploaded || upload.Outcome.Star != 1 || upload.Outcome.Frames != 900 ||
		upload.Draws != 7 || upload.Reseeds != 1 || string(upload.Report) != clientBattleTestReport ||
		upload.EngineMS != 250 || upload.EngineABI != clientBattleTestABI || upload.CorpusID != clientBattleTestCorpus {
		t.Fatalf("decoded upload %+v", upload)
	}
	if upload.AttemptID.String() != clientBattleTestAttempt {
		t.Fatalf("attempt %s", upload.AttemptID)
	}

	for _, reason := range []d.DeclineReason{d.DeclineTimeout, d.DeclineMemory, d.DeclineSelfTest, d.DeclineLoadError, d.DeclineRuntimeError, d.DeclineStreamArgument} {
		payload := clientBattleDeclinedPayload(t, func(fields map[string]any) { fields["decline_reason"] = string(reason) })
		decoded, err := decodeClientUpload(payload)
		if err != nil || decoded.Result != appcombat.ClientUploadDeclined || decoded.DeclineReason != reason {
			t.Fatalf("decline %s: upload=%+v err=%v", reason, decoded, err)
		}
	}
}

func TestDecodeClientUploadPreservesRawReportBytes(t *testing.T) {
	raw := "{\n  \"fighter\": {}\n}"
	payload := strings.Replace(string(clientBattleUploadedPayload(t, nil)), clientBattleTestReport, raw, 1)
	upload, err := decodeClientUpload([]byte(payload))
	if err != nil {
		t.Fatalf("whitespace report refused: %v", err)
	}
	if string(upload.Report) != raw {
		t.Fatalf("report bytes moved: %q want %q", upload.Report, raw)
	}
}

// The OTA overlay sends the report as the JSON text inside a string
// (overlay.lua gxbBattleUploadBody), so the decoder must accept exactly that.
func TestDecodeClientUploadAcceptsOverlayStringReport(t *testing.T) {
	const report = `{"winner":1,"log":[]}`
	payload := clientBattleUploadedPayload(t, func(fields map[string]any) { fields["report"] = report })
	upload, err := decodeClientUpload(payload)
	if err != nil {
		t.Fatalf("string report refused: %v", err)
	}
	if string(upload.Report) != report {
		t.Fatalf("report bytes %q want %q", upload.Report, report)
	}
}

func TestDecodeClientUploadRejectsBadStringReport(t *testing.T) {
	overBudget := `{"log":[` + strings.Repeat("0,", replayschema.NodeBudget()) + `0]}`
	cases := []struct {
		name   string
		report string
	}{
		{"number", `123`},
		{"array", `[1,2]`},
		{"invalid json", `{"winner":1`},
		{"duplicate keys", `{"winner":1,"winner":2}`},
		{"trailing data", `{"winner":1}{"winner":2}`},
		{"over the node budget", overBudget},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			payload := clientBattleUploadedPayload(t, func(fields map[string]any) { fields["report"] = testCase.report })
			if _, err := decodeClientUpload(payload); err == nil {
				t.Fatal("accepted an invalid string report")
			}
		})
	}
}

func TestDecodeClientUploadBounds(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(map[string]any)
		accept bool
	}{
		{"engine ms minimum", func(fields map[string]any) { fields["engine_ms"] = 0 }, true},
		{"engine ms maximum", func(fields map[string]any) { fields["engine_ms"] = 600000 }, true},
		{"engine ms negative", func(fields map[string]any) { fields["engine_ms"] = -1 }, false},
		{"engine ms over", func(fields map[string]any) { fields["engine_ms"] = 600001 }, false},
		{"star minimum", func(fields map[string]any) { fields["outcome"].(map[string]any)["star"] = 0 }, true},
		{"star maximum", func(fields map[string]any) { fields["outcome"].(map[string]any)["star"] = 3 }, true},
		{"star negative", func(fields map[string]any) { fields["outcome"].(map[string]any)["star"] = -1 }, false},
		{"star over", func(fields map[string]any) { fields["outcome"].(map[string]any)["star"] = 4 }, false},
		{"frames minimum", func(fields map[string]any) { fields["outcome"].(map[string]any)["frames"] = 0 }, true},
		{"frames maximum", func(fields map[string]any) { fields["outcome"].(map[string]any)["frames"] = 1<<31 - 1 }, true},
		{"frames negative", func(fields map[string]any) { fields["outcome"].(map[string]any)["frames"] = -1 }, false},
		{"frames over", func(fields map[string]any) { fields["outcome"].(map[string]any)["frames"] = 1 << 31 }, false},
		{"draws minimum", func(fields map[string]any) { fields["draws"] = 0 }, true},
		{"draws maximum", func(fields map[string]any) { fields["draws"] = 1<<31 - 1 }, true},
		{"draws negative", func(fields map[string]any) { fields["draws"] = -1 }, false},
		{"draws over", func(fields map[string]any) { fields["draws"] = 1 << 31 }, false},
		{"reseeds maximum", func(fields map[string]any) { fields["reseeds"] = 1<<31 - 1 }, true},
		{"reseeds negative", func(fields map[string]any) { fields["reseeds"] = -1 }, false},
		{"reseeds over", func(fields map[string]any) { fields["reseeds"] = 1 << 31 }, false},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			payload := clientBattleUploadedPayload(t, testCase.mutate)
			_, err := decodeClientUpload(payload)
			if testCase.accept && err != nil {
				t.Fatalf("refused: %v", err)
			}
			if !testCase.accept && err == nil {
				t.Fatal("accepted out-of-range value")
			}
		})
	}
}

func TestDecodeClientUploadRejectsStrictWire(t *testing.T) {
	base := string(clientBattleUploadedPayload(t, nil))
	outcomeJSON := string(mustJSON(t, clientBattleUploadFields()["outcome"]))
	missingOutcome := strings.Replace(base, `"outcome":`+outcomeJSON+`,`, "", 1)
	cases := []struct {
		name    string
		payload string
	}{
		{"missing attempt", strings.Replace(base, `"attempt_id":"`+clientBattleTestAttempt+`",`, "", 1)},
		{"missing engine abi", strings.Replace(base, `"engine_abi":"`+clientBattleTestABI+`",`, "", 1)},
		{"missing corpus", strings.Replace(base, `"corpus_id":"`+clientBattleTestCorpus+`",`, "", 1)},
		{"missing engine ms", strings.Replace(base, `"engine_ms":250,`, "", 1)},
		{"missing result", strings.Replace(base, `"result":"UPLOADED",`, "", 1)},
		{"missing outcome", missingOutcome},
		{"unknown field", strings.Replace(base, `"engine_ms":250,`, `"engine_ms":250,"snapshot_hash":"`+strings.Repeat("a", 64)+`",`, 1)},
		{"duplicate field", strings.Replace(base, `"engine_ms":250,`, `"engine_ms":250,"engine_ms":250,`, 1)},
		{"duplicate report member", strings.Replace(base, `"partner_id":1`, `"partner_id":1,"partner_id":1`, 1)},
		{"float engine ms", strings.Replace(base, `"engine_ms":250`, `"engine_ms":250.0`, 1)},
		{"exponent engine ms", strings.Replace(base, `"engine_ms":250`, `"engine_ms":25e1`, 1)},
		{"quoted engine ms", strings.Replace(base, `"engine_ms":250`, `"engine_ms":"250"`, 1)},
		{"float star", strings.Replace(base, `"star":1`, `"star":1.0`, 1)},
		{"exponent frames", strings.Replace(base, `"frames":900`, `"frames":9e2`, 1)},
		{"float draws", strings.Replace(base, `"draws":7`, `"draws":7.0`, 1)},
		{"exponent reseeds", strings.Replace(base, `"reseeds":1`, `"reseeds":1e0`, 1)},
		{"numeric attempt id", strings.Replace(base, `"attempt_id":"`+clientBattleTestAttempt+`"`, `"attempt_id":123`, 1)},
		{"uppercase attempt id", strings.Replace(base, clientBattleTestAttempt, strings.ToUpper(clientBattleTestAttempt), 1)},
		{"uppercase corpus", strings.Replace(base, clientBattleTestCorpus, strings.ToUpper(clientBattleTestCorpus), 1)},
		{"short corpus", strings.Replace(base, clientBattleTestCorpus, "abc", 1)},
		{"bad engine abi", strings.Replace(base, clientBattleTestABI, "GXB_CLIENT_ENGINE_LATEST", 1)},
		{"report array", strings.Replace(base, `"report":`+clientBattleTestReport, `"report":[]`, 1)},
		{"report null", strings.Replace(base, `"report":`+clientBattleTestReport, `"report":null`, 1)},
		{"outcome timed out string", strings.Replace(base, `"timed_out":false`, `"timed_out":"false"`, 1)},
		{"outcome report error number", strings.Replace(base, `"report_error":false`, `"report_error":0`, 1)},
		{"outcome unknown field", strings.Replace(base, `"report_error":false`, `"report_error":false,"extra":1`, 1)},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			if _, err := decodeClientUpload([]byte(testCase.payload)); err == nil {
				t.Fatal("accepted an invalid wire")
			}
		})
	}
}

// t0115OverlayBody is one MID 9901 body built by overlay.lua
// gxbBattleUploadBody and encoded by the repository's cjson runner
// (client/ota/patches/backend_http_poll/tests/cjson_runner.go) over the overlay
// test fixtures: the report is the JSON text inside a string, every number the
// hook writes is an integral token, and the report's own escapes survive the
// second encoding. The runner encodes through encoding/json, so for this body
// only member order differs from the device's lua-cjson.
const t0115OverlayBody = `{"app_v":"1.631.0","attempt_id":"99999999-9999-4999-8999-999999999999","corpus_id":"abababababababababababababababababababababababababababababababab","draws":2147483647,"engine_abi":"GXB_CLIENT_ENGINE_V3","engine_ms":600000,"mid":9901,"outcome":{"frames":2147483647,"report_error":true,"star":3,"timed_out":false},"platform":0,"region":1,"report":"{\"fighter\":{\"A|1\":{\"partner_id\":1,\"star\":5}},\"log\":[160.7,1e+21,-0,0.000001,1234567890123456],\"meta\":\"a\\\"b\\\\c\\u001b\",\"star\":2,\"hero_collect_attr\":{},\"zhuge_book_skill_num\":{}}","reseeds":0,"result":"UPLOADED","token":"token-1","v_":"1.631.0"}`

func TestDecodeClientUploadAcceptsTheOverlayEncodedBody(t *testing.T) {
	upload, err := decodeClientUpload([]byte(t0115OverlayBody))
	if err != nil {
		t.Fatalf("overlay body refused: %v", err)
	}
	const report = `{"fighter":{"A|1":{"partner_id":1,"star":5}},"log":[160.7,1e+21,-0,0.000001,1234567890123456],"meta":"a\"b\\c\u001b","star":2,"hero_collect_attr":{},"zhuge_book_skill_num":{}}`
	if string(upload.Report) != report {
		t.Fatalf("report bytes %q want %q", upload.Report, report)
	}
	if upload.AttemptID.String() != "99999999-9999-4999-8999-999999999999" || upload.EngineABI != "GXB_CLIENT_ENGINE_V3" ||
		upload.EngineMS != 600000 || upload.Outcome != (d.Outcome{Star: 3, Frames: 2147483647, ReportError: true}) ||
		upload.Draws != 2147483647 || upload.Reseeds != 0 {
		t.Fatalf("decoded upload %+v", upload)
	}
}

func TestDecodeClientUploadValidatesOptionalTimingTelemetry(t *testing.T) {
	accepted := clientBattleUploadedPayload(t, func(fields map[string]any) {
		fields["wall_ms"] = 500
		fields["setup_ms"] = 120
	})
	upload, err := decodeClientUpload(accepted)
	if err != nil {
		t.Fatalf("overlay timing telemetry refused: %v", err)
	}
	if upload.WallMS != 500 || upload.SetupMS != 120 {
		t.Fatalf("timing telemetry dropped: wall=%d setup=%d", upload.WallMS, upload.SetupMS)
	}
	for name, value := range map[string]json.RawMessage{
		"wall_ms":  json.RawMessage("500.5"),
		"setup_ms": json.RawMessage("-1"),
	} {
		rejected := clientBattleUploadedPayload(t, func(fields map[string]any) {
			fields[name] = value
		})
		if _, err := decodeClientUpload(rejected); err == nil {
			t.Fatalf("%s accepted an invalid value %s", name, value)
		}
	}
}

func TestDecodeClientUploadNamesTheRejectedCheck(t *testing.T) {
	payload := clientBattleUploadedPayload(t, func(fields map[string]any) {
		fields["outcome"].(map[string]any)["frames"] = json.RawMessage("900.0")
	})
	if _, err := decodeClientUpload(payload); err == nil || !strings.Contains(err.Error(), "outcome.frames must be an exact JSON integer") {
		t.Fatalf("cause=%v", err)
	}
}

func TestDecodeClientUploadRejectsUnionConfusion(t *testing.T) {
	uploaded := string(clientBattleUploadedPayload(t, nil))
	cases := []struct {
		name    string
		payload []byte
	}{
		{"uploaded with decline reason", []byte(strings.Replace(uploaded, `"result":"UPLOADED",`, `"result":"UPLOADED","decline_reason":"TIMEOUT",`, 1))},
		{"declined with outcome", clientBattleDeclinedPayload(t, func(fields map[string]any) {
			fields["outcome"] = map[string]any{"star": 1, "timed_out": false, "frames": 1, "report_error": false}
		})},
		{"declined with report", clientBattleDeclinedPayload(t, func(fields map[string]any) { fields["report"] = json.RawMessage(`{"a":1}`) })},
		{"declined with draws", clientBattleDeclinedPayload(t, func(fields map[string]any) { fields["draws"] = 1 })},
		{"declined with reseeds", clientBattleDeclinedPayload(t, func(fields map[string]any) { fields["reseeds"] = 1 })},
		{"declined without reason", clientBattleDeclinedPayload(t, func(fields map[string]any) { delete(fields, "decline_reason") })},
		{"declined unknown reason", clientBattleDeclinedPayload(t, func(fields map[string]any) { fields["decline_reason"] = "GUESSED" })},
		{"unknown result", []byte(strings.Replace(uploaded, `"result":"UPLOADED"`, `"result":"LOST"`, 1))},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			if _, err := decodeClientUpload(testCase.payload); err == nil {
				t.Fatal("accepted a conflicting union")
			}
		})
	}
}

func mustJSON(t *testing.T, value any) []byte {
	t.Helper()
	raw, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

type clientBattleFakeAuthority struct{ actor identity.ActorContext }

func (a clientBattleFakeAuthority) ResolveGameplayBearer(context.Context, string, time.Time) (identity.ActorContext, error) {
	return a.actor, nil
}

type clientBattleFakeService struct {
	state       appcombat.ClientUploadState
	err         error
	got         appcombat.ClientUpload
	uploads     []appcombat.ClientUpload
	calls       int
	errAt       int
	declined    ids.UUID
	declinedIDs []ids.UUID
	declineErr  error
}

func (s *clientBattleFakeService) UploadClientResult(_ context.Context, _ identity.ActorContext, _ ids.UUID, upload appcombat.ClientUpload) (appcombat.ClientUploadState, error) {
	s.calls++
	s.got = upload
	s.uploads = append(s.uploads, upload)
	if s.errAt > 0 {
		if s.calls == s.errAt {
			return "", s.err
		}
		return s.state, nil
	}
	return s.state, s.err
}

func (s *clientBattleFakeService) DeclineRefusedUpload(_ context.Context, _ identity.ActorContext, attemptID ids.UUID) error {
	s.declined = attemptID
	s.declinedIDs = append(s.declinedIDs, attemptID)
	return s.declineErr
}

func clientBattleDispatch(dispatcher ClientBattleUploadDispatcher, payload []byte, token string) httpedge.Response {
	actor, _ := dispatcher.Authority.(clientBattleFakeAuthority)
	return dispatcher.Dispatch(context.Background(), httpedge.DispatchRequest{
		Envelope:   wire.RequestEnvelope{MID: 9901, ReceivedAt: time.Now().UTC(), Claims: wire.CredentialClaims{Token: token, Region: int64(actor.actor.LogicalServerID)}},
		RawPayload: payload,
	})
}

func clientBattlePercentEncodeAll(payload string) string {
	var encoded strings.Builder
	for index := 0; index < len(payload); index++ {
		encoded.WriteString("%")
		encoded.WriteString(strings.ToUpper(hexPair(payload[index])))
	}
	return encoded.String()
}

func hexPair(value byte) string {
	const digits = "0123456789abcdef"
	return string([]byte{digits[value>>4], digits[value&0x0f]})
}

func TestClientBattleUploadWorstCaseEscapedBodyAtEdgeLimit(t *testing.T) {
	const edgeLimit = 1 << 20
	fields := clientBattleUploadFields()
	fields["report"] = json.RawMessage(`{"s":""}`)
	base, err := json.Marshal(fields)
	if err != nil {
		t.Fatal(err)
	}
	baseBody := "payload=" + clientBattlePercentEncodeAll(string(base))
	if len(baseBody) >= edgeLimit {
		t.Fatalf("fixture body %d is already over the edge limit", len(baseBody))
	}
	padding := (edgeLimit - len(baseBody)) / 3
	fields["report"] = json.RawMessage(`{"s":"` + strings.Repeat("A", padding) + `"}`)
	payload, err := json.Marshal(fields)
	if err != nil {
		t.Fatal(err)
	}
	body := "payload=" + clientBattlePercentEncodeAll(string(payload))
	if len(body) > edgeLimit || edgeLimit-len(body) > 2 {
		t.Fatalf("escaped body %d is not at the %d byte edge limit", len(body), edgeLimit)
	}
	request := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body))
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	decoded, edgeErr := httpedge.Decode(request, limits.Default())
	if edgeErr != nil {
		t.Fatalf("edge refused the at-limit escaped body: %+v", edgeErr)
	}
	if _, err = decodeClientUpload(decoded.Payload); err != nil {
		t.Fatalf("decoder refused the escaped report: %v", err)
	}

	over := body + "%41"
	request = httptest.NewRequest(http.MethodPost, "/", strings.NewReader(over))
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if _, edgeErr = httpedge.Decode(request, limits.Default()); edgeErr == nil || edgeErr.Class != wire.ErrTooLarge {
		t.Fatalf("over-limit body class=%v want ErrTooLarge", edgeErr)
	}
}

func TestClientBattleUploadDispatcherDecodesAndAcknowledges(t *testing.T) {
	actor := clientBattleTestActor(t)
	service := &clientBattleFakeService{state: appcombat.ClientUploadStored}
	dispatcher := ClientBattleUploadDispatcher{Authority: clientBattleFakeAuthority{actor: actor}, Service: service}
	response := clientBattleDispatch(dispatcher, clientBattleUploadedPayload(t, nil), "bearer")
	if response.HTTPStatus != http.StatusOK || response.Body["state"] != "STORED" {
		t.Fatalf("response=%d %#v", response.HTTPStatus, response.Body)
	}
	if service.got.AttemptID.String() != clientBattleTestAttempt || string(service.got.Report) != clientBattleTestReport {
		t.Fatalf("service got %+v", service.got)
	}
}

func TestClientBattleUploadDispatcherRefusals(t *testing.T) {
	actor := clientBattleTestActor(t)
	cases := []struct {
		name   string
		err    error
		symbol string
	}{
		{"forbidden", appcombat.ErrClientBattleForbidden, clientBattleForbidden},
		{"conflict", appcombat.ErrClientBattleConflict, clientBattleConflict},
		{"expired", appcombat.ErrClientBattleExpired, clientBattleExpired},
		{"invalid", appcombat.ErrClientBattleInvalid, clientBattleInvalid},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			service := &clientBattleFakeService{err: testCase.err}
			dispatcher := ClientBattleUploadDispatcher{Authority: clientBattleFakeAuthority{actor: actor}, Service: service}
			response := clientBattleDispatch(dispatcher, clientBattleUploadedPayload(t, nil), "bearer")
			if response.HTTPStatus != http.StatusOK {
				t.Fatalf("status=%d want=200 body=%#v", response.HTTPStatus, response.Body)
			}
			results, ok := response.Body["results"].([]clientBattleResult)
			if !ok || len(results) != 1 {
				t.Fatalf("results=%#v", response.Body["results"])
			}
			if results[0].AttemptID != clientBattleTestAttempt || results[0].State != clientBattleServerRefused || results[0].Code != testCase.symbol {
				t.Fatalf("result=%+v want REFUSED %s", results[0], testCase.symbol)
			}
			if response.Body["state"] != clientBattleServerRefused {
				t.Fatalf("legacy state=%#v", response.Body["state"])
			}
		})
	}
}

// A wire refusal keeps its failing check in the response cause (the request
// journal stores it) and in the backend log, so a rejected upload is never
// silent again.
func TestClientBattleUploadDecodeRefusalNamesTheCheck(t *testing.T) {
	actor := clientBattleTestActor(t)
	service := &clientBattleFakeService{state: appcombat.ClientUploadStored}
	dispatcher := ClientBattleUploadDispatcher{Authority: clientBattleFakeAuthority{actor: actor}, Service: service}
	payload := clientBattleUploadedPayload(t, func(fields map[string]any) {
		fields["outcome"].(map[string]any)["frames"] = json.RawMessage("900.0")
	})
	var output bytes.Buffer
	previousWriter := log.Writer()
	previousFlags := log.Flags()
	log.SetOutput(&output)
	log.SetFlags(0)
	t.Cleanup(func() {
		log.SetOutput(previousWriter)
		log.SetFlags(previousFlags)
	})

	response := clientBattleDispatch(dispatcher, payload, "bearer")
	if response.HTTPStatus != http.StatusBadRequest || response.Body["error"] != clientBattleInvalid {
		t.Fatalf("response=%d %#v", response.HTTPStatus, response.Body)
	}
	if response.Cause == nil || !strings.Contains(response.Cause.Error(), "outcome.frames must be an exact JSON integer") {
		t.Fatalf("cause=%v does not name the failing check", response.Cause)
	}
	if !strings.Contains(output.String(), "outcome.frames must be an exact JSON integer") {
		t.Fatalf("log=%q", output.String())
	}
	if service.got.AttemptID != (ids.UUID{}) {
		t.Fatal("the service saw the refused upload")
	}
	if service.declined.String() != clientBattleTestAttempt {
		t.Fatalf("the refused upload did not decline its issued job: %s", service.declined)
	}
}

func TestClientBattleUploadDispatcherRejectsADecodeFailure(t *testing.T) {
	actor := clientBattleTestActor(t)
	service := &clientBattleFakeService{state: appcombat.ClientUploadStored}
	dispatcher := ClientBattleUploadDispatcher{Authority: clientBattleFakeAuthority{actor: actor}, Service: service}
	response := clientBattleDispatch(dispatcher, []byte(`{"mid":9901,"attempt_id":123}`), "bearer")
	if response.HTTPStatus != http.StatusBadRequest || response.Body["error"] != clientBattleInvalid {
		t.Fatalf("response=%d %#v", response.HTTPStatus, response.Body)
	}
	if service.got.AttemptID != (ids.UUID{}) {
		t.Fatal("the service saw an invalid upload")
	}
	if service.declined != (ids.UUID{}) {
		t.Fatalf("an unparsable attempt id declined %s", service.declined)
	}
}

func TestClientBattleUploadDispatcherAuthAndCollaborators(t *testing.T) {
	actor := clientBattleTestActor(t)
	service := &clientBattleFakeService{state: appcombat.ClientUploadStored}
	payload := clientBattleUploadedPayload(t, nil)

	noToken := clientBattleDispatch(ClientBattleUploadDispatcher{Authority: clientBattleFakeAuthority{actor: actor}, Service: service}, payload, "")
	if noToken.HTTPStatus != http.StatusUnauthorized || noToken.Body["error_code"] != sessionFailureCode {
		t.Fatalf("empty token response=%d %#v", noToken.HTTPStatus, noToken.Body)
	}
	noService := clientBattleDispatch(ClientBattleUploadDispatcher{Authority: clientBattleFakeAuthority{actor: actor}}, payload, "bearer")
	if noService.HTTPStatus != http.StatusInternalServerError {
		t.Fatalf("nil service response=%d %#v", noService.HTTPStatus, noService.Body)
	}
	unknownState := &clientBattleFakeService{state: ""}
	badState := clientBattleDispatch(ClientBattleUploadDispatcher{Authority: clientBattleFakeAuthority{actor: actor}, Service: unknownState}, payload, "bearer")
	if badState.HTTPStatus != http.StatusInternalServerError {
		t.Fatalf("empty state response=%d %#v", badState.HTTPStatus, badState.Body)
	}
}

func TestClientBattleUploadServiceErrorsAreNotRefusals(t *testing.T) {
	actor := clientBattleTestActor(t)
	service := &clientBattleFakeService{err: errors.New("database down")}
	dispatcher := ClientBattleUploadDispatcher{Authority: clientBattleFakeAuthority{actor: actor}, Service: service}
	response := clientBattleDispatch(dispatcher, clientBattleUploadedPayload(t, nil), "bearer")
	if response.HTTPStatus != http.StatusInternalServerError || response.Body["error_code"] != unprovenRefusalCode {
		t.Fatalf("response=%d %#v", response.HTTPStatus, response.Body)
	}
}

func batchAttemptIDs(count int) []string {
	attempts := make([]string, count)
	for index := range attempts {
		attempts[index] = fmt.Sprintf("12345678-1234-4234-9234-%012d", index+1)
	}
	return attempts
}

func clientBattleBatchFields(t *testing.T, attempts []string, mutate func(int, map[string]any)) map[string]any {
	t.Helper()
	uploads := make([]json.RawMessage, 0, len(attempts))
	for index, attempt := range attempts {
		fields := clientBattleUploadFields()
		fields["attempt_id"] = attempt
		if mutate != nil {
			mutate(index, fields)
		}
		raw, err := json.Marshal(fields)
		if err != nil {
			t.Fatal(err)
		}
		uploads = append(uploads, raw)
	}
	return map[string]any{
		"mid": 9901, "token": "bearer", "region": 3, "v_": "1.0", "app_v": "1.0", "platform": 2,
		"uploads": uploads,
	}
}

func clientBattleBatchPayload(t *testing.T, attempts []string, mutate func(int, map[string]any)) []byte {
	t.Helper()
	raw, err := json.Marshal(clientBattleBatchFields(t, attempts, mutate))
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func TestDecodeClientUploadDeclineDetail(t *testing.T) {
	detail := "RUNTIME_ERROR app/scenes/Battle.lua:412: attempt to index a nil value"
	accepted := clientBattleDeclinedPayload(t, func(fields map[string]any) { fields["decline_detail"] = detail })
	upload, err := decodeClientUpload(accepted)
	if err != nil {
		t.Fatalf("valid decline detail refused: %v", err)
	}
	if upload.Result != appcombat.ClientUploadDeclined || upload.DeclineDetail != detail {
		t.Fatalf("decoded upload %+v", upload)
	}

	cases := []struct {
		name   string
		mutate func(map[string]any)
	}{
		{"overlong", func(fields map[string]any) { fields["decline_detail"] = strings.Repeat("a", 257) }},
		{"control character", func(fields map[string]any) { fields["decline_detail"] = "line\nbreak" }},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			payload := clientBattleDeclinedPayload(t, testCase.mutate)
			if _, err := decodeClientUpload(payload); err == nil {
				t.Fatal("accepted an invalid decline_detail")
			}
		})
	}

	onUploaded := clientBattleUploadedPayload(t, func(fields map[string]any) { fields["decline_detail"] = "x" })
	if _, err := decodeClientUpload(onUploaded); err == nil {
		t.Fatal("accepted decline_detail on an UPLOADED result")
	}
}

func TestDecodeClientUploadBatchEnvelope(t *testing.T) {
	attempts := batchAttemptIDs(8)
	uploads, batch, err := decodeClientUploads(clientBattleBatchPayload(t, attempts, nil))
	if err != nil || !batch || len(uploads) != 8 {
		t.Fatalf("batch decoded uploads=%d batch=%v err=%v", len(uploads), batch, err)
	}
	for index, upload := range uploads {
		if upload.AttemptID.String() != attempts[index] {
			t.Fatalf("upload %d attempt %s", index, upload.AttemptID)
		}
	}

	if _, batch, err = decodeClientUploads(clientBattleBatchPayload(t, attempts[:1], nil)); err != nil || !batch {
		t.Fatalf("single-element batch batch=%v err=%v", batch, err)
	}

	if _, _, err = decodeClientUploads(clientBattleBatchPayload(t, nil, nil)); err == nil {
		t.Fatal("accepted an empty batch")
	}
	if _, _, err = decodeClientUploads(clientBattleBatchPayload(t, batchAttemptIDs(9), nil)); err == nil {
		t.Fatal("accepted a nine-job batch")
	}

	mixed := clientBattleBatchFields(t, attempts[:1], nil)
	mixed["result"] = "UPLOADED"
	mixedRaw, err := json.Marshal(mixed)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err = decodeClientUploads(mixedRaw); err == nil {
		t.Fatal("accepted a mixed single-job and batch envelope")
	}

	duplicate := strings.Replace(string(clientBattleUploadedPayload(t, nil)), `"engine_ms":250,`, `"engine_ms":250,"engine_ms":250,`, 1)
	nested := clientBattleBatchFields(t, nil, nil)
	nested["uploads"] = []json.RawMessage{json.RawMessage(duplicate)}
	nestedRaw, err := json.Marshal(nested)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err = decodeClientUploads(nestedRaw); err == nil {
		t.Fatal("accepted a duplicate member inside a batch job")
	}

	if _, _, err = decodeClientUploads(make([]byte, clientBattleBatchUploadMaxBytes+1)); err == nil {
		t.Fatal("accepted a body over the 8 MiB batch cap")
	}
}

func TestClientBattleUploadDispatcherAcceptsABatch(t *testing.T) {
	actor := clientBattleTestActor(t)
	attempts := batchAttemptIDs(3)
	service := &clientBattleFakeService{state: appcombat.ClientUploadStored}
	dispatcher := ClientBattleUploadDispatcher{Authority: clientBattleFakeAuthority{actor: actor}, Service: service}

	response := clientBattleDispatch(dispatcher, clientBattleBatchPayload(t, attempts, nil), "bearer")
	if response.HTTPStatus != http.StatusOK || response.Body["state"] != "STORED" {
		t.Fatalf("response=%d %#v", response.HTTPStatus, response.Body)
	}
	states, ok := response.Body["states"].([]string)
	if !ok || len(states) != 3 {
		t.Fatalf("states=%#v", response.Body["states"])
	}
	for index, state := range states {
		if state != "STORED" {
			t.Fatalf("state %d = %q", index, state)
		}
	}
	if len(service.uploads) != 3 {
		t.Fatalf("service saw %d uploads", len(service.uploads))
	}
	for index, upload := range service.uploads {
		if upload.AttemptID.String() != attempts[index] {
			t.Fatalf("upload %d attempt %s", index, upload.AttemptID)
		}
	}
}

func TestClientBattleUploadDispatcherBatchProcessesAllSiblingsOnRefusal(t *testing.T) {
	actor := clientBattleTestActor(t)
	attempts := batchAttemptIDs(3)
	service := &clientBattleFakeService{state: appcombat.ClientUploadStored, err: appcombat.ErrClientBattleExpired, errAt: 2}
	dispatcher := ClientBattleUploadDispatcher{Authority: clientBattleFakeAuthority{actor: actor}, Service: service}

	response := clientBattleDispatch(dispatcher, clientBattleBatchPayload(t, attempts, nil), "bearer")
	if response.HTTPStatus != http.StatusOK {
		t.Fatalf("response=%d %#v", response.HTTPStatus, response.Body)
	}
	results, ok := response.Body["results"].([]clientBattleResult)
	if !ok || len(results) != 3 {
		t.Fatalf("results=%#v", response.Body["results"])
	}
	if results[1].State != clientBattleServerRefused || results[1].Code != clientBattleExpired || results[1].AttemptID != attempts[1] {
		t.Fatalf("expired entry=%+v", results[1])
	}
	if results[0].State != "STORED" || results[2].State != "STORED" {
		t.Fatalf("siblings=%+v", results)
	}
	states, ok := response.Body["states"].([]string)
	if !ok || len(states) != 3 || states[1] != clientBattleServerRefused {
		t.Fatalf("legacy states=%#v", response.Body["states"])
	}
	if len(service.uploads) != 3 {
		t.Fatalf("a refused batch must still store valid later siblings: saw %d uploads", len(service.uploads))
	}
}

func TestClientBattleUploadDispatcherIsolatesMalformedBatchElementFromValidSibling(t *testing.T) {
	actor := clientBattleTestActor(t)
	attempts := batchAttemptIDs(2)
	service := &clientBattleFakeService{state: appcombat.ClientUploadStored}
	dispatcher := ClientBattleUploadDispatcher{Authority: clientBattleFakeAuthority{actor: actor}, Service: service}
	payload := clientBattleBatchPayload(t, attempts, func(index int, fields map[string]any) {
		if index == 1 {
			fields["outcome"].(map[string]any)["frames"] = json.RawMessage("900.0")
		}
	})

	response := clientBattleDispatch(dispatcher, payload, "bearer")
	if response.HTTPStatus != http.StatusOK {
		t.Fatalf("response=%d %#v", response.HTTPStatus, response.Body)
	}
	results, ok := response.Body["results"].([]clientBattleResult)
	if !ok || len(results) != 2 {
		t.Fatalf("results=%#v", response.Body["results"])
	}
	if results[1].AttemptID != attempts[1] || results[1].State != clientBattleServerRefused || results[1].Code != clientBattleInvalid {
		t.Fatalf("malformed entry=%+v", results[1])
	}
	if len(service.uploads) != 1 || service.uploads[0].AttemptID.String() != attempts[0] {
		t.Fatalf("valid sibling must still upload: got %v", service.uploads)
	}
	if len(service.declinedIDs) != 1 || service.declinedIDs[0].String() != attempts[1] {
		t.Fatalf("only malformed element must be declined: got %v", service.declinedIDs)
	}
}

// clientBattlePseudoRandomHex builds deterministic four-bit-symbol text so a
// large report stays under the edge's compressed, inflated and ratio caps.
func clientBattlePseudoRandomHex(size int, seed uint64) string {
	const digits = "0123456789abcdef"
	out := make([]byte, size)
	state := seed
	for index := range out {
		state = state*6364136223846793005 + 1442695040888963407
		out[index] = digits[(state>>33)&15]
	}
	return string(out)
}

func clientBattleLargeReport(size int, seed uint64) json.RawMessage {
	return json.RawMessage(`{"pad":"` + clientBattlePseudoRandomHex(size, seed) + `"}`)
}

func clientBattleZlibRequest(t *testing.T, payload []byte) *http.Request {
	t.Helper()
	var compressed bytes.Buffer
	writer := zlib.NewWriter(&compressed)
	if _, err := writer.Write(payload); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	part, err := form.CreateFormField("payload")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = part.Write(compressed.Bytes()); err != nil {
		t.Fatal(err)
	}
	if err = form.Close(); err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodPost, "/", bytes.NewReader(body.Bytes()))
	request.Header.Set("Content-Type", form.FormDataContentType())
	return request
}

// TestClientBattleUploadZlibMultipartBatchDecodesAndReachesService is
// CLIENT_BATTLE_DELIVERY_V1 rule 1: a stock zlib multipart batch of eight
// ~160 KiB results fits the edge caps and reaches the upload service intact.
func TestClientBattleUploadZlibMultipartBatchDecodesAndReachesService(t *testing.T) {
	actor := clientBattleTestActor(t)
	attempts := batchAttemptIDs(8)
	payload := clientBattleBatchPayload(t, attempts, func(index int, fields map[string]any) {
		fields["report"] = clientBattleLargeReport(160*1024, uint64(index+1))
	})
	if len(payload) < 8*160*1024 {
		t.Fatalf("batch payload is %d bytes, want at least %d", len(payload), 8*160*1024)
	}
	decoded, edgeErr := httpedge.Decode(clientBattleZlibRequest(t, payload), limits.Default())
	if edgeErr != nil {
		t.Fatalf("edge refused the zlib batch: %+v", edgeErr)
	}
	if decoded.MID != 9901 || decoded.Encoding != wire.EncodingZlibMultipart || !bytes.Equal(decoded.Payload, payload) {
		t.Fatalf("decoded mid=%d encoding=%s payload=%d", decoded.MID, decoded.Encoding, len(decoded.Payload))
	}
	service := &clientBattleFakeService{state: appcombat.ClientUploadStored}
	dispatcher := ClientBattleUploadDispatcher{Authority: clientBattleFakeAuthority{actor: actor}, Service: service}
	response := clientBattleDispatch(dispatcher, decoded.Payload, "bearer")
	if response.HTTPStatus != http.StatusOK {
		t.Fatalf("response=%d %#v", response.HTTPStatus, response.Body)
	}
	if len(service.uploads) != 8 {
		t.Fatalf("service saw %d uploads, want 8", len(service.uploads))
	}
	for index, upload := range service.uploads {
		if upload.AttemptID.String() != attempts[index] {
			t.Fatalf("upload %d attempt %s", index, upload.AttemptID)
		}
	}
}

// TestClientBattleUploadZlibMultipartKeepsEdgeCaps proves the zlib route keeps
// the compressed, inflated and ratio budgets.
func TestClientBattleUploadZlibMultipartKeepsEdgeCaps(t *testing.T) {
	payload := clientBattleBatchPayload(t, batchAttemptIDs(2), func(_ int, fields map[string]any) {
		fields["report"] = json.RawMessage(`{"pad":"` + strings.Repeat("A", 4096) + `"}`)
	})
	ratioConfig := limits.Default()
	ratioConfig.MaxInflateRatio = 1
	_, edgeErr := httpedge.Decode(clientBattleZlibRequest(t, payload), ratioConfig)
	if edgeErr == nil || edgeErr.Class != wire.ErrTooLarge || edgeErr.PublicCode != "inflate_ratio" {
		t.Fatalf("ratio cap err=%+v", edgeErr)
	}
	inflatedConfig := limits.Default()
	inflatedConfig.InflatedBytes = 1024
	_, edgeErr = httpedge.Decode(clientBattleZlibRequest(t, payload), inflatedConfig)
	if edgeErr == nil || edgeErr.Class != wire.ErrTooLarge || edgeErr.PublicCode != "inflated_too_large" {
		t.Fatalf("inflated cap err=%+v", edgeErr)
	}
	invalidUTF8 := bytes.Replace(payload, []byte(`"pad":"A`), []byte("\"pad\":\"\xffA"), 1)
	if bytes.Equal(invalidUTF8, payload) {
		t.Fatal("invalid UTF-8 fixture was not built")
	}
	if _, edgeErr = httpedge.Decode(clientBattleZlibRequest(t, invalidUTF8), limits.Default()); edgeErr == nil {
		t.Fatal("the zlib path accepted invalid UTF-8 the ordinary path refuses")
	}
}

// TestClientBattleUploadDispatcherMapsDeclinedState is rule 3: the service's
// recorded decline is acknowledged as DECLINED, not STORED.
func TestClientBattleUploadDispatcherMapsDeclinedState(t *testing.T) {
	actor := clientBattleTestActor(t)
	service := &clientBattleFakeService{state: appcombat.ClientUploadStateDeclined}
	dispatcher := ClientBattleUploadDispatcher{Authority: clientBattleFakeAuthority{actor: actor}, Service: service}
	response := clientBattleDispatch(dispatcher, clientBattleDeclinedPayload(t, nil), "bearer")
	if response.HTTPStatus != http.StatusOK || response.Body["state"] != "DECLINED" {
		t.Fatalf("response=%d %#v", response.HTTPStatus, response.Body)
	}
	results, ok := response.Body["results"].([]clientBattleResult)
	if !ok || len(results) != 1 || results[0].State != "DECLINED" || results[0].Code != "" {
		t.Fatalf("results=%#v", response.Body["results"])
	}
}

// TestDecodeClientUploadAcceptsTheSchemaNodeBudget is rule 2: the decoder walks
// a report under REPLAY_REPORT_SCHEMA_V1's node budget, not a second literal.
func TestDecodeClientUploadAcceptsTheSchemaNodeBudget(t *testing.T) {
	base, err := os.ReadFile("../../domain/combat/replayschema/testdata/valid/base.json")
	if err != nil {
		t.Fatal(err)
	}
	var report map[string]any
	if err = json.Unmarshal(base, &report); err != nil {
		t.Fatal(err)
	}
	fighter := report["fighter"].(map[string]any)["A|1"].(map[string]any)
	added := 150000
	padded := make([]any, 0, added)
	for range added {
		padded = append(padded, float64(0))
	}
	// A records field carries an unbounded number array, so the report reaches
	// the schema's node range without breaking a fixed-shape field.
	fighter["add_bullet"] = padded
	raw, err := json.Marshal(report)
	if err != nil {
		t.Fatal(err)
	}
	if err = replayschema.Validate(raw); err != nil {
		t.Fatalf("the padded report is not schema valid: %v", err)
	}
	payload := clientBattleUploadedPayload(t, func(fields map[string]any) { fields["report"] = string(raw) })
	if _, err = decodeClientUpload(payload); err != nil {
		t.Fatalf("decoder refused a schema-valid %d-node report: %v", added, err)
	}
}
