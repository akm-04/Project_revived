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
	"gxb.local/backend/v2/internal/foundation/ids"
)

const benchTestContext = "bbbbbbbb-2222-4222-8222-bbbbbbbbbbbb"

// benchDeliveryRun registers one ready run with one pushed job and its server
// reference, so a MID 9901 upload can be recorded directly.
func benchDeliveryRun(t *testing.T, reference d.BenchReference, prepared json.RawMessage) (*ClientBenchRuns, *BenchRun, d.BenchJob) {
	t.Helper()
	run := &BenchRun{
		ID: benchTestID(t), Target: BenchTarget{AccountID: benchTestAccount, PlayerID: 7, LogicalServerID: 3, ContextID: benchTestContext},
		Battles: 1, JIT: d.BenchJITOff, State: d.BenchReady, StartedAt: time.Unix(1700000000, 0).UTC(),
		Modes: []BenchModeRun{{Mode: d.ModeOneOnOne, JobIndexes: []int{0}}},
	}
	attemptID, err := ids.NewUUID()
	if err != nil {
		t.Fatal(err)
	}
	seed := [6]uint32{1, 2, 3, 4, 5, 6}
	job := d.BenchJob{
		AttemptID: attemptID, Mode: d.ModeOneOnOne, EngineABI: d.ClientEngineABI, CorpusID: "corpus",
		TransformID: "transform", SnapshotHash: "snapshot", PreparedInputHash: "prepared",
		Seed: seed, DeadlineUnix: time.Now().Add(time.Hour).Unix(), BenchID: run.ID, Index: 0,
	}
	wire := BenchJobWire{
		AttemptID: attemptID.String(), Mode: string(d.ModeOneOnOne), EngineABI: d.ClientEngineABI,
		CorpusID: "corpus", TransformID: "transform", SnapshotHash: "snapshot", PreparedInputHash: "prepared",
		PreparedInput: prepared, Stream: BenchStreamWire{Policy: d.ClientEntropyPolicyVersion, Seed: seed},
		DeadlineUnix: job.DeadlineUnix, BenchID: run.ID, JobIndex: 0,
	}
	runs := NewClientBenchRuns(time.Unix(1700000000, 0))
	runs.Create(run)
	runs.Update(run.ID, func(current *BenchRun) {
		current.Jobs = []d.BenchJob{job}
		current.Wire = []BenchJobWire{wire}
	})
	if err = runs.RegisterDelivery(run.ID, []d.BenchJob{job}, []d.BenchReference{reference}, d.BenchFaults{}, run.StartedAt); err != nil {
		t.Fatal(err)
	}
	return runs, run, job
}

// TestClientBenchDivergedUploadPersistsReplayEvidence is CLIENT_BATTLE_DETERMINISTIC_MATH_V1
// rule 5: a job whose stored result differs from the server reference writes a
// replayable evidence file from the MID 9901 upload, the operator read returns
// it and the status names it.
func TestClientBenchDivergedUploadPersistsReplayEvidence(t *testing.T) {
	serverReport := `{"frames":900,"star":2}`
	phoneReport := `{"frames":901,"star":2}`
	serverOutcome := d.Outcome{Star: 2, Frames: 900}
	clientOutcome := d.Outcome{Star: 2, Frames: 901}
	preparedInput := json.RawMessage(`{"os_time":1700000000,"team_a":[]}`)
	serverHash := d.ReportHash([]byte(serverReport))
	phoneHash := d.ReportHash([]byte(phoneReport))
	reference := d.BenchReference{Outcome: serverOutcome, ReportSHA256: serverHash, Report: []byte(serverReport), Draws: 7, Reseeds: 1, WallMS: 20}

	runs, run, job := benchDeliveryRun(t, reference, preparedInput)
	evidenceRoot := t.TempDir()
	runs.Evidence = BenchEvidenceStore{Root: evidenceRoot}
	service := ClientBenchService{Runs: runs, Evidence: runs.Evidence}

	state, handled, err := runs.RecordDelivery(benchTestAccount, 7, benchTestContext, ClientUpload{
		AttemptID: job.AttemptID, EngineABI: d.ClientEngineABI, CorpusID: "corpus", EngineMS: 40,
		Result: ClientUploadUploaded, Outcome: clientOutcome, Report: []byte(phoneReport), Draws: 8, Reseeds: 2,
	}, time.Unix(1700000001, 0))
	if err != nil || !handled || state != ClientUploadStored {
		t.Fatalf("recorded state=%q handled=%t err=%v", state, handled, err)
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
		stored.EngineABI != d.ClientEngineABI || stored.Seed != job.Seed ||
		!reflect.DeepEqual(gotInput, wantInput) || stored.ServerReport != serverReport ||
		stored.ServerReportSHA256 != serverHash || stored.PhoneReportSHA256 != phoneHash ||
		stored.PhoneReport == nil || *stored.PhoneReport != phoneReport {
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

	status, err := service.Status(run.ID)
	if err != nil {
		t.Fatal(err)
	}
	if status.Mismatches != 1 || len(status.Evidence) != 1 || status.Evidence[0].JobIndex != 0 ||
		status.Evidence[0].Path != service.Evidence.Path(run.ID, 0) || status.EvidenceDir != service.Evidence.Directory(run.ID) {
		t.Fatalf("status evidence %+v", status)
	}

	commands := ClientBenchCommands{Service: service}
	read, err := commands.evidenceHandler(context.Background(), url.Values{"bench_id": {run.ID}, "job": {"0"}})
	if err != nil {
		t.Fatal(err)
	}
	readEvidence, ok := read.(BenchEvidence)
	if !ok || readEvidence.ServerReport != serverReport || readEvidence.PhoneReport == nil || *readEvidence.PhoneReport != phoneReport {
		t.Fatalf("operator read %#v", read)
	}
}

// TestClientBenchMatchingUploadWritesNoEvidence proves a MATCH writes no
// evidence file.
func TestClientBenchMatchingUploadWritesNoEvidence(t *testing.T) {
	report := []byte(`{"frames":900}`)
	hash := d.ReportHash(report)
	reference := d.BenchReference{Outcome: d.Outcome{Star: 1, Frames: 900}, ReportSHA256: hash, Report: report, Draws: 1, Reseeds: 1}
	runs, run, job := benchDeliveryRun(t, reference, json.RawMessage(`{}`))
	evidenceRoot := t.TempDir()
	runs.Evidence = BenchEvidenceStore{Root: evidenceRoot}

	state, handled, err := runs.RecordDelivery(benchTestAccount, 7, benchTestContext, ClientUpload{
		AttemptID: job.AttemptID, EngineABI: d.ClientEngineABI, CorpusID: "corpus", EngineMS: 10,
		Result: ClientUploadUploaded, Outcome: d.Outcome{Star: 1, Frames: 900}, Report: report, Draws: 1, Reseeds: 1,
	}, time.Unix(1700000001, 0))
	if err != nil || !handled || state != ClientUploadStored {
		t.Fatalf("recorded state=%q handled=%t err=%v", state, handled, err)
	}
	if _, err = runs.Evidence.Read(run.ID, 0); !os.IsNotExist(err) {
		t.Fatalf("a matching job wrote evidence: %v", err)
	}
}

// TestClientBenchSummaryRecordsPhoneCountsAndOutboxDepth proves the MID 9903
// summary lands on the run and only its target account may send it.
func TestClientBenchSummaryRecordsPhoneCountsAndOutboxDepth(t *testing.T) {
	reference := d.BenchReference{Outcome: d.Outcome{Star: 1, Frames: 900}, ReportSHA256: d.ReportHash([]byte("r")), Report: []byte("r")}
	runs, run, job := benchDeliveryRun(t, reference, json.RawMessage(`{}`))
	runs.History = BenchHistoryStore{Root: t.TempDir()}
	runs.Update(run.ID, func(current *BenchRun) { current.FinishedAt = time.Unix(1700000002, 0).UTC() })
	summary := d.BenchSummary{BenchID: run.ID, MaxOutboxDepth: 3, Runs: []d.BenchRunCount{{AttemptID: job.AttemptID, Runs: 2}}}
	if err := runs.RecordSummary(benchTestAccount, summary); err != nil {
		t.Fatal(err)
	}
	record, err := runs.History.Read(run.ID)
	if err != nil {
		t.Fatalf("the summary did not reach the persisted run: %v", err)
	}
	if record.Status.Delivery == nil || record.Status.Delivery.MaxOutboxDepth == nil || *record.Status.Delivery.MaxOutboxDepth != 3 ||
		len(record.Status.Delivery.Jobs) != 1 || record.Status.Delivery.Jobs[0].Runs != 2 {
		t.Fatalf("persisted summary %+v", record.Status.Delivery)
	}
	stored, _ := runs.Get(run.ID)
	if stored.Delivery.maxOutboxDepth == nil || *stored.Delivery.maxOutboxDepth != 3 || stored.Delivery.Jobs[0].Runs != 2 {
		t.Fatalf("summary not recorded: %+v", stored.Delivery)
	}
	if err := runs.RecordSummary("cccccccc-3333-4333-8333-cccccccccccc", summary); err != d.ErrBenchForbidden {
		t.Fatalf("a foreign account recorded the summary: %v", err)
	}
	if err := runs.RecordSummary(benchTestAccount, d.BenchSummary{BenchID: run.ID, MaxOutboxDepth: -1}); err == nil {
		t.Fatal("a negative depth was accepted")
	}
}
