package operatoragent

import (
	"os"
	"path/filepath"
	"strings"

	appotarelease "gxb.local/backend/v2/internal/application/otarelease"
)

// The setup items P1/P2 gate every action that needs them on.
const (
	SetupKeyBackendPath = "backend_path"
	SetupKeyOTARoot     = "ota_root"
	SetupKeyResPath     = "res_path"
	SetupKeyToolchain   = "toolchain"
	SetupKeyAgentConfig = "agent_config"
)

// SetupItem is one readiness fact: OK is false with Message naming what to fix.
type SetupItem struct {
	Key     string `json:"key"`
	Label   string `json:"label"`
	OK      bool   `json:"ok"`
	Message string `json:"message"`
}

// SetupReport is the P1/P2 readiness report the dashboard, the agent API and
// the CLI show. Ready is true only when every item is OK.
type SetupReport struct {
	Ready bool        `json:"ready"`
	Items []SetupItem `json:"items"`
}

// The items each gated action needs; one list per action, never per caller.
var (
	// setupKeysBackend gates every backend start and restart: P2 runs the
	// toolchain diagnostic before each one, because a missing tool breaks the
	// backend or the operation that started it.
	setupKeysBackend = []string{SetupKeyBackendPath, SetupKeyOTARoot, SetupKeyResPath, SetupKeyToolchain}
	setupKeysPublish = []string{SetupKeyOTARoot, SetupKeyResPath}
	setupKeysBuild   = []string{SetupKeyOTARoot, SetupKeyResPath, SetupKeyToolchain}
)

// CheckSetup reads agent.json and the OTA root's settings.json and reports the
// P1 paths and the P2 toolchain.
func CheckSetup(root string) SetupReport {
	config, err := ReadConfig(root)
	if err != nil {
		return SetupReport{Items: []SetupItem{{
			Key:     SetupKeyAgentConfig,
			Label:   "Agent config",
			Message: err.Error(),
		}}}
	}
	return checkConfigSetup(config)
}

func checkConfigSetup(config Config) SetupReport {
	items := append(checkP1Setup(config), checkToolchain(config))
	return newSetupReport(items)
}

// checkP1Setup is the P1 path set without the P2 toolchain, so a caller that
// needs the full toolchain report (server.diagnose) runs the diagnostic once.
func checkP1Setup(config Config) []SetupItem {
	return []SetupItem{
		checkBackendPath(config),
		checkOTARoot(config),
		checkResPath(config),
	}
}

func newSetupReport(items []SetupItem) SetupReport {
	report := SetupReport{Items: items}
	report.Ready = true
	for _, item := range items {
		if !item.OK {
			report.Ready = false
			break
		}
	}
	return report
}

func checkBackendPath(config Config) SetupItem {
	item := SetupItem{Key: SetupKeyBackendPath, Label: "Backend path"}
	if err := ValidateBackendBinary(config.Backend.Binary); err != nil {
		item.Message = err.Error()
		return item
	}
	item.OK = true
	item.Message = "the backend binary is set and executable"
	return item
}

func checkOTARoot(config Config) SetupItem {
	item := SetupItem{Key: SetupKeyOTARoot, Label: "OTA root"}
	if config.OTARoot == "" {
		item.Message = "the OTA root is required"
		return item
	}
	info, err := os.Stat(config.OTARoot)
	if err != nil || !info.IsDir() {
		item.Message = "the OTA root is not a readable folder"
		return item
	}
	item.OK = true
	item.Message = "the folder holding settings.json and the release folders"
	return item
}

// checkResPath verifies the shape the assets build itself requires of res_path:
// otabuild.resolveResRoot reads one readable folder, and the exact files come
// from the stock catalogue paths, so an empty folder is not a usable res root.
func checkResPath(config Config) SetupItem {
	item := SetupItem{Key: SetupKeyResPath, Label: "Res path"}
	settings, err := appotarelease.SettingsFile{Root: config.OTARoot}.Load()
	if err != nil {
		item.Message = "settings.json is unreadable: " + err.Error()
		return item
	}
	resPath := strings.TrimSpace(settings.ResPath)
	if resPath == "" {
		item.Message = "settings.json has no res_path"
		return item
	}
	if !filepath.IsAbs(resPath) {
		item.Message = "res_path must be absolute"
		return item
	}
	info, err := os.Stat(resPath)
	if err != nil || !info.IsDir() {
		item.Message = "res_path is not a readable folder"
		return item
	}
	entries, err := os.ReadDir(resPath)
	if err != nil {
		item.Message = "res_path cannot be read: " + err.Error()
		return item
	}
	if len(entries) == 0 {
		item.Message = "res_path folder is empty"
		return item
	}
	item.OK = true
	item.Message = "the readable folder the assets build reads; its files are named by the stock catalogue"
	return item
}

func checkToolchain(config Config) SetupItem {
	item := SetupItem{Key: SetupKeyToolchain, Label: "Toolchain"}
	report := DiagnoseToolchain(config.ToolchainPath, "")
	if problem := report.Problem(); problem != "" {
		item.Message = problem
		return item
	}
	item.OK = true
	item.Message = "every tool answered (" + report.Mode + ")"
	return item
}

// requireSetup refuses when any selected item fails, naming every failure in
// one message, so the operator fixes all of them in one pass.
func requireSetup(report SetupReport, keys ...string) error {
	for _, item := range report.Items {
		if item.Key == SetupKeyAgentConfig && !item.OK {
			return Refuse(CodeSetupIncomplete, "setup is incomplete: "+item.Label+": "+item.Message)
		}
	}
	failures := make([]string, 0, len(keys))
	for _, key := range keys {
		item, found := reportItem(report, key)
		if !found {
			failures = append(failures, key+" was not checked")
			continue
		}
		if !item.OK {
			failures = append(failures, item.Label+": "+item.Message)
		}
	}
	if len(failures) == 0 {
		return nil
	}
	return Refuse(CodeSetupIncomplete, "setup is incomplete: "+strings.Join(failures, "; "))
}

func reportItem(report SetupReport, key string) (SetupItem, bool) {
	for _, item := range report.Items {
		if item.Key == key {
			return item, true
		}
	}
	return SetupItem{}, false
}
