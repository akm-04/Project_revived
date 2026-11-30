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
	for _, marker := range []string{databaseRestoreMarker, databasePreRestoreMarker, databaseFailedMarker} {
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
