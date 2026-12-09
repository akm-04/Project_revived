package operatoragent

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	osexec "os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"gxb.local/backend/v2/internal/adapters/pgtoolchain"
	"gxb.local/backend/v2/internal/application/operator"
)

// TestBackupSnapshotRestoreRenameNative proves B4/B5 on a fresh database:
// snapshot, change, restore by rename, and an injected failing restore that
// leaves the original database serving. GXB_I11A_BK_DSN names the fresh DB.
func TestBackupSnapshotRestoreRenameNative(t *testing.T) {
	dsn := os.Getenv("GXB_I11A_BK_DSN")
	if dsn == "" {
		t.Skip("GXB_I11A_BK_DSN is not set")
	}
	tools, err := pgtoolchain.Resolve(os.Getenv("GXB_PG_TOOLCHAIN"))
	if err != nil {
		t.Skip("pg toolchain unavailable: " + err.Error())
	}
	database, err := DatabaseNameFromDSN(dsn)
	if err != nil {
		t.Fatalf("DSN: %v", err)
	}
	adminDSN, err := AdminDSN(dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cleanupNativeDatabases(context.Background(), tools, adminDSN, database)
	})
	cleanupNativeDatabases(context.Background(), tools, adminDSN, database)
	ctx := context.Background()
	if err := tools.Execute(ctx, dsn, "DROP TABLE IF EXISTS backup_native_probe"); err != nil {
		t.Fatal(err)
	}
	if err := tools.Execute(ctx, dsn, "CREATE TABLE backup_native_probe (value text)"); err != nil {
		t.Fatal(err)
	}
	if err := tools.Execute(ctx, dsn, "INSERT INTO backup_native_probe VALUES ('original')"); err != nil {
		t.Fatal(err)
	}

	now := time.Now
	service := &BackupService{
		Directory:  t.TempDir(),
		Keep:       5,
		Tools:      tools,
		Operator:   fakeVersionReader{version: operator.VersionInfo{Migration: 100000}},
		Backend:    &fakeProcess{running: true},
		Tokens:     &TokenHolder{},
		Operations: NewOperations(filepath.Join(t.TempDir(), OperationsDirectory), nil, now),
		Guard:      &BackendGuard{},
		Now:        now,
	}
	t.Setenv(PostgresDSNVariable, dsn)

	snapshot, err := service.Snapshot(ctx, SnapshotOptions{Kind: BackupKindManual, Reason: "native snapshot"})
	if err != nil || snapshot.State != OperationDone {
		t.Fatalf("snapshot: %+v %v", snapshot, err)
	}
	list, err := service.List(ctx)
	if err != nil || len(list.Backups) != 1 {
		t.Fatalf("list = %+v (%v)", list, err)
	}
	id := list.Backups[0].ID

	if err := tools.Execute(ctx, dsn, "UPDATE backup_native_probe SET value = 'changed'"); err != nil {
		t.Fatal(err)
	}
	restored, err := service.Restore(ctx, id, "native restore")
	if err != nil || restored.State != OperationDone {
		t.Fatalf("restore: %+v %v", restored, err)
	}
	assertProbeValue(t, tools, dsn, "original")

	retentionPath := filepath.Join(service.Directory, backupPreRestoreFileName)
	contents, err := os.ReadFile(retentionPath)
	if err != nil {
		t.Fatalf("the prerestore marker is missing: %v", err)
	}
	if !strings.Contains(string(contents), "_prerestore_") {
		t.Fatalf("marker = %s", contents)
	}

	failing := &failingRestoreTools{DatabaseTools: tools, err: errors.New("injected restore failure")}
	service.Tools = failing
	if err := tools.Execute(ctx, dsn, "UPDATE backup_native_probe SET value = 'before failed restore'"); err != nil {
		t.Fatal(err)
	}
	operation, err := service.Restore(ctx, id, "injected failing restore")
	if err == nil {
		t.Fatal("the injected restore failure was not reported")
	}
	if operation.FailedStep != "restore into new database" {
		t.Fatalf("failed step = %q", operation.FailedStep)
	}
	assertProbeValue(t, tools, dsn, "before failed restore")

	if err := os.Remove(retentionPath); err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
}

// TestBackupSnapshotAtTheCapPrunesNative proves BACKUP_AUTO_PRUNE_V1 on a real
// cluster: at the cap the oldest unpinned dump and manifest go, the pinned one
// stays, and the new snapshot fits. GXB_I11A_BK_DSN names the fresh DB.
func TestBackupSnapshotAtTheCapPrunesNative(t *testing.T) {
	dsn := os.Getenv("GXB_I11A_BK_DSN")
	if dsn == "" {
		t.Skip("GXB_I11A_BK_DSN is not set")
	}
	tools, err := pgtoolchain.Resolve(os.Getenv("GXB_PG_TOOLCHAIN"))
	if err != nil {
		t.Skip("pg toolchain unavailable: " + err.Error())
	}
	ctx := context.Background()
	now := time.Now
	service := &BackupService{
		Directory:  t.TempDir(),
		Keep:       5,
		Max:        3,
		Tools:      tools,
		Operator:   fakeVersionReader{version: operator.VersionInfo{Migration: 100000}},
		Backend:    &fakeProcess{running: true},
		Tokens:     &TokenHolder{},
		Operations: NewOperations(filepath.Join(t.TempDir(), OperationsDirectory), nil, now),
		Guard:      &BackendGuard{},
		Now:        now,
	}
	t.Setenv(PostgresDSNVariable, dsn)

	take := func(kind, reason string) string {
		t.Helper()
		operation, err := service.Snapshot(ctx, SnapshotOptions{Kind: kind, Reason: reason})
		if err != nil || operation.State != OperationDone {
			t.Fatalf("snapshot %s: %+v %v", reason, operation, err)
		}
		entries, err := service.entries()
		if err != nil || len(entries) == 0 {
			t.Fatalf("entries = %+v %v", entries, err)
		}
		return entries[0].ID
	}

	pinned := take(BackupKindManual, "pinned oldest")
	if _, err := service.Pin(pinned, "keep me"); err != nil {
		t.Fatalf("pin: %v", err)
	}
	removable := take(BackupKindManual, "oldest unpinned")
	take(BackupKindManual, "newest")
	take(BackupKindManual, "over the cap")

	for _, suffix := range []string{backupDumpSuffix, backupManifestSuffix} {
		if _, err := os.Stat(filepath.Join(service.Directory, removable+suffix)); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("the oldest unpinned %s was kept: %v", suffix, err)
		}
		if _, err := os.Stat(filepath.Join(service.Directory, pinned+suffix)); err != nil {
			t.Fatalf("the pinned %s was removed: %v", suffix, err)
		}
	}
	list, err := service.List(ctx)
	if err != nil || len(list.Backups) != 3 || list.Max != 3 {
		t.Fatalf("list = %+v %v", list, err)
	}
}

// TestBackupRestoreLongDatabaseNameNative proves on a real cluster that a
// restore of a database whose derived name would exceed 63 bytes renames to the
// exact shortened name it records, instead of accepting PostgreSQL's silent
// truncation. GXB_I11A_BK_DSN names the fresh DB the test uses for the cluster.
func TestBackupRestoreLongDatabaseNameNative(t *testing.T) {
	dsn := os.Getenv("GXB_I11A_BK_DSN")
	if dsn == "" {
		t.Skip("GXB_I11A_BK_DSN is not set")
	}
	tools, err := pgtoolchain.Resolve(os.Getenv("GXB_PG_TOOLCHAIN"))
	if err != nil {
		t.Skip("pg toolchain unavailable: " + err.Error())
	}
	database, err := DatabaseNameFromDSN(dsn)
	if err != nil {
		t.Fatalf("DSN: %v", err)
	}
	longDatabase := database + "_long_database_name_for_the_restore_native"
	if len(longDatabase) > 60 {
		longDatabase = longDatabase[:60]
	}
	if len(longDatabase) < 40 {
		t.Fatalf("the long database name is only %d bytes", len(longDatabase))
	}
	longDSN, err := DSNWithDatabase(dsn, longDatabase)
	if err != nil {
		t.Fatal(err)
	}
	adminDSN, err := AdminDSN(dsn)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	dropLongDatabase := func() {
		_ = tools.Execute(ctx, adminDSN, terminateConnections(longDatabase))
		_ = tools.Execute(ctx, adminDSN, `DROP DATABASE IF EXISTS "`+longDatabase+`"`)
	}
	t.Cleanup(func() {
		cleanupNativeDatabases(ctx, tools, adminDSN, longDatabase)
		dropLongDatabase()
	})
	cleanupNativeDatabases(ctx, tools, adminDSN, longDatabase)
	dropLongDatabase()
	if err := tools.Execute(ctx, adminDSN, `CREATE DATABASE "`+longDatabase+`"`); err != nil {
		t.Fatal(err)
	}

	now := time.Now
	service := &BackupService{
		Directory:  t.TempDir(),
		Keep:       5,
		Tools:      tools,
		Operator:   fakeVersionReader{version: operator.VersionInfo{Migration: 100000}},
		Backend:    &fakeProcess{running: true},
		Tokens:     &TokenHolder{},
		Operations: NewOperations(filepath.Join(t.TempDir(), OperationsDirectory), nil, now),
		Guard:      &BackendGuard{},
		Now:        now,
	}
	t.Setenv(PostgresDSNVariable, longDSN)

	snapshot, err := service.Snapshot(ctx, SnapshotOptions{Kind: BackupKindManual, Reason: "long database name"})
	if err != nil || snapshot.State != OperationDone {
		t.Fatalf("snapshot: %+v %v", snapshot, err)
	}
	list, err := service.List(ctx)
	if err != nil || len(list.Backups) != 1 {
		t.Fatalf("list = %+v (%v)", list, err)
	}
	restored, err := service.Restore(ctx, list.Backups[0].ID, "long database name")
	if err != nil || restored.State != OperationDone {
		t.Fatalf("restore: %+v %v", restored, err)
	}

	contents, err := os.ReadFile(filepath.Join(service.Directory, backupPreRestoreFileName))
	if err != nil {
		t.Fatalf("the prerestore marker is missing: %v", err)
	}
	var retention preRestoreRetention
	if err := json.Unmarshal(contents, &retention); err != nil {
		t.Fatalf("marker = %s (%v)", contents, err)
	}
	if len(retention.Database) > postgresIdentifierLimit {
		t.Fatalf("the recorded prerestore name is %d bytes", len(retention.Database))
	}
	if !strings.Contains(retention.Database, "_prerestore_") {
		t.Fatalf("the prerestore marker is missing: %q", retention.Database)
	}
	stamp := retention.Database[len(retention.Database)-len(restoreStampLayout):]
	if _, err := time.Parse(restoreStampLayout, stamp); err != nil {
		t.Fatalf("the recorded name has no stamp: %q", retention.Database)
	}
	plain := longDatabase + "_prerestore_" + stamp
	if len(plain) <= postgresIdentifierLimit {
		t.Fatalf("the derived plain name does not overflow: %d bytes", len(plain))
	}
	if retention.Database == plain || retention.Database == plain[:postgresIdentifierLimit] {
		t.Fatalf("the recorded name is the untruncated or silently truncated plain name: %q", retention.Database)
	}
	answer, err := tools.Query(ctx, adminDSN, `SELECT 1 FROM pg_database WHERE datname = '`+retention.Database+`'`)
	if err != nil || strings.TrimSpace(answer) != "1" {
		t.Fatalf("the recorded prerestore database does not exist: %q (%v)", retention.Database, err)
	}
	answer, err = tools.Query(ctx, adminDSN, `SELECT 1 FROM pg_database WHERE datname = '`+longDatabase+`'`)
	if err != nil || strings.TrimSpace(answer) != "1" {
		t.Fatalf("the live database is not mounted: %q (%v)", longDatabase, err)
	}
}

// TestBackupRestoreMigratesOlderSnapshotNative proves G54 on a real cluster:
// a snapshot taken at a real older migration level is restored into a new
// database, brought to head by the same goose runner the deployment uses, and
// only then mounted. GXB_I11A_BK_DSN names a fresh database on the cluster.
func TestBackupRestoreMigratesOlderSnapshotNative(t *testing.T) {
	dsn := os.Getenv("GXB_I11A_BK_DSN")
	if dsn == "" {
		t.Skip("GXB_I11A_BK_DSN is not set")
	}
	tools, err := pgtoolchain.Resolve(os.Getenv("GXB_PG_TOOLCHAIN"))
	if err != nil {
		t.Skip("pg toolchain unavailable: " + err.Error())
	}
	if tools.GoosePath == "" {
		t.Skip("goose is not on PATH or in the tools folder")
	}
	migrations := filepath.Join("..", "..", "..", "migrations")
	headMigration, err := newestMigrationVersion(migrations)
	if err != nil {
		t.Fatal(err)
	}
	const olderMigration = int64(182)

	database, err := DatabaseNameFromDSN(dsn)
	if err != nil {
		t.Fatalf("DSN: %v", err)
	}
	adminDSN, err := AdminDSN(dsn)
	if err != nil {
		t.Fatal(err)
	}
	oldDatabase := database + "_older"
	oldDSN, err := DSNWithDatabase(dsn, oldDatabase)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	t.Cleanup(func() {
		cleanupNativeDatabases(ctx, tools, adminDSN, oldDatabase)
	})
	cleanupNativeDatabases(ctx, tools, adminDSN, oldDatabase)
	_ = tools.Execute(ctx, adminDSN, `DROP DATABASE IF EXISTS "`+oldDatabase+`"`)
	if err := tools.Execute(ctx, adminDSN, `CREATE DATABASE "`+oldDatabase+`"`); err != nil {
		t.Fatal(err)
	}
	runGoose(t, tools.GoosePath, migrations, oldDSN, "up-to", "00182")

	now := time.Now
	service := &BackupService{
		Directory:           t.TempDir(),
		Keep:                5,
		Tools:               tools,
		Operator:            fakeVersionReader{version: operator.VersionInfo{Migration: olderMigration}},
		Backend:             &fakeProcess{running: true},
		Tokens:              &TokenHolder{},
		Operations:          NewOperations(filepath.Join(t.TempDir(), OperationsDirectory), nil, now),
		Guard:               &BackendGuard{},
		Now:                 now,
		MigrationsDirectory: migrations,
	}
	t.Setenv(PostgresDSNVariable, oldDSN)

	snapshot, err := service.Snapshot(ctx, SnapshotOptions{Kind: BackupKindManual, Reason: "older schema"})
	if err != nil || snapshot.State != OperationDone {
		t.Fatalf("snapshot: %+v %v", snapshot, err)
	}
	list, err := service.List(ctx)
	if err != nil || len(list.Backups) != 1 || list.Backups[0].Migration != olderMigration {
		t.Fatalf("list = %+v (%v)", list, err)
	}
	id := list.Backups[0].ID

	runGoose(t, tools.GoosePath, migrations, oldDSN, "up")
	service.Operator = fakeVersionReader{version: operator.VersionInfo{Migration: headMigration}}
	restored, err := service.Restore(ctx, id, "migrate the older snapshot forward")
	if err != nil || restored.State != OperationDone {
		t.Fatalf("restore: %+v %v", restored, err)
	}
	stepNames := make([]string, 0, len(restored.Steps))
	for _, step := range restored.Steps {
		stepNames = append(stepNames, step.Name)
	}
	joined := strings.Join(stepNames, ",")
	if !strings.Contains(joined, "restore into new database,migrate restored database,swap databases") {
		t.Fatalf("steps = %s", joined)
	}
	answer, err := tools.Query(ctx, oldDSN, `SELECT max(version_id) FROM goose_db_version WHERE is_applied`)
	if err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(answer) != strconv.FormatInt(headMigration, 10) {
		t.Fatalf("migrated database version = %q, want %d", strings.TrimSpace(answer), headMigration)
	}
}

func newestMigrationVersion(directory string) (int64, error) {
	entries, err := os.ReadDir(directory)
	if err != nil {
		return 0, err
	}
	var newest int64
	for _, entry := range entries {
		name := strings.TrimSuffix(entry.Name(), ".sql")
		prefix, _, found := strings.Cut(name, "_")
		if !found {
			continue
		}
		version, err := strconv.ParseInt(prefix, 10, 64)
		if err != nil {
			continue
		}
		if version > newest {
			newest = version
		}
	}
	if newest == 0 {
		return 0, errors.New("the migrations folder holds no numeric migration")
	}
	return newest, nil
}

func runGoose(t *testing.T, goosePath, directory, dsn string, arguments ...string) {
	t.Helper()
	commandArguments := append([]string{"-dir", directory, "postgres", dsn}, arguments...)
	output, err := osexec.Command(goosePath, commandArguments...).CombinedOutput()
	if err != nil {
		t.Fatalf("goose %v: %v: %s", arguments, err, output)
	}
}

func assertProbeValue(t *testing.T, tools DatabaseTools, dsn, wanted string) {
	t.Helper()
	value, err := tools.Query(context.Background(), dsn, "SELECT value FROM backup_native_probe")
	if err != nil {
		t.Fatalf("probe query: %v", err)
	}
	if got := strings.TrimSpace(value); got != wanted {
		t.Fatalf("probe = %q, want %q", got, wanted)
	}
}

// cleanupNativeDatabases drops the restore, prerestore and failed databases
// this test created, so a rerun on the same fresh database starts clean. The
// legacy pattern finds names the old derivation passed to PostgreSQL (which
// truncated them); the derived prefixes find the shortened names.
func cleanupNativeDatabases(ctx context.Context, tools DatabaseTools, adminDSN, database string) {
	patterns := []string{database + `\_%`}
	for _, marker := range []string{databaseRestoreMarker, databasePreRestoreMarker, databaseFailedMarker, databasePlayerMarker} {
		patterns = append(patterns, derivedDatabaseNamePrefix(database, marker)+"%")
	}
	conditions := make([]string, 0, len(patterns))
	for _, pattern := range patterns {
		conditions = append(conditions, "datname LIKE '"+pattern+"'")
	}
	entries, err := tools.Query(ctx, adminDSN, "SELECT DISTINCT datname FROM pg_database WHERE "+strings.Join(conditions, " OR "))
	if err != nil {
		return
	}
	for _, name := range strings.Fields(entries) {
		_ = tools.Execute(ctx, adminDSN, terminateConnections(name))
		_ = tools.Execute(ctx, adminDSN, `DROP DATABASE IF EXISTS "`+name+`"`)
	}
}

type failingRestoreTools struct {
	DatabaseTools
	err error
}

func (tools *failingRestoreTools) Restore(context.Context, string, string) error {
	return tools.err
}

// TestBackupRestorePlayerNative proves G54's one-player restore on a real
// cluster: a snapshot carries a seeded player, the live row changes, and
// restore_player puts the snapshot's rows back while the scratch database is
// dropped and both export files are kept. GXB_I11A_BK_DSN names the fresh DB.
func TestBackupRestorePlayerNative(t *testing.T) {
	dsn := os.Getenv("GXB_I11A_BK_DSN")
	if dsn == "" {
		t.Skip("GXB_I11A_BK_DSN is not set")
	}
	tools, err := pgtoolchain.Resolve(os.Getenv("GXB_PG_TOOLCHAIN"))
	if err != nil {
		t.Skip("pg toolchain unavailable: " + err.Error())
	}
	root := operatorAgentBackendRoot(t)
	playerDataBinary := buildPlayerDataBinary(t, root)
	database, err := DatabaseNameFromDSN(dsn)
	if err != nil {
		t.Fatalf("DSN: %v", err)
	}
	adminDSN, err := AdminDSN(dsn)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	t.Cleanup(func() {
		cleanupNativeDatabases(ctx, tools, adminDSN, database)
	})
	cleanupNativeDatabases(ctx, tools, adminDSN, database)

	const (
		playerID  = int64(100042)
		accountID = "00000000-0000-4000-8000-000000010042"
	)
	cleanupStatements := []string{
		`DELETE FROM player_compat_preferences WHERE player_id = 100042`,
		`DELETE FROM players WHERE player_id = 100042`,
		`DELETE FROM accounts WHERE account_id = '` + accountID + `'`,
	}
	for _, statement := range cleanupStatements {
		_ = tools.Execute(ctx, dsn, statement)
	}
	t.Cleanup(func() {
		for _, statement := range cleanupStatements {
			_ = tools.Execute(ctx, dsn, statement)
		}
	})
	seedStatements := []string{
		`INSERT INTO accounts(account_id,status,created_at,account_uid) VALUES ('` + accountID + `','ACTIVE',now(),'t0105-native-100042')`,
		`INSERT INTO players(player_id,account_id,logical_server_id,created_at,bootstrap_profile_version) VALUES (100042,'` + accountID + `',1,now(),'v1')`,
		`INSERT INTO player_compat_preferences(player_id,first_main_touch,message_push_ids,state_version,created_at,updated_at) VALUES (100042,0,'{}',1,now(),now())`,
	}
	for _, statement := range seedStatements {
		if err := tools.Execute(ctx, dsn, statement); err != nil {
			t.Fatalf("seed: %v", err)
		}
	}

	now := time.Now
	service := &BackupService{
		Directory:      t.TempDir(),
		Keep:           5,
		Tools:          tools,
		Operator:       fakeVersionReader{version: operator.VersionInfo{Migration: 100000}},
		Backend:        &fakeProcess{running: true},
		Tokens:         &TokenHolder{},
		Operations:     NewOperations(filepath.Join(t.TempDir(), OperationsDirectory), nil, now),
		Guard:          &BackendGuard{},
		Now:            now,
		PlayerData:     PlayerDataExecutable{Path: playerDataBinary, Environment: os.Environ()},
		PlayerDataRoot: root,
	}
	t.Setenv(PostgresDSNVariable, dsn)

	snapshot, err := service.Snapshot(ctx, SnapshotOptions{Kind: BackupKindManual, Reason: "native player snapshot"})
	if err != nil || snapshot.State != OperationDone {
		t.Fatalf("snapshot: %+v %v", snapshot, err)
	}
	list, err := service.List(ctx)
	if err != nil || len(list.Backups) != 1 {
		t.Fatalf("list = %+v (%v)", list, err)
	}
	snapshotID := list.Backups[0].ID

	changedStatements := []string{
		`UPDATE player_compat_preferences SET first_main_touch = 1, state_version = state_version + 1 WHERE player_id = 100042`,
		`UPDATE players SET bootstrap_profile_version = 'changed' WHERE player_id = 100042`,
	}
	for _, statement := range changedStatements {
		if err := tools.Execute(ctx, dsn, statement); err != nil {
			t.Fatalf("change: %v", err)
		}
	}

	restored, err := service.RestorePlayer(ctx, snapshotID, playerID, "native player restore")
	if err != nil || restored.State != OperationDone {
		t.Fatalf("restore player: %+v %v", restored, err)
	}
	if answer, err := tools.Query(ctx, dsn, `SELECT first_main_touch FROM player_compat_preferences WHERE player_id = 100042`); err != nil || strings.TrimSpace(answer) != "0" {
		t.Fatalf("first_main_touch = %q (%v)", strings.TrimSpace(answer), err)
	}
	if answer, err := tools.Query(ctx, dsn, `SELECT bootstrap_profile_version FROM players WHERE player_id = 100042`); err != nil || strings.TrimSpace(answer) != "v1" {
		t.Fatalf("bootstrap_profile_version = %q (%v)", strings.TrimSpace(answer), err)
	}

	pattern := derivedDatabaseNamePrefix(database, databasePlayerMarker) + "%"
	if answer, err := tools.Query(ctx, adminDSN, `SELECT datname FROM pg_database WHERE datname LIKE '`+pattern+`'`); err != nil || strings.TrimSpace(answer) != "" {
		t.Fatalf("scratch database remains: %q (%v)", strings.TrimSpace(answer), err)
	}

	entries, err := os.ReadDir(filepath.Join(service.Directory, playerExportsDirectoryName))
	if err != nil {
		t.Fatalf("player exports: %v", err)
	}
	if len(entries) != 2 {
		t.Fatalf("player exports = %d, want 2", len(entries))
	}
	for _, entry := range entries {
		if !strings.Contains(entry.Name(), "-100042-") {
			t.Fatalf("export file %q does not name the player", entry.Name())
		}
	}
}

// operatorAgentBackendRoot walks up to the tree holding go.mod, so the native
// builds the same gxb-player-data source the backend ships.
func operatorAgentBackendRoot(t *testing.T) string {
	t.Helper()
	directory, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	for {
		if _, err := os.Stat(filepath.Join(directory, "go.mod")); err == nil {
			return directory
		}
		parent := filepath.Dir(directory)
		if parent == directory {
			t.Fatal("backend root with go.mod not found")
		}
		directory = parent
	}
}

func buildPlayerDataBinary(t *testing.T, root string) string {
	t.Helper()
	goPath, err := osexec.LookPath("go")
	if err != nil {
		t.Fatalf("go is not on PATH: %v", err)
	}
	binary := filepath.Join(t.TempDir(), "gxb-player-data")
	command := osexec.Command(goPath, "build", "-tags", "postgres,river", "-o", binary, "./cmd/gxb-player-data")
	command.Dir = root
	if output, err := command.CombinedOutput(); err != nil {
		t.Fatalf("build gxb-player-data: %v: %s", err, output)
	}
	return binary
}
