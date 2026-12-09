package operatoragent

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"gxb.local/backend/v2/internal/application/operator"
)

type diagnoseOperator struct {
	version operator.VersionInfo
	err     error
}

func (client diagnoseOperator) Version(context.Context) (operator.VersionInfo, error) {
	return client.version, client.err
}

func (client diagnoseOperator) Command(context.Context, OperatorRequest) (BackendResponse, error) {
	return BackendResponse{}, errors.New("the diagnose report must not send a command")
}

func (client diagnoseOperator) Read(context.Context, string, string) (BackendResponse, error) {
	return BackendResponse{}, errors.New("the diagnose report must not run a read")
}

type diagnosePings struct {
	report PingReport
}

func (source diagnosePings) Read() PingReport { return source.report }

type diagnoseTools struct {
	queryAnswer string
	queryErr    error
}

func (tools diagnoseTools) Dump(context.Context, string, string) error    { return nil }
func (tools diagnoseTools) VerifyDump(context.Context, string) error      { return nil }
func (tools diagnoseTools) Restore(context.Context, string, string) error { return nil }
func (tools diagnoseTools) Execute(context.Context, string, string) error { return nil }
func (tools diagnoseTools) Migrate(context.Context, string, string) error { return nil }
func (tools diagnoseTools) Query(context.Context, string, string) (string, error) {
	return tools.queryAnswer, tools.queryErr
}

type diagnoseBackend struct {
	status BackendStatus
}

func (backend diagnoseBackend) Start(bool, string) error { return nil }
func (backend diagnoseBackend) Stop() error              { return nil }
func (backend diagnoseBackend) Status() BackendStatus    { return backend.status }

func sectionByName(t *testing.T, report DiagnoseReport, name string) DiagnoseSection {
	t.Helper()
	for _, section := range report.Sections {
		if section.Name == name {
			return section
		}
	}
	t.Fatalf("no %q section in %+v", name, report.Sections)
	return DiagnoseSection{}
}

func TestDiagnoseReportNamesEverySectionAndItsWorstState(t *testing.T) {
	fixture := writeSetupFixture(t, true)
	backup := filepath.Join(t.TempDir(), "snapshots")
	if err := os.MkdirAll(backup, 0o700); err != nil {
		t.Fatal(err)
	}
	config, err := ReadConfig(fixture.Root)
	if err != nil {
		t.Fatal(err)
	}
	config.BackupPath = backup
	if err := SaveConfig(fixture.Root, config); err != nil {
		t.Fatal(err)
	}
	sample := int64(12)
	diagnostics := Diagnostics{
		Root:     fixture.Root,
		Database: &DatabaseControl{Root: fixture.Root, LookupEnvironment: func(string) string { return "" }},
		Backend:  diagnoseBackend{status: BackendStatus{Running: true, PID: 42}},
		Operator: diagnoseOperator{version: operator.VersionInfo{Migration: 244}},
		Pings: diagnosePings{report: PingReport{Targets: []PingTarget{{
			ID: "public_api", Label: "Game API URL (HTTP)", Samples: []PingSample{{At: time.Now(), Milliseconds: &sample}},
		}}}},
		Now: time.Now,
	}
	report := diagnostics.Run(context.Background())
	want := []string{"setup", "toolchain", "database", "backend", "pings", "disk"}
	if len(report.Sections) != len(want) {
		t.Fatalf("sections = %+v", report.Sections)
	}
	for index, name := range want {
		if report.Sections[index].Name != name {
			t.Fatalf("section %d = %q, want %q", index, report.Sections[index].Name, name)
		}
	}
	if section := sectionByName(t, report, "setup"); section.State != DiagnoseStateOK {
		t.Fatalf("setup = %+v", section)
	}
	if section := sectionByName(t, report, "toolchain"); section.State != DiagnoseStateOK {
		t.Fatalf("toolchain = %+v", section)
	}
	if section := sectionByName(t, report, "database"); section.State != DiagnoseStateWarn {
		t.Fatalf("unmanaged database = %+v", section)
	}
	if section := sectionByName(t, report, "backend"); section.State != DiagnoseStateOK {
		t.Fatalf("backend = %+v", section)
	}
	if section := sectionByName(t, report, "pings"); section.State != DiagnoseStateOK {
		t.Fatalf("pings = %+v", section)
	}
	if section := sectionByName(t, report, "disk"); section.State != DiagnoseStateOK || section.Message == "" {
		t.Fatalf("disk = %+v", section)
	}
	if report.State != DiagnoseStateWarn {
		t.Fatalf("report state = %q", report.State)
	}
}

func TestDiagnoseManagedDatabaseRunsPgCtlAndTheSQLPing(t *testing.T) {
	root := t.TempDir()
	dataDir := filepath.Join(root, "data")
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		t.Fatal(err)
	}
	pgCtl, _ := writeFakePgCtl(t, root, "pg_ctl: server is running (PID: 42)", 0)
	diagnostics := Diagnostics{
		Root: root,
		Database: &DatabaseControl{
			Config: &DatabaseConfig{DataDir: dataDir, PgCtl: pgCtl},
			Root:   root,
			Tools:  diagnoseTools{queryAnswer: "1"},
			LookupEnvironment: func(key string) string {
				if key == PostgresDSNVariable {
					return "postgres://postgres@127.0.0.1:1/gxb"
				}
				return ""
			},
			Now: time.Now,
		},
		Backend:  diagnoseBackend{status: BackendStatus{Running: true, PID: 7}},
		Operator: diagnoseOperator{version: operator.VersionInfo{Migration: 244}},
		Pings:    diagnosePings{report: PingReport{}},
		Now:      time.Now,
	}
	// The root has no agent.json, so setup fails; the database section still
	// proves the managed path.
	section := diagnostics.databaseSection(context.Background())
	if section.State != DiagnoseStateOK {
		t.Fatalf("managed database = %+v", section)
	}
}

func TestDiagnoseFailsWhenTheToolchainOrBackendProbeFails(t *testing.T) {
	fixture := writeSetupFixture(t, false)
	config, err := ReadConfig(fixture.Root)
	if err != nil {
		t.Fatal(err)
	}
	config.ToolchainPath = t.TempDir()
	if err := SaveConfig(fixture.Root, config); err != nil {
		t.Fatal(err)
	}
	diagnostics := Diagnostics{
		Root:     fixture.Root,
		Backend:  diagnoseBackend{status: BackendStatus{Running: true, PID: 9}},
		Operator: diagnoseOperator{err: errors.New("connection refused")},
		Pings: diagnosePings{report: PingReport{Targets: []PingTarget{{
			ID: "public_sdk", Label: "SDK URL (HTTP)",
		}}}},
		Now: time.Now,
	}
	report := diagnostics.Run(context.Background())
	if section := sectionByName(t, report, "toolchain"); section.State != DiagnoseStateFail {
		t.Fatalf("toolchain = %+v", section)
	}
	if section := sectionByName(t, report, "backend"); section.State != DiagnoseStateFail {
		t.Fatalf("backend = %+v", section)
	}
	if section := sectionByName(t, report, "pings"); section.State != DiagnoseStateWarn {
		t.Fatalf("unmeasured pings = %+v", section)
	}
	if report.State != DiagnoseStateFail {
		t.Fatalf("report state = %q", report.State)
	}
}

func TestDiagnosePingFailureAndDiskWarning(t *testing.T) {
	fixture := writeSetupFixture(t, true)
	diagnostics := Diagnostics{
		Root:    fixture.Root,
		Backend: diagnoseBackend{status: BackendStatus{Running: false, State: "crashed"}},
		Pings: diagnosePings{report: PingReport{
			Targets: []PingTarget{{ID: "public_api", Label: "Game API URL (HTTP)", Samples: []PingSample{{At: time.Now()}}}},
			Omitted: []PingOmission{{ID: "public_assets", Reason: "the assets URL is not set"}},
		}},
		Now: time.Now,
	}
	report := diagnostics.Run(context.Background())
	if section := sectionByName(t, report, "pings"); section.State != DiagnoseStateFail {
		t.Fatalf("pings = %+v", section)
	}
	if section := sectionByName(t, report, "backend"); section.State != DiagnoseStateWarn {
		t.Fatalf("backend = %+v", section)
	}
	if section := sectionByName(t, report, "disk"); section.State != DiagnoseStateWarn {
		t.Fatalf("disk = %+v", section)
	}
}
