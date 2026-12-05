//go:build postgres

package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"gxb.local/backend/v2/internal/adapters/postgres"
	"gxb.local/backend/v2/internal/adapters/postgres/combatstore"
	"gxb.local/backend/v2/internal/adapters/postgres/contentstore"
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

// frozenShapeExpectation is built from the mode's own domain constants and
// active content, never from representativeBattle, so the seeder cannot prove
// its own output correct by copying it.
type frozenShapeExpectation struct {
	mode           string
	attackerHeroes int
	attackerPets   int
	waveSizes      []int
	defenderPets   int
	campaignType   int64
	battleID       int64
	transform      string
	parameterKeys  []string
}

func expectedFrozenShape(ctx context.Context, queryer tx.Queryer, service appcombat.Service, content contentstore.Store, revision string, key d.ModeKey) (frozenShapeExpectation, error) {
	out := frozenShapeExpectation{mode: string(key), transform: d.MustMode(key).Transform}
	switch key {
	case d.ModeChampionsLeague:
		out.attackerHeroes, out.attackerPets, out.defenderPets = dchamp.MaxHeroes, dchamp.MaxPets, dchamp.MaxPets
		out.waveSizes, out.campaignType, out.battleID = []int{dchamp.MaxHeroes}, dchamp.CampaignType, dchamp.BattleID
	case d.ModeWorkplace:
		catalog, err := content.WorkplaceCatalogTx(ctx, queryer, revision)
		if err != nil {
			return out, err
		}
		tops, err := content.TopFloorCatalogTx(ctx, queryer, revision)
		if err != nil {
			return out, err
		}
		enemies, err := (topfloor.Service{Content: content}).WorkplaceOpponentTx(ctx, queryer, largestRobotLevel(tops))
		if err != nil {
			return out, err
		}
		out.attackerHeroes, out.waveSizes = catalog.Policy.MaxCombatCrew, []int{len(enemies)}
		out.campaignType, out.battleID = catalog.Policy.CampaignType, catalog.Policy.BattleID
	case d.ModeMemoirPlayer:
		catalog, err := content.MemoirCatalogTx(ctx, queryer, revision)
		if err != nil {
			return out, err
		}
		encounter := memoirEncounter(catalog)
		if encounter == 0 {
			return out, fmt.Errorf("memoir catalog has no encounter")
		}
		out.attackerHeroes, out.attackerPets = dmemoir.TeamLimit, 1 // player.go:131-134 freezes one optional pet
		out.waveSizes, out.campaignType, out.battleID = []int{dmemoir.TeamLimit}, dmemoir.PlayerCampaignType, encounter
		out.parameterKeys = []string{"heroes_status", "enemy_status"}
	case d.ModeEventCentreBoard:
		catalog, err := content.WorkshopInputsTx(ctx, queryer, revision)
		if err != nil {
			return out, err
		}
		mission, found := largestMission(catalog)
		if !found {
			return out, fmt.Errorf("no board mission with enemies")
		}
		out.attackerHeroes = 1 + dec.BoardMaxPartners
		out.waveSizes = []int{countEnemies(mission.EnemyIDs)}
		out.campaignType, out.battleID = dec.BoardCampaignType, mission.FightID
	case d.ModeAdventurePVP:
		out.attackerHeroes, out.attackerPets, out.defenderPets = dadv.DefenseRoomCapacity, 1, 1 // pvp.go:138-143 freezes one pet a side
		out.waveSizes, out.campaignType, out.battleID = []int{dadv.DefenseRoomCapacity}, darena.CampaignType, darena.BattleID
	case d.ModeAdventureCoop:
		campaign, err := firstIllusionCampaign(ctx, queryer, content, revision)
		if err != nil {
			return out, err
		}
		waves, err := service.MonsterWaves(campaign.FightID)
		if err != nil {
			return out, err
		}
		out.attackerHeroes, out.attackerPets = dadv.IllusionCoopSeats*dadv.IllusionHeroes, dadv.IllusionCoopSeats
		out.waveSizes, out.campaignType, out.battleID = waveSizes(waves), appadventure.CoopCampaignType, campaign.FightID
	case d.ModeIllusionTeam:
		campaign, err := firstIllusionCampaign(ctx, queryer, content, revision)
		if err != nil {
			return out, err
		}
		waves, err := service.MonsterWaves(campaign.FightID)
		if err != nil {
			return out, err
		}
		out.attackerHeroes, out.attackerPets = dillusion.TeamHeroLimit, 1 // team.go:50-53: master pet mandatory, mate pets refused
		out.waveSizes, out.battleID = waveSizes(waves), campaign.FightID
		out.campaignType = campaign.CampaignType
	case d.ModeOccultTeam:
		campaign, err := firstOccultCampaign(ctx, queryer, content, revision)
		if err != nil {
			return out, err
		}
		if len(campaign.FightIDs) == 0 {
			return out, fmt.Errorf("occult campaign %d has no fight", campaign.ID)
		}
		waves, err := service.MonsterWaves(campaign.FightIDs[0])
		if err != nil {
			return out, err
		}
		out.attackerHeroes, out.attackerPets = doccult.RoomCapacity*doccult.TeamHeroSlots, doccult.RoomCapacity
		out.waveSizes, out.campaignType, out.battleID = waveSizes(waves), appoccult.TeamCombatCampaignType, campaign.FightIDs[0]
		out.parameterKeys = []string{"enemy_status", "member_status"}
	default:
		return out, fmt.Errorf("no expected shape for mode %s", key)
	}
	return out, nil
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
			expected, shapeErr := expectedFrozenShape(ctx, pool, service, content, revision, key)
			if shapeErr != nil {
				t.Fatalf("%s expected shape: %v", fields[0], shapeErr)
			}
			t.Logf("%s expected: A=%d petsA=%d waves=%v petsB=%d transform=%q campaign=%d battle=%d params=%v",
				fields[0], expected.attackerHeroes, expected.attackerPets, expected.waveSizes, expected.defenderPets,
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
// mode's own domain and the active content, never against the seeder's builder.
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
		}
	}
	transform := ""
	if frozen.Context != nil {
		transform = frozen.Context.Transform
	}
	if transform != expected.transform {
		t.Errorf("%s transform %q, want %q", mode, transform, expected.transform)
	}
	assertParameters(t, expected, frozen.Context)
}

// assertParameters checks the exact Context.Parameters key set and that each
// carried status map is non-empty with the fields the transform reads.
func assertParameters(t *testing.T, expected frozenShapeExpectation, context *d.BattleContext) {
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
}

func keysOf(values map[string]json.RawMessage) []string {
	out := make([]string, 0, len(values))
	for key := range values {
		out = append(out, key)
	}
	return out
}
