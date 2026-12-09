package combatresolver

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	lua "github.com/yuin/gopher-lua"

	"gxb.local/backend/v2/internal/adapters/otacorpus"
	"gxb.local/backend/v2/internal/application/otabuild"
	"gxb.local/backend/v2/internal/content/combatcorpus"
	"gxb.local/backend/v2/internal/domain/combat"
	"gxb.local/backend/v2/internal/domain/combat/replayschema"
	zhuge "gxb.local/backend/v2/internal/domain/events/zhuge"
)

// materializeEngine writes the release engine the OTA build would ship, so the
// differential runs exactly the bytes of a code release (CLIENT_BATTLE_ROUTE_V3
// ruling 8, "one source").
func materializeEngine(t *testing.T) string {
	t.Helper()
	corpus, err := combatcorpus.Load()
	if err != nil {
		t.Fatalf("combat corpus: %v", err)
	}
	bundle, err := otabuild.BuildEngineBundle(filepath.Join("..", "..", "..", "client", "ota"), otacorpus.Source{Corpus: corpus})
	if err != nil {
		t.Fatalf("engine bundle: %v", err)
	}
	root := t.TempDir()
	files := append(append([]otabuild.EngineFile{}, bundle.Generated...), bundle.Shipped...)
	for _, file := range files {
		target := filepath.Join(root, filepath.FromSlash(file.Path))
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			t.Fatal(err)
		}
		writeFile(t, target, file.Content)
	}
	return root
}

type enginePlanJob struct {
	name          string
	input         *lua.LTable
	seed          [6]uint32
	failModule    string
	spinner       string
	budgetMS      int
	memoryLimitKB int
	cancelAfter   int
	jsonInput     bool
	jitOn         bool
}

func writePlan(t *testing.T, path, corpusID string, jobs []enginePlanJob) {
	t.Helper()
	b := &bytes.Buffer{}
	b.WriteString("return { jobs = {\n")
	for _, job := range jobs {
		b.WriteString("{ name = ")
		luaString(b, job.name)
		b.WriteString(", input = ")
		if err := luaLiteral(b, job.input); err != nil {
			t.Fatal(err)
		}
		fmt.Fprintf(b, ", stream = { policy = %q, seed = {%d,%d,%d,%d,%d,%d} }, engine_abi = %q, corpus_id = %q", combat.ClientEntropyPolicyVersion, job.seed[0], job.seed[1], job.seed[2], job.seed[3], job.seed[4], job.seed[5], otabuild.EngineABI, corpusID)
		if job.failModule != "" {
			fmt.Fprintf(b, ", fail_module = %q", job.failModule)
		}
		if job.spinner != "" {
			fmt.Fprintf(b, ", spinner = %q", job.spinner)
		}
		if job.budgetMS > 0 {
			fmt.Fprintf(b, ", budget_ms = %d", job.budgetMS)
		}
		if job.memoryLimitKB > 0 {
			fmt.Fprintf(b, ", memory_limit_kb = %d", job.memoryLimitKB)
		}
		if job.cancelAfter > 0 {
			fmt.Fprintf(b, ", cancel_after = %d", job.cancelAfter)
		}
		if job.jsonInput {
			b.WriteString(", json_input = true")
		}
		if job.jitOn {
			b.WriteString(", jit_on = true")
		}
		b.WriteString(" },\n")
	}
	b.WriteString("} }\n")
	writeFile(t, path, b.Bytes())
}

type clientOutcome struct {
	Star        float64 `json:"star"`
	TimedOut    bool    `json:"timed_out"`
	Frames      float64 `json:"frames"`
	ReportError bool    `json:"report_error"`
}

type clientResult struct {
	Name          string         `json:"name"`
	Result        string         `json:"result"`
	DeclineReason string         `json:"decline_reason"`
	Detail        string         `json:"detail"`
	Outcome       *clientOutcome `json:"outcome"`
	Report        string         `json:"report"`
	Draws         uint64         `json:"draws"`
	Reseeds       uint64         `json:"reseeds"`
	EngineMS      uint64         `json:"engine_ms"`
	MemoryKB      uint64         `json:"memory_kb"`
	WallMS        uint64         `json:"wall_ms"`
	HeapKB        uint64         `json:"heap_kb"`
	CancelReason  string         `json:"cancel_reason"`
}

type clientSentinel struct {
	GlobalsSame      bool   `json:"globals_same"`
	GlobalsAdded     string `json:"globals_added"`
	GlobalsRemoved   string `json:"globals_removed"`
	SentinelValue    string `json:"sentinel_value"`
	LoadedSame       bool   `json:"loaded_same"`
	SentinelModule   string `json:"sentinel_module"`
	HookSame         bool   `json:"hook_same"`
	JITSame          bool   `json:"jit_same"`
	LiveEnvironments int    `json:"live_environments"`
	SelftestFailure  string `json:"selftest_failure"`
	// A249: the job environment must not expose the live string metatable.
	StringMetatableLive    bool   `json:"string_metatable_live"`
	StringAliasIsolated    bool   `json:"string_alias_isolated"`
	LiveAliasAbsent        bool   `json:"live_alias_absent"`
	JobStringCopiesPrivate bool   `json:"job_string_copies_private"`
	WaveMemoryKBBefore     uint64 `json:"wave_memory_kb_before"`
	WaveMemoryKBAfter      uint64 `json:"wave_memory_kb_after"`
	// V6 T0081: job 1's battle sandbox is not retained by the parsed table
	// cache, so it is collectable after release() + finishWave().
	Job1EnvironmentCaptured  bool   `json:"job1_environment_captured"`
	Job1EnvironmentCollected bool   `json:"job1_environment_collected"`
	Mode                     string `json:"mode"`
}

type clientHarnessOutput struct {
	Results  []clientResult `json:"results"`
	Sentinel clientSentinel `json:"sentinel"`
}

type engineFixture struct {
	name     string
	snapshot combat.Snapshot
	root     [32]byte
}

func engineFixtures(t *testing.T, corpus *combatcorpus.Corpus) []engineFixture {
	t.Helper()
	hero := func(id int64) combat.Actor { return TemplateHero(t, id, 3, 20, 2) }
	basic := templateSnapshot(t, []combat.Actor{hero(10001001), hero(10001040)}, []combat.Actor{hero(10001002)})
	basic.EntropyPolicy = combat.ClientEntropyPolicyVersion

	raw := readFile(t, filepath.Join("testdata", "i9_10_topfloor_manchong_mirror.json"))
	sum := sha256.Sum256(raw)
	topFloor, err := combat.DecodeSnapshot(raw, fmt.Sprintf("%x", sum))
	if err != nil {
		t.Fatal(err)
	}
	topFloor.EntropyPolicy = combat.ClientEntropyPolicyVersion

	ownedRaw := readFile(t, filepath.Join("testdata", "i8_3b_owned_snapshot.json"))
	ownedSum := sha256.Sum256(ownedRaw)
	owned, err := combat.DecodeSnapshot(ownedRaw, fmt.Sprintf("%x", ownedSum))
	if err != nil {
		t.Fatal(err)
	}
	owned.EntropyPolicy = combat.ClientEntropyPolicyVersion

	zhuge := zhugeFixture(t, corpus)

	mirrorTeam := []combat.Actor{hero(10001001), hero(10001040), hero(10001002), hero(10001122), hero(10001042)}
	mirror := templateSnapshot(t, mirrorTeam, mirrorTeam)
	mirror.EntropyPolicy = combat.ClientEntropyPolicyVersion

	award := func(id int64, transform string) combat.Actor {
		act := hero(id)
		act.Transform = json.RawMessage(transform)
		return act
	}
	arena := templateSnapshot(t, []combat.Actor{award(10001001, `{"arena_add_star":2,"arena_awake":1}`), hero(10001040)},
		[]combat.Actor{award(10001002, `{"arena_add_star":3,"arena_awake":1}`), hero(10001070)})
	arena.Battle.CampaignType, arena.Battle.BattleID = 45, 111001
	arena.Battle.PetsA, arena.Battle.PetsB = []combat.Actor{templatePet(t, 10010001)}, []combat.Actor{templatePet(t, 10020001)}
	arena.Battle.Context = &combat.BattleContext{Transform: "REGION_ARENA_SEASON_AWARDS_V1"}
	arena.EntropyPolicy = combat.ClientEntropyPolicyVersion
	// CHAMPIONS_LEAGUE (C5F, campaign 3 battle 111001) has no battle transform, so
	// the prepared input is the frozen snapshot the league resolver runs.
	league := templateSnapshot(t, []combat.Actor{hero(10001001), hero(10001040)}, []combat.Actor{hero(10001002)})
	league.Battle.CampaignType, league.Battle.BattleID = 3, 111001
	league.EntropyPolicy = combat.ClientEntropyPolicyVersion
	// CLIENT_BATTLE_ROUTE_V3 wave 2a: the three modes the client route now
	// serves, each with its registered transform (EVENT_CENTRE_BOARD has none).
	oneOnOne := templateSnapshot(t, []combat.Actor{hero(10001001), hero(10001040)}, []combat.Actor{hero(10001002)})
	oneOnOne.EntropyPolicy = combat.ClientEntropyPolicyVersion
	oneOnOne.Battle.CampaignType, oneOnOne.Battle.BattleID = 65, 114001
	oneOnOne.Battle.Context = &combat.BattleContext{Transform: "SUPER_ARENA_ROUND_V1"}
	lvbu := templateSnapshot(t, []combat.Actor{hero(10001001), hero(10001040), hero(10001002)}, []combat.Actor{hero(10001004), hero(10001070), hero(10001122)})
	lvbu.EntropyPolicy = combat.ClientEntropyPolicyVersion
	lvbu.Battle.CampaignType, lvbu.Battle.BattleID = 3, 114001
	lvbu.Battle.Context = &combat.BattleContext{Transform: "LVBU_TOURNAMENT_TEMPLATE_V1"}
	board := templateSnapshot(t, []combat.Actor{hero(10001001), hero(10001040)}, []combat.Actor{hero(10001002), hero(10001070), hero(10001122)})
	board.EntropyPolicy = combat.ClientEntropyPolicyVersion
	board.Battle.CampaignType, board.Battle.BattleID = 96, 9001
	return []engineFixture{
		{name: "H-18 basic fight", snapshot: basic, root: sha256.Sum256([]byte("t0067-basic"))},
		{name: "TOP_FLOOR recorded battle", snapshot: topFloor, root: sha256.Sum256([]byte("t0067-top-floor"))},
		{name: "ZHUGE_ENEMY template team", snapshot: zhuge, root: sha256.Sum256([]byte("t0067-zhuge"))},
		{name: "I8-3B owned fight", snapshot: owned, root: sha256.Sum256([]byte("t0067-owned"))},
		{name: "mirror match sort ties", snapshot: mirror, root: sha256.Sum256([]byte("t0067-mirror"))},
		{name: "ARENA season awards", snapshot: arena, root: sha256.Sum256([]byte("t0096-arena"))},
		{name: "CHAMPIONS_LEAGUE no transform", snapshot: league, root: sha256.Sum256([]byte("t0098-league"))},
		{name: "ONE_ON_ONE SUPER_ARENA round", snapshot: oneOnOne, root: sha256.Sum256([]byte("t0089-one-on-one"))},
		{name: "LVBU_TOURNAMENT template", snapshot: lvbu, root: sha256.Sum256([]byte("t0089-lvbu"))},
		{name: "EVENT_CENTRE_BOARD battle", snapshot: board, root: sha256.Sum256([]byte("t0089-board"))},
	}
}

// zhugeFixture is the frozen ZHUGE_ENEMY START shape: campaign 51, event 1109
// fight 95280101 from the corpus battle table, an all-rented template team
// equalized by ZHUGE_TEAM_TEMPLATE_V1, and the monsters as table-shaped actors.
// No owned actor is involved, so the production freezer reads no owner state;
// the snapshot validates and the server resolver accepts it.
func zhugeFixture(t *testing.T, corpus *combatcorpus.Corpus) combat.Snapshot {
	t.Helper()
	const fightID int64 = 95280101
	waves, _, err := corpus.BattleLineup(fightID)
	if err != nil || len(waves) != 1 {
		t.Fatalf("fight %d lineup: %v, waves %d", fightID, err, len(waves))
	}
	template := func(tableID, initID, star int64) combat.Actor {
		params, err := combat.CanonicalJSON(zhuge.BattleHeroTemplate(zhuge.MemberInfo{TableID: tableID, InitID: initID}, star))
		if err != nil {
			t.Fatal(err)
		}
		class, present, known := corpus.FighterClass("partner", tableID)
		if !known || !present {
			t.Fatalf("partner %d has no fighter class", tableID)
		}
		return combat.Actor{Origin: combat.Template, Kind: combat.HeroActor, Identity: initID, TableID: tableID, FighterClass: class, Params: params}
	}
	monster := func(tableID int64) combat.Actor {
		params, err := combat.CanonicalJSON(map[string]any{"table_id": tableID})
		if err != nil {
			t.Fatal(err)
		}
		class, present, known := corpus.FighterClass("monster", tableID)
		if !known || !present {
			t.Fatalf("monster %d has no fighter class", tableID)
		}
		return combat.Actor{Origin: combat.Template, Kind: combat.HeroActor, Identity: tableID, TableID: tableID, FighterClass: class, Params: params}
	}
	team := []combat.Actor{template(10001008, 10001008, 5), template(10001040, 10001040, 5)}
	enemies := make([]combat.Actor, 0, len(waves[0]))
	for _, id := range waves[0] {
		enemies = append(enemies, monster(id))
	}
	return combat.Snapshot{
		Schema: combat.SnapshotSchema, ProducerProfile: combat.ProducerProfileID, Contract: combat.ContractID,
		ContentRevision: strings.Repeat("b", 64), CorpusID: corpus.ID(), SourceArchiveSHA256: corpus.SourceArchiveSHA256(),
		TrustProfile: combat.TrustProfileID, EntropyPolicy: combat.ClientEntropyPolicyVersion,
		AdapterPolicy: combat.AdapterPolicyVersion, CollectionPolicy: combat.CollectionPolicy,
		DecidedAt: time.Unix(1700000000, 0).UTC(),
		Battle: combat.Battle{CampaignType: 51, BattleID: fightID, TeamA: team, WavesB: [][]combat.Actor{enemies},
			Context: &combat.BattleContext{Transform: "ZHUGE_TEAM_TEMPLATE_V1"}},
		Players: []combat.PlayerContext{},
	}
}

func jobInput(t *testing.T, snapshot combat.Snapshot) *lua.LTable {
	t.Helper()
	state := lua.NewState(lua.Options{SkipOpenLibs: true})
	defer state.Close()
	input, err := inputTable(state, snapshot)
	if err != nil {
		t.Fatal(err)
	}
	return input
}

func runClientEngineHarness(t *testing.T, luajit, engineRoot, corpusRoot, planPath, outputPath, mode string) clientHarnessOutput {
	t.Helper()
	args := []string{}
	if mode == "jit-off" {
		args = append(args, "-joff")
	}
	args = append(args, filepath.Join(mustAbs(t, "testdata"), "clientengine_harness.lua"), engineRoot, corpusRoot, planPath, outputPath, mode)
	cmd := exec.Command(luajit, args...)
	cmd.Env = []string{}
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("client engine harness (%s): %v\n%s", mode, err, output)
	}
	var result clientHarnessOutput
	if err := json.Unmarshal(readFile(t, outputPath), &result); err != nil {
		t.Fatalf("client engine output (%s): %v", mode, err)
	}
	return result
}

func compareClientResult(t *testing.T, label string, server Result, client clientResult) {
	t.Helper()
	if client.Result != "UPLOADED" {
		t.Fatalf("%s: client %s %s: %s", label, client.Result, client.DeclineReason, client.Detail)
	}
	if client.Outcome == nil {
		t.Fatalf("%s: no outcome", label)
	}
	want := clientOutcome{Star: float64(server.Outcome.Star), TimedOut: server.Outcome.TimedOut, Frames: float64(server.Outcome.Frames), ReportError: server.Outcome.ReportError}
	if !reflect.DeepEqual(*client.Outcome, want) {
		t.Fatalf("%s: outcome client %+v server %+v", label, *client.Outcome, want)
	}
	if client.Draws != server.EntropyDraws || client.Reseeds != server.EntropyReseeds {
		t.Fatalf("%s: draws/reseeds client %d/%d server %d/%d", label, client.Draws, client.Reseeds, server.EntropyDraws, server.EntropyReseeds)
	}
	report := []byte(client.Report)
	if err := replayschema.Validate(report); err != nil {
		t.Fatalf("%s: client report fails REPLAY_REPORT_SCHEMA_V1: %v", label, err)
	}
	var decoded any
	if err := json.Unmarshal(report, &decoded); err != nil {
		t.Fatalf("%s: client report is not JSON: %v", label, err)
	}
	canonical, err := json.Marshal(decoded)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(canonical, server.Report) {
		var serverReport any
		_ = json.Unmarshal(server.Report, &serverReport)
		t.Fatalf("%s: report differs at %s", label, firstDifference("$", serverReport, decoded))
	}
	if client.EngineMS > 600000 {
		t.Fatalf("%s: engine_ms %d is outside the wire bound", label, client.EngineMS)
	}
}

func TestClientEngineDifferentialLuaJIT(t *testing.T) {
	luajit := luajitBinary(t)
	corpus, err := combatcorpus.Load()
	if err != nil {
		t.Fatal(err)
	}
	corpusRoot := exportCorpus(t, corpus)
	engineRoot := materializeEngine(t)
	fixtures := engineFixtures(t, corpus)

	jobs := []enginePlanJob{}
	for _, fixture := range fixtures {
		jobs = append(jobs, enginePlanJob{name: fixture.name, input: jobInput(t, fixture.snapshot), seed: combat.ClientSeed(fixture.root)})
	}
	basic := jobInput(t, fixtures[0].snapshot)
	basicSeed := combat.ClientSeed(fixtures[0].root)
	isolationBRoot := sha256.Sum256([]byte("t0067-isolation-b"))
	isolationB := jobInput(t, fixtures[1].snapshot)
	jobs = append(jobs,
		enginePlanJob{name: "isolation A", input: basic, seed: basicSeed},
		enginePlanJob{name: "isolation B", input: isolationB, seed: combat.ClientSeed(isolationBRoot)},
		enginePlanJob{name: "isolation failed job", input: basic, seed: basicSeed, failModule: "framework.functions"},
		enginePlanJob{name: "isolation A again", input: basic, seed: basicSeed},
		enginePlanJob{name: "json shaped input", input: basic, seed: basicSeed, jsonInput: true},
		enginePlanJob{name: "basic with host JIT", input: basic, seed: basicSeed, jitOn: true},
		enginePlanJob{name: "bounded long loop", input: basic, seed: basicSeed, spinner: "app.scenes.BattleCreateReport", budgetMS: 60},
		enginePlanJob{name: "cancelled job", input: basic, seed: basicSeed, cancelAfter: 2},
		enginePlanJob{name: "after cancellation", input: basic, seed: basicSeed},
		enginePlanJob{name: "over memory bound", input: basic, seed: basicSeed, memoryLimitKB: 1},
		enginePlanJob{name: "after memory decline", input: basic, seed: basicSeed},
	)
	planPath := filepath.Join(t.TempDir(), "plan.lua")
	writePlan(t, planPath, corpus.ID(), jobs)

	// The server resolver runs once per fixture; both LuaJIT modes compare
	// against the same result.
	servers := make([]Result, len(fixtures))
	for index, fixture := range fixtures {
		server, err := Resolve(corpus, fixture.snapshot, fixture.root)
		if err != nil {
			t.Fatalf("%s: server resolver: %v", fixture.name, err)
		}
		servers[index] = server
	}
	serverIsolationB, err := Resolve(corpus, fixtures[1].snapshot, isolationBRoot)
	if err != nil {
		t.Fatal(err)
	}
	serverBasic := servers[0]

	for _, mode := range []string{"jit-on", "jit-off"} {
		t.Run(mode, func(t *testing.T) {
			outputPath := filepath.Join(t.TempDir(), "out.json")
			harness := runClientEngineHarness(t, luajit, engineRoot, corpusRoot, planPath, outputPath, mode)
			if len(harness.Results) != len(jobs) {
				t.Fatalf("results = %d, want %d", len(harness.Results), len(jobs))
			}
			for index, fixture := range fixtures {
				compareClientResult(t, fixture.name, servers[index], harness.Results[index])
				t.Logf("%s: engine %d ms, growth %d KB, draws %d", fixture.name, harness.Results[index].EngineMS, harness.Results[index].MemoryKB, harness.Results[index].Draws)
			}
			base := len(fixtures)
			if harness.Results[base].Result != "UPLOADED" || harness.Results[base+1].Result != "UPLOADED" || harness.Results[base+3].Result != "UPLOADED" {
				t.Fatalf("A/B/A: %+v", harness.Results[base:base+4])
			}
			if harness.Results[base].Report != harness.Results[base+3].Report {
				t.Fatal("A/B/A: B and a failed job changed A's report")
			}
			if harness.Results[base].Report == harness.Results[base+1].Report {
				t.Fatal("A/B/A: two distinct jobs produced the same report")
			}
			if harness.Results[base+2].Result != "DECLINED" || harness.Results[base+2].DeclineReason != "LOAD_ERROR" {
				t.Fatalf("failed job = %+v", harness.Results[base+2])
			}
			compareClientResult(t, "isolation B", serverIsolationB, harness.Results[base+1])
			compareClientResult(t, "isolation A again", serverBasic, harness.Results[base+3])
			compareClientResult(t, "json shaped input", serverBasic, harness.Results[base+4])
			compareClientResult(t, "basic with host JIT", serverBasic, harness.Results[base+5])
			if harness.Results[base+6].Result != "DECLINED" || harness.Results[base+6].DeclineReason != "TIMEOUT" {
				t.Fatalf("bounded long loop = %+v", harness.Results[base+6])
			}
			if harness.Results[base+7].Result != "CANCELLED" {
				t.Fatalf("cancelled job = %+v", harness.Results[base+7])
			}
			if harness.Results[base+8].Result != "UPLOADED" {
				t.Fatalf("job after cancellation = %+v", harness.Results[base+8])
			}
			if harness.Results[base+9].Result != "DECLINED" || harness.Results[base+9].DeclineReason != "MEMORY" {
				t.Fatalf("over memory bound = %+v", harness.Results[base+9])
			}
			compareClientResult(t, "job after memory decline", serverBasic, harness.Results[base+10])
			sentinel := harness.Sentinel
			if !sentinel.GlobalsSame || sentinel.SentinelValue != "live" || !sentinel.LoadedSame || sentinel.SentinelModule != "true" {
				t.Fatalf("live VM sentinels: %+v", sentinel)
			}
			if !sentinel.HookSame || !sentinel.JITSame {
				t.Fatalf("host hooks not restored: %+v", sentinel)
			}
			if sentinel.LiveEnvironments != 0 {
				t.Fatalf("job environments still live: %d", sentinel.LiveEnvironments)
			}
			if sentinel.SelftestFailure != "DECLINED:SELF_TEST" {
				t.Fatalf("corrupted generator did not turn the capability off: %q", sentinel.SelftestFailure)
			}
			if sentinel.StringMetatableLive || !sentinel.StringAliasIsolated || !sentinel.LiveAliasAbsent {
				t.Fatalf("live string metatable alias: %+v", sentinel)
			}
			if !sentinel.JobStringCopiesPrivate {
				t.Fatalf("job string tables are not private copies: %+v", sentinel)
			}
			if !sentinel.Job1EnvironmentCaptured {
				t.Fatalf("harness captured no job 1 environment: %+v", sentinel)
			}
			if !sentinel.Job1EnvironmentCollected {
				t.Fatalf("job 1's battle environment is still reachable after release: %+v", sentinel)
			}
			if sentinel.Mode != mode {
				t.Fatalf("harness mode = %q", sentinel.Mode)
			}
		})
	}
}
