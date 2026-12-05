//go:build postgres

package main

import (
	"context"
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
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	t.Cleanup(cancel)
	pool, err := postgres.Open(ctx, dsn, postgres.PoolSettings{MaxConns: 4, MaxConnLifetime: time.Minute, MaxConnIdleTime: time.Minute, HealthCheckPeriod: time.Second, ApplicationName: "gxb-benchseed-native"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	return pool, ctx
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
	explicit := factory
	explicit.Modes = map[d.ModeKey]d.Route{key: d.RouteClient}
	if err := checkRoute(explicit, key); err == nil {
		t.Fatal("an explicit CLIENT mode was not refused")
	}
	server := factory
	server.Modes = map[d.ModeKey]d.Route{key: d.RouteServer}
	if err := checkRoute(server, key); err != nil {
		t.Fatalf("explicit SERVER mode refused: %v", err)
	}
}

// TestBenchseedSeedsEveryModeNative runs the built gxb-benchseed on a fresh,
// content-deployed database and proves the phone bench can now sample every
// mode that had no settled server-resolved attempt.
func TestBenchseedSeedsEveryModeNative(t *testing.T) {
	pool, ctx := benchseedPool(t)
	dir, err := os.MkdirTemp("", "gxb-benchseed-native-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	worker := benchseedBuild(t, dir, "gxb.local/backend/v2/cmd/gxb-combat-worker", "gxb-combat-worker")
	seeder := benchseedBuild(t, dir, "gxb.local/backend/v2/cmd/gxb-benchseed", "gxb-benchseed")
	server := int64(700000 + time.Now().UnixNano()%100000)

	command := exec.Command(seeder, "--server", strconv.FormatInt(server, 10), "--count", "1", "--modes", strings.Join(DefaultModes, ","))
	command.Env = append(os.Environ(), "GXB_COMBAT_WORKER_BINARY="+worker)
	output, runErr := command.CombinedOutput()
	t.Logf("seeder output:\n%s", output)
	if runErr != nil {
		t.Fatalf("seeder exited %v", runErr)
	}

	lines := strings.Split(strings.TrimSpace(string(output)), "\n")
	if len(lines) != len(DefaultModes) {
		t.Fatalf("got %d result lines, want %d", len(lines), len(DefaultModes))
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
		family := d.MustMode(d.ModeKey(fields[0])).Family
		samples, readErr := (combatstore.Store{}).BenchSettledAttemptsTx(ctx, pool, family, scope, d.BenchMaxPerMode)
		if readErr != nil {
			t.Fatalf("%s bench samples: %v", fields[0], readErr)
		}
		found := false
		for _, sample := range samples {
			if fmt.Sprint(sample.AttemptID) == fields[1] {
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("%s: attempt %s is not a bench sample (family %s, scope %s, %d samples)", fields[0], fields[1], family, scope, len(samples))
		}
	}
}
