package combat

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	d "gxb.local/backend/v2/internal/domain/combat"
	"gxb.local/backend/v2/internal/foundation/ids"
	"gxb.local/backend/v2/internal/foundation/tx"
	"gxb.local/backend/v2/internal/protocol/limits"
	"gxb.local/backend/v2/internal/protocol/realtime"
)

const benchTestAccount = "aaaaaaaa-1111-4111-8111-aaaaaaaaaaaa"

func benchTestID(t *testing.T) string {
	t.Helper()
	raw, err := ids.NewUUID()
	if err != nil {
		t.Fatal(err)
	}
	return strings.ReplaceAll(raw.String(), "-", "")
}

func benchTestWire(count int) []BenchJobWire {
	wire := make([]BenchJobWire, 0, count)
	for index := 0; index < count; index++ {
		wire = append(wire, BenchJobWire{BenchID: "0123456789abcdef0123456789abcdef", JobIndex: index})
	}
	return wire
}

func benchTestRun(t *testing.T) (*ClientBenchRuns, *BenchRun) {
	t.Helper()
	runs := NewClientBenchRuns(time.Unix(1700000000, 0))
	run := &BenchRun{
		ID: benchTestID(t), Target: BenchTarget{AccountID: benchTestAccount, PlayerID: 7, LogicalServerID: 3},
		Battles: 1, JIT: d.BenchJITOn, State: d.BenchReady, StartedAt: time.Unix(1700000000, 0).UTC(),
		Modes: []BenchModeRun{}, Delivery: &BenchDeliveryState{IssuedAt: time.Unix(1700000000, 0).UTC()},
	}
	runs.Create(run)
	return runs, run
}

func TestBenchLatencyOfSummarisesNearestRanks(t *testing.T) {
	if row := d.BenchLatencyOf(nil); row != (d.BenchLatency{}) {
		t.Fatalf("empty row %+v", row)
	}
	single := d.BenchLatencyOf([]time.Duration{500 * time.Millisecond})
	if single.Samples != 1 || single.MeanMS != 500 || single.MedianMS != 500 || single.P95MS != 500 || single.MaxMS != 500 || single.PerSecond != 2 {
		t.Fatalf("single row %+v", single)
	}
	pair := d.BenchLatencyOf([]time.Duration{10 * time.Millisecond, 20 * time.Millisecond})
	if pair.MeanMS != 15 || pair.MedianMS != 15 || pair.P95MS != 20 || pair.MaxMS != 20 {
		t.Fatalf("pair row %+v", pair)
	}
	if pair.PerSecond < 66.6 || pair.PerSecond > 66.7 {
		t.Fatalf("pair per second %v", pair.PerSecond)
	}
	quartet := d.BenchLatencyOf([]time.Duration{40 * time.Millisecond, 10 * time.Millisecond, 30 * time.Millisecond, 20 * time.Millisecond})
	if quartet.MeanMS != 25 || quartet.MedianMS != 25 || quartet.P95MS != 40 || quartet.MaxMS != 40 || quartet.PerSecond != 40 {
		t.Fatalf("quartet row %+v", quartet)
	}
}

func TestBenchReferenceMatchesTheRulingFourteenIdentity(t *testing.T) {
	reference := d.BenchReference{Outcome: d.Outcome{Star: 2, Frames: 900}, ReportSHA256: strings.Repeat("a", 64), Draws: 7, Reseeds: 1}
	outcome := d.Outcome{Star: 2, Frames: 900}
	if !reference.Matches(outcome, strings.Repeat("a", 64), 7, 1, true) {
		t.Fatal("identical identity did not match")
	}
	if reference.Matches(outcome, strings.Repeat("a", 64), 7, 1, false) {
		t.Fatal("a declined result matched")
	}
	if reference.Matches(d.Outcome{Star: 3, Frames: 900}, strings.Repeat("a", 64), 7, 1, true) ||
		reference.Matches(outcome, strings.Repeat("b", 64), 7, 1, true) ||
		reference.Matches(outcome, strings.Repeat("a", 64), 8, 1, true) ||
		reference.Matches(outcome, strings.Repeat("a", 64), 7, 2, true) {
		t.Fatal("a changed identity still matched")
	}
}

func TestClientBenchModeSelectionUsesTheServerResolverSet(t *testing.T) {
	defaults := DefaultBenchModeKeys()
	if len(defaults) == 0 {
		t.Fatal("no default modes")
	}
	for _, key := range defaults {
		if key == fixtureExcludedModeKey {
			t.Fatal("the excluded fixture is in the default set")
		}
		if !d.MustMode(key).Trust.ServerResolution() {
			t.Fatalf("%s has no server resolver", key)
		}
	}
	for _, key := range []d.ModeKey{d.ModeAdventureCoop, d.ModeIllusionTeam, d.ModeOccultTeam} {
		if _, err := BenchModeSelection([]string{string(key)}); err != nil {
			t.Fatalf("%s has no bench sample source: %v", key, err)
		}
	}
	selected, err := BenchModeSelection([]string{" TOP_FLOOR ", "TOP_FLOOR", "ONE_ON_ONE"})
	if err != nil || len(selected) != 2 || selected[0] != d.ModeTopFloor || selected[1] != d.ModeOneOnOne {
		t.Fatalf("selection %v err %v", selected, err)
	}
	if _, err = BenchModeSelection([]string{string(fixtureExcludedModeKey)}); !errors.Is(err, d.ErrBenchInvalidRequest) {
		t.Fatalf("the excluded fixture was accepted: %v", err)
	}
	if _, err = BenchModeSelection([]string{"NOT_A_MODE"}); !errors.Is(err, d.ErrBenchInvalidRequest) {
		t.Fatalf("unknown mode accepted: %v", err)
	}
	all, err := BenchModeSelection(nil)
	if err != nil || len(all) != len(defaults) {
		t.Fatalf("default selection %v err %v", all, err)
	}
}

func TestDecodeBenchStartAcceptsThePlayerShapeAndBounds(t *testing.T) {
	request, err := decodeBenchStart(json.RawMessage(`{"player_id":7,"server_id":3,"battles":20,"player_name":"Ana"}`))
	if err != nil {
		t.Fatal(err)
	}
	if request.PlayerID != 7 || request.ServerID != 3 || request.Battles != 20 || request.PlayerName != "Ana" || request.JIT != d.BenchJITOff {
		t.Fatalf("decoded %+v", request)
	}
	if len(request.Modes) != len(DefaultBenchModeKeys()) {
		t.Fatalf("default modes %+v", request.Modes)
	}
	request, err = decodeBenchStart(json.RawMessage(`{"account_id":"` + benchTestAccount + `","battles":5,"modes":["TOP_FLOOR"],"jit":true,"faults":{"drop_reply_every":3}}`))
	if err != nil {
		t.Fatal(err)
	}
	if request.Battles != 5 || request.JIT != d.BenchJITOn || len(request.Modes) != 1 || request.Faults.DropReplyEvery != 3 {
		t.Fatalf("explicit %+v", request)
	}

	superseded := []string{
		`{"account_id":"` + benchTestAccount + `","per_mode":1}`,
		`{"account_id":"` + benchTestAccount + `","per_mode":32,"modes":["TOP_FLOOR"]}`,
		`{"account_id":"` + benchTestAccount + `"}`,
	}
	for index, raw := range superseded {
		if _, err := decodeBenchStart(json.RawMessage(raw)); !errors.Is(err, d.ErrBenchSuperseded) {
			t.Fatalf("old-shape payload %d was not refused as superseded: %v", index, err)
		}
	}
	refused := []string{
		`{}`,
		`{"player_id":7,"battles":1}`,
		`{"player_id":7,"server_id":3,"battles":0}`,
		`{"player_id":7,"server_id":3,"battles":101}`,
		`{"player_id":7,"server_id":3,"battles":1,"extra":true}`,
		`{"account_id":"not-a-uuid","battles":1}`,
		`{"player_id":7,"server_id":3,"battles":1,"modes":["NOT_A_MODE"]}`,
	}
	for index, raw := range refused {
		if _, err := decodeBenchStart(json.RawMessage(raw)); err == nil {
			t.Fatalf("payload %d accepted", index)
		}
	}
}

type benchOfflineStore struct{}

func (benchOfflineStore) BenchSettledAttemptsTx(context.Context, tx.Queryer, string, string, int) ([]BenchSample, error) {
	return nil, nil
}

func (benchOfflineStore) BenchSettledAttemptsByOwnerTx(context.Context, tx.Queryer, string, int64, int) ([]BenchSample, error) {
	return nil, nil
}

func (benchOfflineStore) ReadSnapshotTx(context.Context, tx.Queryer, string) ([]byte, error) {
	return nil, nil
}

type benchRoutingStore struct {
	scopeCalls []struct {
		family string
		scope  string
	}
	ownerCalls []struct {
		family string
		server int64
	}
}

func (store *benchRoutingStore) BenchSettledAttemptsTx(_ context.Context, _ tx.Queryer, family, authorityScope string, _ int) ([]BenchSample, error) {
	store.scopeCalls = append(store.scopeCalls, struct {
		family string
		scope  string
	}{family: family, scope: authorityScope})
	return nil, nil
}

func (store *benchRoutingStore) BenchSettledAttemptsByOwnerTx(_ context.Context, _ tx.Queryer, family string, ownerServer int64, _ int) ([]BenchSample, error) {
	store.ownerCalls = append(store.ownerCalls, struct {
		family string
		server int64
	}{family: family, server: ownerServer})
	return nil, nil
}

func (store *benchRoutingStore) ReadSnapshotTx(context.Context, tx.Queryer, string) ([]byte, error) {
	return nil, nil
}

// TestClientBenchSamplesRouteByTheModeRegistration proves H6: an owner-scoped
// mode reads through the logical server that owns the attempt actor, and a
// non-owner-scoped mode reads its "server:<id>" scope, never a bare number.
func TestClientBenchSamplesRouteByTheModeRegistration(t *testing.T) {
	store := &benchRoutingStore{}
	service := ClientBenchService{Store: store}

	ownerMode := d.MustMode(fixtureExcludedModeKey)
	if !ownerMode.Bench.OwnerScoped {
		t.Fatalf("%s is not owner-scoped", ownerMode.Key)
	}
	if _, err := service.readModeSamples(context.Background(), nil, ownerMode, 7, 4); err != nil {
		t.Fatal(err)
	}
	if len(store.scopeCalls) != 0 {
		t.Fatalf("an owner-scoped mode read the authority scope: %+v", store.scopeCalls)
	}
	if len(store.ownerCalls) != 1 || store.ownerCalls[0].family != ownerMode.Family || store.ownerCalls[0].server != 7 {
		t.Fatalf("owner reads %+v", store.ownerCalls)
	}

	scopeMode := d.MustMode(d.ModeTopFloor)
	if scopeMode.Bench.OwnerScoped {
		t.Fatalf("%s is owner-scoped", scopeMode.Key)
	}
	if _, err := service.readModeSamples(context.Background(), nil, scopeMode, 7, 4); err != nil {
		t.Fatal(err)
	}
	if len(store.ownerCalls) != 1 {
		t.Fatalf("a scoped mode read by owner: %+v", store.ownerCalls)
	}
	if len(store.scopeCalls) != 1 || store.scopeCalls[0].family != scopeMode.Family || store.scopeCalls[0].scope != "server:7" {
		t.Fatalf("scope reads %+v", store.scopeCalls)
	}
}

type benchOfflinePreparer struct{}

func (benchOfflinePreparer) PrepareInput(d.Snapshot) (d.PreparedInput, error) {
	return d.PreparedInput{}, nil
}

type benchOfflineResolverFactory struct{}

func (benchOfflineResolverFactory) NewRun() (BenchReferenceResolver, error) {
	return nil, errors.New("offline test does not resolve")
}

type benchOfflineDelivery struct{ online bool }

func (delivery benchOfflineDelivery) Target(context.Context, BenchTargetQuery) (BenchTarget, bool, error) {
	return BenchTarget{AccountID: benchTestAccount, PlayerID: 7, LogicalServerID: 3, ContextID: "bbbbbbbb-2222-4222-8222-bbbbbbbbbbbb"}, delivery.online, nil
}

func (benchOfflineDelivery) Push(context.Context, BenchTarget, BenchPush) error { return nil }

func TestClientBenchStartRefusesOfflineOrAnUncomposedService(t *testing.T) {
	runs := NewClientBenchRuns(time.Unix(1700000000, 0))
	service := ClientBenchService{
		Delivery: benchOfflineDelivery{}, Store: benchOfflineStore{}, Prepare: benchOfflinePreparer{},
		Resolver: benchOfflineResolverFactory{}, Runs: runs,
	}
	request := BenchStartRequest{PlayerID: 7, ServerID: 3, Battles: 1, Modes: []d.ModeKey{d.ModeTopFloor}, JIT: d.BenchJITOff}
	if _, err := service.Start(context.Background(), request); !errors.Is(err, d.ErrBenchOffline) {
		t.Fatalf("offline start error %v", err)
	}
	if len(runs.order) != 0 {
		t.Fatal("an offline start recorded a run")
	}
	if _, err := (ClientBenchService{}).Start(context.Background(), request); !errors.Is(err, d.ErrBenchUnavailable) {
		t.Fatalf("uncomposed start error %v", err)
	}
	invalid := request
	invalid.Battles = 0
	if _, err := service.Start(context.Background(), invalid); !errors.Is(err, d.ErrBenchInvalidRequest) {
		t.Fatalf("battle bound error %v", err)
	}
}

func TestClientBenchRunsEvictTheOldestRun(t *testing.T) {
	runs := NewClientBenchRuns(time.Unix(1700000000, 0))
	created := make([]string, 0, BenchMaxRuns+1)
	for index := 0; index < BenchMaxRuns+1; index++ {
		id := benchTestID(t)
		created = append(created, id)
		runs.Create(&BenchRun{ID: id})
	}
	if _, found := runs.Get(created[0]); found {
		t.Fatal("the oldest run was not evicted")
	}
	for _, id := range created[1:] {
		if _, found := runs.Get(id); !found {
			t.Fatalf("run %s was evicted", id)
		}
	}
}

type benchTestDelivery struct {
	batches [][]BenchJobWire
	failAt  int
}

func (delivery *benchTestDelivery) Target(context.Context, BenchTargetQuery) (BenchTarget, bool, error) {
	return BenchTarget{AccountID: benchTestAccount, PlayerID: 7, LogicalServerID: 3, ContextID: "bbbbbbbb-2222-4222-8222-bbbbbbbbbbbb"}, true, nil
}

func (delivery *benchTestDelivery) Push(_ context.Context, _ BenchTarget, push BenchPush) error {
	delivery.batches = append(delivery.batches, push.Jobs)
	if delivery.failAt > 0 && len(delivery.batches) == delivery.failAt {
		return errors.New("channel closed")
	}
	return nil
}

func TestClientBenchPushSendsBatchesOfAtMostEight(t *testing.T) {
	delivery := &benchTestDelivery{}
	service := ClientBenchService{Delivery: delivery}
	runs := NewClientBenchRuns(time.Unix(1700000000, 0))
	run := &BenchRun{ID: benchTestID(t), Target: BenchTarget{AccountID: benchTestAccount, PlayerID: 7, LogicalServerID: 3}}
	runs.Create(run)
	service.Runs = runs

	service.push(context.Background(), run.ID, run.Target, d.BenchJITOn, benchTestWire(20))
	if len(delivery.batches) != 3 {
		t.Fatalf("batches %d", len(delivery.batches))
	}
	sizes := []int{len(delivery.batches[0]), len(delivery.batches[1]), len(delivery.batches[2])}
	if sizes[0] != d.BenchBatchSize || sizes[1] != d.BenchBatchSize || sizes[2] != 4 {
		t.Fatalf("batch sizes %v", sizes)
	}
	stored, _ := runs.Get(run.ID)
	if stored.Sent != 20 || stored.PushFailure != "" {
		t.Fatalf("sent %d failure %q", stored.Sent, stored.PushFailure)
	}
}

func TestClientBenchPushStopsAtTheFirstRefusal(t *testing.T) {
	delivery := &benchTestDelivery{failAt: 2}
	runs := NewClientBenchRuns(time.Unix(1700000000, 0))
	run := &BenchRun{ID: benchTestID(t), Target: BenchTarget{AccountID: benchTestAccount, PlayerID: 7, LogicalServerID: 3}, State: d.BenchReady}
	runs.Create(run)
	service := ClientBenchService{Delivery: delivery, Runs: runs}

	service.push(context.Background(), run.ID, run.Target, d.BenchJITOff, benchTestWire(20))
	if len(delivery.batches) != 2 {
		t.Fatalf("batches %d", len(delivery.batches))
	}
	stored, _ := runs.Get(run.ID)
	if stored.Sent != d.BenchBatchSize || stored.PushFailure == "" {
		t.Fatalf("sent %d failure %q", stored.Sent, stored.PushFailure)
	}
	if stored.State != d.BenchFailed || stored.Failure != stored.PushFailure {
		t.Fatalf("a refused push left the run in %s failure %q", stored.State, stored.Failure)
	}
}

// TestClientBenchSplitsLargeJobsUnderTheFrameLimit proves a 19-job large-payload
// run is split by the byte budget and every MID 9902 frame the realtime encoder
// builds stays under limits.NativeFramePayloadMax.
func TestClientBenchSplitsLargeJobsUnderTheFrameLimit(t *testing.T) {
	wire := make([]BenchJobWire, 19)
	for index := range wire {
		largeInput := json.RawMessage(fmt.Sprintf(`{"canonical":"%02d-%s"}`, index, strings.Repeat("A", 10*1024)))
		wire[index] = BenchJobWire{BenchID: "0123456789abcdef0123456789abcdef", JobIndex: index, PreparedInput: largeInput}
	}
	delivery := &benchTestDelivery{}
	runs := NewClientBenchRuns(time.Unix(1700000000, 0))
	run := &BenchRun{ID: benchTestID(t), Target: BenchTarget{AccountID: benchTestAccount, PlayerID: 7, LogicalServerID: 3}, State: d.BenchReady}
	runs.Create(run)
	service := ClientBenchService{Delivery: delivery, Runs: runs}

	service.push(context.Background(), run.ID, run.Target, d.BenchJITOn, wire)
	if len(delivery.batches) < 2 {
		t.Fatalf("large jobs were not split: %d batches", len(delivery.batches))
	}
	delivered, largest := 0, 0
	for index, batch := range delivery.batches {
		if len(batch) < 1 || len(batch) > d.BenchBatchSize {
			t.Fatalf("batch %d carries %d jobs", index, len(batch))
		}
		frame, err := realtime.EncodeFrameWithConfig(benchTestPushFrame(t, run.ID, d.BenchJITOn, batch), limits.Default())
		if err != nil {
			t.Fatalf("batch %d frame refused: %v", index, err)
		}
		if payload := len(frame) - realtime.HeaderBytes; payload > limits.NativeFramePayloadMax {
			t.Fatalf("batch %d payload %d exceeds %d", index, payload, limits.NativeFramePayloadMax)
		} else {
			largest = max(largest, payload)
		}
		delivered += len(batch)
	}
	t.Logf("%d batches, largest frame payload %d of %d", len(delivery.batches), largest, limits.NativeFramePayloadMax)
	stored, _ := runs.Get(run.ID)
	if delivered != 19 || stored.Sent != 19 || stored.PushFailure != "" {
		t.Fatalf("delivered %d sent %d failure %q", delivered, stored.Sent, stored.PushFailure)
	}
}

func benchTestPushFrame(t *testing.T, benchID string, jit d.BenchJIT, jobs []BenchJobWire) realtime.Frame {
	t.Helper()
	push := BenchPush{BenchID: benchID, JIT: jit, Jobs: jobs}
	raw, err := json.Marshal(push)
	if err != nil {
		t.Fatal(err)
	}
	var params map[string]any
	if err = json.Unmarshal(raw, &params); err != nil {
		t.Fatal(err)
	}
	return realtime.Frame{MID: 9902, Params: params}
}

func benchSyntheticRun(t *testing.T) (*ClientBenchRuns, *BenchRun) {
	t.Helper()
	reference := func(star int64, frames int64, drawCounter, reseedCounter uint64, wall int64) d.BenchReference {
		return d.BenchReference{
			Outcome: d.Outcome{Star: star, Frames: frames}, ReportSHA256: strings.Repeat("a", 64),
			Draws: drawCounter, Reseeds: reseedCounter, WallMS: wall,
		}
	}
	base := time.Unix(1700000000, 0).UTC()
	run := &BenchRun{
		ID: benchTestID(t), Target: BenchTarget{AccountID: benchTestAccount, PlayerID: 7, LogicalServerID: 3, PlayerName: "Ana"},
		Battles: 5, JIT: d.BenchJITOn, State: d.BenchReady, StartedAt: base,
		Modes: []BenchModeRun{
			{Mode: d.ModeTopFloor, JobIndexes: []int{0, 1, 2}},
			{Mode: d.ModeOneOnOne, JobIndexes: []int{3, 4}},
			{Mode: d.ModeArena, NoSample: true},
		},
		Jobs: make([]d.BenchJob, 5),
		References: []d.BenchReference{
			reference(1, 10, 1, 1, 5), reference(1, 20, 1, 1, 10), reference(1, 30, 1, 1, 20),
			reference(2, 40, 1, 1, 7), reference(3, 50, 1, 1, 9),
		},
		Sent:     5,
		Delivery: &BenchDeliveryState{IssuedAt: base, lastStoredAt: base.Add(4 * time.Second), stored: 4, refusals: 1},
	}
	for index := range run.Jobs {
		run.Jobs[index].EngineABI = d.ClientEngineABI
	}
	for index := 0; index < 5; index++ {
		job := BenchDeliveryJob{Index: index, Mode: d.ModeTopFloor, EngineABI: d.ClientEngineABI, Reference: run.References[index], State: ClientUploadStored}
		job.Outcome = run.References[index].Outcome
		job.Draws = run.References[index].Draws
		job.Reseeds = run.References[index].Reseeds
		job.ReportSHA256 = run.References[index].ReportSHA256
		job.Matches = true
		switch index {
		case 0:
			job.EngineMS = 10
			job.ReceivedAt = base.Add(time.Second)
		case 1:
			job.EngineMS = 20
			job.ReceivedAt = base.Add(2 * time.Second)
		case 2:
			job.EngineMS = 30
			job.ReceivedAt = base.Add(3 * time.Second)
		case 3:
			job.Mode = d.ModeOneOnOne
			job.EngineMS = 11
			job.ReportSHA256 = strings.Repeat("d", 64)
			job.Matches = false
			job.ReceivedAt = base.Add(4 * time.Second)
		case 4:
			job.Mode = d.ModeOneOnOne
			job.State = ClientUploadStateDeclined
			job.DeclineReason = d.DeclineTimeout
		}
		run.Delivery.Jobs = append(run.Delivery.Jobs, job)
	}
	runs := NewClientBenchRuns(time.Unix(1700000000, 0))
	runs.Create(run)
	return runs, run
}

func TestClientBenchStatusComputesPerModeAndOverallTimings(t *testing.T) {
	runs, run := benchSyntheticRun(t)
	service := ClientBenchService{Runs: runs}
	status, err := service.Status(run.ID)
	if err != nil {
		t.Fatal(err)
	}
	if status.PlayerName != "Ana" || status.EngineABI != d.ClientEngineABI || status.Battles != 5 {
		t.Fatalf("summary labels %+v", status)
	}
	if status.JobCount != 5 || status.Sent != 5 || status.Done != 4 || status.Declined != 1 || status.Pending != 0 {
		t.Fatalf("overall counts %+v", status)
	}
	if status.Matches != 3 || status.Mismatches != 1 || len(status.MismatchIndexes) != 1 || status.MismatchIndexes[0] != 3 {
		t.Fatalf("overall comparison %+v", status.ClientBenchAggregate)
	}
	if status.ClientEngine.MeanMS != 17 || status.ClientEngine.MedianMS != 15 || status.ClientEngine.P95MS != 30 || status.ClientEngine.Samples != 4 {
		t.Fatalf("overall client engine %+v", status.ClientEngine)
	}
	if status.Server.MedianMS != 8 {
		t.Fatalf("overall server %+v", status.Server)
	}
	if len(status.Modes) != 3 || status.Delivery == nil || status.Delivery.Matches != 3 || status.Delivery.Diverged != 1 {
		t.Fatalf("modes or delivery %+v %+v", status.Modes, status.Delivery)
	}
	top := status.Modes[0]
	if top.Mode != d.ModeTopFloor || top.Name == "" || top.Jobs != 3 || top.Done != 3 || top.Matches != 3 || top.Mismatches != 0 {
		t.Fatalf("top floor %+v", top)
	}
	if top.ClientEngine.MedianMS != 20 || top.ClientEngine.MeanMS != 20 || top.Server.MedianMS != 10 {
		t.Fatalf("top floor timings %+v %+v", top.ClientEngine, top.Server)
	}
	oneOnOne := status.Modes[1]
	if oneOnOne.Jobs != 2 || oneOnOne.Done != 2 || oneOnOne.Declined != 1 || oneOnOne.Matches != 0 || oneOnOne.Mismatches != 1 {
		t.Fatalf("one on one %+v", oneOnOne)
	}
	if oneOnOne.DeclinedByReason["TIMEOUT"] != 1 {
		t.Fatalf("decline reasons %v", oneOnOne.DeclinedByReason)
	}
	if len(oneOnOne.MismatchIndexes) != 1 || oneOnOne.MismatchIndexes[0] != 3 {
		t.Fatalf("one on one mismatch %v", oneOnOne.MismatchIndexes)
	}
	if arena := status.Modes[2]; !arena.NoSample || arena.Jobs != 0 {
		t.Fatalf("arena %+v", arena)
	}
	if !status.ProcessLocal || !status.ResetAtRestart.Equal(runs.StartedAt()) {
		t.Fatalf("process local markers %+v", status)
	}
}

func TestClientBenchStatusRefusesUnknownRun(t *testing.T) {
	runs := NewClientBenchRuns(time.Unix(1700000000, 0))
	service := ClientBenchService{Runs: runs}
	if _, err := service.Status("0123456789abcdef0123456789abcdef"); !errors.Is(err, d.ErrBenchUnknownRun) {
		t.Fatalf("unknown run: %v", err)
	}
}

func benchCompletedRun(t *testing.T, id string, startedAt time.Time) *BenchRun {
	t.Helper()
	reference := d.BenchReference{Outcome: d.Outcome{Star: 1, Frames: 10}, ReportSHA256: strings.Repeat("a", 64), Report: []byte("server"), Draws: 1, Reseeds: 1, WallMS: 8}
	run := &BenchRun{
		ID: id, Target: BenchTarget{AccountID: benchTestAccount, PlayerID: 7, LogicalServerID: 3, PlayerName: "Ana"},
		Battles: 1, JIT: d.BenchJITOff, State: d.BenchReady, StartedAt: startedAt, FinishedAt: startedAt.Add(time.Second),
		Modes:      []BenchModeRun{{Mode: d.ModeTopFloor, JobIndexes: []int{0}}},
		Jobs:       []d.BenchJob{{EngineABI: d.ClientEngineABI, Mode: d.ModeTopFloor, BenchID: id}},
		References: []d.BenchReference{reference},
		Delivery: &BenchDeliveryState{
			IssuedAt: startedAt, FinishedAt: startedAt.Add(time.Second), stored: 1, lastStoredAt: startedAt.Add(time.Second),
			Jobs: []BenchDeliveryJob{{
				Index: 0, Mode: d.ModeTopFloor, EngineABI: d.ClientEngineABI, EngineMS: 12, State: ClientUploadStored,
				Matches: true, Outcome: reference.Outcome, ReportSHA256: reference.ReportSHA256, Reference: reference,
			}},
		},
	}
	return run
}

func TestClientBenchHistoryPersistsAndPrunesAt21(t *testing.T) {
	root := t.TempDir()
	evidenceRoot := filepath.Join(root, "bench-evidence")
	history := BenchHistoryStore{Root: filepath.Join(root, "bench-runs"), EvidenceRoot: evidenceRoot}
	runs := NewClientBenchRuns(time.Unix(1700000000, 0))
	runs.History = history
	runs.Evidence = BenchEvidenceStore{Root: evidenceRoot}

	var oldest string
	for index := 0; index < BenchHistoryKeep+1; index++ {
		id := benchTestID(t)
		if index == 0 {
			oldest = id
		}
		started := time.Unix(1700000000+int64(index), 0).UTC()
		runs.Create(benchCompletedRun(t, id, started))
		runs.Persist(id)
	}
	summaries, err := history.List()
	if err != nil {
		t.Fatal(err)
	}
	if len(summaries) != BenchHistoryKeep {
		t.Fatalf("history kept %d runs", len(summaries))
	}
	if summaries[0].StartedAt.Before(summaries[len(summaries)-1].StartedAt) {
		t.Fatalf("history is not newest first: %+v", summaries)
	}
	if _, err = os.Stat(history.Path(oldest)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the oldest run was not pruned: %v", err)
	}
	newest := summaries[0]
	if newest.PlayerName != "Ana" || newest.Battles != 1 || newest.EngineABI != d.ClientEngineABI ||
		newest.Matches != 1 || newest.Diverged != 0 || newest.TotalWallMS != 1000 || newest.MeanEngineMS != 12 {
		t.Fatalf("history summary %+v", newest)
	}
}

func TestClientBenchStatusServesAPersistedRunAfterRestart(t *testing.T) {
	root := t.TempDir()
	history := BenchHistoryStore{Root: filepath.Join(root, "bench-runs")}
	runs := NewClientBenchRuns(time.Unix(1700000000, 0))
	runs.History = history
	id := benchTestID(t)
	runs.Create(benchCompletedRun(t, id, time.Unix(1700000000, 0).UTC()))
	runs.Persist(id)

	restarted := NewClientBenchRuns(time.Unix(1700009999, 0))
	restarted.History = history
	service := ClientBenchService{Runs: restarted}
	status, err := service.Status(id)
	if err != nil {
		t.Fatal(err)
	}
	if status.BenchID != id || status.PlayerName != "Ana" || status.ProcessLocal || status.Done != 1 || status.Matches != 1 {
		t.Fatalf("persisted status %+v", status)
	}
	listed, err := service.History()
	if err != nil || len(listed) != 1 || listed[0].BenchID != id {
		t.Fatalf("history %+v err %v", listed, err)
	}
}
