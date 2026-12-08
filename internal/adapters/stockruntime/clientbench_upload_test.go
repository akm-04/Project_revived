package stockruntime

import (
	"encoding/json"
	"strings"
	"testing"
)

const (
	clientBenchTestID      = "0123456789abcdef0123456789abcdef"
	clientBenchTestAttempt = "11111111-1111-4111-8111-111111111111"
)

// clientBenchSummaryFields is one complete MID 9903 summary body as the battle
// overlay sends it: the stock request wrapper plus the harness's own members.
func clientBenchSummaryFields() map[string]any {
	return map[string]any{
		"mid": 9903, "token": "bearer", "region": 3, "v_": "1.0", "app_v": "1.0", "platform": 2,
		"bench_id": clientBenchTestID, "result": "SUMMARY", "max_outbox_depth": 3,
		"runs": []any{map[string]any{"attempt_id": clientBenchTestAttempt, "runs": 2}},
	}
}

func clientBenchSummaryPayload(t *testing.T, mutate func(map[string]any)) []byte {
	t.Helper()
	fields := clientBenchSummaryFields()
	if mutate != nil {
		mutate(fields)
	}
	raw, err := json.Marshal(fields)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func TestDecodeClientBenchSummary(t *testing.T) {
	summary, err := decodeClientBenchSummary(clientBenchSummaryPayload(t, nil))
	if err != nil {
		t.Fatalf("valid summary refused: %v", err)
	}
	if summary.BenchID != clientBenchTestID || summary.MaxOutboxDepth != 3 || len(summary.Runs) != 1 ||
		summary.Runs[0].AttemptID.String() != clientBenchTestAttempt || summary.Runs[0].Runs != 2 {
		t.Fatalf("decoded summary %+v", summary)
	}
	if err = summary.Validate(); err != nil {
		t.Fatalf("decoded summary does not validate: %v", err)
	}
	empty, err := decodeClientBenchSummary(clientBenchSummaryPayload(t, func(fields map[string]any) {
		fields["runs"] = []any{}
		fields["max_outbox_depth"] = 0
	}))
	if err != nil || len(empty.Runs) != 0 || empty.MaxOutboxDepth != 0 {
		t.Fatalf("empty summary %+v err %v", empty, err)
	}
}

func TestDecodeClientBenchSummaryRejectsInvalidWire(t *testing.T) {
	base := string(clientBenchSummaryPayload(t, nil))
	cases := []struct {
		name    string
		payload []byte
	}{
		{"old per-job result", clientBenchSummaryPayload(t, func(fields map[string]any) {
			delete(fields, "runs")
			delete(fields, "max_outbox_depth")
			fields["job_index"] = 7
			fields["outcome"] = map[string]any{"star": 1}
		})},
		{"unknown result", []byte(strings.Replace(base, `"result":"SUMMARY"`, `"result":"UPLOADED"`, 1))},
		{"missing result", []byte(strings.Replace(base, `"result":"SUMMARY",`, "", 1))},
		{"missing bench id", []byte(strings.Replace(base, `"bench_id":"`+clientBenchTestID+`",`, "", 1))},
		{"missing depth", []byte(strings.Replace(base, `"max_outbox_depth":3,`, "", 1))},
		{"negative depth", []byte(strings.Replace(base, `"max_outbox_depth":3`, `"max_outbox_depth":-1`, 1))},
		{"depth over", []byte(strings.Replace(base, `"max_outbox_depth":3`, `"max_outbox_depth":257`, 1))},
		{"quoted depth", []byte(strings.Replace(base, `"max_outbox_depth":3`, `"max_outbox_depth":"3"`, 1))},
		{"zero runs", []byte(strings.Replace(base, `"runs":2`, `"runs":0`, 1))},
		{"runs over", []byte(strings.Replace(base, `"runs":2`, `"runs":1001`, 1))},
		{"bad attempt id", []byte(strings.Replace(base, clientBenchTestAttempt, "not-a-uuid", 1))},
		{"missing attempt id", []byte(strings.Replace(base, `"attempt_id":"`+clientBenchTestAttempt+`",`, "", 1))},
		{"missing runs", []byte(strings.Replace(base, `,"runs":2`, "", 1))},
		{"unknown field", []byte(strings.Replace(base, `"max_outbox_depth":3,`, `"max_outbox_depth":3,"snapshot_hash":"x",`, 1))},
		{"duplicate field", []byte(strings.Replace(base, `"max_outbox_depth":3,`, `"max_outbox_depth":3,"max_outbox_depth":3,`, 1))},
		{"trailing document", []byte(base + "{}")},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			if _, err := decodeClientBenchSummary(testCase.payload); err == nil {
				t.Fatal("accepted an invalid summary wire")
			}
		})
	}
	// Two rows naming the same attempt id are refused by Validate.
	duplicate := clientBenchSummaryPayload(t, func(fields map[string]any) {
		fields["runs"] = []any{
			map[string]any{"attempt_id": clientBenchTestAttempt, "runs": 1},
			map[string]any{"attempt_id": clientBenchTestAttempt, "runs": 2},
		}
	})
	if _, err := decodeClientBenchSummary(duplicate); err == nil {
		t.Fatal("a repeated attempt id was accepted")
	}
}

func TestDecodeClientBenchSummaryRejectsEmptyAndHugeBodies(t *testing.T) {
	if _, err := decodeClientBenchSummary(nil); err == nil {
		t.Fatal("accepted an empty body")
	}
	if _, err := decodeClientBenchSummary([]byte("[]")); err == nil {
		t.Fatal("accepted a non-object body")
	}
	huge := make([]byte, 1<<20+1)
	for index := range huge {
		huge[index] = ' '
	}
	if _, err := decodeClientBenchSummary(huge); err == nil {
		t.Fatal("accepted an oversized body")
	}
}
