package operatoragent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// writeFakePgCtl writes a POSIX pg_ctl stand-in that records its argv and
// answers status with the given exit code.
func writeFakePgCtl(t *testing.T, root, statusOutput string, statusExit int) (string, string) {
	t.Helper()
	argvFile := filepath.Join(root, "pg-ctl-argv.log")
	path := filepath.Join(root, "pg_ctl")
	script := "#!/bin/sh\nprintf '%s\\n' \"$*\" >> '" + argvFile + "'\n" +
		"if [ \"$1\" = status ]; then\n  printf '%s\\n' '" + statusOutput + "'\n  exit " + strconv.Itoa(statusExit) + "\nfi\nexit 0\n"
	if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return path, argvFile
}

func readArgvLines(t *testing.T, path string) []string {
	t.Helper()
	contents, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		t.Fatal(err)
	}
	text := strings.TrimSpace(string(contents))
	if text == "" {
		return nil
	}
	return strings.Split(text, "\n")
}

type databaseBackend struct {
	running bool
}

func (backend *databaseBackend) Start(bool, string) error { return nil }
func (backend *databaseBackend) Stop() error              { return nil }
func (backend *databaseBackend) Status() BackendStatus {
	return BackendStatus{Running: backend.running}
}

func newDatabaseControl(t *testing.T, root string, statusOutput string, statusExit int) (*DatabaseControl, string) {
	t.Helper()
	dataDir := filepath.Join(root, "data")
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		t.Fatal(err)
	}
	pgCtl, argvFile := writeFakePgCtl(t, root, statusOutput, statusExit)
	return &DatabaseControl{
		Config:            &DatabaseConfig{DataDir: dataDir, PgCtl: pgCtl},
		Root:              root,
		LookupEnvironment: func(string) string { return "" },
		Now:               time.Now,
	}, argvFile
}

func TestDatabaseStatusStartAndStopRunPgCtl(t *testing.T) {
	root := t.TempDir()
	control, argvFile := newDatabaseControl(t, root, "pg_ctl: server is running (PID: 42)", 0)
	var logBuffer bytes.Buffer
	control.Log = NewToolLog(&logBuffer, time.Now)

	status, err := control.Status(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if !status.Running || !status.Managed || status.Detail != "pg_ctl: server is running (PID: 42)" {
		t.Fatalf("status = %+v", status)
	}
	if status.Ping.Message == "" || status.Ping.SQL {
		t.Fatalf("a missing DSN must be named and never a SQL pass: %+v", status.Ping)
	}
	lines := readArgvLines(t, argvFile)
	if len(lines) != 1 || lines[0] != "status -D "+control.Config.DataDir {
		t.Fatalf("status argv = %v", lines)
	}

	started, err := control.Start(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if !started.Running || started.LogPath != filepath.Join(root, LogsDirectoryName, DatabaseLogFileName) {
		t.Fatalf("started = %+v", started)
	}
	if _, err := os.Stat(filepath.Join(root, LogsDirectoryName)); err != nil {
		t.Fatalf("the log folder was not created: %v", err)
	}
	lines = readArgvLines(t, argvFile)
	wantStart := "start -D " + control.Config.DataDir + " -l " + started.LogPath + " -w -t 60"
	if len(lines) != 2 || lines[1] != wantStart {
		t.Fatalf("start argv = %v", lines)
	}

	control.Backend = &databaseBackend{running: false}
	if err := control.Stop(context.Background(), false); err != nil {
		t.Fatal(err)
	}
	lines = readArgvLines(t, argvFile)
	wantStop := "stop -D " + control.Config.DataDir + " -m fast -w"
	if len(lines) != 3 || lines[2] != wantStop {
		t.Fatalf("stop argv = %v", lines)
	}

	log := logBuffer.String()
	for _, fragment := range []string{`"op":"database"`, `"step":"status"`, `"step":"start"`, `"step":"stop"`, `"duration_ms"`} {
		if !strings.Contains(log, fragment) {
			t.Fatalf("tool log lost %q:\n%s", fragment, log)
		}
	}
}

func TestDatabaseStopRefusesWhileTheBackendRunsUnlessForced(t *testing.T) {
	root := t.TempDir()
	control, argvFile := newDatabaseControl(t, root, "pg_ctl: server is running (PID: 42)", 0)
	control.Backend = &databaseBackend{running: true}

	err := control.Stop(context.Background(), false)
	var refusal *Refusal
	if !errors.As(err, &refusal) || refusal.Code != CodeDatabaseBackendRunning {
		t.Fatalf("stop while running = %v", err)
	}
	if lines := readArgvLines(t, argvFile); len(lines) != 0 {
		t.Fatalf("a refused stop ran pg_ctl: %v", lines)
	}

	if err := control.Stop(context.Background(), true); err != nil {
		t.Fatal(err)
	}
	lines := readArgvLines(t, argvFile)
	if len(lines) != 1 || !strings.HasPrefix(lines[0], "stop -D ") {
		t.Fatalf("forced stop argv = %v", lines)
	}
}

func TestDatabaseCommandsRefuseWhenUnmanaged(t *testing.T) {
	control := &DatabaseControl{Root: t.TempDir()}
	actions := map[string]func() error{
		"status": func() error {
			_, err := control.Status(context.Background())
			return err
		},
		"start": func() error {
			_, err := control.Start(context.Background())
			return err
		},
		"stop": func() error {
			return control.Stop(context.Background(), true)
		},
		"restart": func() error {
			return control.Restart(context.Background())
		},
	}
	for name, action := range actions {
		var refusal *Refusal
		err := action()
		if !errors.As(err, &refusal) || refusal.Code != CodeDatabaseUnmanaged {
			t.Fatalf("%s unmanaged = %v", name, err)
		}
		if !strings.Contains(refusal.Message, "outside") {
			t.Fatalf("%s does not say the database is managed outside the tool", name)
		}
	}
}

// TestDatabaseLogFolderFailureIsAPermanentRefusal keeps the contract rule that
// 503 is only temporary unavailability: a log folder that cannot be created is
// a permanent refusal.
func TestDatabaseLogFolderFailureIsAPermanentRefusal(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, LogsDirectoryName), []byte("not a folder"), 0o600); err != nil {
		t.Fatal(err)
	}
	control, _ := newDatabaseControl(t, root, "pg_ctl: server is running (PID: 42)", 0)
	_, err := control.Start(context.Background())
	var refusal *Refusal
	if !errors.As(err, &refusal) || refusal.Code != CodeDatabaseFailed {
		t.Fatalf("start = %v", err)
	}
	var transient *Transient
	if errors.As(err, &transient) {
		t.Fatal("a permanent log folder failure was reported as temporary")
	}
}

func TestDatabaseStatusReportsAStoppedServer(t *testing.T) {
	root := t.TempDir()
	control, _ := newDatabaseControl(t, root, "pg_ctl: no server running", 3)
	status, err := control.Status(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if status.Running {
		t.Fatalf("status = %+v", status)
	}
}

func TestDatabaseStatusFailsOnAnUnexpectedPgCtlExit(t *testing.T) {
	root := t.TempDir()
	control, _ := newDatabaseControl(t, root, "pg_ctl: cannot access data directory", 4)
	_, err := control.Status(context.Background())
	var refusal *Refusal
	if !errors.As(err, &refusal) || refusal.Code != CodeDatabaseFailed {
		t.Fatalf("status = %v", err)
	}
	if !strings.Contains(refusal.Message, "cannot access data directory") {
		t.Fatalf("message = %q", refusal.Message)
	}
}

func TestDatabasePgCtlResolvesTheToolchainBinFolder(t *testing.T) {
	toolchain := t.TempDir()
	binDirectory := filepath.Join(toolchain, "bin")
	if err := os.MkdirAll(binDirectory, 0o755); err != nil {
		t.Fatal(err)
	}
	pgCtl := filepath.Join(binDirectory, PgCtlExecutable)
	if err := os.WriteFile(pgCtl, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	control := &DatabaseControl{Config: &DatabaseConfig{DataDir: t.TempDir()}, ToolchainPath: toolchain}
	resolved, err := control.pgCtlPath()
	if err != nil {
		t.Fatal(err)
	}
	if resolved != pgCtl {
		t.Fatalf("pg_ctl = %q", resolved)
	}
}

func TestDatabaseLogPathDefaultsToTheManagedLogFile(t *testing.T) {
	root := t.TempDir()
	configured := Config{DatabaseLog: "/var/log/postgresql/custom.log", Database: &DatabaseConfig{DataDir: "/data"}}
	if configured.DatabaseLogPath(root) != "/var/log/postgresql/custom.log" {
		t.Fatalf("configured log = %q", configured.DatabaseLogPath(root))
	}
	managed := Config{Database: &DatabaseConfig{DataDir: "/data"}}
	if managed.DatabaseLogPath(root) != filepath.Join(root, LogsDirectoryName, DatabaseLogFileName) {
		t.Fatalf("managed log = %q", managed.DatabaseLogPath(root))
	}
	if (Config{}).DatabaseLogPath(root) != "" {
		t.Fatal("an unmanaged database named a log file")
	}
}

func TestDSNAddressNeverExposesCredentials(t *testing.T) {
	cases := []struct {
		dsn     string
		address string
		known   bool
	}{
		{"postgres://user:secret@db.internal:5433/gxb?sslmode=disable", "db.internal:5433", true},
		{"postgres://user:secret@db.internal/gxb", "db.internal:5432", true},
		{"host=127.0.0.1 port=55853 user=postgres dbname=gxb", "127.0.0.1:55853", true},
		{"host=127.0.0.1 user=postgres dbname=gxb", "127.0.0.1:5432", true},
		{"host=/var/run/postgresql port=5432 dbname=gxb", "", false},
		{"dbname=gxb", "", false},
	}
	for _, testCase := range cases {
		address, known := dsnAddress(testCase.dsn)
		if address != testCase.address || known != testCase.known {
			t.Fatalf("dsnAddress(%q) = %q, %v", testCase.dsn, address, known)
		}
		if strings.Contains(address, "secret") {
			t.Fatalf("the address leaked the password: %q", address)
		}
	}
}

func TestDatabaseConfigMustBeAbsolute(t *testing.T) {
	base := `"listen":"127.0.0.1:8090","backend":{"operator_addr":"127.0.0.1:8091"}`
	load := func(contents string) (Config, error) {
		directory := t.TempDir()
		if err := os.WriteFile(filepath.Join(directory, AgentConfigFileName), []byte("{"+base+contents+"}"), 0o600); err != nil {
			t.Fatal(err)
		}
		return LoadConfig(directory)
	}
	if _, err := load(`,"database":{"data_dir":"data"}`); err == nil || !strings.Contains(err.Error(), "absolute") {
		t.Fatalf("a relative data_dir was accepted: %v", err)
	}
	if _, err := load(`,"database":{"data_dir":"/data","pg_ctl":"pg_ctl"}`); err == nil || !strings.Contains(err.Error(), "pg_ctl") {
		t.Fatalf("a relative pg_ctl was accepted: %v", err)
	}
	config, err := load(`,"database":{"data_dir":"/data","pg_ctl":"/usr/bin/pg_ctl"}`)
	if err != nil {
		t.Fatal(err)
	}
	if config.Database == nil || config.Database.DataDir != "/data" {
		t.Fatalf("config = %+v", config.Database)
	}
	encoded, err := json.Marshal(config)
	if err != nil || !strings.Contains(string(encoded), `"database"`) {
		t.Fatalf("database block did not round-trip: %s (%v)", encoded, err)
	}
}
