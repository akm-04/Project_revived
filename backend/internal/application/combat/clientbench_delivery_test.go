package combat

import (
	"bytes"
	"encoding/json"
	"errors"
	"path/filepath"
	"testing"
	"time"

	d "gxb.local/backend/v2/internal/domain/combat"
	"gxb.local/backend/v2/internal/foundation/ids"
)

func deliveryTestAttempt(t *testing.T) ids.UUID {
	t.Helper()
	id, err := ids.NewUUID()
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func deliveryTestRun(t *testing.T, count int, faults d.BenchFaults) (*ClientBenchRuns, string, []d.BenchJob) {
	t.Helper()
	runs := NewClientBenchRuns(time.Unix(1700000000, 0))
	run := &BenchRun{
		ID: "0123456789abcdef0123456789abcdef", Target: BenchTarget{
			AccountID: "aaaaaaaa-1111-4111-8111-aaaaaaaaaaaa", PlayerID: 77,
			LogicalServerID: 3, ContextID: "bbbbbbbb-2222-4222-8222-bbbbbbbbbbbb",
		},
		State: d.BenchReady, Modes: []BenchModeRun{{Mode: d.ModeTopFloor}},
		Delivery: &BenchDeliveryState{Faults: faults},
	}
	runs.Create(run)
	jobs := make([]d.BenchJob, 0, count)
	for index := 0; index < count; index++ {
		jobs = append(jobs, d.BenchJob{
			AttemptID: deliveryTestAttempt(t), Mode: d.ModeTopFloor, EngineABI: d.ClientEngineABI,
			CorpusID: "abcdef0123456789abcdef0123456789abcdef0123456789abcdef0123456789", Index: index, BenchID: run.ID,
		})
	}
	references := make([]d.BenchReference, count)
	for index := range references {
		references[index] = d.BenchReference{Outcome: d.Outcome{Star: 2, Frames: 100}, ReportSHA256: d.ReportHash([]byte("{}")), Report: []byte("{}"), Draws: 7, Reseeds: 1, WallMS: 20}
	}
	if err := runs.RegisterDelivery(run.ID, jobs, references, faults, time.Unix(1700000000, 0)); err != nil {
		t.Fatalf("register: %v", err)
	}
	return runs, run.ID, jobs
}

func deliveryTestUpload(attemptID ids.UUID, engineMS int64, report string) ClientUpload {
	return ClientUpload{
		AttemptID: attemptID, EngineABI: d.ClientEngineABI,
		CorpusID: "abcdef0123456789abcdef0123456789abcdef0123456789abcdef0123456789",
		EngineMS: engineMS, WallMS: engineMS + 40, SetupMS: 20, Result: ClientUploadUploaded,
		Outcome: d.Outcome{Star: 2, Frames: 100, TimedOut: false, ReportError: false},
		Report:  []byte(report), Draws: 7, Reseeds: 1,
	}
}

func TestDeliveryRecordStoredThenIdempotent(t *testing.T) {
	runs, _, jobs := deliveryTestRun(t, 2, d.BenchFaults{})
	account, player, contextID := "aaaaaaaa-1111-4111-8111-aaaaaaaaaaaa", int64(77), "bbbbbbbb-2222-4222-8222-bbbbbbbbbbbb"
	upload := deliveryTestUpload(jobs[0].AttemptID, 250, "{\"a\":1}")
	now := time.Unix(1700000100, 0)
	state, handled, err := runs.RecordDelivery(account, player, contextID, upload, now)
	if err != nil || !handled || state != ClientUploadStored {
		t.Fatalf("stored state=%q handled=%v err=%v", state, handled, err)
	}
	state, handled, err = runs.RecordDelivery(account, player, contextID, upload, now.Add(time.Second))
	if err != nil || !handled || state != ClientUploadIdempotent {
		t.Fatalf("idempotent state=%q handled=%v err=%v", state, handled, err)
	}
	changed := upload
	changed.Report = []byte("{\"a\":2}")
	if _, handled, err = runs.RecordDelivery(account, player, contextID, changed, now); !errors.Is(err, ErrClientBattleConflict) || !handled {
		t.Fatalf("changed result err=%v handled=%v", err, handled)
	}
	if _, handled, err = runs.RecordDelivery("cccccccc-3333-4333-8333-cccccccccccc", player, contextID, upload, now); !errors.Is(err, d.ErrBenchForbidden) || !handled {
		t.Fatalf("foreign account err=%v handled=%v", err, handled)
	}
	unknown := deliveryTestUpload(deliveryTestAttempt(t), 10, "{}")
	if _, handled, _ = runs.RecordDelivery(account, player, contextID, unknown, now); handled {
		t.Fatal("an unregistered attempt was handled by the bench")
	}
	run, found := runs.Get(jobs[0].BenchID)
	if !found || run.Delivery == nil || run.Delivery.stored != 1 || run.Delivery.duplicates != 1 {
		t.Fatalf("delivery state %+v", run.Delivery)
	}
}

// TestDeliveryCompletionMarksTheRunDone is CLIENT_BENCH_V2: the last stored or
// declined result moves the run out of READY into DONE and persists that state,
// so the status read, the history row and the GUI stop showing READY forever.
func TestDeliveryCompletionMarksTheRunDone(t *testing.T) {
	root := t.TempDir()
	runs, runID, jobs := deliveryTestRun(t, 2, d.BenchFaults{})
	runs.History = BenchHistoryStore{Root: filepath.Join(root, "bench-runs")}
	account, player, contextID := "aaaaaaaa-1111-4111-8111-aaaaaaaaaaaa", int64(77), "bbbbbbbb-2222-4222-8222-bbbbbbbbbbbb"
	now := time.Unix(1700000100, 0)
	if _, _, err := runs.RecordDelivery(account, player, contextID, deliveryTestUpload(jobs[0].AttemptID, 100, "{}"), now); err != nil {
		t.Fatal(err)
	}
	run, _ := runs.Get(runID)
	if run.State != d.BenchReady {
		t.Fatalf("the first of two results moved the run to %s", run.State)
	}
	if _, _, err := runs.RecordDelivery(account, player, contextID, deliveryTestUpload(jobs[1].AttemptID, 100, "{}"), now.Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	run, _ = runs.Get(runID)
	if run.State != d.BenchDone || run.FinishedAt.IsZero() {
		t.Fatalf("finished run state=%s finished=%v", run.State, run.FinishedAt)
	}
	if !run.State.Terminal() {
		t.Fatalf("%s is not terminal", run.State)
	}
	record, err := runs.History.Read(runID)
	if err != nil {
		t.Fatal(err)
	}
	if record.Summary.State != string(d.BenchDone) || record.Status.State != string(d.BenchDone) {
		t.Fatalf("persisted state summary=%q status=%q", record.Summary.State, record.Status.State)
	}
}

// TestDeliveryTimeoutMarksTheRunTimedOut keeps a phone that never answers
// distinct from an internal failure: the run becomes TIMED_OUT with its reason.
func TestDeliveryTimeoutMarksTheRunTimedOut(t *testing.T) {
	runs, runID, _ := deliveryTestRun(t, 1, d.BenchFaults{})
	deadline := time.Unix(1700000000, 0).Add(time.Duration(BenchJobDeadlineSeconds) * time.Second)
	runs.Update(runID, func(run *BenchRun) {
		run.Jobs = []d.BenchJob{{DeadlineUnix: deadline.Unix()}}
	})
	runs.ExpireIfTimedOut(runID, deadline.Add(time.Second))
	run, found := runs.Get(runID)
	if !found || run.State != d.BenchTimedOut || run.Failure == "" || run.FinishedAt.IsZero() {
		t.Fatalf("timed-out run %+v", run)
	}
	if !run.State.Terminal() {
		t.Fatalf("%s is not terminal", run.State)
	}
}

func TestDeliveryDeclinedRecordsRefusal(t *testing.T) {
	runs, _, jobs := deliveryTestRun(t, 1, d.BenchFaults{})
	state, handled, err := runs.RecordDelivery("aaaaaaaa-1111-4111-8111-aaaaaaaaaaaa", 77, "bbbbbbbb-2222-4222-8222-bbbbbbbbbbbb",
		ClientUpload{AttemptID: jobs[0].AttemptID, EngineABI: d.ClientEngineABI, CorpusID: jobs[0].CorpusID, Result: ClientUploadDeclined, DeclineReason: d.DeclineRuntimeError},
		time.Unix(1700000100, 0))
	if err != nil || !handled || state != ClientUploadStateDeclined {
		t.Fatalf("declined state=%q handled=%v err=%v", state, handled, err)
	}
	run, _ := runs.Get(jobs[0].BenchID)
	if run.Delivery.refusals != 1 || run.Delivery.stored != 0 {
		t.Fatalf("refusals %+v", run.Delivery)
	}
}

func TestDeliveryFaultPlans(t *testing.T) {
	cases := []struct {
		name      string
		faults    d.BenchFaults
		wantFault string
		wantAck   int
	}{
		{"retryable", d.BenchFaults{RetryableErrorEvery: 1}, DeliveryFaultRetryableError, 0},
		{"partial", d.BenchFaults{PartialAckEvery: 1}, DeliveryFaultPartialAck, 2},
		{"drop", d.BenchFaults{DropReplyEvery: 1}, DeliveryFaultDropReply, 0},
		{"none", d.BenchFaults{}, "", 0},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			runs, _, jobs := deliveryTestRun(t, 3, testCase.faults)
			attempts := []ids.UUID{jobs[0].AttemptID, jobs[1].AttemptID, jobs[2].AttemptID}
			plan, planned := runs.PlanDeliveryRequest(attempts)
			if !planned || plan.Fault != testCase.wantFault || plan.AckLimit != testCase.wantAck {
				t.Fatalf("plan %+v planned=%v", plan, planned)
			}
		})
	}
}

func TestDeliveryFaultPeriodsAndMixedRunRejected(t *testing.T) {
	runs, _, jobs := deliveryTestRun(t, 4, d.BenchFaults{DropReplyEvery: 2})
	if plan, planned := runs.PlanDeliveryRequest([]ids.UUID{jobs[0].AttemptID}); !planned || plan.Fault != "" {
		t.Fatalf("first request plan %+v", plan)
	}
	if plan, planned := runs.PlanDeliveryRequest([]ids.UUID{jobs[1].AttemptID}); !planned || plan.Fault != DeliveryFaultDropReply {
		t.Fatalf("second request plan %+v", plan)
	}
	other, _, otherJobs := deliveryTestRun(t, 1, d.BenchFaults{})
	if _, planned := runs.PlanDeliveryRequest([]ids.UUID{jobs[0].AttemptID, otherJobs[0].AttemptID}); planned {
		t.Fatal("a chunk spanning two runs was planned")
	}
	if _, planned := other.PlanDeliveryRequest([]ids.UUID{deliveryTestAttempt(t)}); planned {
		t.Fatal("an unknown attempt was planned")
	}
}

func TestDeliveryStatusSummary(t *testing.T) {
	runs, runID, jobs := deliveryTestRun(t, 2, d.BenchFaults{})
	account, player, contextID := "aaaaaaaa-1111-4111-8111-aaaaaaaaaaaa", int64(77), "bbbbbbbb-2222-4222-8222-bbbbbbbbbbbb"
	base := time.Unix(1700000000, 0)
	runs.Update(runID, func(run *BenchRun) { run.Delivery.IssuedAt = base })
	if _, _, err := runs.RecordDelivery(account, player, contextID, deliveryTestUpload(jobs[0].AttemptID, 100, "{}"), base.Add(2*time.Second)); err != nil {
		t.Fatal(err)
	}
	plan, planned := runs.PlanDeliveryRequest([]ids.UUID{jobs[0].AttemptID})
	if !planned {
		t.Fatal("not planned")
	}
	runs.RecordDeliveryRequest(plan, DeliveryRequestObservation{ReceivedAt: base.Add(2 * time.Second), Results: 1, RawBytes: 100, RequestBytes: 120, Latency: 15 * time.Millisecond, States: []string{"STORED"}})
	if _, _, err := runs.RecordDelivery(account, player, contextID, deliveryTestUpload(jobs[1].AttemptID, 100, "{}"), base.Add(4*time.Second)); err != nil {
		t.Fatal(err)
	}
	plan, _ = runs.PlanDeliveryRequest([]ids.UUID{jobs[1].AttemptID})
	runs.RecordDeliveryRequest(plan, DeliveryRequestObservation{ReceivedAt: base.Add(4 * time.Second), Results: 1, RawBytes: 90, RequestBytes: 110, Latency: 20 * time.Millisecond, States: []string{"STORED"}})
	run, _ := runs.Get(runID)
	status := buildDeliveryStatus(run)
	if status == nil || status.JobCount != 2 || status.Stored != 2 || status.Pending != 0 || !status.Complete {
		t.Fatalf("status %+v", status)
	}
	if status.TotalWallMS != 4000 || status.TimeToArrival.Samples != 2 || status.TimeToArrival.MaxMS != 4000 {
		t.Fatalf("wall=%d arrival=%+v", status.TotalWallMS, status.TimeToArrival)
	}
	if status.Jobs[0].WallMS != 140 || status.Jobs[0].SetupMS != 20 || status.Jobs[0].ServerMS != 20 {
		t.Fatalf("timing row %+v", status.Jobs[0])
	}
	if status.PhoneWall.Samples != 2 || status.PhoneWall.MeanMS != 140 || status.PhoneSetup.MeanMS != 20 || status.OutsideEngine.MeanMS != 20 {
		t.Fatalf("phone timing wall=%+v setup=%+v outside=%+v", status.PhoneWall, status.PhoneSetup, status.OutsideEngine)
	}
	if status.Gap.Samples != 1 || status.Gap.MeanMS != 2000 || status.Jobs[1].GapMS != 2000 {
		t.Fatalf("battle gap %+v rows=%d/%d", status.Gap, status.Jobs[0].GapMS, status.Jobs[1].GapMS)
	}
	encoded, err := json.Marshal(status)
	if err != nil {
		t.Fatal(err)
	}
	for _, field := range []string{
		`"phone_wall"`, `"phone_setup"`, `"outside_engine"`, `"gap"`,
		`"wall_ms"`, `"setup_ms"`, `"server_ms"`, `"gap_ms"`,
	} {
		if !bytes.Contains(encoded, []byte(field)) {
			t.Fatalf("delivery status JSON lost %s", field)
		}
	}
	if status.RequestCount != 2 || status.MeanResultsPerRequest != 1 || len(status.Requests) != 2 {
		t.Fatalf("requests %+v", status)
	}
	if status.Requests[0].RawBytes != 100 || status.Requests[0].RequestBytes != 120 || status.Requests[0].LatencyMS != 15 {
		t.Fatalf("request row %+v", status.Requests[0])
	}
	if status.MaxOutboxDepth != nil {
		t.Fatalf("an unreported outbox depth was invented: %v", *status.MaxOutboxDepth)
	}
	if !runs.SetDeliveryOutboxDepth(runID, 9) {
		t.Fatal("outbox depth was not recorded")
	}
	run, _ = runs.Get(runID)
	if status = buildDeliveryStatus(run); status.MaxOutboxDepth == nil || *status.MaxOutboxDepth != 9 {
		t.Fatalf("outbox depth %+v", status.MaxOutboxDepth)
	}
}

func TestDeliveryCleanupRemovesBindings(t *testing.T) {
	runs, runID, jobs := deliveryTestRun(t, 1, d.BenchFaults{})
	if !runs.CleanupDelivery(runID) {
		t.Fatal("cleanup refused a known run")
	}
	if _, handled, _ := runs.RecordDelivery("aaaaaaaa-1111-4111-8111-aaaaaaaaaaaa", 77, "bbbbbbbb-2222-4222-8222-bbbbbbbbbbbb", deliveryTestUpload(jobs[0].AttemptID, 1, "{}"), time.Now()); handled {
		t.Fatal("a cleaned bench attempt still reached the bench")
	}
	if runs.CleanupDelivery(runID) {
		t.Fatal("cleanup reported a second delivery run")
	}
}
