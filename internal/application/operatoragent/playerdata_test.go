package operatoragent

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type playerDataExport struct {
	planPath    string
	dsn         string
	playerID    int64
	destination string
}

type playerDataRestore struct {
	planPath string
	dsn      string
	playerID int64
	source   string
}

type fakePlayerData struct {
	exports    []playerDataExport
	restores   []playerDataRestore
	exportErr  error
	restoreErr error
}

func (tool *fakePlayerData) ExportPlayer(_ context.Context, planPath, dsn string, playerID int64, destination string) error {
	tool.exports = append(tool.exports, playerDataExport{planPath: planPath, dsn: dsn, playerID: playerID, destination: destination})
	if tool.exportErr != nil {
		return tool.exportErr
	}
	return os.WriteFile(destination, []byte("{\n}"), 0o600)
}

func (tool *fakePlayerData) RestorePlayer(_ context.Context, planPath, dsn string, playerID int64, source string) error {
	tool.restores = append(tool.restores, playerDataRestore{planPath: planPath, dsn: dsn, playerID: playerID, source: source})
	return tool.restoreErr
}

func writePlayerRestorePlan(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	directory := filepath.Join(root, "docs", "data")
	if err := os.MkdirAll(directory, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(directory, "PLAYER_RESTORE_PLAN.json"), []byte("{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return root
}

func TestRestorePlayerRefusals(t *testing.T) {
	t.Run("bad player id", func(t *testing.T) {
		service, _, _ := newBackupService(t)
		service.PlayerData = &fakePlayerData{}
		service.PlayerDataRoot = writePlayerRestorePlan(t)
		writeSnapshot(t, service.Directory, recoveryTestSnapshotID, BackupKindManual, time.Now(), "dump")
		_, err := service.RestorePlayer(context.Background(), recoveryTestSnapshotID, 0, "restore")
		if !backupRefusalCode(err, CodeBodyInvalid) {
			t.Fatalf("refusal = %v", err)
		}
	})
	t.Run("unknown snapshot", func(t *testing.T) {
		service, _, _ := newBackupService(t)
		service.PlayerData = &fakePlayerData{}
		service.PlayerDataRoot = writePlayerRestorePlan(t)
		_, err := service.RestorePlayer(context.Background(), "20260102T000000.000000000Z-manual", 7, "restore")
		if !backupRefusalCode(err, CodeBackupUnknown) {
			t.Fatalf("refusal = %v", err)
		}
	})
	t.Run("missing plan", func(t *testing.T) {
		service, _, _ := newBackupService(t)
		service.PlayerData = &fakePlayerData{}
		t.Setenv(PlayerDataRootEnvironment, "")
		writeSnapshot(t, service.Directory, recoveryTestSnapshotID, BackupKindManual, time.Now(), "dump")
		_, err := service.RestorePlayer(context.Background(), recoveryTestSnapshotID, 7, "restore")
		if !backupRefusalCode(err, CodeBackupToolsMissing) || !strings.Contains(err.Error(), PlayerDataRootEnvironment) {
			t.Fatalf("refusal = %v", err)
		}
	})
	t.Run("missing binary", func(t *testing.T) {
		service, _, _ := newBackupService(t)
		service.PlayerDataRoot = writePlayerRestorePlan(t)
		t.Setenv(PlayerDataBinaryEnvironment, "")
		t.Setenv("PATH", t.TempDir())
		writeSnapshot(t, service.Directory, recoveryTestSnapshotID, BackupKindManual, time.Now(), "dump")
		_, err := service.RestorePlayer(context.Background(), recoveryTestSnapshotID, 7, "restore")
		if !backupRefusalCode(err, CodeBackupToolsMissing) || !strings.Contains(err.Error(), PlayerDataBinaryEnvironment) {
			t.Fatalf("refusal = %v", err)
		}
	})
}

func TestRestorePlayerPreparesScratchDatabaseAndDropsIt(t *testing.T) {
	service, tools, _ := newBackupService(t)
	playerData := &fakePlayerData{}
	service.PlayerData = playerData
	service.PlayerDataRoot = writePlayerRestorePlan(t)
	writeSnapshot(t, service.Directory, recoveryTestSnapshotID, BackupKindManual, time.Now(), "dump")

	operation, err := service.RestorePlayer(context.Background(), recoveryTestSnapshotID, 42, "give the player back")
	if err != nil || operation.State != OperationDone {
		t.Fatalf("restore player: %+v %v", operation, err)
	}
	names := make([]string, 0, len(operation.Steps))
	for _, step := range operation.Steps {
		names = append(names, step.Name)
	}
	wanted := []string{"verify snapshot", "prepare scratch database", "migrate scratch database", "export player from snapshot", "save the player's current data", "restore player into live database", "drop scratch database"}
	if strings.Join(names, ",") != strings.Join(wanted, ",") {
		t.Fatalf("steps = %v", names)
	}

	scratch := derivedDatabaseName("gxb_bk", databasePlayerMarker, "20261122T120000")
	if !tools.executed(`CREATE DATABASE "` + scratch + `"`) {
		t.Fatalf("the scratch database creation is missing from %+v", tools.statements)
	}
	if !tools.executed(`DROP DATABASE IF EXISTS "` + scratch + `"`) {
		t.Fatalf("the scratch database drop is missing from %+v", tools.statements)
	}
	if len(playerData.exports) != 2 {
		t.Fatalf("exports = %+v", playerData.exports)
	}
	snapshotExport := filepath.Join(service.Directory, playerExportsDirectoryName, "20261122T120000-42-from-"+recoveryTestSnapshotID+".json")
	safetyExport := filepath.Join(service.Directory, playerExportsDirectoryName, "20261122T120000-42-before-restore.json")
	scratchDSN, err := DSNWithDatabase("postgres://postgres@/gxb_bk?host=127.0.0.1&port=55853", scratch)
	if err != nil {
		t.Fatal(err)
	}
	if playerData.exports[0].destination != snapshotExport || playerData.exports[0].dsn != scratchDSN {
		t.Fatalf("snapshot export = %+v", playerData.exports[0])
	}
	if playerData.exports[1].destination != safetyExport {
		t.Fatalf("safety export = %+v", playerData.exports[1])
	}
	if len(playerData.restores) != 1 || playerData.restores[0].source != snapshotExport {
		t.Fatalf("restore = %+v", playerData.restores)
	}
	for _, path := range []string{snapshotExport, safetyExport} {
		if _, err := os.Stat(path); err != nil {
			t.Fatalf("export file %s: %v", path, err)
		}
	}
}

func TestRestorePlayerDropsTheScratchDatabaseWhenTheSnapshotLacksThePlayer(t *testing.T) {
	service, tools, _ := newBackupService(t)
	service.PlayerData = &fakePlayerData{exportErr: &PlayerDataExitError{ExitCode: 3, Output: "player not found: 42"}}
	service.PlayerDataRoot = writePlayerRestorePlan(t)
	writeSnapshot(t, service.Directory, recoveryTestSnapshotID, BackupKindManual, time.Now(), "dump")

	operation, err := service.RestorePlayer(context.Background(), recoveryTestSnapshotID, 42, "restore")
	if err == nil || !backupRefusalCode(err, CodeBackupRestoreRefused) {
		t.Fatalf("refusal = %v", err)
	}
	if operation.FailedStep != "export player from snapshot" {
		t.Fatalf("failed step = %q", operation.FailedStep)
	}
	scratch := derivedDatabaseName("gxb_bk", databasePlayerMarker, "20261122T120000")
	if !tools.executed(`DROP DATABASE IF EXISTS "` + scratch + `"`) {
		t.Fatalf("the failed restore did not drop the scratch database: %+v", tools.statements)
	}
}

func TestRecoverRestoreDropsLeftoverPlayerDatabases(t *testing.T) {
	service, tools, _ := newBackupService(t)
	leftover := derivedDatabaseName("gxb_bk", databasePlayerMarker, "20260101T000000")
	tools.queryAnswer = leftover
	if err := service.RecoverRestore(context.Background()); err != nil {
		t.Fatal(err)
	}
	if !tools.executed(`DROP DATABASE IF EXISTS "` + leftover + `"`) {
		t.Fatalf("leftover scratch database not dropped: %+v", tools.statements)
	}
}
