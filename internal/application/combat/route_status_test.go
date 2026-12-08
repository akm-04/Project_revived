package combat

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	d "gxb.local/backend/v2/internal/domain/combat"
)

func factoryRevision() RouteTuningRevision {
	return RouteTuningRevision{
		Revision:   1,
		Tuning:     d.DefaultRouteTuning(),
		Command:    "factory",
		CommandKey: "factory",
		AppliedAt:  routeTestBase,
	}
}

func TestBuildRouteStatusNoSamplesAndJobTableAbsent(t *testing.T) {
	samples := NewRouteSamples(routeTestBase)
	status := buildRouteStatus(factoryRevision(), samples, routeTestBase.Add(10*time.Second))
	if status.Revision != 1 {
		t.Fatalf("revision=%d", status.Revision)
	}
	if status.Document.Default != d.RouteClient || status.Document.Fallback != d.RouteFallbackNone {
		t.Fatalf("factory document %+v", status.Document)
	}
	if len(status.Modes) != len(d.RegisteredModeKeys()) {
		t.Fatalf("modes=%d want %d", len(status.Modes), len(d.RegisteredModeKeys()))
	}
	qualified := map[d.ModeKey]bool{d.ModeAdventureCoop: true, d.ModeAdventurePVP: true, d.ModeArena: true, d.ModeChampionsLeague: true, d.ModeEventCentreBoard: true, d.ModeIllusionTeam: true, d.ModeMemoirPlayer: true, d.ModeOccultTeam: true, d.ModeOneOnOne: true, d.ModeTopFloor: true, d.ModeTopFloorTask: true, d.ModeWorkplace: true, fixtureModeKey: true}
	for _, mode := range status.Modes {
		// The factory document defaults to CLIENT; a mode outside the capability
		// set still resolves on the server and an operator switch can change
		// both.
		want := d.RouteServer
		if qualified[mode.Mode] {
			want = d.RouteClient
		}
		if mode.ClientCapable != qualified[mode.Mode] || mode.Effective != want || mode.Configured != d.RouteClient {
			t.Fatalf("mode=%+v want configured CLIENT effective %s", mode, want)
		}
	}
	if status.Auto.State != "warming up (samples 0/20)" {
		t.Fatalf("auto state=%q", status.Auto.State)
	}
	if !status.Auto.ProcessLocal {
		t.Fatal("AUTO state is not labelled process-local")
	}
	if status.Auto.Reset != "reset at restart "+routeTestBase.Format(time.RFC3339) {
		t.Fatalf("auto reset=%q", status.Auto.Reset)
	}
	if status.Auto.LastRefusals == nil || len(status.Auto.LastRefusals) != 0 {
		t.Fatalf("last refusals=%v", status.Auto.LastRefusals)
	}
	if status.Jobs.Available || status.Jobs.Note != "job table not yet installed" {
		t.Fatalf("jobs=%+v", status.Jobs)
	}
}

// TestRouteStatusCoversEveryModeOnceWithItsSimulationClass pins the switch's
// input list: every registered mode, each once, with the player-facing name
// and the class the GUI groups on. A mode added to the registry without a name
// or with a changed trust fails here.
func TestRouteStatusCoversEveryModeOnceWithItsSimulationClass(t *testing.T) {
	serverResolved := map[d.ModeKey]bool{
		d.ModeAdventurePVP: true, d.ModeAdventureCoop: true, d.ModeArena: true,
		d.ModeArenaPlayoffs: true, d.ModeArenaFriendFight: true, d.ModeChampionsLeague: true,
		d.ModeEventCentreBoard: true, d.ModeIllusionTeam: true,
		d.ModeMemoirPlayer: true, d.ModeOccultTeam: true, d.ModeOneOnOne: true,
		d.ModeTopFloor: true, d.ModeTopFloorTask: true, d.ModeWorkplace: true, fixtureExcludedModeKey: true, fixtureModeKey: true,
	}
	status := buildRouteStatus(factoryRevision(), NewRouteSamples(routeTestBase), routeTestBase)
	if len(d.RegisteredModeKeys()) != fixtureRegisteredModes() || len(status.Modes) != fixtureRegisteredModes() {
		t.Fatalf("modes=%d registered=%d want %d", len(status.Modes), len(d.RegisteredModeKeys()), fixtureRegisteredModes())
	}
	seen := make(map[d.ModeKey]bool, len(status.Modes))
	for _, mode := range status.Modes {
		if seen[mode.Mode] {
			t.Fatalf("mode %s appears twice", mode.Mode)
		}
		seen[mode.Mode] = true
		if mode.Name == "" || mode.Name == string(mode.Mode) {
			t.Fatalf("mode %s has no display name (%q)", mode.Mode, mode.Name)
		}
		want := d.SimulationClientAlways
		if serverResolved[mode.Mode] {
			want = d.SimulationServer
		}
		if mode.Simulation != want {
			t.Fatalf("mode %s simulation=%q want %q", mode.Mode, mode.Simulation, want)
		}
		registration := d.MustMode(mode.Mode)
		wantReason := ""
		if want == d.SimulationServer && !mode.ClientCapable {
			wantReason = reasonClientEngineNotQualified
			if registration.ServerOnlyReason != "" {
				wantReason = registration.ServerOnlyReason
			}
			if registration.Bench.Excluded {
				wantReason = registration.Bench.Reason
			}
		}
		if mode.Reason != wantReason {
			t.Fatalf("mode %s reason=%q want %q", mode.Mode, mode.Reason, wantReason)
		}
	}
	if len(seen) != fixtureRegisteredModes() {
		t.Fatalf("distinct modes=%d", len(seen))
	}
}

// TestRouteStatusScheduledTournamentModesSayServerOnly pins the reason of the
// two modes the arena reconciler stages and resolves: an operator must read why
// they never switch to CLIENT, while an unqualified mode keeps the pending text
// (CLIENT_BATTLE_ROUTE_V3 ruling 9).
func TestRouteStatusScheduledTournamentModesSayServerOnly(t *testing.T) {
	status := buildRouteStatus(factoryRevision(), NewRouteSamples(routeTestBase), routeTestBase)
	rows := make(map[d.ModeKey]RouteModeStatus, len(status.Modes))
	for _, row := range status.Modes {
		rows[row.Mode] = row
	}
	for _, key := range []d.ModeKey{d.ModeArenaPlayoffs, d.ModeArenaFriendFight} {
		row := rows[key]
		if row.ClientCapable || row.Reason != d.MustMode(d.ModeArenaPlayoffs).ServerOnlyReason || !strings.Contains(row.Reason, "server-only by design") {
			t.Fatalf("mode %s row=%+v", key, row)
		}
	}
	if row := rows[fixtureExcludedModeKey]; row.ClientCapable || row.Reason != d.MustMode(fixtureExcludedModeKey).Bench.Reason {
		t.Fatalf("unqualified mode row=%+v", row)
	}
	if row := rows[d.ModeArena]; !row.ClientCapable || row.Reason != "" {
		t.Fatalf("qualified mode row=%+v", row)
	}
}

func TestBuildRouteStatusReportsSamplesAndRefusals(t *testing.T) {
	samples := NewRouteSamples(routeTestBase)
	samples.ObserveResolve(10 * time.Millisecond)
	samples.ObserveResolve(20 * time.Millisecond)
	samples.ObserveResolve(30 * time.Millisecond)
	samples.ObserveAdmissionRefusal(routeTestBase.Add(5 * time.Second))
	now := routeTestBase.Add(10 * time.Second)
	status := buildRouteStatus(factoryRevision(), samples, now)
	if status.Auto.ResolveSamples != 3 || status.Auto.P95ResolveMS != 30 {
		t.Fatalf("auto=%+v", status.Auto)
	}
	if status.Auto.AdmissionRefusals != 1 || len(status.Auto.LastRefusals) != 1 {
		t.Fatalf("refusals=%+v", status.Auto)
	}
	if !status.Auto.LastRefusals[0].Equal(routeTestBase.Add(5 * time.Second)) {
		t.Fatalf("last refusal=%s", status.Auto.LastRefusals[0])
	}
	if status.Auto.State != "warming up (samples 3/20)" {
		t.Fatalf("state=%q", status.Auto.State)
	}
}

// TestBuildRouteStatusAutoDocumentOnlyWidensCapableModes proves ruling 4's
// precedence: AUTO resolving CLIENT widens only a CLIENT_CAPABLE mode.
func TestBuildRouteStatusAutoDocumentOnlyWidensCapableModes(t *testing.T) {
	tuning := d.DefaultRouteTuning()
	tuning.Default = d.RouteAuto
	samples := NewRouteSamples(routeTestBase)
	samples.ObserveAdmissionRefusal(routeTestBase.Add(time.Second))
	status := buildRouteStatus(RouteTuningRevision{Revision: 2, Tuning: tuning, Command: CommandRouteSet, AppliedAt: routeTestBase}, samples, routeTestBase.Add(2*time.Second))
	if !status.Auto.ResolvesClient {
		t.Fatal("AUTO predicate did not see the refusal")
	}
	qualified := map[d.ModeKey]bool{d.ModeAdventureCoop: true, d.ModeAdventurePVP: true, d.ModeArena: true, d.ModeChampionsLeague: true, d.ModeEventCentreBoard: true, d.ModeIllusionTeam: true, d.ModeMemoirPlayer: true, d.ModeOccultTeam: true, d.ModeOneOnOne: true, d.ModeTopFloor: true, d.ModeTopFloorTask: true, d.ModeWorkplace: true, fixtureModeKey: true}
	for _, mode := range status.Modes {
		want := d.RouteServer
		if qualified[mode.Mode] {
			want = d.RouteClient
		}
		if mode.Configured != d.RouteAuto || mode.Effective != want {
			t.Fatalf("mode=%+v want %s", mode, want)
		}
	}
}

// TestRouteJobStatusReportsFiveStatesPerProducer pins ruling 4's status rows:
// the five states, the producer each implies, the retention label and ruling
// 8's NONE/SERVER split with the last reasons.
func TestRouteJobStatusReportsFiveStatesPerProducer(t *testing.T) {
	reasons := []RouteJobReason{{Mode: string(d.ModeTopFloor), State: "EXPIRED", Fallback: d.ClientBattleFallbackNone, Reason: "deadline", At: routeTestBase}}
	status := routeJobStatus(RouteJobCounts{Issued: 3, Uploaded: 4, Declined: 5, Expired: 6, Fallback: 11, FallbackNone: 7}, reasons)
	if !status.Available || status.Note != "within job retention" {
		t.Fatalf("status %+v", status)
	}
	if status.ClientFailuresNone != 7 || status.ServerFallbacks != 11 || len(status.LastReasons) != 1 || status.LastReasons[0].Reason != "deadline" {
		t.Fatalf("fallback split %+v", status)
	}
	want := []RouteJobCount{
		{State: "ISSUED", Producer: "PENDING", Count: 3},
		{State: "UPLOADED", Producer: d.ProducerClientEngineV1, Count: 4},
		{State: "DECLINED", Producer: d.ProducerServerWorkerV1, Count: 5},
		{State: "EXPIRED", Producer: d.ProducerServerWorkerV1, Count: 6},
		{State: "FALLBACK", Producer: d.ProducerServerWorkerV1, Count: 11},
	}
	if len(status.Counts) != len(want) {
		t.Fatalf("counts %+v", status.Counts)
	}
	for index := range want {
		if status.Counts[index] != want[index] {
			t.Fatalf("row %d = %+v, want %+v", index, status.Counts[index], want[index])
		}
	}
}

func TestLastRefusalTimestampsNewestFirstAndBounded(t *testing.T) {
	values := make([]time.Time, 0, 15)
	for index := 0; index < 15; index++ {
		values = append(values, routeTestBase.Add(time.Duration(index)*time.Second))
	}
	got := lastRefusalTimestamps(values)
	if len(got) != lastRouteRefusals {
		t.Fatalf("count=%d", len(got))
	}
	if !got[0].After(got[len(got)-1]) {
		t.Fatal("refusals are not newest first")
	}
	if !strings.EqualFold(got[0].UTC().Format(time.RFC3339), routeTestBase.Add(14*time.Second).Format(time.RFC3339)) {
		t.Fatalf("newest=%s", got[0])
	}
}

func routeRow(t *testing.T, status RouteStatus, key d.ModeKey) RouteModeStatus {
	t.Helper()
	for _, row := range status.Modes {
		if row.Mode == key {
			return row
		}
	}
	t.Fatalf("mode %s is missing from route status", key)
	return RouteModeStatus{}
}

// TestRegisteredModeReachesRouteStatusByNameAndSource proves a runtime row is
// visible without a combat edit: its source, its name, its bench policy, and a
// document entry that switches it (EVENT_BATTLE_BRIDGE_V1 section 5 item 5).
func TestRegisteredModeReachesRouteStatusByNameAndSource(t *testing.T) {
	status := buildRouteStatus(factoryRevision(), NewRouteSamples(routeTestBase), routeTestBase)
	row := routeRow(t, status, fixtureModeKey)
	if row.Source != "event:9999" || row.Name != "Route Fixture" || row.Bench.Excluded {
		t.Fatalf("fixture row=%+v", row)
	}
	tuning, err := d.DecodeRouteTuning([]byte(`{"version":1,"default":"SERVER","modes":{"EVT_9999_ROUTE_FIXTURE":"CLIENT"}}`))
	if err != nil {
		t.Fatalf("the write path refused the registered fixture mode: %v", err)
	}
	switched := buildRouteStatus(RouteTuningRevision{Revision: 2, Tuning: tuning, Command: CommandRouteSet, AppliedAt: routeTestBase}, NewRouteSamples(routeTestBase), routeTestBase)
	if got := routeRow(t, switched, fixtureModeKey).Effective; got != d.RouteClient {
		t.Fatalf("fixture effective route=%s want CLIENT", got)
	}
	benched := false
	for _, key := range DefaultBenchModeKeys() {
		if key == fixtureModeKey {
			benched = true
		}
	}
	if !benched {
		t.Fatal("a registered server-resolved row is missing from the default bench set")
	}
}

// TestStoredDocumentNamingRemovedModeLoadsAndIsReported proves B5: a document
// written before a mode unregistered still loads, its entry is ignored for
// routing, and the status names it instead of refusing startup.
func TestStoredDocumentNamingRemovedModeLoadsAndIsReported(t *testing.T) {
	removed := d.ModeKey("EVT_0000_REMOVED")
	tuning := d.DefaultRouteTuning()
	tuning.Default = d.RouteServer
	tuning.Modes[removed] = d.RouteClient
	status := buildRouteStatus(RouteTuningRevision{Revision: 7, Tuning: tuning, Command: CommandRouteSet, AppliedAt: routeTestBase}, NewRouteSamples(routeTestBase), routeTestBase)
	if len(status.Unregistered) != 1 || status.Unregistered[0].Mode != removed || status.Unregistered[0].Route != d.RouteClient {
		t.Fatalf("unregistered=%+v", status.Unregistered)
	}
	if row := routeRow(t, status, d.ModeArena); row.Effective != d.RouteServer {
		t.Fatalf("a removed entry changed a registered mode: %+v", row)
	}
	raw, err := json.Marshal(status)
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{`"unregistered"`, `"source"`, `"bench"`, `"server_only_reason"`} {
		if !strings.Contains(string(raw), key) {
			t.Fatalf("status JSON lost %s: %s", key, raw)
		}
	}
}

// TestLatestBenchPerModeFeedsTheStatusRead proves the bench evidence the GUI
// renders: client and server medians, matches, samples and the run time.
func TestLatestBenchPerModeFeedsTheStatusRead(t *testing.T) {
	runs, run := benchTestRun(t)
	reference := d.BenchReference{WallMS: 20, Outcome: d.Outcome{Star: 1, Frames: 10}, ReportSHA256: d.ReportHash([]byte("r")), Report: []byte("r"), Draws: 1, Reseeds: 1}
	runs.Update(run.ID, func(current *BenchRun) {
		current.Modes = []BenchModeRun{{Mode: d.ModeTopFloor, JobIndexes: []int{0}}}
		current.Jobs = make([]d.BenchJob, 1)
		current.Delivery.Jobs = []BenchDeliveryJob{{
			Index: 0, Mode: d.ModeTopFloor, EngineABI: d.ClientEngineABI, EngineMS: 40, State: ClientUploadStored,
			Result: ClientUploadUploaded, Matches: true, Outcome: reference.Outcome, ReportSHA256: reference.ReportSHA256,
			Draws: 1, Reseeds: 1, Reference: reference,
		}}
	})
	rows := runs.LatestPerMode()
	if len(rows) != 1 {
		t.Fatalf("bench rows=%+v", rows)
	}
	row := rows[0]
	if row.Mode != d.ModeTopFloor || row.BenchID != run.ID || row.ClientMedianMS != 40 || row.ServerMedianMS != 20 || row.Matches != 1 || row.Mismatches != 0 || row.Samples != 1 {
		t.Fatalf("bench row=%+v", row)
	}
	if !row.At.Equal(run.StartedAt) {
		t.Fatalf("bench time=%s want %s", row.At, run.StartedAt)
	}
	if empty := (*ClientBenchRuns)(nil).LatestPerMode(); len(empty) != 0 {
		t.Fatalf("nil store answered %+v", empty)
	}
}
