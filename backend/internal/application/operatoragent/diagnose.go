package operatoragent

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
)

// The diagnose section states; the report state is the worst section state.
const (
	DiagnoseStateOK   = "ok"
	DiagnoseStateWarn = "warn"
	DiagnoseStateFail = "fail"
)

// diagnoseLowDiskBytes is the free-space warning line of the disk section.
const diagnoseLowDiskBytes = 1 << 30

// DiagnoseSection is one named part of the diagnose report.
type DiagnoseSection struct {
	Name    string `json:"name"`
	State   string `json:"state"`
	Message string `json:"message"`
}

// DiagnoseReport is server.diagnose: the P1/P2 setup, the toolchain report, the
// managed database, the backend process and health, the public URL pings and
// the disk free of the agent root and the snapshot folder.
type DiagnoseReport struct {
	At       time.Time         `json:"at"`
	State    string            `json:"state"`
	Sections []DiagnoseSection `json:"sections"`
}

// PingReportSource is the sampler the diagnose report reads.
type PingReportSource interface {
	Read() PingReport
}

// Diagnostics builds one diagnose report from the agent's own facts.
type Diagnostics struct {
	Root     string
	Database *DatabaseControl
	Backend  BackendControl
	Operator OperatorClient
	Pings    PingReportSource
	Now      func() time.Time
}

// Run answers the report. A failing section never includes a secret: refusal
// messages are the agent's own, and command output is masked before it is read.
func (diagnostics Diagnostics) Run(ctx context.Context) DiagnoseReport {
	config, configErr := ReadConfig(diagnostics.Root)
	sections := []DiagnoseSection{
		diagnostics.setupSection(config, configErr),
		diagnostics.toolchainSection(config, configErr),
		diagnostics.databaseSection(ctx),
		diagnostics.backendSection(ctx),
		diagnostics.pingSection(),
		diskSection(diagnostics.Root, config, configErr),
	}
	report := DiagnoseReport{At: diagnostics.now(), Sections: sections, State: DiagnoseStateOK}
	for _, section := range sections {
		if diagnoseSeverity(section.State) > diagnoseSeverity(report.State) {
			report.State = section.State
		}
	}
	return report
}

func (diagnostics Diagnostics) now() time.Time {
	if diagnostics.Now == nil {
		return time.Now().UTC()
	}
	return diagnostics.Now().UTC()
}

func (diagnostics Diagnostics) setupSection(config Config, configErr error) DiagnoseSection {
	section := DiagnoseSection{Name: "setup"}
	if configErr != nil {
		section.State = DiagnoseStateFail
		section.Message = "agent.json is unreadable: " + configErr.Error()
		return section
	}
	failures := make([]string, 0, 3)
	for _, item := range checkP1Setup(config) {
		if !item.OK {
			failures = append(failures, item.Label+": "+item.Message)
		}
	}
	if len(failures) > 0 {
		section.State = DiagnoseStateFail
		section.Message = strings.Join(failures, "; ")
		return section
	}
	section.State = DiagnoseStateOK
	section.Message = "the backend path, the OTA root and the res path are ready"
	return section
}

func (diagnostics Diagnostics) toolchainSection(config Config, configErr error) DiagnoseSection {
	section := DiagnoseSection{Name: "toolchain"}
	if configErr != nil {
		section.State = DiagnoseStateFail
		section.Message = "agent.json is unreadable: " + configErr.Error()
		return section
	}
	report := DiagnoseToolchain(config.ToolchainPath, "")
	if problem := report.Problem(); problem != "" {
		section.State = DiagnoseStateFail
		section.Message = problem
		return section
	}
	section.State = DiagnoseStateOK
	section.Message = fmt.Sprintf("every tool answered (%s)", report.Mode)
	return section
}

func (diagnostics Diagnostics) databaseSection(ctx context.Context) DiagnoseSection {
	section := DiagnoseSection{Name: "database"}
	control := diagnostics.Database
	if control == nil {
		section.State = DiagnoseStateWarn
		section.Message = "the database control is not configured"
		return section
	}
	if !control.Managed() {
		section.State = DiagnoseStateWarn
		section.Message = "PostgreSQL is managed outside this tool"
		ping := control.Probe(ctx)
		if ping.SQL {
			section.Message += "; the backend DSN answered the SQL ping"
		} else if ping.Message != "" {
			section.Message += "; " + ping.Message
		}
		return section
	}
	status, err := control.Status(ctx)
	if err != nil {
		section.State = DiagnoseStateFail
		section.Message = diagnoseMessage(err)
		return section
	}
	if !status.Running {
		section.State = DiagnoseStateFail
		section.Message = "PostgreSQL is not running"
		if status.Detail != "" {
			section.Message += ": " + status.Detail
		}
		return section
	}
	if !status.Ping.SQL {
		section.State = DiagnoseStateWarn
		section.Message = "PostgreSQL is running, but the SQL ping did not answer"
		if status.Ping.Message != "" {
			section.Message += ": " + status.Ping.Message
		}
		return section
	}
	section.State = DiagnoseStateOK
	section.Message = "PostgreSQL is running and the backend DSN answered the SQL ping"
	return section
}

func (diagnostics Diagnostics) backendSection(ctx context.Context) DiagnoseSection {
	section := DiagnoseSection{Name: "backend"}
	if diagnostics.Backend == nil {
		section.State = DiagnoseStateWarn
		section.Message = "the backend process control is not configured"
		return section
	}
	status := diagnostics.Backend.Status()
	if !status.Running {
		section.State = DiagnoseStateWarn
		section.Message = "the backend process is not running"
		if status.State != "" {
			section.Message += " (" + status.State + ")"
		}
		return section
	}
	if diagnostics.Operator == nil {
		section.State = DiagnoseStateWarn
		section.Message = "the backend is running, but the operator API is not configured for a health probe"
		return section
	}
	version, err := diagnostics.Operator.Version(ctx)
	if err != nil {
		section.State = DiagnoseStateFail
		section.Message = "the backend is running, but the health probe failed: " + diagnoseMessage(err)
		return section
	}
	section.State = DiagnoseStateOK
	section.Message = fmt.Sprintf("the backend is running (pid %d) and /operator/v1/version answered (migration %d)", status.PID, version.Migration)
	return section
}

func (diagnostics Diagnostics) pingSection() DiagnoseSection {
	section := DiagnoseSection{Name: "pings"}
	if diagnostics.Pings == nil {
		section.State = DiagnoseStateWarn
		section.Message = "the ping sampler is not configured"
		return section
	}
	report := diagnostics.Pings.Read()
	failures := make([]string, 0, len(report.Targets))
	unmeasured := make([]string, 0, len(report.Targets))
	for _, target := range report.Targets {
		if len(target.Samples) == 0 {
			unmeasured = append(unmeasured, target.Label)
			continue
		}
		sample := target.Samples[len(target.Samples)-1]
		if sample.Milliseconds == nil {
			reason := sample.Error
			if reason == "" {
				reason = "no answer"
			}
			failures = append(failures, target.Label+": "+MaskString(reason))
		}
	}
	omissions := make([]string, 0, len(report.Omitted))
	for _, omission := range report.Omitted {
		omissions = append(omissions, omission.Reason)
	}
	if len(failures) > 0 {
		section.State = DiagnoseStateFail
		section.Message = "unreachable: " + strings.Join(failures, "; ")
		return section
	}
	if len(unmeasured) > 0 || len(omissions) > 0 {
		section.State = DiagnoseStateWarn
		parts := make([]string, 0, 2)
		if len(unmeasured) > 0 {
			parts = append(parts, "not measured yet: "+strings.Join(unmeasured, ", "))
		}
		if len(omissions) > 0 {
			parts = append(parts, strings.Join(omissions, "; "))
		}
		section.Message = strings.Join(parts, "; ")
		return section
	}
	section.State = DiagnoseStateOK
	section.Message = "every ping target answered"
	return section
}

func diskSection(root string, config Config, configErr error) DiagnoseSection {
	section := DiagnoseSection{Name: "disk"}
	paths := []struct {
		label string
		path  string
	}{{label: "agent root", path: root}}
	backupDirectory := ""
	if configErr == nil {
		backupDirectory = config.BackupDirectory(root)
	}
	if backupDirectory != "" {
		paths = append(paths, struct {
			label string
			path  string
		}{label: "snapshot folder", path: backupDirectory})
	}
	facts := make([]string, 0, len(paths))
	failed := false
	low := false
	for _, entry := range paths {
		free, err := DiskFree(entry.path)
		if err != nil {
			failed = true
			facts = append(facts, entry.label+" is unreadable")
			continue
		}
		if free < diagnoseLowDiskBytes {
			low = true
		}
		facts = append(facts, fmt.Sprintf("%s: %s free", entry.label, humanBytes(free)))
	}
	switch {
	case failed:
		section.State = DiagnoseStateFail
	case low || backupDirectory == "":
		section.State = DiagnoseStateWarn
	default:
		section.State = DiagnoseStateOK
	}
	if backupDirectory == "" && configErr == nil {
		facts = append(facts, "no snapshot folder is set")
	}
	section.Message = strings.Join(facts, "; ")
	return section
}

func diagnoseSeverity(state string) int {
	switch state {
	case DiagnoseStateFail:
		return 2
	case DiagnoseStateWarn:
		return 1
	default:
		return 0
	}
}

// diagnoseMessage names the agent's own refusal text for a report, never the
// code alone, and falls back to the error text of a plain failure.
func diagnoseMessage(err error) string {
	var refusal *Refusal
	if errors.As(err, &refusal) {
		return refusal.Message
	}
	return MaskString(err.Error())
}

// humanBytes renders a byte count for the diagnose message.
func humanBytes(bytes uint64) string {
	const (
		kib = uint64(1024)
		mib = kib * 1024
		gib = mib * 1024
		tib = gib * 1024
	)
	switch {
	case bytes >= tib:
		return fmt.Sprintf("%.1f TiB", float64(bytes)/float64(tib))
	case bytes >= gib:
		return fmt.Sprintf("%.1f GiB", float64(bytes)/float64(gib))
	case bytes >= mib:
		return fmt.Sprintf("%.1f MiB", float64(bytes)/float64(mib))
	case bytes >= kib:
		return fmt.Sprintf("%.1f KiB", float64(bytes)/float64(kib))
	default:
		return fmt.Sprintf("%d B", bytes)
	}
}
