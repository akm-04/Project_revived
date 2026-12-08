package combat

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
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
		PerMode: 1, JIT: d.BenchJITOn, State: d.BenchReady, StartedAt: time.Unix(1700000000, 0).UTC(),
		Results: map[int]d.BenchUpload{},
	}
	runs.Create(run)
	return runs, run
}

// TestClientBenchStatusShowsTheObservedRuntimeLabels proves the status answers
// what the phone's runtime reported, next to the requested JIT state, and keeps
// an empty answer before any upload arrives.
func TestClientBenchStatusShowsTheObservedRuntimeLabels(t *testing.T) {
	run := BenchRun{
		ID: "0123456789abcdef0123456789abcdef", JIT: d.BenchJITOn, State: d.BenchReady,
		Modes:      []BenchModeRun{{Mode: d.ModeTopFloor, JobIndexes: []int{0}}},
		Jobs:       make([]d.BenchJob, 1),
		References: []d.BenchReference{{}},
		Results: map[int]d.BenchUpload{
			0: {Result: d.BenchUploaded, JIT: d.BenchJITOff, JITVersion: "LuaJIT 2.1.0-beta3", Arch: "arm64"},
		},
	}
	status := buildClientBenchStatus(run, time.Unix(1700000000, 0))
	if status.JIT != string(d.BenchJITOn) || status.DeviceJIT != string(d.BenchJITOff) ||
		status.JITVersion != "LuaJIT 2.1.0-beta3" || status.Arch != "arm64" {
		t.Fatalf("runtime labels jit=%q device_jit=%q version=%q arch=%q",
			status.JIT, status.DeviceJIT, status.JITVersion, status.Arch)
	}

	empty := buildClientBenchStatus(BenchRun{ID: run.ID, State: d.BenchPreparing}, time.Unix(1700000000, 0))
	if empty.DeviceJIT != "" || empty.JITVersion != "" || empty.Arch != "" {
		t.Fatalf("labels before an upload: %+v", empty)
	}
}

func TestBenchLatencyOfSummarisesNearestRanks(t *testing.T) {
	if row := d.BenchLatencyOf(nil); row != (d.BenchLatency{}) {
		t.Fatalf("empty row %+v", row)
	}
	single := d.BenchLatencyOf([]time.Duration{500 * time.Millisecond})
	if single.Samples != 1 || single.MedianMS != 500 || single.P95MS != 500 || single.MaxMS != 500 || single.PerSecond != 2 {
		t.Fatalf("single row %+v", single)
	}
	pair := d.BenchLatencyOf([]time.Duration{10 * time.Millisecond, 20 * time.Millisecond})
	if pair.MedianMS != 15 || pair.P95MS != 20 || pair.MaxMS != 20 {
		t.Fatalf("pair row %+v", pair)
	}
	if pair.PerSecond < 66.6 || pair.PerSecond > 66.7 {
		t.Fatalf("pair per second %v", pair.PerSecond)
	}
	quartet := d.BenchLatencyOf([]time.Duration{40 * time.Millisecond, 10 * time.Millisecond, 30 * time.Millisecond, 20 * time.Millisecond})
	if quartet.MedianMS != 25 || quartet.P95MS != 40 || quartet.MaxMS != 40 || quartet.PerSecond != 40 {
		t.Fatalf("quartet row %+v", quartet)
	}
}

func TestBenchReferenceMatchesTheRulingFourteenIdentity(t *testing.T) {
	reference := d.BenchReference{Outcome: d.Outcome{Star: 2, Frames: 900}, ReportSHA256: strings.Repeat("a", 64), Draws: 7, Reseeds: 1}
	upload := d.BenchUpload{
		Result: d.BenchUploaded, Outcome: d.Outcome{Star: 2, Frames: 900},
		ReportSHA256: strings.Repeat("a", 64), Draws: 7, Reseeds: 1,
	}
	if !reference.Matches(upload) {
		t.Fatal("identical identity did not match")
	}
	changes := []func(*d.BenchUpload){
		func(value *d.BenchUpload) { value.Outcome.Star = 3 },
		func(value *d.BenchUpload) { value.Outcome.Frames = 901 },
		func(value *d.BenchUpload) { value.ReportSHA256 = strings.Repeat("b", 64) },
		func(value *d.BenchUpload) { value.Draws = 8 },
		func(value *d.BenchUpload) { value.Reseeds = 2 },
		func(value *d.BenchUpload) { value.Result = d.BenchDeclined },
	}
	for index, change := range changes {
		changed := upload
		change(&changed)
		if reference.Matches(changed) {
			t.Fatalf("change %d still matched", index)
		}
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
	// Every newly flagged mode must have a sample source (CLIENT_BATTLE_ROUTE_V3
	// amendment 2026-12-01); the wave-2b rooms freeze a bare "server:<id>" scope.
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

func TestDecodeBenchStartAppliesDefaultsAndBounds(t *testing.T) {
	request, err := decodeBenchStart(json.RawMessage("{\"account_id\":\"" + benchTestAccount + "\"}"))
	if err != nil {
		t.Fatal(err)
	}
	if request.PerMode != 1 || request.JIT != d.BenchJITOff || len(request.Modes) != len(DefaultBenchModeKeys()) {
		t.Fatalf("defaults %+v", request)
	}
	request, err = decodeBenchStart(json.RawMessage("{\"account_id\":\"" + benchTestAccount + "\",\"per_mode\":32,\"modes\":[\"TOP_FLOOR\"],\"jit\":false}"))
	if err != nil {
		t.Fatal(err)
	}
	if request.PerMode != 32 || request.JIT != d.BenchJITOff || len(request.Modes) != 1 {
		t.Fatalf("explicit %+v", request)
	}
	request, err = decodeBenchStart(json.RawMessage("{\"account_id\":\"" + benchTestAccount + "\",\"jit\":true}"))
	if err != nil || request.JIT != d.BenchJITOn {
		t.Fatalf("jit=true decoded as %+v, %v", request, err)
	}
	refused := []string{
		"{}",
		"{\"account_id\":\"" + benchTestAccount + "\",\"per_mode\":0}",
		"{\"account_id\":\"" + benchTestAccount + "\",\"per_mode\":33}",
		"{\"account_id\":\"" + benchTestAccount + "\",\"extra\":true}",
		"{\"account_id\":\"not-a-uuid\"}",
		"{\"account_id\":\"" + benchTestAccount + "\",\"per_mode\":32,\"modes\":[\"TOP_FLOOR\",\"ONE_ON_ONE\",\"ARENA\",\"ADVENTURE\",\"MEMOIR\",\"WORKPLACE\",\"ILLUSION_TEAM\",\"OCCULT_TEAM\",\"LVBU\"]}",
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

func (delivery benchOfflineDelivery) Target(context.Context, string) (BenchTarget, bool, error) {
	return BenchTarget{AccountID: benchTestAccount, PlayerID: 7, LogicalServerID: 3}, delivery.online, nil
}

func (benchOfflineDelivery) Push(context.Context, BenchTarget, BenchPush) error { return nil }

func TestClientBenchStartRefusesOfflineOrAnUncomposedService(t *testing.T) {
	runs := NewClientBenchRuns(time.Unix(1700000000, 0))
	service := ClientBenchService{
		Delivery: benchOfflineDelivery{}, Store: benchOfflineStore{}, Prepare: benchOfflinePreparer{},
		Resolver: benchOfflineResolverFactory{}, Runs: runs,
	}
	request := BenchStartRequest{AccountID: benchTestAccount, PerMode: 1, Modes: []d.ModeKey{d.ModeTopFloor}, JIT: d.BenchJITOff}
	if _, err := service.Start(context.Background(), request); !errors.Is(err, d.ErrBenchOffline) {
		t.Fatalf("offline start error %v", err)
	}
	if len(runs.order) != 0 {
		t.Fatal("an offline start recorded a run")
	}
	if _, err := (ClientBenchService{}).Start(context.Background(), request); !errors.Is(err, d.ErrBenchUnavailable) {
		t.Fatalf("uncomposed start error %v", err)
	}
}

func TestClientBenchRecordRefusesForeignRunsAccountsAndIndexes(t *testing.T) {
	runs, run := benchTestRun(t)
	deadline := time.Now().Add(time.Hour).Unix()
	run.Jobs = []d.BenchJob{{DeadlineUnix: deadline}, {DeadlineUnix: deadline}}
	service := ClientBenchService{Runs: runs}
	upload := d.BenchUpload{BenchID: run.ID, JobIndex: 0, Result: d.BenchUploaded}

	if _, err := service.Record("bbbbbbbb-2222-4222-8222-bbbbbbbbbbbb", upload); !errors.Is(err, d.ErrBenchForbidden) {
		t.Fatalf("foreign account: %v", err)
	}
	if _, err := service.Record(benchTestAccount, d.BenchUpload{BenchID: run.ID, JobIndex: 2}); !errors.Is(err, d.ErrBenchJobUnknown) {
		t.Fatalf("foreign index: %v", err)
	}
	if _, err := service.Record(benchTestAccount, d.BenchUpload{BenchID: run.ID, JobIndex: -1}); !errors.Is(err, d.ErrBenchJobUnknown) {
		t.Fatalf("negative index: %v", err)
	}
	if _, err := service.Record(benchTestAccount, d.BenchUpload{BenchID: benchTestID(t), JobIndex: 0}); !errors.Is(err, d.ErrBenchUnknownRun) {
		t.Fatalf("unknown run: %v", err)
	}
	state, err := service.Record(benchTestAccount, upload)
	if err != nil || state != ClientUploadStored {
		t.Fatalf("store state %s err %v", state, err)
	}
	state, err = service.Record(benchTestAccount, upload)
	if err != nil || state != ClientUploadIdempotent {
		t.Fatalf("repeat state %s err %v", state, err)
	}
	stored, found := runs.Get(run.ID)
	if !found || len(stored.Results) != 1 {
		t.Fatalf("stored results %+v", stored.Results)
	}
	if _, found = runs.Get(benchTestID(t)); found {
		t.Fatal("unknown run is readable")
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

func (delivery *benchTestDelivery) Target(context.Context, string) (BenchTarget, bool, error) {
	return BenchTarget{AccountID: benchTestAccount, PlayerID: 7, LogicalServerID: 3}, true, nil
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

// benchTestPushFrame builds the adapter's MID 9902 value tree with float64
// numbers; that is larger than the adapter's exact integers, so a frame that
// fits here fits in production.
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
	matched := func(star int64, frames int64, hash string) d.BenchReference {
		return d.BenchReference{Outcome: d.Outcome{Star: star, Frames: frames}, ReportSHA256: strings.Repeat(hash, 64)}
	}
	run := &BenchRun{
		ID: benchTestID(t), Target: BenchTarget{AccountID: benchTestAccount, PlayerID: 7, LogicalServerID: 3},
		PerMode: 1, JIT: d.BenchJITOn, State: d.BenchReady, StartedAt: time.Unix(1700000000, 0).UTC(),
		Modes: []BenchModeRun{
			{Mode: d.ModeTopFloor, JobIndexes: []int{0, 1, 2}},
			{Mode: d.ModeOneOnOne, JobIndexes: []int{3, 4}},
			{Mode: d.ModeArena, NoSample: true},
		},
		Jobs: make([]d.BenchJob, 5),
		References: []d.BenchReference{
			{Outcome: matched(1, 10, "a").Outcome, ReportSHA256: matched(1, 10, "a").ReportSHA256, WallMS: 5},
			{Outcome: matched(1, 20, "a").Outcome, ReportSHA256: matched(1, 20, "a").ReportSHA256, WallMS: 10},
			{Outcome: matched(1, 30, "a").Outcome, ReportSHA256: matched(1, 30, "a").ReportSHA256, WallMS: 20},
			{Outcome: matched(2, 40, "b").Outcome, ReportSHA256: matched(2, 40, "b").ReportSHA256, WallMS: 7},
			{Outcome: matched(3, 50, "c").Outcome, ReportSHA256: matched(3, 50, "c").ReportSHA256, WallMS: 9},
		},
		Results: map[int]d.BenchUpload{
			0: {Result: d.BenchUploaded, Outcome: matched(1, 10, "a").Outcome, ReportSHA256: strings.Repeat("a", 64), EngineMS: 10, WallMS: 15},
			1: {Result: d.BenchUploaded, Outcome: matched(1, 20, "a").Outcome, ReportSHA256: strings.Repeat("a", 64), EngineMS: 20, WallMS: 25},
			2: {Result: d.BenchUploaded, Outcome: matched(1, 30, "a").Outcome, ReportSHA256: strings.Repeat("a", 64), EngineMS: 30, WallMS: 35},
			3: {Result: d.BenchUploaded, Outcome: matched(2, 40, "b").Outcome, ReportSHA256: strings.Repeat("d", 64), EngineMS: 11, WallMS: 16},
			4: {Result: d.BenchDeclined, DeclineReason: d.DeclineTimeout, WallMS: 40},
		},
		Sent: 5,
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
	if status.JobCount != 5 || status.Sent != 5 || status.Done != 5 || status.Declined != 1 || status.Pending != 0 {
		t.Fatalf("overall counts %+v", status)
	}
	if status.Matches != 3 || status.Mismatches != 1 || len(status.MismatchIndexes) != 1 || status.MismatchIndexes[0] != 3 {
		t.Fatalf("overall comparison %+v", status.ClientBenchAggregate)
	}
	if status.ClientEngine.MedianMS != 15 || status.ClientEngine.P95MS != 30 || status.ClientEngine.MaxMS != 30 || status.ClientEngine.Samples != 4 {
		t.Fatalf("overall client engine %+v", status.ClientEngine)
	}
	if status.ClientWall.MedianMS != 20 || status.Server.MedianMS != 8 || status.Ratio != 1.875 {
		t.Fatalf("overall wall/server/ratio %+v %+v %v", status.ClientWall, status.Server, status.Ratio)
	}
	if len(status.Modes) != 3 {
		t.Fatalf("modes %d", len(status.Modes))
	}
	top := status.Modes[0]
	if top.Mode != d.ModeTopFloor || top.Jobs != 3 || top.Done != 3 || top.Pending != 0 || top.Matches != 3 || top.Mismatches != 0 {
		t.Fatalf("top floor %+v", top)
	}
	if top.ClientEngine.PerSecond != 50 || top.ClientWall.PerSecond != 40 || top.Server.PerSecond < 85.7 || top.Server.PerSecond > 85.8 {
		t.Fatalf("top floor rates %+v %+v %+v", top.ClientEngine, top.ClientWall, top.Server)
	}
	oneOnOne := status.Modes[1]
	if oneOnOne.Jobs != 2 || oneOnOne.Done != 2 || oneOnOne.Declined != 1 || oneOnOne.Matches != 0 || oneOnOne.Mismatches != 1 {
		t.Fatalf("one on one %+v", oneOnOne)
	}
	if oneOnOne.DeclinedByReason["TIMEOUT"] != 1 {
		t.Fatalf("decline reasons %v", oneOnOne.DeclinedByReason)
	}
	if oneOnOne.ClientEngine.Samples != 1 || oneOnOne.ClientEngine.MedianMS != 11 || oneOnOne.Server.Samples != 1 {
		t.Fatalf("one on one timings %+v %+v", oneOnOne.ClientEngine, oneOnOne.Server)
	}
	if len(oneOnOne.MismatchIndexes) != 1 || oneOnOne.MismatchIndexes[0] != 3 {
		t.Fatalf("one on one mismatch %v", oneOnOne.MismatchIndexes)
	}
	arena := status.Modes[2]
	if !arena.NoSample || arena.Jobs != 0 || arena.ClientEngine.Samples != 0 {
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

// TestClientBenchRecordRefusesStaleAndConflictingUploads is T51 A-258: a result
// for a job past its deadline is refused, an identical retry of the stored
// result stays idempotent, a different result for a stored index is refused
// and the first result stands, and an upload that reaches the API before the
// push counter moves is still accepted (the deadline, not Sent, is the fence).
func TestClientBenchRecordRefusesStaleAndConflictingUploads(t *testing.T) {
	runs, run := benchTestRun(t)
	run.Jobs = []d.BenchJob{
		{DeadlineUnix: time.Now().Add(time.Hour).Unix()},
		{DeadlineUnix: 1},
	}
	run.Sent = 0
	service := ClientBenchService{Runs: runs}
	upload := d.BenchUpload{BenchID: run.ID, JobIndex: 0, Result: d.BenchDeclined, DeclineReason: d.DeclineTimeout, JIT: d.BenchJITOff, Prefix: d.BenchPrefixSRC64, ClockSource: d.BenchClockWall}
	if err := upload.Validate(); err != nil {
		t.Fatal(err)
	}
	state, err := service.Record(benchTestAccount, upload)
	if err != nil || state != ClientUploadStored {
		t.Fatalf("an upload before the push acknowledgement was %s err %v", state, err)
	}
	if state, err = service.Record(benchTestAccount, upload); err != nil || state != ClientUploadIdempotent {
		t.Fatalf("an identical retry was %s err %v", state, err)
	}
	conflicting := upload
	conflicting.DeclineReason = d.DeclineMemory
	if _, err = service.Record(benchTestAccount, conflicting); !errors.Is(err, d.ErrBenchInvalidRequest) {
		t.Fatalf("a changed result for a stored index was accepted: %v", err)
	}
	stored, _ := runs.Get(run.ID)
	if stored.Results[0].DeclineReason != d.DeclineTimeout {
		t.Fatalf("the stored result changed: %+v", stored.Results[0])
	}
	late := d.BenchUpload{BenchID: run.ID, JobIndex: 1, Result: d.BenchDeclined, DeclineReason: d.DeclineTimeout, JIT: d.BenchJITOff, Prefix: d.BenchPrefixSRC64}
	if _, err = service.Record(benchTestAccount, late); !errors.Is(err, d.ErrBenchInvalidRequest) {
		t.Fatalf("a result past its job deadline was accepted: %v", err)
	}
	if _, found := runs.Get(run.ID); !found {
		t.Fatal("the run disappeared")
	}
}

// TestClientBenchStatusShowsProcessCPUAndTheClientClock is T51 A-260: the
// reference's process CPU reaches the operator read instead of being discarded,
// and the phone's clock source labels the ratio, so a phone CPU number over a
// server wall number is never read as a CPU comparison.
func TestClientBenchStatusShowsProcessCPUAndTheClientClock(t *testing.T) {
	run := BenchRun{
		ID: "0123456789abcdef0123456789abcdef", JIT: d.BenchJITOff, State: d.BenchReady,
		Modes:      []BenchModeRun{{Mode: d.ModeTopFloor, JobIndexes: []int{0}}},
		Jobs:       make([]d.BenchJob, 1),
		References: []d.BenchReference{{WallMS: 100, ProcessCPUS: 900}},
		Results: map[int]d.BenchUpload{
			0: {Result: d.BenchUploaded, EngineMS: 200, WallMS: 250, ClockSource: d.BenchClockWall},
		},
		Sent: 1,
	}
	first := buildClientBenchStatus(run, time.Unix(1700000000, 0))
	if first.ServerProcessCPU.MedianMS != 900 || first.ServerProcessCPU.Samples != 1 {
		t.Fatalf("reference CPU discarded: %+v", first.ServerProcessCPU)
	}
	if first.ServerCPUClock != BenchServerCPUClock {
		t.Fatalf("server CPU scope is unlabelled: %q", first.ServerCPUClock)
	}
	if first.ClientClock != string(d.BenchClockWall) || first.Ratio != 2 {
		t.Fatalf("clock %q ratio %v", first.ClientClock, first.Ratio)
	}
	if first.RatioBasis != "client socket.gettime wall / server run wall" {
		t.Fatalf("ratio basis %q", first.RatioBasis)
	}
	run.References[0].ProcessCPUS = 1
	if second := buildClientBenchStatus(run, time.Unix(1700000000, 0)); second.ServerProcessCPU.MedianMS != 1 {
		t.Fatalf("CPU 900ms -> 1ms left the read at %+v", second.ServerProcessCPU)
	}
	run.Results[0] = d.BenchUpload{Result: d.BenchUploaded, EngineMS: 200, WallMS: 250, ClockSource: d.BenchClockCPU}
	if cpu := buildClientBenchStatus(run, time.Unix(1700000000, 0)); cpu.ClientClock != string(d.BenchClockCPU) || !strings.Contains(cpu.RatioBasis, "unlike clocks") {
		t.Fatalf("an os.clock upload is not labelled unlike: clock=%q basis=%q", cpu.ClientClock, cpu.RatioBasis)
	}
	run.Results[0] = d.BenchUpload{Result: d.BenchUploaded, EngineMS: 200, WallMS: 250}
	if unknown := buildClientBenchStatus(run, time.Unix(1700000000, 0)); unknown.ClientClock != "unknown" || !strings.Contains(unknown.RatioBasis, "unlike clocks") {
		t.Fatalf("an old client's missing clock is not labelled: clock=%q basis=%q", unknown.ClientClock, unknown.RatioBasis)
	}
}

// TestClientBenchStatusLabelsMixedClocks is T53 A-269: uploads measured with
// different clocks are one aggregate but two unlike distributions, so the row
// must say "mixed" and publish no wall-to-wall ratio. Sol's q4_clock_probe
// case is the wall-then-CPU row.
func TestClientBenchStatusLabelsMixedClocks(t *testing.T) {
	cases := []struct {
		name   string
		first  d.BenchClockSource
		second d.BenchClockSource
	}{
		{"wall-then-cpu", d.BenchClockWall, d.BenchClockCPU},
		{"cpu-then-wall", d.BenchClockCPU, d.BenchClockWall},
		{"unknown-then-wall", d.BenchClockUnknown, d.BenchClockWall},
		{"wall-then-unknown", d.BenchClockWall, d.BenchClockUnknown},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			run := BenchRun{
				ID: "0123456789abcdef0123456789abcdef", JIT: d.BenchJITOff, State: d.BenchReady,
				Modes:      []BenchModeRun{{Mode: d.ModeTopFloor, JobIndexes: []int{0, 1}}},
				Jobs:       make([]d.BenchJob, 2),
				References: []d.BenchReference{{WallMS: 100}, {WallMS: 100}},
				Results: map[int]d.BenchUpload{
					0: {Result: d.BenchUploaded, EngineMS: 200, ClockSource: testCase.first},
					1: {Result: d.BenchUploaded, EngineMS: 100, ClockSource: testCase.second},
				},
				Sent: 2,
			}
			for index, upload := range run.Results {
				upload.BenchID, upload.JobIndex = run.ID, index
				upload.ReportSHA256 = strings.Repeat("a", 64)
				upload.JIT, upload.Prefix = d.BenchJITOff, d.BenchPrefixSRC64
				if err := upload.Validate(); err != nil {
					t.Fatalf("fixture upload %d is invalid: %v", index, err)
				}
				run.Results[index] = upload
			}
			status := buildClientBenchStatus(run, time.Unix(1700000000, 0))
			if status.ClientClock != "mixed" {
				t.Fatalf("mixed clocks labelled %q", status.ClientClock)
			}
			if status.ClientEngine.Samples != 2 {
				t.Fatalf("mixed aggregate kept %d samples", status.ClientEngine.Samples)
			}
			if status.Ratio != 0 || !strings.Contains(status.RatioBasis, "unlike clocks") {
				t.Fatalf("mixed aggregate published ratio %v basis %q", status.Ratio, status.RatioBasis)
			}
			if len(status.Modes) != 1 || status.Modes[0].ClientClock != "mixed" {
				t.Fatalf("mode row did not keep the mixed label: %+v", status.Modes)
			}
		})
	}
	// One clock keeps its own label and its ratio: only mixed rows change.
	run := BenchRun{
		ID: "0123456789abcdef0123456789abcdef", JIT: d.BenchJITOff, State: d.BenchReady,
		Modes:      []BenchModeRun{{Mode: d.ModeTopFloor, JobIndexes: []int{0, 1}}},
		Jobs:       make([]d.BenchJob, 2),
		References: []d.BenchReference{{WallMS: 100}, {WallMS: 100}},
		Results: map[int]d.BenchUpload{
			0: {Result: d.BenchUploaded, EngineMS: 200, ClockSource: d.BenchClockWall},
			1: {Result: d.BenchUploaded, EngineMS: 200, ClockSource: d.BenchClockWall},
		},
		Sent: 2,
	}
	if status := buildClientBenchStatus(run, time.Unix(1700000000, 0)); status.ClientClock != string(d.BenchClockWall) || status.Ratio != 2 {
		t.Fatalf("one wall clock: label %q ratio %v", status.ClientClock, status.Ratio)
	}
}

// TestClientBenchStartRefusesJITOn is T51 A-261: the runner interprets every
// job slice for hook safety, so a run that asked for JIT on would qualify a
// state the phone never executed. The start is refused before a run exists.
func TestClientBenchStartRefusesJITOn(t *testing.T) {
	runs := NewClientBenchRuns(time.Unix(1700000000, 0))
	service := ClientBenchService{
		Delivery: benchOfflineDelivery{online: true}, Store: benchOfflineStore{}, Prepare: benchOfflinePreparer{},
		Resolver: benchOfflineResolverFactory{}, Runs: runs,
	}
	request := BenchStartRequest{AccountID: benchTestAccount, PerMode: 1, Modes: []d.ModeKey{d.ModeTopFloor}, JIT: d.BenchJITOn}
	if _, err := service.Start(context.Background(), request); !errors.Is(err, d.ErrBenchInvalidRequest) {
		t.Fatalf("JIT-on start error %v", err)
	}
	if len(runs.order) != 0 {
		t.Fatal("a refused start recorded a run")
	}
}
