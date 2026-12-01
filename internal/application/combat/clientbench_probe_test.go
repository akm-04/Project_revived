package combat

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"testing"
	"time"

	d "gxb.local/backend/v2/internal/domain/combat"
)

func chunkDigests(report []byte, chunk int) []string {
	digests := make([]string, 0, (len(report)+chunk-1)/chunk)
	for start := 0; start < len(report); start += chunk {
		end := start + chunk
		if end > len(report) {
			end = len(report)
		}
		sum := sha256.Sum256(report[start:end])
		digests = append(digests, hex.EncodeToString(sum[:]))
	}
	return digests
}

func selfTestDigest() string {
	sum := sha256.Sum256(d.BenchProbeSelfTestInput)
	return hex.EncodeToString(sum[:])
}

func TestClientBenchStatusShowsTheReportProbeDiff(t *testing.T) {
	report := []byte(`{"fighter":{"A|1":{"attribute_value":[160.7,3071]},"star":3}}`)
	reference := d.BenchReference{
		Outcome: d.Outcome{Star: 3, Frames: 900}, ReportSHA256: d.ReportHash(report), Report: report, Draws: 7, Reseeds: 1,
	}
	probe := &d.BenchReportProbe{
		Bytes: int64(len(report)), Chunk: 8, Chunks: chunkDigests(report, 8), SelfTest: selfTestDigest(),
	}
	probe.Chunks[1] = chunkDigests([]byte("YYYYYYYY"), 8)[0]
	upload := d.BenchUpload{
		BenchID: benchTestID(t), JobIndex: 0, Result: d.BenchUploaded, Outcome: reference.Outcome,
		ReportSHA256: strings.Repeat("0", 64), ReportProbe: probe, Draws: 7, Reseeds: 1,
		EngineMS: 10, WallMS: 15, JIT: d.BenchJITOn, Prefix: d.BenchPrefixSRC64, Device: "test",
	}
	run := &BenchRun{
		ID: upload.BenchID, Target: BenchTarget{AccountID: benchTestAccount, PlayerID: 7, LogicalServerID: 3},
		PerMode: 1, JIT: d.BenchJITOn, State: d.BenchReady, StartedAt: time.Unix(1700000000, 0).UTC(),
		Modes: []BenchModeRun{{Mode: d.ModeTopFloor, JobIndexes: []int{0}}},
		Jobs:  make([]d.BenchJob, 1), References: []d.BenchReference{reference},
		Results: map[int]d.BenchUpload{0: upload}, Sent: 1,
	}
	runs := NewClientBenchRuns(time.Unix(1700000000, 0))
	runs.Create(run)
	service := ClientBenchService{Runs: runs}
	status, err := service.Status(run.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(status.MismatchDetail) != 1 {
		t.Fatalf("mismatch detail %+v", status.MismatchDetail)
	}
	detail := status.MismatchDetail[0]
	if detail.ReportEqual || !detail.Probe || detail.ClientBytes != int64(len(report)) || detail.ServerBytes != int64(len(report)) {
		t.Fatalf("detail %+v", detail)
	}
	if !detail.SelfTestOK || detail.FirstDiffChunk != 1 || detail.FirstDiffOffset != 8 {
		t.Fatalf("probe diff %+v", detail)
	}
	if detail.ServerExcerpt != string(report[8:16]) {
		t.Fatalf("server excerpt %q", detail.ServerExcerpt)
	}

	diff, mismatch := runs.ReportDiff(benchTestAccount, upload)
	if !mismatch || diff.FirstDiffChunk != 1 || diff.FirstDiffOffset != 8 || diff.ServerExcerpt != string(report[8:16]) {
		t.Fatalf("recorded diff %+v mismatch=%t", diff, mismatch)
	}
	if _, mismatch := runs.ReportDiff("bbbbbbbb-2222-4222-8222-bbbbbbbbbbbb", upload); mismatch {
		t.Fatal("a foreign account read the run's diff")
	}
	if _, mismatch := runs.ReportDiff(benchTestAccount, d.BenchUpload{BenchID: upload.BenchID, JobIndex: 9, Result: d.BenchUploaded}); mismatch {
		t.Fatal("an out-of-range job read the run's diff")
	}
}
