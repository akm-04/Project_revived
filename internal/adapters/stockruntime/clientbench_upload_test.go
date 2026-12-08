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
		"clock_source": "socket.gettime",
		"jit_version":  "LuaJIT 2.1.0-beta3", "arch": "arm64",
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
		upload.JIT != d.BenchJITOn || upload.Prefix != d.BenchPrefixSRC64 || upload.Device != clientBenchTestDevice ||
		upload.JITVersion != "LuaJIT 2.1.0-beta3" || upload.Arch != "arm64" ||
		upload.ClockSource != d.BenchClockWall {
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

// TestDecodeClientBenchUploadAcceptsAnOldClientWithoutRuntimeLabels proves the
// new diagnostics are optional: an upload built by the previous overlay still
// decodes, with empty labels.
func TestDecodeClientBenchUploadAcceptsAnOldClientWithoutRuntimeLabels(t *testing.T) {
	payload := clientBenchUploadedPayload(t, func(fields map[string]any) {
		delete(fields, "jit_version")
		delete(fields, "arch")
		delete(fields, "clock_source")
	})
	upload, err := decodeClientBenchUpload(payload)
	if err != nil {
		t.Fatalf("old upload refused: %v", err)
	}
	if upload.JITVersion != "" || upload.Arch != "" {
		t.Fatalf("labels %q %q", upload.JITVersion, upload.Arch)
	}
	if upload.ClockSource != d.BenchClockUnknown {
		t.Fatalf("an upload without a clock label claims %q", upload.ClockSource)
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
		{"clock label cpu", func(fields map[string]any) { fields["clock_source"] = "os.clock" }, true},
		{"clock label unregistered", func(fields map[string]any) { fields["clock_source"] = "gettimeofday" }, false},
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
		{"jit version maximum", func(fields map[string]any) { fields["jit_version"] = strings.Repeat("v", 64) }, true},
		{"jit version over", func(fields map[string]any) { fields["jit_version"] = strings.Repeat("v", 65) }, false},
		{"arch maximum", func(fields map[string]any) { fields["arch"] = strings.Repeat("a", 64) }, true},
		{"arch over", func(fields map[string]any) { fields["arch"] = strings.Repeat("a", 65) }, false},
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

func clientBenchProbePayload(chunks []any, mutate func(map[string]any)) map[string]any {
	probe := map[string]any{"bytes": 9, "chunk": 512, "chunks": chunks, "self_test": clientBenchTestHash}
	if mutate != nil {
		mutate(probe)
	}
	return probe
}

func TestDecodeClientBenchUploadReportProbe(t *testing.T) {
	upload, err := decodeClientBenchUpload(clientBenchUploadedPayload(t, func(fields map[string]any) {
		fields["report_probe"] = clientBenchProbePayload([]any{clientBenchTestHash}, nil)
	}))
	if err != nil {
		t.Fatalf("valid probe refused: %v", err)
	}
	if upload.ReportProbe == nil || upload.ReportProbe.Bytes != 9 || upload.ReportProbe.Chunk != 512 ||
		len(upload.ReportProbe.Chunks) != 1 || upload.ReportProbe.Chunks[0] != clientBenchTestHash ||
		upload.ReportProbe.SelfTest != clientBenchTestHash {
		t.Fatalf("decoded probe %+v", upload.ReportProbe)
	}
	if upload.ReportProbe.Validate() != nil {
		t.Fatal("the decoded probe does not validate")
	}
	if _, err := decodeClientBenchUpload(clientBenchUploadedPayload(t, nil)); err != nil {
		t.Fatalf("an old client without a probe was refused: %v", err)
	}
}

func TestDecodeClientBenchUploadReportProbeBounds(t *testing.T) {
	nineChunks := make([]any, 9)
	maxChunks := make([]any, 8)
	for index := range nineChunks {
		nineChunks[index] = clientBenchTestHash
	}
	for index := range maxChunks {
		maxChunks[index] = clientBenchTestHash
	}
	cases := []struct {
		name   string
		probe  map[string]any
		accept bool
	}{
		{"chunk of one byte", clientBenchProbePayload(nineChunks, func(probe map[string]any) { probe["chunk"] = 1 }), true},
		{"largest report and chunk", clientBenchProbePayload(maxChunks, func(probe map[string]any) {
			probe["bytes"] = 512 << 10
			probe["chunk"] = 64 << 10
		}), true},
		{"zero bytes", clientBenchProbePayload(nil, func(probe map[string]any) { probe["bytes"] = 0 }), false},
		{"bytes over the report bound", clientBenchProbePayload(nil, func(probe map[string]any) { probe["bytes"] = 512<<10 + 1 }), false},
		{"rounded bytes", clientBenchProbePayload(nil, func(probe map[string]any) { probe["bytes"] = 9.5 }), false},
		{"zero chunk", clientBenchProbePayload([]any{clientBenchTestHash}, func(probe map[string]any) { probe["chunk"] = 0 }), false},
		{"chunk over the bound", clientBenchProbePayload([]any{clientBenchTestHash}, func(probe map[string]any) { probe["chunk"] = 64<<10 + 1 }), false},
		{"missing chunk size", clientBenchProbePayload([]any{clientBenchTestHash}, func(probe map[string]any) { delete(probe, "chunk") }), false},
		{"chunk count disagrees with the length", clientBenchProbePayload([]any{clientBenchTestHash}, func(probe map[string]any) { probe["bytes"] = 10; probe["chunk"] = 4 }), false},
		{"chunks null", clientBenchProbePayload(nil, func(probe map[string]any) { probe["chunks"] = nil }), false},
		{"short chunk digest", clientBenchProbePayload([]any{clientBenchTestHash[:63]}, nil), false},
		{"uppercase chunk digest", clientBenchProbePayload([]any{strings.ToUpper(clientBenchTestHash)}, nil), false},
		{"missing self test", clientBenchProbePayload([]any{clientBenchTestHash}, func(probe map[string]any) { delete(probe, "self_test") }), false},
		{"short self test", clientBenchProbePayload([]any{clientBenchTestHash}, func(probe map[string]any) { probe["self_test"] = clientBenchTestHash[:63] }), false},
		{"unknown probe member", clientBenchProbePayload([]any{clientBenchTestHash}, func(probe map[string]any) { probe["excerpt"] = "x" }), false},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			payload := clientBenchUploadedPayload(t, func(fields map[string]any) { fields["report_probe"] = testCase.probe })
			_, err := decodeClientBenchUpload(payload)
			if testCase.accept && err != nil {
				t.Fatalf("refused: %v", err)
			}
			if !testCase.accept && err == nil {
				t.Fatal("accepted an out-of-bounds probe")
			}
		})
	}
	declined := clientBenchDeclinedPayload(t, func(fields map[string]any) {
		fields["report_probe"] = clientBenchProbePayload([]any{clientBenchTestHash}, nil)
	})
	if _, err := decodeClientBenchUpload(declined); err == nil {
		t.Fatal("a declined upload accepted a report probe")
	}
	base := string(clientBenchUploadedPayload(t, func(fields map[string]any) {
		fields["report_probe"] = clientBenchProbePayload([]any{clientBenchTestHash}, nil)
	}))
	duplicate := strings.Replace(base, `"chunk":512`, `"chunk":512,"chunk":512`, 1)
	if duplicate == base {
		t.Fatal("probe chunk member not found for the duplicate case")
	}
	if _, err := decodeClientBenchUpload([]byte(duplicate)); err == nil {
		t.Fatal("a duplicate probe member was accepted")
	}
}

func clientBenchReportFields() map[string]any {
	return map[string]any{
		"mid": 9903, "token": "bearer", "region": 3, "v_": "1.0", "app_v": "1.0", "platform": 2,
		"bench_id": clientBenchTestID, "job_index": 7, "result": "REPORT",
		"report_bytes": 9, "report_chunk_index": 0, "report_chunk_count": 1,
		"report_data": `{"job":7}`, "report_sha256": clientBenchTestHash,
	}
}

func clientBenchReportPayload(t *testing.T, mutate func(map[string]any)) []byte {
	t.Helper()
	fields := clientBenchReportFields()
	if mutate != nil {
		mutate(fields)
	}
	raw, err := json.Marshal(fields)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func TestDecodeClientBenchReportChunk(t *testing.T) {
	chunk, err := decodeClientBenchReport(clientBenchReportPayload(t, nil))
	if err != nil {
		t.Fatalf("valid report chunk refused: %v", err)
	}
	if chunk.BenchID != clientBenchTestID || chunk.JobIndex != 7 || chunk.Bytes != 9 || chunk.ChunkIndex != 0 ||
		chunk.ChunkCount != 1 || string(chunk.Data) != `{"job":7}` || chunk.ReportSHA256 != clientBenchTestHash {
		t.Fatalf("chunk %+v", chunk)
	}
	for name, mutate := range map[string]func(map[string]any){
		"wrong result":      func(fields map[string]any) { fields["result"] = "UPLOADED" },
		"missing data":      func(fields map[string]any) { delete(fields, "report_data") },
		"unknown member":    func(fields map[string]any) { fields["jit"] = "off" },
		"short chunk":       func(fields map[string]any) { fields["report_data"] = `{"job":` },
		"wrong chunk count": func(fields map[string]any) { fields["report_chunk_count"] = 2 },
		"chunk over bytes":  func(fields map[string]any) { fields["report_bytes"] = 3; fields["report_chunk_count"] = 1 },
		"bad report hash":   func(fields map[string]any) { fields["report_sha256"] = strings.Repeat("z", 64) },
		"missing job index": func(fields map[string]any) { delete(fields, "job_index") },
		"fractional count":  func(fields map[string]any) { fields["report_chunk_count"] = 1.5 },
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := decodeClientBenchReport(clientBenchReportPayload(t, mutate)); err == nil {
				t.Fatal("invalid report chunk accepted")
			}
		})
	}
}
