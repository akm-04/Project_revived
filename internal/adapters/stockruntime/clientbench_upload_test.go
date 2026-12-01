package stockruntime

import (
	"encoding/json"
	"strings"
	"testing"

	d "gxb.local/backend/v2/internal/domain/combat"
)

const (
	clientBenchTestID     = "0123456789abcdef0123456789abcdef"
	clientBenchTestHash   = "abcdef0123456789abcdef0123456789abcdef0123456789abcdef0123456789"
	clientBenchTestDevice = "Pixel 7 Android 14"
)

// clientBenchUploadFields is one complete MID 9903 body as the OTA bench patch
// sends it: the stock request wrapper plus the harness's own members.
func clientBenchUploadFields() map[string]any {
	return map[string]any{
		"mid": 9903, "token": "bearer", "region": 3, "v_": "1.0", "app_v": "1.0", "platform": 2,
		"bench_id": clientBenchTestID, "job_index": 7, "result": "UPLOADED",
		"outcome":       map[string]any{"star": 2, "timed_out": false, "frames": 900, "report_error": false},
		"report_sha256": clientBenchTestHash, "draws": 7, "reseeds": 1,
		"engine_ms": 250, "wall_ms": 400, "frames": 900,
		"memory_kb_before": 1200, "memory_kb_after": 1400,
		"jit": "on", "prefix": "src_64", "device": clientBenchTestDevice,
	}
}

func clientBenchUploadedPayload(t *testing.T, mutate func(map[string]any)) []byte {
	t.Helper()
	fields := clientBenchUploadFields()
	if mutate != nil {
		mutate(fields)
	}
	raw, err := json.Marshal(fields)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func clientBenchDeclinedPayload(t *testing.T, mutate func(map[string]any)) []byte {
	t.Helper()
	fields := clientBenchUploadFields()
	delete(fields, "outcome")
	delete(fields, "report_sha256")
	delete(fields, "draws")
	delete(fields, "reseeds")
	fields["result"] = "DECLINED"
	fields["decline_reason"] = "TIMEOUT"
	fields["frames"] = 0
	if mutate != nil {
		mutate(fields)
	}
	raw, err := json.Marshal(fields)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func TestDecodeClientBenchUploadTaggedUnion(t *testing.T) {
	upload, err := decodeClientBenchUpload(clientBenchUploadedPayload(t, nil))
	if err != nil {
		t.Fatalf("valid upload refused: %v", err)
	}
	if upload.Result != d.BenchUploaded || upload.BenchID != clientBenchTestID || upload.JobIndex != 7 ||
		upload.Outcome.Star != 2 || upload.Outcome.Frames != 900 || upload.Outcome.TimedOut ||
		upload.Outcome.ReportError || upload.ReportSHA256 != clientBenchTestHash ||
		upload.Draws != 7 || upload.Reseeds != 1 || upload.EngineMS != 250 || upload.WallMS != 400 ||
		upload.Frames != 900 || upload.MemoryBefore != 1200 || upload.MemoryAfter != 1400 ||
		upload.JIT != d.BenchJITOn || upload.Prefix != d.BenchPrefixSRC64 || upload.Device != clientBenchTestDevice {
		t.Fatalf("decoded upload %+v", upload)
	}
	if upload.DeclineReason != "" {
		t.Fatalf("uploaded upload carries a decline reason %q", upload.DeclineReason)
	}

	for _, reason := range []d.DeclineReason{d.DeclineTimeout, d.DeclineMemory, d.DeclineSelfTest, d.DeclineLoadError, d.DeclineRuntimeError, d.DeclineStreamArgument} {
		payload := clientBenchDeclinedPayload(t, func(fields map[string]any) { fields["decline_reason"] = string(reason) })
		decoded, err := decodeClientBenchUpload(payload)
		if err != nil || decoded.Result != d.BenchDeclined || decoded.DeclineReason != reason {
			t.Fatalf("decline %s: upload=%+v err=%v", reason, decoded, err)
		}
	}
}

func TestDecodeClientBenchUploadBounds(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(map[string]any)
		accept bool
	}{
		{"job index minimum", func(fields map[string]any) { fields["job_index"] = 0 }, true},
		{"job index maximum", func(fields map[string]any) { fields["job_index"] = 255 }, true},
		{"job index over", func(fields map[string]any) { fields["job_index"] = 256 }, false},
		{"job index negative", func(fields map[string]any) { fields["job_index"] = -1 }, false},
		{"engine ms minimum", func(fields map[string]any) { fields["engine_ms"] = 0 }, true},
		{"engine ms maximum", func(fields map[string]any) { fields["engine_ms"] = 600000 }, true},
		{"engine ms over", func(fields map[string]any) { fields["engine_ms"] = 600001 }, false},
		{"wall ms minimum", func(fields map[string]any) { fields["wall_ms"] = 0 }, true},
		{"wall ms maximum", func(fields map[string]any) { fields["wall_ms"] = 2400000 }, true},
		{"wall ms over", func(fields map[string]any) { fields["wall_ms"] = 2400001 }, false},
		{"frames minimum", func(fields map[string]any) {
			fields["frames"] = 0
			fields["outcome"].(map[string]any)["frames"] = 0
		}, true},
		{"frames maximum", func(fields map[string]any) {
			fields["frames"] = 1<<31 - 1
			fields["outcome"].(map[string]any)["frames"] = 1<<31 - 1
		}, true},
		{"frames over", func(fields map[string]any) { fields["frames"] = 1 << 31 }, false},
		{"outcome frames differ", func(fields map[string]any) { fields["outcome"].(map[string]any)["frames"] = 899 }, false},
		{"star minimum", func(fields map[string]any) { fields["outcome"].(map[string]any)["star"] = 0 }, true},
		{"star maximum", func(fields map[string]any) { fields["outcome"].(map[string]any)["star"] = 3 }, true},
		{"star over", func(fields map[string]any) { fields["outcome"].(map[string]any)["star"] = 4 }, false},
		{"draws maximum", func(fields map[string]any) { fields["draws"] = 1<<31 - 1 }, true},
		{"draws over", func(fields map[string]any) { fields["draws"] = 1 << 31 }, false},
		{"reseeds maximum", func(fields map[string]any) { fields["reseeds"] = 1<<31 - 1 }, true},
		{"reseeds negative", func(fields map[string]any) { fields["reseeds"] = -1 }, false},
		{"memory maximum", func(fields map[string]any) { fields["memory_kb_before"] = 64 << 20 }, true},
		{"memory over", func(fields map[string]any) { fields["memory_kb_after"] = 64<<20 + 1 }, false},
		{"memory negative", func(fields map[string]any) { fields["memory_kb_before"] = -1 }, false},
		{"device empty", func(fields map[string]any) { fields["device"] = "" }, true},
		{"device maximum", func(fields map[string]any) { fields["device"] = strings.Repeat("d", 128) }, true},
		{"device over", func(fields map[string]any) { fields["device"] = strings.Repeat("d", 129) }, false},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			payload := clientBenchUploadedPayload(t, testCase.mutate)
			_, err := decodeClientBenchUpload(payload)
			if testCase.accept && err != nil {
				t.Fatalf("refused: %v", err)
			}
			if !testCase.accept && err == nil {
				t.Fatal("accepted out-of-range value")
			}
		})
	}
}

func TestDecodeClientBenchUploadRejectsStrictWire(t *testing.T) {
	base := string(clientBenchUploadedPayload(t, nil))
	outcomeJSON := string(mustJSON(t, clientBenchUploadFields()["outcome"]))
	cases := []struct {
		name    string
		payload string
	}{
		{"missing bench id", strings.Replace(base, "\"bench_id\":\""+clientBenchTestID+"\",", "", 1)},
		{"missing job index", strings.Replace(base, "\"job_index\":7,", "", 1)},
		{"missing result", strings.Replace(base, "\"result\":\"UPLOADED\",", "", 1)},
		{"missing outcome", strings.Replace(base, "\"outcome\":"+outcomeJSON+",", "", 1)},
		{"missing report hash", strings.Replace(base, "\"report_sha256\":\""+clientBenchTestHash+"\",", "", 1)},
		{"missing engine ms", strings.Replace(base, "\"engine_ms\":250,", "", 1)},
		{"missing wall ms", strings.Replace(base, ",\"wall_ms\":400", "", 1)},
		{"missing frames", strings.Replace(base, "\"frames\":900,", "", 1)},
		{"missing memory before", strings.Replace(base, "\"memory_kb_before\":1200,", "", 1)},
		{"missing memory after", strings.Replace(base, "\"memory_kb_after\":1400,", "", 1)},
		{"missing jit", strings.Replace(base, "\"jit\":\"on\",", "", 1)},
		{"missing prefix", strings.Replace(base, "\"prefix\":\"src_64\",", "", 1)},
		{"missing device", strings.Replace(base, ",\"device\":\""+clientBenchTestDevice+"\"", "", 1)},
		{"unknown field", strings.Replace(base, "\"engine_ms\":250,", "\"engine_ms\":250,\"snapshot_hash\":\""+clientBenchTestHash+"\",", 1)},
		{"duplicate field", strings.Replace(base, "\"engine_ms\":250,", "\"engine_ms\":250,\"engine_ms\":250,", 1)},
		{"duplicate outcome member", strings.Replace(base, "\"star\":2", "\"star\":2,\"star\":2", 1)},
		{"trailing document", base + "{}"},
		{"float job index", strings.Replace(base, "\"job_index\":7", "\"job_index\":7.0", 1)},
		{"quoted engine ms", strings.Replace(base, "\"engine_ms\":250", "\"engine_ms\":\"250\"", 1)},
		{"exponent wall ms", strings.Replace(base, "\"wall_ms\":400", "\"wall_ms\":4e2", 1)},
		{"float star", strings.Replace(base, "\"star\":2", "\"star\":2.0", 1)},
		{"timed out string", strings.Replace(base, "\"timed_out\":false", "\"timed_out\":\"false\"", 1)},
		{"report error number", strings.Replace(base, "\"report_error\":false", "\"report_error\":0", 1)},
		{"outcome unknown field", strings.Replace(base, "\"report_error\":false", "\"report_error\":false,\"extra\":1", 1)},
		{"uppercase bench id", strings.Replace(base, clientBenchTestID, strings.ToUpper(clientBenchTestID), 1)},
		{"short bench id", strings.Replace(base, clientBenchTestID, clientBenchTestID[:31], 1)},
		{"short report hash", strings.Replace(base, clientBenchTestHash, clientBenchTestHash[:63], 1)},
		{"uppercase report hash", strings.Replace(base, clientBenchTestHash, strings.ToUpper(clientBenchTestHash), 1)},
		{"unknown result", strings.Replace(base, "\"result\":\"UPLOADED\"", "\"result\":\"OK\"", 1)},
		{"unknown jit", strings.Replace(base, "\"jit\":\"on\"", "\"jit\":\"maybe\"", 1)},
		{"unknown prefix", strings.Replace(base, "\"prefix\":\"src_64\"", "\"prefix\":\"x86\"", 1)},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			if _, err := decodeClientBenchUpload([]byte(testCase.payload)); err == nil {
				t.Fatal("accepted an invalid wire")
			}
		})
	}
}

func TestDecodeClientBenchUploadRejectsUnionConfusion(t *testing.T) {
	uploaded := string(clientBenchUploadedPayload(t, nil))
	cases := []struct {
		name    string
		payload []byte
	}{
		{"uploaded with decline reason", []byte(strings.Replace(uploaded, "\"result\":\"UPLOADED\",", "\"result\":\"UPLOADED\",\"decline_reason\":\"TIMEOUT\",", 1))},
		{"declined with outcome", clientBenchDeclinedPayload(t, func(fields map[string]any) {
			fields["outcome"] = map[string]any{"star": 1, "timed_out": false, "frames": 0, "report_error": false}
		})},
		{"declined with report hash", clientBenchDeclinedPayload(t, func(fields map[string]any) { fields["report_sha256"] = clientBenchTestHash })},
		{"declined with draws", clientBenchDeclinedPayload(t, func(fields map[string]any) { fields["draws"] = 1 })},
		{"declined with reseeds", clientBenchDeclinedPayload(t, func(fields map[string]any) { fields["reseeds"] = 1 })},
		{"declined with frames", clientBenchDeclinedPayload(t, func(fields map[string]any) { fields["frames"] = 1 })},
		{"declined unknown reason", clientBenchDeclinedPayload(t, func(fields map[string]any) { fields["decline_reason"] = "PANIC" })},
		{"declined missing reason", clientBenchDeclinedPayload(t, func(fields map[string]any) { delete(fields, "decline_reason") })},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			if _, err := decodeClientBenchUpload(testCase.payload); err == nil {
				t.Fatal("accepted union confusion")
			}
		})
	}
}

func TestDecodeClientBenchUploadRejectsEmptyAndHugeBodies(t *testing.T) {
	if _, err := decodeClientBenchUpload(nil); err == nil {
		t.Fatal("accepted an empty body")
	}
	if _, err := decodeClientBenchUpload([]byte("[]")); err == nil {
		t.Fatal("accepted a non-object body")
	}
	huge := make([]byte, 1<<20+1)
	for index := range huge {
		huge[index] = ' '
	}
	if _, err := decodeClientBenchUpload(huge); err == nil {
		t.Fatal("accepted an oversized body")
	}
}
