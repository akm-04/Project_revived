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
	appcombat "gxb.local/backend/v2/internal/application/combat"
	"gxb.local/backend/v2/internal/composition/combatcore"
	d "gxb.local/backend/v2/internal/domain/combat"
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

// TestBenchseedSeedsEveryModeNative runs the built gxb-benchseed on a fresh,
// content-deployed database against server 1 (the phone-bench target) and
// proves each sample is a representative, settled server-resolved battle.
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
			expected, shapeErr := representativeBattle(ctx, pool, key, service, content, revision, 1)
			if shapeErr != nil {
				t.Fatalf("%s expected shape: %v", fields[0], shapeErr)
			}
			waveActors := 0
			for _, wave := range expected.WavesB {
				waveActors += len(wave)
			}
			wantTransform := ""
			if expected.Context != nil {
				wantTransform = expected.Context.Transform
			}
			t.Logf("%s shape builder: A=%d B=%d transform=%q campaign=%d battle=%d", fields[0], len(expected.TeamA), waveActors, wantTransform, expected.CampaignType, expected.BattleID)
			raw, snapshotErr := (combatstore.Store{}).ReadSnapshotTx(ctx, pool, sample.SnapshotHash)
			if snapshotErr != nil {
				t.Fatalf("%s snapshot: %v", fields[0], snapshotErr)
			}
			var snapshot d.Snapshot
			if snapshotErr = json.Unmarshal(raw, &snapshot); snapshotErr != nil {
				t.Fatalf("%s snapshot decode: %v", fields[0], snapshotErr)
			}
			assertFrozenShape(t, fields[0], expected, snapshot.Battle)
		}
		if !found {
			t.Fatalf("%s: attempt %s is not a bench sample (family %s, scope %s, %d samples)", fields[0], fields[1], family, scope, len(samples))
		}
	}
}

// assertFrozenShape compares the frozen battle against the same builder the
// seeder used, so the expected counts and transform are never a copied constant.
func assertFrozenShape(t *testing.T, mode string, expected appcombat.BattleRequest, frozen d.Battle) {
	t.Helper()
	if frozen.CampaignType != expected.CampaignType {
		t.Errorf("%s campaign type %d, builder %d", mode, frozen.CampaignType, expected.CampaignType)
	}
	if frozen.BattleID != expected.BattleID {
		t.Errorf("%s battle id %d, builder %d", mode, frozen.BattleID, expected.BattleID)
	}
	if len(frozen.TeamA) != len(expected.TeamA) {
		t.Errorf("%s TeamA %d actors, builder %d", mode, len(frozen.TeamA), len(expected.TeamA))
	}
	if len(frozen.PetsA) != len(expected.PetsA) {
		t.Errorf("%s PetsA %d actors, builder %d", mode, len(frozen.PetsA), len(expected.PetsA))
	}
	if len(frozen.WavesB) != len(expected.WavesB) {
		t.Errorf("%s WavesB %d waves, builder %d", mode, len(frozen.WavesB), len(expected.WavesB))
	} else {
		for index := range expected.WavesB {
			if len(frozen.WavesB[index]) != len(expected.WavesB[index]) {
				t.Errorf("%s wave %d has %d actors, builder %d", mode, index, len(frozen.WavesB[index]), len(expected.WavesB[index]))
			}
		}
	}
	if len(frozen.PetsB) != len(expected.PetsB) {
		t.Errorf("%s PetsB %d actors, builder %d", mode, len(frozen.PetsB), len(expected.PetsB))
	}
	wantTransform := ""
	if expected.Context != nil {
		wantTransform = expected.Context.Transform
	}
	gotTransform := ""
	if frozen.Context != nil {
		gotTransform = frozen.Context.Transform
	}
	if gotTransform != wantTransform {
		t.Errorf("%s transform %q, builder %q", mode, gotTransform, wantTransform)
	}
}
