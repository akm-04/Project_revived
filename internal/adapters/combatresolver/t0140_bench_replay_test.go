package combatresolver

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"testing"

	lua "github.com/yuin/gopher-lua"

	"gxb.local/backend/v2/internal/content/combatcorpus"
	"gxb.local/backend/v2/internal/domain/combat"
)

// T0140: replay one persisted client-bench evidence file on the PC through the
// same LuaJIT device path the phone runs, with jit off, and decide which side
// (server reference or phone) the PC reproduces. The evidence carries the
// prepared input, the six-word seed and both canonical reports, so the replay
// needs no snapshot.
type benchReplayEvidence struct {
	BenchID            string          `json:"bench_id"`
	JobIndex           int             `json:"job_index"`
	Mode               string          `json:"mode"`
	EngineABI          string          `json:"engine_abi"`
	Seed               [6]uint32       `json:"seed"`
	PreparedInput      json.RawMessage `json:"prepared_input"`
	ServerReport       string          `json:"server_report"`
	ServerReportSHA256 string          `json:"server_report_sha256"`
	PhoneReport        *string         `json:"phone_report"`
	PhoneReportSHA256  string          `json:"phone_report_sha256"`
	ClientOutcome      combat.Outcome  `json:"client_outcome"`
	ServerOutcome      combat.Outcome  `json:"server_outcome"`
	ClientDraws        uint64          `json:"client_draws"`
	ServerDraws        uint64          `json:"server_draws"`
}

type benchReplaySide struct {
	name     string
	outcome  combat.Outcome
	draws    uint64
	sha256   string
	report   []byte
	evidence bool
}

func (side benchReplaySide) matches(outcome combat.Outcome, draws uint64, sha256 string) bool {
	return side.outcome == outcome && side.draws == draws && side.sha256 == sha256
}

// firstJSONPathDifference walks two decoded JSON values in serialization order
// (objects in sorted key order, arrays by index) and returns the first path
// whose value differs.
func firstJSONPathDifference(left, right any, path string) string {
	if fmt.Sprintf("%T", left) != fmt.Sprintf("%T", right) {
		return fmt.Sprintf("%s: type %T != %T", path, left, right)
	}
	switch leftValue := left.(type) {
	case nil:
		return ""
	case string, bool, json.Number:
		if fmt.Sprint(left) != fmt.Sprint(right) {
			return fmt.Sprintf("%s: %v != %v", path, left, right)
		}
		return ""
	case []any:
		rightValue := right.([]any)
		for index := 0; index < len(leftValue) && index < len(rightValue); index++ {
			if difference := firstJSONPathDifference(leftValue[index], rightValue[index], fmt.Sprintf("%s[%d]", path, index)); difference != "" {
				return difference
			}
		}
		if len(leftValue) != len(rightValue) {
			return fmt.Sprintf("%s: length %d != %d", path, len(leftValue), len(rightValue))
		}
		return ""
	case map[string]any:
		rightValue := right.(map[string]any)
		keys := make([]string, 0, len(leftValue)+len(rightValue))
		for key := range leftValue {
			keys = append(keys, key)
		}
		for key := range rightValue {
			if _, present := leftValue[key]; !present {
				keys = append(keys, key)
			}
		}
		slices.Sort(keys)
		for _, key := range keys {
			if difference := firstJSONPathDifference(leftValue[key], rightValue[key], path+"."+key); difference != "" {
				return difference
			}
		}
		return ""
	}
	return ""
}

func decodeCanonicalReport(t *testing.T, label string, raw []byte) any {
	t.Helper()
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	var decoded any
	if err := decoder.Decode(&decoded); err != nil {
		t.Fatalf("%s: decode report: %v", label, err)
	}
	return decoded
}

func TestBenchEvidenceReplayLuaJIT(t *testing.T) {
	luajit := luajitBinary(t)
	evidencePath := os.Getenv("GXB_BENCH_EVIDENCE")
	if evidencePath == "" {
		t.Skip("GXB_BENCH_EVIDENCE unset: no bench evidence file to replay")
	}
	rawEvidence, err := os.ReadFile(evidencePath)
	if err != nil {
		t.Fatalf("read evidence: %v", err)
	}
	var evidence benchReplayEvidence
	if err := json.Unmarshal(rawEvidence, &evidence); err != nil {
		t.Fatalf("decode evidence: %v", err)
	}
	if evidence.PhoneReport == nil {
		t.Skip("evidence has no phone report: nothing to decide against")
	}
	serverEvidence := benchReplaySide{
		name: "evidence server report", outcome: evidence.ServerOutcome, draws: evidence.ServerDraws,
		sha256: evidence.ServerReportSHA256, report: []byte(evidence.ServerReport), evidence: true,
	}
	phoneEvidence := benchReplaySide{
		name: "evidence phone report", outcome: evidence.ClientOutcome, draws: evidence.ClientDraws,
		sha256: evidence.PhoneReportSHA256, report: []byte(*evidence.PhoneReport), evidence: true,
	}
	if combat.ReportHash(serverEvidence.report) != serverEvidence.sha256 {
		t.Fatalf("evidence server report does not hash to server_report_sha256")
	}
	if combat.ReportHash(phoneEvidence.report) != phoneEvidence.sha256 {
		t.Fatalf("evidence phone report does not hash to phone_report_sha256")
	}

	corpus, err := combatcorpus.Load()
	if err != nil {
		t.Fatal(err)
	}

	server, err := ResolvePrepared(corpus, evidence.PreparedInput, evidence.Seed)
	if err != nil {
		t.Fatalf("server reference: %v", err)
	}
	serverSide := benchReplaySide{
		name: "server reference", outcome: server.Outcome, draws: server.EntropyDraws,
		sha256: combat.ReportHash(server.Report), report: server.Report,
	}

	state := lua.NewState(lua.Options{SkipOpenLibs: true})
	defer state.Close()
	decoded, err := fromJSON(state, evidence.PreparedInput)
	if err != nil {
		t.Fatalf("decode prepared input: %v", err)
	}
	input, ok := decoded.(*lua.LTable)
	if !ok {
		t.Fatal("prepared input is not an object")
	}
	planPath := t.TempDir() + "/plan.lua"
	writePlan(t, planPath, corpus.ID(), []enginePlanJob{{
		name: fmt.Sprintf("evidence job %d", evidence.JobIndex), input: input, seed: evidence.Seed,
	}})
	output := runDeviceHarnessJIT(t, luajit, deviceRoot(t), planPath, "source", true)
	if output.Thrown != "" {
		t.Fatalf("device harness threw: %s", output.Thrown)
	}
	if output.Result == nil {
		t.Fatalf("device harness returned no result")
	}
	if output.Result.Result != "UPLOADED" {
		t.Fatalf("device harness declined: %s %s", output.Result.DeclineReason, output.Result.Detail)
	}
	if output.Result.Outcome == nil {
		t.Fatal("device harness returned no outcome")
	}
	result := output.Result
	pcSide := benchReplaySide{
		name: "PC device path", outcome: combat.Outcome{
			Star: int64(result.Outcome.Star), TimedOut: result.Outcome.TimedOut,
			Frames: int64(result.Outcome.Frames), ReportError: result.Outcome.ReportError,
		},
		draws: result.Draws, sha256: combat.ReportHash([]byte(result.Report)), report: []byte(result.Report),
	}

	t.Logf("evidence %s job %d mode %s seed %v", evidence.BenchID, evidence.JobIndex, evidence.Mode, evidence.Seed)
	t.Logf("server evidence: outcome %+v draws %d sha %s", serverEvidence.outcome, serverEvidence.draws, serverEvidence.sha256)
	t.Logf("phone evidence:  outcome %+v draws %d sha %s", phoneEvidence.outcome, phoneEvidence.draws, phoneEvidence.sha256)
	t.Logf("server reference: outcome %+v draws %d sha %s", serverSide.outcome, serverSide.draws, serverSide.sha256)
	t.Logf("PC device path:  outcome %+v draws %d sha %s", pcSide.outcome, pcSide.draws, pcSide.sha256)

	if !serverSide.matches(serverEvidence.outcome, serverEvidence.draws, serverEvidence.sha256) {
		t.Errorf("the tree's server reference no longer reproduces the evidence server report")
	}
	if difference := firstJSONPathDifference(
		decodeCanonicalReport(t, "server evidence", serverEvidence.report),
		decodeCanonicalReport(t, "phone evidence", phoneEvidence.report), "$"); difference != "" {
		t.Logf("first server/phone report difference: %s", difference)
	}

	matchesServer := pcSide.matches(serverSide.outcome, serverSide.draws, serverSide.sha256)
	matchesPhone := pcSide.matches(phoneEvidence.outcome, phoneEvidence.draws, phoneEvidence.sha256)
	switch {
	case matchesServer && matchesPhone:
		t.Log("PC device path reproduces both reports")
	case matchesServer:
		t.Log("PC device path reproduces the server; the divergence is device-specific")
	case matchesPhone:
		t.Log("PC device path reproduces the phone; the divergence is in the server reference")
	default:
		if difference := firstJSONPathDifference(
			decodeCanonicalReport(t, "PC device path", pcSide.report),
			decodeCanonicalReport(t, "server reference", serverSide.report), "$"); difference != "" {
			t.Logf("first PC/server report difference: %s", difference)
		}
		if difference := firstJSONPathDifference(
			decodeCanonicalReport(t, "PC device path", pcSide.report),
			decodeCanonicalReport(t, "phone evidence", phoneEvidence.report), "$"); difference != "" {
			t.Logf("first PC/phone report difference: %s", difference)
		}
		t.Errorf("PC device path matches neither the server reference nor the phone")
	}
}
