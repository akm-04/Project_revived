//go:build postgres

package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"gxb.local/backend/v2/internal/adapters/postgres"
	"gxb.local/backend/v2/internal/adapters/postgres/combatstore"
	"gxb.local/backend/v2/internal/adapters/postgres/contentstore"
	"gxb.local/backend/v2/internal/adapters/postgres/i4store"
	"gxb.local/backend/v2/internal/adapters/postgres/topfloorstore"
	appadventure "gxb.local/backend/v2/internal/application/adventure"
	appcombat "gxb.local/backend/v2/internal/application/combat"
	appoccult "gxb.local/backend/v2/internal/application/occult"
	"gxb.local/backend/v2/internal/application/topfloor"
	"gxb.local/backend/v2/internal/composition/combatcore"
	dadv "gxb.local/backend/v2/internal/domain/adventure"
	darena "gxb.local/backend/v2/internal/domain/arena"
	dchamp "gxb.local/backend/v2/internal/domain/championsleague"
	d "gxb.local/backend/v2/internal/domain/combat"
	dec "gxb.local/backend/v2/internal/domain/eventcentre"
	"gxb.local/backend/v2/internal/domain/identity"
	dillusion "gxb.local/backend/v2/internal/domain/illusion"
	dmemoir "gxb.local/backend/v2/internal/domain/memoir"
	doccult "gxb.local/backend/v2/internal/domain/occult"
	"gxb.local/backend/v2/internal/foundation/tx"
)

// benchseedBuild compiles a command with the pinned toolchain into dir. The
// native test drives the built binaries, not a hand-wired copy of their code.
func benchseedBuild(t *testing.T, dir, packagePath, name string) string {
	t.Helper()
	binary := filepath.Join(dir, name)
	command := exec.Command("go", "build", "-tags", "postgres", "-o", binary, packagePath)
	if output, err := command.CombinedOutput(); err != nil {
		t.Fatalf("build %s: %v: %s", name, err, output)
	}
	return binary
}

func benchseedPool(t *testing.T) (*postgres.Pool, context.Context) {
	t.Helper()
	dsn := os.Getenv("GXB_BENCHSEED_DSN")
	if dsn == "" {
		t.Skip("GXB_BENCHSEED_DSN with a migrated, content-deployed disposable database is required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	t.Cleanup(cancel)
	pool, err := postgres.Open(ctx, dsn, postgres.PoolSettings{MaxConns: 4, MaxConnLifetime: time.Minute, MaxConnIdleTime: time.Minute, HealthCheckPeriod: time.Second, ApplicationName: "gxb-benchseed-native"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	return pool, ctx
}

func playerCursor(t *testing.T, ctx context.Context, pool *postgres.Pool, server int64) int64 {
	t.Helper()
	var cursor int64
	if err := pool.Raw().QueryRow(ctx, "SELECT next_player_id FROM logical_servers WHERE logical_server_id=$1", server).Scan(&cursor); err != nil {
		t.Fatalf("server %d cursor: %v", server, err)
	}
	return cursor
}

func TestBenchseedRouteFence(t *testing.T) {
	key := d.ModeWorkplace
	factory := d.DefaultRouteTuning()
	if err := checkRoute(factory, key); err != nil {
		t.Fatalf("factory SERVER route refused: %v", err)
	}
	client := factory
	client.Default = d.RouteClient
	if err := checkRoute(client, key); err == nil {
		t.Fatal("a CLIENT default was not refused")
	}
	clientDefault := factory
	clientDefault.Modes = map[d.ModeKey]d.Route{key: d.RouteClient}
	if err := checkRoute(clientDefault, key); err == nil {
		t.Fatal("an explicit CLIENT mode was not refused")
	}
	auto := factory
	auto.Default = d.RouteAuto
	if err := checkRoute(auto, key); err == nil {
		t.Fatal("an AUTO default was not refused")
	}
	explicitAuto := factory
	explicitAuto.Modes = map[d.ModeKey]d.Route{key: d.RouteAuto}
	if err := checkRoute(explicitAuto, key); err == nil {
		t.Fatal("an explicit AUTO mode was not refused")
	}
	server := factory
	server.Modes = map[d.ModeKey]d.Route{key: d.RouteServer}
	if err := checkRoute(server, key); err != nil {
		t.Fatalf("explicit SERVER mode refused: %v", err)
	}
}

// frozenShapeExpectation is derived in this file from domain constants and a
// brute-force scan of active content. It never calls a builder selector.
type frozenShapeExpectation struct {
	mode           string
	attackerHeroes int
	attackerPets   int
	waveSizes      []int
	enemyCount     int
	waveIDs        [][]int64
	defenderPets   int
	campaignType   int64
	battleID       int64
	transform      string
	parameterKeys  []string
	coverage       []statusCoverageExpectation
}

type statusCoverageExpectation struct {
	parameter string
	memberKey bool
}

func expectedFrozenShape(ctx context.Context, queryer tx.Queryer, service appcombat.Service, content contentstore.Store, revision string, key d.ModeKey, server int64, viewer identity.PlayerID) (frozenShapeExpectation, error) {
	out := frozenShapeExpectation{mode: string(key), transform: d.MustMode(key).Transform}
	switch key {
	case d.ModeChampionsLeague:
		out.attackerHeroes, out.attackerPets, out.defenderPets = dchamp.MaxHeroes, dchamp.MaxPets, dchamp.MaxPets
		out.waveSizes, out.enemyCount, out.campaignType, out.battleID = []int{dchamp.MaxHeroes}, dchamp.MaxHeroes, dchamp.CampaignType, dchamp.BattleID
	case d.ModeWorkplace:
		catalog, err := content.WorkplaceCatalogTx(ctx, queryer, revision)
		if err != nil {
			return out, err
		}
		tops, err := content.TopFloorCatalogTx(ctx, queryer, revision)
		if err != nil {
			return out, err
		}
		// START asks for the robot closest to the chosen crew level; the
		// level of the largest robot selects that exact robot (first wins ties).
		bestLevel, bestSize := int64(0), -1
		for _, robot := range tops.Robots {
			if len(robot.Heroes) > bestSize {
				bestLevel, bestSize = robot.Level, len(robot.Heroes)
			}
		}
		chosen, distance := -1, int64(1<<62)
		for index, robot := range tops.Robots {
			gap := robot.Level - bestLevel
			if gap < 0 {
				gap = -gap
			}
			if gap < distance {
				chosen, distance = index, gap
			}
		}
		if chosen < 0 {
			return out, fmt.Errorf("no workplace robot")
		}
		out.attackerHeroes, out.waveSizes, out.enemyCount = catalog.Policy.MaxCombatCrew, []int{len(tops.Robots[chosen].Heroes)}, len(tops.Robots[chosen].Heroes)
		out.campaignType, out.battleID = catalog.Policy.CampaignType, catalog.Policy.BattleID
	case d.ModeMemoirPlayer:
		catalog, err := content.MemoirCatalogTx(ctx, queryer, revision)
		if err != nil {
			return out, err
		}
		battleID, waveIDs, err := oracleMemoirFight(ctx, queryer, content, revision, identity.ActorContext{
			LogicalServerID: identity.LogicalServerID(server), PlayerID: viewer}, catalog)
		if err != nil {
			return out, err
		}
		out.attackerHeroes, out.attackerPets = dmemoir.TeamLimit, 1
		out.waveSizes, out.enemyCount, out.waveIDs = []int{len(waveIDs)}, len(waveIDs), [][]int64{waveIDs}
		out.campaignType, out.battleID = dmemoir.PlayerCampaignType, battleID
		out.parameterKeys = []string{"heroes_status", "enemy_status"}
		out.coverage = []statusCoverageExpectation{{parameter: "heroes_status"}, {parameter: "enemy_status"}}
	case d.ModeEventCentreBoard:
		catalog, err := content.WorkshopInputsTx(ctx, queryer, revision)
		if err != nil {
			return out, err
		}
		keys := make([]int64, 0, len(catalog.Missions))
		for key := range catalog.Missions {
			keys = append(keys, key)
		}
		sort.Slice(keys, func(left, right int) bool { return keys[left] < keys[right] })
		bestCount, bestFight := -1, int64(0)
		for _, key := range keys {
			mission := catalog.Missions[key]
			count := countEnemies(mission.EnemyIDs)
			if mission.FightID > 0 && count > bestCount {
				bestCount, bestFight = count, mission.FightID
			}
		}
		if bestCount < 0 {
			return out, fmt.Errorf("no board mission with enemies")
		}
		out.attackerHeroes, out.waveSizes, out.enemyCount = 1+dec.BoardMaxPartners, []int{bestCount}, bestCount
		out.campaignType, out.battleID = dec.BoardCampaignType, bestFight
	case d.ModeAdventurePVP:
		out.attackerHeroes, out.attackerPets, out.defenderPets = dadv.DefenseRoomCapacity, 1, 1
		out.waveSizes, out.enemyCount, out.campaignType, out.battleID = []int{dadv.DefenseRoomCapacity}, dadv.DefenseRoomCapacity, darena.CampaignType, darena.BattleID
	case d.ModeAdventureCoop, d.ModeIllusionTeam:
		campaign, waves, err := oracleIllusionFight(ctx, queryer, content, revision, service)
		if err != nil {
			return out, err
		}
		out.waveSizes, out.enemyCount, out.battleID = waveSizes(waves), positiveActors(waves), campaign.FightID
		out.campaignType = campaign.CampaignType
		if key == d.ModeAdventureCoop {
			out.attackerHeroes, out.attackerPets, out.campaignType = dadv.IllusionCoopSeats*dadv.IllusionHeroes, dadv.IllusionCoopSeats, appadventure.CoopCampaignType
		} else {
			out.attackerHeroes, out.attackerPets = dillusion.TeamHeroLimit, 1
		}
	case d.ModeOccultTeam:
		battleID, waves, err := oracleOccultFight(ctx, queryer, content, revision, service)
		if err != nil {
			return out, err
		}
		out.attackerHeroes, out.attackerPets = doccult.RoomCapacity*doccult.TeamHeroSlots, doccult.RoomCapacity
		out.waveSizes, out.enemyCount, out.campaignType, out.battleID = waveSizes(waves), positiveActors(waves), appoccult.TeamCombatCampaignType, battleID
		out.parameterKeys = []string{"enemy_status", "member_status"}
		out.coverage = []statusCoverageExpectation{{parameter: "enemy_status"}, {parameter: "member_status", memberKey: true}}
	default:
		return out, fmt.Errorf("no expected shape for mode %s", key)
	}
	return out, nil
}

// oracleMemoirFight reimplements START's per-floor opponent slicing and
// renumbering on the active march projection, then brute-forces the largest
// legal encounter across every floor. It is independent of the seeder's
// builder (memoir/commands.go:70-90, memoir/player.go:121-134).
func oracleMemoirFight(ctx context.Context, queryer tx.Queryer, content contentstore.Store, revision string, actor identity.ActorContext, catalog dmemoir.Catalog) (int64, []int64, error) {
	candidates, err := (topfloor.Service{Store: topfloorstore.Store{}, Content: content,
		Directory: i4store.PlayerDirectoryReader{Queryer: queryer}}).MarchCandidatesTx(ctx, queryer, actor, time.Now().UTC(), 1000, true)
	if err != nil {
		return 0, nil, err
	}
	if len(catalog.Floors) == 0 {
		return 0, nil, fmt.Errorf("memoir catalog has no floor")
	}
	if len(candidates) == 0 {
		return 0, nil, fmt.Errorf("memoir has no opponent candidates")
	}
	bestID, bestSize, bestFloor := int64(0), -1, -1
	bestKeys := []int64{}
	for floorIndex, floor := range catalog.Floors {
		if len(floor.Opponents) != 2 {
			return 0, nil, fmt.Errorf("memoir catalog has no floor opponent range")
		}
		first := min(max(floor.Opponents[0]-1, 0), len(candidates)-1)
		last := min(max(floor.Opponents[1], 1), len(candidates))
		if last <= first {
			last = first + 1
		}
		floorSize, floorIndexBest := -1, -1
		floorKeys := []int64{}
		for index := first; index < last; index++ {
			keys := make([]int64, 0, len(candidates[index].Heroes))
			for key := range candidates[index].Heroes {
				identifier, err := strconv.ParseInt(key, 10, 64)
				if err != nil {
					return 0, nil, err
				}
				keys = append(keys, identifier)
			}
			sort.Slice(keys, func(left, right int) bool { return keys[left] < keys[right] })
			if len(keys) > floorSize {
				floorSize, floorIndexBest, floorKeys = len(keys), index, keys
			}
		}
		if floorSize > bestSize || (floorSize == bestSize && floorIndex >= bestFloor) {
			bestID, bestSize, bestFloor, bestKeys = int64(floorIndexBest-first+1), floorSize, floorIndex, floorKeys
		}
	}
	if bestSize <= 0 {
		return 0, nil, fmt.Errorf("memoir floors have no opponent heroes")
	}
	return bestID, bestKeys, nil
}

// oracleIllusionFight scans every active illusion campaign's real battle row
// and picks the largest the coop/team START could freeze: most positive-id
// enemies summed over all waves, then more waves, then the later campaign.
// Its scan and counting are written here, never borrowed from the builder.
func oracleIllusionFight(ctx context.Context, queryer tx.Queryer, content contentstore.Store, revision string, service appcombat.Service) (dillusion.Campaign, [][]appcombat.Participant, error) {
	catalog, err := content.IllusionCatalogTx(ctx, queryer, revision)
	if err != nil {
		return dillusion.Campaign{}, nil, err
	}
	best, bestWaves := dillusion.Campaign{}, [][]appcombat.Participant(nil)
	bestEnemies, bestWaveCount := -1, -1
	for _, campaign := range catalog.Campaigns {
		waves, err := service.MonsterWaves(campaign.FightID)
		if err != nil {
			continue
		}
		enemies := 0
		for _, wave := range waves {
			for _, actor := range wave {
				if actor.Identity > 0 {
					enemies++
				}
			}
		}
		waveCount := len(waves)
		if enemies > bestEnemies || (enemies == bestEnemies && waveCount >= bestWaveCount) {
			best, bestWaves, bestEnemies, bestWaveCount = campaign, waves, enemies, waveCount
		}
	}
	if bestEnemies <= 0 {
		return dillusion.Campaign{}, nil, fmt.Errorf("no illusion campaign with a wave")
	}
	return best, bestWaves, nil
}

// oracleOccultFight scans every active multi campaign and every selectable
// fight for the largest real wave, matching the room START's stageOf index.
// Its scan and counting are written here, never borrowed from the builder.
func oracleOccultFight(ctx context.Context, queryer tx.Queryer, content contentstore.Store, revision string, service appcombat.Service) (int64, [][]appcombat.Participant, error) {
	catalog, err := content.OccultCatalogTx(ctx, queryer, revision)
	if err != nil {
		return 0, nil, err
	}
	bestFight, bestWaves := int64(0), [][]appcombat.Participant(nil)
	bestEnemies, bestWaveCount := -1, -1
	for _, campaign := range catalog.Campaigns {
		if campaign.CampaignType != doccult.MultiCampaignType {
			continue
		}
		for _, fight := range campaign.FightIDs {
			waves, err := service.MonsterWaves(fight)
			if err != nil {
				continue
			}
			enemies := 0
			for _, wave := range waves {
				for _, actor := range wave {
					if actor.Identity > 0 {
						enemies++
					}
				}
			}
			waveCount := len(waves)
			if enemies > bestEnemies || (enemies == bestEnemies && waveCount >= bestWaveCount) {
				bestFight, bestWaves, bestEnemies, bestWaveCount = fight, waves, enemies, waveCount
			}
		}
	}
	if bestEnemies <= 0 {
		return 0, nil, fmt.Errorf("no occult multi fight with a wave")
	}
	return bestFight, bestWaves, nil
}

func countEnemies(ids []int64) int {
	count := 0
	for _, id := range ids {
		if id > 0 {
			count++
		}
	}
	return count
}

func waveSizes(waves [][]appcombat.Participant) []int {
	out := make([]int, 0, len(waves))
	for _, wave := range waves {
		out = append(out, len(wave))
	}
	return out
}

func positiveActors(waves [][]appcombat.Participant) int {
	count := 0
	for _, wave := range waves {
		for _, actor := range wave {
			if actor.Identity > 0 {
				count++
			}
		}
	}
	return count
}

// TestBenchseedSeedsEveryModeNative runs the built gxb-benchseed on a fresh,
// content-deployed database against server 1 (the phone-bench target) and
// proves each sample is the largest settled, server-resolved battle its mode
// can freeze.
func TestBenchseedSeedsEveryModeNative(t *testing.T) {
	pool, ctx := benchseedPool(t)
	dir, err := os.MkdirTemp("", "gxb-benchseed-native-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	worker := benchseedBuild(t, dir, "gxb.local/backend/v2/cmd/gxb-combat-worker", "gxb-combat-worker")
	seeder := benchseedBuild(t, dir, "gxb.local/backend/v2/cmd/gxb-benchseed", "gxb-benchseed")

	const server int64 = 1
	before := playerCursor(t, ctx, pool, server)
	command := exec.Command(seeder, "--server", strconv.FormatInt(server, 10), "--count", "1", "--modes", strings.Join(DefaultModes, ","))
	command.Env = append(os.Environ(), "GXB_COMBAT_WORKER_BINARY="+worker)
	output, runErr := command.CombinedOutput()
	t.Logf("seeder output:\n%s", output)
	if runErr != nil {
		t.Fatalf("seeder exited %v", runErr)
	}
	after := playerCursor(t, ctx, pool, server)
	if after < before {
		t.Fatalf("server %d player cursor rewound from %d to %d", server, before, after)
	}
	if after <= before {
		t.Fatalf("server %d player cursor did not advance from %d", server, before)
	}
	t.Logf("server %d player cursor advanced %d -> %d", server, before, after)

	lines := strings.Split(strings.TrimSpace(string(output)), "\n")
	if len(lines) != len(DefaultModes) {
		t.Fatalf("got %d result lines, want %d", len(lines), len(DefaultModes))
	}
	corpus, err := combatcore.Corpus()
	if err != nil {
		t.Fatal(err)
	}
	service := appcombat.Service{Rules: corpus}
	content := contentstore.Store{Queryer: pool}
	revision, err := activeRevision(ctx, pool)
	if err != nil {
		t.Fatal(err)
	}
	scope := "server:" + strconv.FormatInt(server, 10)
	for index, line := range lines {
		fields := strings.Fields(line)
		if len(fields) != 3 || fields[0] != DefaultModes[index] {
			t.Fatalf("line %d malformed: %q", index, line)
		}
		if fields[1] == "-" || fields[1] == "" {
			t.Fatalf("line %d has no attempt id: %q", index, line)
		}
		if fields[2] != string(d.Terminal) {
			t.Fatalf("line %d state %q, want TERMINAL", index, fields[2])
		}
		key := d.ModeKey(fields[0])
		family := d.MustMode(key).Family
		samples, readErr := (combatstore.Store{}).BenchSettledAttemptsTx(ctx, pool, family, scope, d.BenchMaxPerMode)
		if readErr != nil {
			t.Fatalf("%s bench samples: %v", fields[0], readErr)
		}
		found := false
		for _, sample := range samples {
			if fmt.Sprint(sample.AttemptID) != fields[1] {
				continue
			}
			found = true
			viewer := before + int64(index) + 1
			expected, shapeErr := expectedFrozenShape(ctx, pool, service, content, revision, key, server, identity.PlayerID(viewer))
			if shapeErr != nil {
				t.Fatalf("%s expected shape: %v", fields[0], shapeErr)
			}
			t.Logf("%s expected: A=%d petsA=%d waves=%v enemies=%d petsB=%d transform=%q campaign=%d battle=%d params=%v",
				fields[0], expected.attackerHeroes, expected.attackerPets, expected.waveSizes, expected.enemyCount, expected.defenderPets,
				expected.transform, expected.campaignType, expected.battleID, expected.parameterKeys)
			raw, snapshotErr := (combatstore.Store{}).ReadSnapshotTx(ctx, pool, sample.SnapshotHash)
			if snapshotErr != nil {
				t.Fatalf("%s snapshot: %v", fields[0], snapshotErr)
			}
			var snapshot d.Snapshot
			if snapshotErr = json.Unmarshal(raw, &snapshot); snapshotErr != nil {
				t.Fatalf("%s snapshot decode: %v", fields[0], snapshotErr)
			}
			assertFrozenShape(t, expected, snapshot.Battle)
		}
		if !found {
			t.Fatalf("%s: attempt %s is not a bench sample (family %s, scope %s, %d samples)", fields[0], fields[1], family, scope, len(samples))
		}
	}
}

// assertFrozenShape checks the frozen battle against limits imported from the
// mode's own domain and an independent scan of the active content.
func assertFrozenShape(t *testing.T, expected frozenShapeExpectation, frozen d.Battle) {
	t.Helper()
	mode := expected.mode
	if frozen.CampaignType != expected.campaignType {
		t.Errorf("%s campaign type %d, want %d", mode, frozen.CampaignType, expected.campaignType)
	}
	if frozen.BattleID != expected.battleID {
		t.Errorf("%s battle id %d, want %d", mode, frozen.BattleID, expected.battleID)
	}
	if len(frozen.TeamA) != expected.attackerHeroes {
		t.Errorf("%s TeamA %d heroes, want %d", mode, len(frozen.TeamA), expected.attackerHeroes)
	}
	if len(frozen.PetsA) != expected.attackerPets {
		t.Errorf("%s PetsA %d pets, want %d", mode, len(frozen.PetsA), expected.attackerPets)
	}
	if len(frozen.PetsB) != expected.defenderPets {
		t.Errorf("%s PetsB %d pets, want %d", mode, len(frozen.PetsB), expected.defenderPets)
	}
	if len(frozen.WavesB) != len(expected.waveSizes) {
		t.Errorf("%s WavesB %d waves, want %d", mode, len(frozen.WavesB), len(expected.waveSizes))
	} else {
		for index, size := range expected.waveSizes {
			if len(frozen.WavesB[index]) != size {
				t.Errorf("%s wave %d has %d actors, want %d", mode, index, len(frozen.WavesB[index]), size)
			}
			if len(expected.waveIDs) != len(expected.waveSizes) {
				continue
			}
			wantIDs := expected.waveIDs[index]
			if len(wantIDs) != len(frozen.WavesB[index]) {
				t.Errorf("%s wave %d has %d ids, want %d", mode, index, len(frozen.WavesB[index]), len(wantIDs))
				continue
			}
			for actorIndex, identifier := range wantIDs {
				if frozen.WavesB[index][actorIndex].Identity != identifier {
					t.Errorf("%s wave %d actor %d id %d, want %d", mode, index, actorIndex, frozen.WavesB[index][actorIndex].Identity, identifier)
				}
			}
		}
	}
	transform := ""
	if frozen.Context != nil {
		transform = frozen.Context.Transform
	}
	if transform != expected.transform {
		t.Errorf("%s transform %q, want %q", mode, transform, expected.transform)
	}
	assertParameters(t, expected, frozen.Context, frozen)
}

// assertParameters checks the exact Context.Parameters key set, each carried
// status map is non-empty with the fields the transform reads, and every
// frozen attacker/enemy has the key the Lua transform looks up.
func assertParameters(t *testing.T, expected frozenShapeExpectation, context *d.BattleContext, battle d.Battle) {
	t.Helper()
	if context == nil {
		if len(expected.parameterKeys) != 0 {
			t.Errorf("%s has no battle context, want parameters %v", expected.mode, expected.parameterKeys)
		}
		return
	}
	got := map[string]json.RawMessage{}
	if len(context.Parameters) > 0 {
		if err := json.Unmarshal(context.Parameters, &got); err != nil {
			t.Fatalf("%s parameters: %v", expected.mode, err)
		}
	}
	if len(got) != len(expected.parameterKeys) {
		t.Errorf("%s parameter keys %v, want %v", expected.mode, keysOf(got), expected.parameterKeys)
	}
	for _, key := range expected.parameterKeys {
		raw, present := got[key]
		if !present {
			t.Errorf("%s missing parameter %q", expected.mode, key)
			continue
		}
		var statuses map[string]map[string]any
		if err := json.Unmarshal(raw, &statuses); err != nil {
			t.Fatalf("%s parameter %q: %v", expected.mode, key, err)
		}
		if len(statuses) == 0 {
			t.Errorf("%s parameter %q is empty", expected.mode, key)
			continue
		}
		for actor, status := range statuses {
			for _, field := range []string{"hp", "mp", "is_reborn"} {
				if _, present := status[field]; !present {
					t.Errorf("%s parameter %q[%s] has no %s", expected.mode, key, actor, field)
				}
			}
		}
	}
	assertStatusCoverage(t, expected, got, battle)
}

func assertStatusCoverage(t *testing.T, expected frozenShapeExpectation, parameters map[string]json.RawMessage, battle d.Battle) {
	t.Helper()
	for _, coverage := range expected.coverage {
		raw, present := parameters[coverage.parameter]
		if !present {
			continue
		}
		var statuses map[string]json.RawMessage
		if err := json.Unmarshal(raw, &statuses); err != nil {
			t.Fatalf("%s coverage %q: %v", expected.mode, coverage.parameter, err)
		}
		actors := battle.TeamA
		if coverage.parameter == "enemy_status" {
			actors = []d.Actor{}
			for _, wave := range battle.WavesB {
				actors = append(actors, wave...)
			}
		}
		keys := heroStatusKeys(actors)
		if coverage.memberKey {
			keys = memberStatusKeys(actors)
		}
		for _, key := range keys {
			if _, found := statuses[key]; !found {
				t.Errorf("%s %q has no status for %q", expected.mode, coverage.parameter, key)
			}
		}
	}
}

func heroStatusKeys(actors []d.Actor) []string {
	out := make([]string, 0, len(actors))
	for _, actor := range actors {
		if actor.Kind == d.HeroActor {
			out = append(out, strconv.FormatInt(actor.Identity, 10))
		}
	}
	return out
}

func memberStatusKeys(actors []d.Actor) []string {
	out := make([]string, 0, len(actors))
	for _, actor := range actors {
		if actor.Kind == d.HeroActor {
			out = append(out, strconv.FormatInt(actor.Player, 10)+":"+strconv.FormatInt(actor.Identity, 10))
		}
	}
	return out
}

func keysOf(values map[string]json.RawMessage) []string {
	out := make([]string, 0, len(values))
	for key := range values {
		out = append(out, key)
	}
	return out
}
