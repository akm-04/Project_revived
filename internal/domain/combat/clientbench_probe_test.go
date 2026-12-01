package combat

import (
	"crypto/sha256"
	"encoding/hex"
	"testing"
)

func reportChunkDigests(report []byte, chunk int) []string {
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

func benchSelfTestDigest() string {
	sum := sha256.Sum256(BenchProbeSelfTestInput)
	return hex.EncodeToString(sum[:])
}

func TestDiffBenchReportLocatesTheFirstDivergentChunk(t *testing.T) {
	report := []byte("0123456789")
	reference := BenchReference{Outcome: Outcome{Star: 2, Frames: 10}, ReportSHA256: ReportHash(report), Report: report}
	probe := func(clientBytes, chunk int, chunks []string, selfTest string) *BenchReportProbe {
		return &BenchReportProbe{Bytes: int64(clientBytes), Chunk: int64(chunk), Chunks: chunks, SelfTest: selfTest}
	}

	t.Run("matching probe", func(t *testing.T) {
		diff := DiffBenchReport(reference, probe(10, 4, reportChunkDigests(report, 4), benchSelfTestDigest()))
		if !diff.Probe || !diff.SelfTestOK || diff.ClientBytes != 10 || diff.ServerBytes != 10 {
			t.Fatalf("diff %+v", diff)
		}
		if diff.FirstDiffChunk != -1 || diff.FirstDiffOffset != 0 || diff.ServerExcerpt != "" {
			t.Fatalf("a matching probe reported a difference %+v", diff)
		}
	})

	t.Run("second chunk differs", func(t *testing.T) {
		chunks := reportChunkDigests(report, 4)
		chunks[1] = reportChunkDigests([]byte("XXXX"), 4)[0]
		diff := DiffBenchReport(reference, probe(10, 4, chunks, benchSelfTestDigest()))
		if diff.FirstDiffChunk != 1 || diff.FirstDiffOffset != 4 || diff.ServerExcerpt != "4567" {
			t.Fatalf("diff %+v", diff)
		}
	})

	t.Run("client report is shorter", func(t *testing.T) {
		diff := DiffBenchReport(reference, probe(8, 4, reportChunkDigests(report[:8], 4), benchSelfTestDigest()))
		if diff.FirstDiffChunk != 2 || diff.FirstDiffOffset != 8 || diff.ServerExcerpt != "89" {
			t.Fatalf("diff %+v", diff)
		}
	})

	t.Run("client report is longer", func(t *testing.T) {
		diff := DiffBenchReport(reference, probe(12, 4, reportChunkDigests([]byte("0123456789zz"), 4), benchSelfTestDigest()))
		if diff.FirstDiffChunk != 2 || diff.FirstDiffOffset != 8 || diff.ServerExcerpt != "89" {
			t.Fatalf("diff %+v", diff)
		}
	})

	t.Run("self test mismatch", func(t *testing.T) {
		diff := DiffBenchReport(reference, probe(10, 4, reportChunkDigests(report, 4), ReportHash([]byte("wrong"))))
		if diff.SelfTestOK {
			t.Fatal("a foreign self-test digest passed")
		}
		if diff.FirstDiffChunk != -1 {
			t.Fatalf("chunks differ although they match %+v", diff)
		}
	})

	t.Run("no probe", func(t *testing.T) {
		diff := DiffBenchReport(reference, nil)
		if diff.Probe || diff.FirstDiffChunk != -1 || diff.ServerBytes != 10 || diff.ServerExcerpt != "" {
			t.Fatalf("diff %+v", diff)
		}
	})
}

func TestBenchReportProbeBounds(t *testing.T) {
	selfTest := benchSelfTestDigest()
	valid := BenchReportProbe{Bytes: 10, Chunk: 4, Chunks: reportChunkDigests([]byte("0123456789"), 4), SelfTest: selfTest}
	if err := valid.Validate(); err != nil {
		t.Fatalf("valid probe refused: %v", err)
	}
	cases := []struct {
		name  string
		probe BenchReportProbe
	}{
		{"zero bytes", BenchReportProbe{Bytes: 0, Chunk: 4, Chunks: nil, SelfTest: selfTest}},
		{"bytes over the report bound", BenchReportProbe{Bytes: BenchProbeMaxReportBytes + 1, Chunk: BenchProbeMaxChunk, SelfTest: selfTest}},
		{"zero chunk", BenchReportProbe{Bytes: 10, Chunk: 0, Chunks: valid.Chunks, SelfTest: selfTest}},
		{"chunk over the bound", BenchReportProbe{Bytes: 10, Chunk: BenchProbeMaxChunk + 1, Chunks: valid.Chunks, SelfTest: selfTest}},
		{"chunk count disagrees with the length", BenchReportProbe{Bytes: 10, Chunk: 4, Chunks: valid.Chunks[:1], SelfTest: selfTest}},
		{"short digest", BenchReportProbe{Bytes: 10, Chunk: 10, Chunks: []string{selfTest[:63]}, SelfTest: selfTest}},
		{"missing self test", BenchReportProbe{Bytes: 10, Chunk: 4, Chunks: valid.Chunks}},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			if err := testCase.probe.Validate(); err == nil {
				t.Fatal("invalid probe accepted")
			}
		})
	}
	uppercase := BenchReportProbe{Bytes: 10, Chunk: 10, Chunks: []string{"ABCDEF0123456789ABCDEF0123456789ABCDEF0123456789ABCDEF0123456789"}, SelfTest: selfTest}
	if err := uppercase.Validate(); err == nil {
		t.Fatal("an uppercase digest was accepted")
	}
}
