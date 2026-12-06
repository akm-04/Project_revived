package agentapi

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"gxb.local/backend/v2/internal/application/operatoragent"
)

// newBackupSettingsHandler roots the agent's backup service in a real agent.json
// so a save goes through the same ReadConfig/Validate/SaveConfig path the
// production agent uses.
func newBackupSettingsHandler(t *testing.T) (Handler, string, string) {
	t.Helper()
	handler, _, session := newForwardingHandler(t)
	root := t.TempDir()
	backups := filepath.Join(root, "backups")
	if err := os.MkdirAll(backups, 0o700); err != nil {
		t.Fatal(err)
	}
	config := operatoragent.Config{
		Listen:     testListen,
		OTARoot:    filepath.Join(root, "ota"),
		BackupPath: backups,
	}
	config.Backend.OperatorAddr = "127.0.0.1:8091"
	if err := os.MkdirAll(config.OTARoot, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := operatoragent.SaveConfig(root, config); err != nil {
		t.Fatal(err)
	}
	interval := 24 * time.Hour
	handler.Backup = &operatoragent.BackupService{
		Directory:  backups,
		Root:       root,
		Keep:       5,
		Schedule:   &interval,
		Operations: operatoragent.NewOperations(filepath.Join(root, "ops"), nil, time.Now),
		Guard:      &operatoragent.BackendGuard{},
		Now:        time.Now,
	}
	return handler, root, session
}

func readAgentConfig(t *testing.T, root string) operatoragent.Config {
	t.Helper()
	config, err := operatoragent.ReadConfig(root)
	if err != nil {
		t.Fatal(err)
	}
	return config
}

// TestBackupSettingsApplySavesScheduleAndKeep is the G34 regression: the
// Backups page's Apply posts backup.schedule and backup.keep, and both land in
// agent.json and in the reply the page shows as the saved state.
func TestBackupSettingsApplySavesScheduleAndKeep(t *testing.T) {
	handler, root, session := newBackupSettingsHandler(t)

	scheduled := serveAgent(handler, http.MethodPost, "/agent/v1/backup/schedule", session, `{"schedule":"7d"}`)
	if scheduled.Code != http.StatusOK {
		t.Fatalf("schedule: %d %s", scheduled.Code, scheduled.Body)
	}
	var list operatoragent.BackupList
	if err := json.Unmarshal(scheduled.Body.Bytes(), &list); err != nil {
		t.Fatal(err)
	}
	if list.Schedule != "7d" {
		t.Fatalf("schedule reply = %q", list.Schedule)
	}
	config := readAgentConfig(t, root)
	if config.BackupEveryHours == nil || *config.BackupEveryHours != 168 {
		t.Fatalf("backup_every_hours = %v", config.BackupEveryHours)
	}

	kept := serveAgent(handler, http.MethodPost, "/agent/v1/backup/keep", session, `{"keep":10}`)
	if kept.Code != http.StatusOK {
		t.Fatalf("keep: %d %s", kept.Code, kept.Body)
	}
	config = readAgentConfig(t, root)
	if config.BackupKeep == nil || *config.BackupKeep != 10 {
		t.Fatalf("backup_keep = %v", config.BackupKeep)
	}

	stored := serveAgent(handler, http.MethodGet, "/agent/v1/backup/schedule", session, "")
	if stored.Code != http.StatusOK || !containsAll(stored.Body.String(), `"schedule":"7d"`, `"keep":10`) {
		t.Fatalf("stored settings: %d %s", stored.Code, stored.Body)
	}
}

// TestBackupSettingsApplyRefusalKeepsTheStoredValue proves a refused choice
// leaves agent.json untouched, so the page can re-show the saved state.
func TestBackupSettingsApplyRefusalKeepsTheStoredValue(t *testing.T) {
	handler, root, session := newBackupSettingsHandler(t)
	refused := serveAgent(handler, http.MethodPost, "/agent/v1/backup/schedule", session, `{"schedule":"2d"}`)
	if refused.Code != http.StatusConflict || refusalCodeOf(t, refused) != operatoragent.CodeSettingsInvalid {
		t.Fatalf("refusal: %d %s", refused.Code, refused.Body)
	}
	config := readAgentConfig(t, root)
	if config.BackupEveryHours != nil {
		t.Fatalf("a refused schedule was stored: %v", config.BackupEveryHours)
	}
}

func containsAll(text string, fragments ...string) bool {
	for _, fragment := range fragments {
		if !strings.Contains(text, fragment) {
			return false
		}
	}
	return true
}
