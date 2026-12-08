package combat

import (
	"context"
	"encoding/json"
	"net/url"
	"os"
	"reflect"
	"testing"
	"time"

	d "gxb.local/backend/v2/internal/domain/combat"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/ids"
)

func benchEvidenceActor(t *testing.T) identity.ActorContext {
	t.Helper()
	parsed, err := ids.ParseUUID(benchTestAccount)
	if err != nil {
		t.Fatal(err)
	}
	account, err := identity.AccountIDFrom(parsed)
	if err != nil {
		t.Fatal(err)
	}
	return identity.ActorContext{AccountID: account, PlayerID: 7, LogicalServerID: 3}
}

// TestClientBenchMismatchPersistsReplayEvidence is CLIENT_BATTLE_DETERMINISTIC_MATH_V1
// rule 5: a diverged job writes a replayable evidence file, the operator read
// returns it, the status names it, and the phone's full report fills it once the
// requested chunks arrive.
func TestClientBenchMismatchPersistsReplayEvidence(t *testing.T) {
	serverReport := `{"frames":900,"star":2}`
	phoneReport := `{"frames":901,"star":2}`
	serverOutcome := d.Outcome{Star: 2, Frames: 900}
	clientOutcome := d.Outcome{Star: 2, Frames: 901}
	preparedInput := json.RawMessage(`{"os_time":1700000000,"team_a":[]}`)
	seed := [6]uint32{1, 2, 3, 4, 5, 6}
	serverHash := d.ReportHash([]byte(serverReport))
	phoneHash := d.ReportHash([]byte(phoneReport))

	runs := NewClientBenchRuns(time.Unix(1700000000, 0))
	run := &BenchRun{
		ID: benchTestID(t), Target: BenchTarget{AccountID: benchTestAccount, PlayerID: 7, LogicalServerID: 3},
		PerMode: 1, JIT: d.BenchJITOff, State: d.BenchReady, StartedAt: time.Unix(1700000000, 0).UTC(),
		Modes: []BenchModeRun{{Mode: d.ModeOneOnOne, JobIndexes: []int{0}}},
		Jobs:  []d.BenchJob{{Mode: d.ModeOneOnOne, EngineABI: d.ClientEngineABI, DeadlineUnix: time.Now().Add(time.Hour).Unix(), BenchID: "0123456789abcdef0123456789abcdef"}},
		Wire: []BenchJobWire{{
			AttemptID: "11111111-1111-4111-8111-111111111111", Mode: string(d.ModeOneOnOne), EngineABI: d.ClientEngineABI,
			PreparedInput: preparedInput, Stream: BenchStreamWire{Policy: d.ClientEntropyPolicyVersion, Seed: seed},
			BenchID: "0123456789abcdef0123456789abcdef", JobIndex: 0,
		}},
		References: []d.BenchReference{{Outcome: serverOutcome, ReportSHA256: serverHash, Report: []byte(serverReport), Draws: 7, Reseeds: 1}},
		Results:    map[int]d.BenchUpload{},
		Sent:       1,
	}
	run.Jobs[0].BenchID = run.ID
	run.Wire[0].BenchID = run.ID
	runs.Create(run)

	service := ClientBenchService{Runs: runs, Evidence: BenchEvidenceStore{Root: t.TempDir()}}
	upload := d.BenchUpload{
		BenchID: run.ID, JobIndex: 0, Result: d.BenchUploaded, Outcome: clientOutcome,
		ReportSHA256: phoneHash, Draws: 8, Reseeds: 2,
	}
	if _, err := service.Record(benchTestAccount, upload); err != nil {
		t.Fatal(err)
	}
	actor := benchEvidenceActor(t)
	requested, err := service.RecordMismatchForActor(context.Background(), actor, upload)
	if err != nil || !requested {
		t.Fatalf("mismatch requested=%t err=%v", requested, err)
	}

	stored, err := service.Evidence.Read(run.ID, 0)
	if err != nil {
		t.Fatal(err)
	}
	var wantInput, gotInput any
	if err = json.Unmarshal(preparedInput, &wantInput); err != nil {
		t.Fatal(err)
	}
	if err = json.Unmarshal(stored.PreparedInput, &gotInput); err != nil {
		t.Fatal(err)
	}
	if stored.BenchID != run.ID || stored.JobIndex != 0 || stored.Mode != string(d.ModeOneOnOne) ||
		stored.EngineABI != d.ClientEngineABI || stored.Seed != seed ||
		!reflect.DeepEqual(gotInput, wantInput) || stored.ServerReport != serverReport ||
		stored.ServerReportSHA256 != serverHash || stored.PhoneReportSHA256 != phoneHash || stored.PhoneReport != nil {
		t.Fatalf("evidence %+v", stored)
	}
	if stored.ClientDraws != 8 || stored.ServerDraws != 7 || stored.ClientReseeds != 2 || stored.ServerReseeds != 1 ||
		stored.ClientOutcome != clientOutcome || stored.ServerOutcome != serverOutcome {
		t.Fatalf("evidence comparison %+v", stored)
	}
	raw, err := os.ReadFile(service.Evidence.Path(run.ID, 0))
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]json.RawMessage
	if err = json.Unmarshal(raw, &fields); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{
		"bench_id", "job_index", "mode", "engine_abi", "seed", "prepared_input", "server_report",
		"server_report_sha256", "phone_report", "phone_report_sha256",
	} {
		if _, found := fields[key]; !found {
			t.Fatalf("evidence file is missing %q: %s", key, raw)
		}
	}
	if string(fields["phone_report"]) != "null" {
		t.Fatalf("missing phone report is not null: %s", fields["phone_report"])
	}

	status, err := service.Status(run.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(status.Evidence) != 1 || status.Evidence[0].JobIndex != 0 || status.Evidence[0].Path != service.Evidence.Path(run.ID, 0) {
		t.Fatalf("status evidence %+v", status.Evidence)
	}
	if status.EvidenceDir != service.Evidence.Directory(run.ID) {
		t.Fatalf("status evidence dir %q", status.EvidenceDir)
	}

	commands := ClientBenchCommands{Service: service}
	read, err := commands.evidenceHandler(context.Background(), url.Values{"bench_id": {run.ID}, "job": {"0"}})
	if err != nil {
		t.Fatal(err)
	}
	readEvidence, ok := read.(BenchEvidence)
	if !ok || readEvidence.ServerReport != serverReport || readEvidence.PhoneReport != nil {
		t.Fatalf("operator read %#v", read)
	}

	chunk := d.BenchReportChunk{
		BenchID: run.ID, JobIndex: 0, Bytes: int64(len(phoneReport)), ChunkIndex: 0, ChunkCount: 1,
		Data: []byte(phoneReport), ReportSHA256: phoneHash,
	}
	if err = service.RecordReportChunkForActor(context.Background(), actor, chunk); err != nil {
		t.Fatal(err)
	}
	stored, err = service.Evidence.Read(run.ID, 0)
	if err != nil {
		t.Fatal(err)
	}
	if stored.PhoneReport == nil || *stored.PhoneReport != phoneReport || stored.PhoneReportSHA256 != phoneHash {
		t.Fatalf("phone report not filled: %+v", stored)
	}
}

// TestClientBenchMatchingJobRequestsNoEvidence proves a MATCH writes no
// evidence and asks the phone for nothing.
func TestClientBenchMatchingJobRequestsNoEvidence(t *testing.T) {
	report := []byte(`{"frames":900}`)
	hash := d.ReportHash(report)
	run := &BenchRun{
		ID: benchTestID(t), Target: BenchTarget{AccountID: benchTestAccount, PlayerID: 7, LogicalServerID: 3},
		Jobs:       []d.BenchJob{{DeadlineUnix: time.Now().Add(time.Hour).Unix()}},
		Wire:       []BenchJobWire{{}},
		References: []d.BenchReference{{Outcome: d.Outcome{Star: 1, Frames: 900}, ReportSHA256: hash, Report: report, Draws: 1, Reseeds: 1}},
		Results:    map[int]d.BenchUpload{},
	}
	runs := NewClientBenchRuns(time.Unix(1700000000, 0))
	runs.Create(run)
	service := ClientBenchService{Runs: runs, Evidence: BenchEvidenceStore{Root: t.TempDir()}}
	upload := d.BenchUpload{BenchID: run.ID, JobIndex: 0, Result: d.BenchUploaded, Outcome: d.Outcome{Star: 1, Frames: 900}, ReportSHA256: hash, Draws: 1, Reseeds: 1}
	if _, err := service.Record(benchTestAccount, upload); err != nil {
		t.Fatal(err)
	}
	requested, err := service.RecordMismatchForActor(context.Background(), benchEvidenceActor(t), upload)
	if err != nil || requested {
		t.Fatalf("matching job requested=%t err=%v", requested, err)
	}
	if _, err = service.Evidence.Read(run.ID, 0); !os.IsNotExist(err) {
		t.Fatalf("a matching job wrote evidence: %v", err)
	}
}
