package operatoragent

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// setupFixture is one ready P1/P2 layout: an executable backend path, an OTA
// root with settings.json, a non-empty res folder and a portable toolchain.
type setupFixture struct {
	Root      string
	OTARoot   string
	ResPath   string
	Toolchain string
}

func writeFakeTool(t *testing.T, directory, name, output string) {
	t.Helper()
	path := filepath.Join(directory, name)
	if err := os.WriteFile(path, []byte("#!/bin/sh\necho \""+output+"\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
}

func writeSetupFixture(t *testing.T, withGo bool) setupFixture {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the portable toolchain fixture is a POSIX shell script")
	}
	root := t.TempDir()
	binary := filepath.Join(root, "gxb-api")
	if err := os.WriteFile(binary, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	fixture := setupFixture{
		Root:      root,
		OTARoot:   filepath.Join(root, "ota"),
		ResPath:   filepath.Join(root, "res"),
		Toolchain: filepath.Join(root, "tools"),
	}
	for _, directory := range []string{fixture.OTARoot, fixture.ResPath, fixture.Toolchain} {
		if err := os.MkdirAll(directory, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(fixture.ResPath, "placeholder.png"), []byte("res\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if withGo {
		writeFakeTool(t, fixture.Toolchain, "go", "go version go1.99.0 linux/amd64")
	}
	for _, name := range []string{"pg_dump", "pg_restore", "psql"} {
		writeFakeTool(t, fixture.Toolchain, name, name+" (PostgreSQL) 17.0")
	}
	settings, err := json.Marshal(map[string]any{"lazy_fetch": "auto", "res_path": fixture.ResPath})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(fixture.OTARoot, "settings.json"), settings, 0o644); err != nil {
		t.Fatal(err)
	}
	config, err := json.Marshal(map[string]any{
		"listen":         "127.0.0.1:8090",
		"ota_root":       fixture.OTARoot,
		"toolchain_path": fixture.Toolchain,
		"backend":        map[string]any{"binary": binary, "operator_addr": "127.0.0.1:8091"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, AgentConfigFileName), config, 0o600); err != nil {
		t.Fatal(err)
	}
	return fixture
}

func setupItemByKey(report SetupReport, key string) SetupItem {
	for _, item := range report.Items {
		if item.Key == key {
			return item
		}
	}
	return SetupItem{}
}

func TestCheckSetupReady(t *testing.T) {
	fixture := writeSetupFixture(t, true)
	report := CheckSetup(fixture.Root)
	if !report.Ready {
		t.Fatalf("items = %+v", report.Items)
	}
	if len(report.Items) != 4 {
		t.Fatalf("items = %+v", report.Items)
	}
}

func TestCheckSetupMissingBackendBinary(t *testing.T) {
	fixture := writeSetupFixture(t, true)
	config, err := ReadConfig(fixture.Root)
	if err != nil {
		t.Fatal(err)
	}
	config.Backend.Binary = filepath.Join(fixture.Root, "missing-gxb-api")
	if err := SaveConfig(fixture.Root, config); err != nil {
		t.Fatal(err)
	}
	item := setupItemByKey(CheckSetup(fixture.Root), SetupKeyBackendPath)
	if item.OK || !strings.Contains(item.Message, "does not exist") {
		t.Fatalf("item = %+v", item)
	}
}

func TestCheckSetupRelativeResPath(t *testing.T) {
	fixture := writeSetupFixture(t, true)
	if err := os.WriteFile(filepath.Join(fixture.OTARoot, "settings.json"), []byte(`{"lazy_fetch":"auto","res_path":"res"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	item := setupItemByKey(CheckSetup(fixture.Root), SetupKeyResPath)
	if item.OK || !strings.Contains(item.Message, "absolute") {
		t.Fatalf("item = %+v", item)
	}
}

func TestCheckSetupMissingResDirectory(t *testing.T) {
	fixture := writeSetupFixture(t, true)
	settings, err := json.Marshal(map[string]any{"lazy_fetch": "auto", "res_path": filepath.Join(fixture.Root, "gone")})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(fixture.OTARoot, "settings.json"), settings, 0o644); err != nil {
		t.Fatal(err)
	}
	item := setupItemByKey(CheckSetup(fixture.Root), SetupKeyResPath)
	if item.OK || !strings.Contains(item.Message, "not a readable folder") {
		t.Fatalf("item = %+v", item)
	}
}

func TestCheckSetupEmptyResDirectory(t *testing.T) {
	fixture := writeSetupFixture(t, true)
	empty := filepath.Join(fixture.Root, "empty-res")
	if err := os.MkdirAll(empty, 0o755); err != nil {
		t.Fatal(err)
	}
	settings, err := json.Marshal(map[string]any{"lazy_fetch": "auto", "res_path": empty})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(fixture.OTARoot, "settings.json"), settings, 0o644); err != nil {
		t.Fatal(err)
	}
	item := setupItemByKey(CheckSetup(fixture.Root), SetupKeyResPath)
	if item.OK || !strings.Contains(item.Message, "empty") {
		t.Fatalf("item = %+v", item)
	}
}

func TestCheckSetupMissingGoInPortableFolder(t *testing.T) {
	fixture := writeSetupFixture(t, false)
	item := setupItemByKey(CheckSetup(fixture.Root), SetupKeyToolchain)
	if item.OK || !strings.Contains(item.Message, "go is missing from the toolchain folder") {
		t.Fatalf("item = %+v", item)
	}
	if !strings.Contains(item.Message, "portable tools folder") {
		t.Fatalf("the item does not name the mode: %+v", item)
	}
}

func TestDiagnoseToolchainComparesTheGoModDirective(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the portable toolchain fixture is a POSIX shell script")
	}
	tools := t.TempDir()
	writeFakeTool(t, tools, "go", "go version go1.20.1 linux/amd64")
	for _, name := range []string{"pg_dump", "pg_restore", "psql"} {
		writeFakeTool(t, tools, name, name+" (PostgreSQL) 17.0")
	}
	source := t.TempDir()
	if err := os.WriteFile(filepath.Join(source, "go.mod"), []byte("module example\n\ngo 1.26.0\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	report := DiagnoseToolchain(tools, source)
	if report.Ready {
		t.Fatalf("an older go was accepted: %+v", report.Tools)
	}
	if !strings.Contains(report.Problem(), "older than go.mod requires go 1.26.0") {
		t.Fatalf("problem = %q", report.Problem())
	}
}

func TestRequireSetupNamesEveryFailingItem(t *testing.T) {
	fixture := writeSetupFixture(t, true)
	config, err := ReadConfig(fixture.Root)
	if err != nil {
		t.Fatal(err)
	}
	config.Backend.Binary = ""
	if err := os.WriteFile(filepath.Join(fixture.OTARoot, "settings.json"), []byte(`{"lazy_fetch":"auto","res_path":""}`), 0o644); err != nil {
		t.Fatal(err)
	}
	err = requireSetup(checkConfigSetup(config), setupKeysBackend...)
	var refusal *Refusal
	if !errors.As(err, &refusal) || refusal.Code != CodeSetupIncomplete {
		t.Fatalf("refusal = %v", err)
	}
	for _, want := range []string{"Backend path", "Res path"} {
		if !strings.Contains(refusal.Message, want) {
			t.Fatalf("the refusal does not name %q: %s", want, refusal.Message)
		}
	}
}
