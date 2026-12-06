package operatoragent

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"gxb.local/backend/v2/internal/foundation/toolchain"
)

// toolVersionTimeout bounds one tool's version command, so a hung executable
// never holds the agent start or a build gate.
const toolVersionTimeout = 5 * time.Second

var (
	goVersionPattern   = regexp.MustCompile(`go(\d+)\.(\d+)(?:\.(\d+))?`)
	goDirectivePattern = regexp.MustCompile(`^(\d+)\.(\d+)(?:\.(\d+))?$`)
)

// ToolStatus is one tool the P2 diagnostic looked for: where it was found, its
// reported version and the problem that makes the toolchain not ready.
type ToolStatus struct {
	Name    string `json:"name"`
	Path    string `json:"path,omitempty"`
	Version string `json:"version,omitempty"`
	Problem string `json:"problem,omitempty"`
}

// ToolchainReport is the P2 diagnostic: the same code runs for the portable
// tools folder and for system-wide tools, and Mode names which is in use.
type ToolchainReport struct {
	Mode  string       `json:"mode"`
	Tools []ToolStatus `json:"tools"`
	Ready bool         `json:"ready"`
}

// DiagnoseToolchain resolves go and the PostgreSQL client tools, reports each
// one's version and, when sourceDirectory names a Go source tree, refuses a go
// older than its go.mod directive.
func DiagnoseToolchain(toolchainPath, sourceDirectory string) ToolchainReport {
	mode := "system-wide (PATH)"
	if toolchainPath != "" {
		mode = "portable tools folder " + toolchainPath
	}
	report := ToolchainReport{Mode: mode, Tools: make([]ToolStatus, 0, 4)}
	report.Tools = append(report.Tools, diagnoseGo(toolchainPath, sourceDirectory))
	for _, name := range []string{toolchain.DumpExecutable, toolchain.RestoreExecutable, toolchain.SQLExecutable} {
		report.Tools = append(report.Tools, diagnosePostgresTool(toolchainPath, name))
	}
	report.Ready = report.Problem() == ""
	return report
}

// Problem names every failing tool and the mode in use, or returns "" when the
// toolchain is ready.
func (report ToolchainReport) Problem() string {
	problems := make([]string, 0, len(report.Tools))
	for _, tool := range report.Tools {
		if tool.Problem != "" {
			problems = append(problems, tool.Name+": "+tool.Problem)
		}
	}
	if len(problems) == 0 {
		return ""
	}
	return strings.Join(problems, "; ") + " (" + report.Mode + ")"
}

func diagnoseGo(toolchainPath, sourceDirectory string) ToolStatus {
	tool := ToolStatus{Name: "go"}
	path, err := resolveGoExecutable(toolchainPath)
	if err != nil {
		tool.Problem = err.Error()
		return tool
	}
	tool.Path = path
	version, problem := toolVersion(path, "version")
	if problem != "" {
		tool.Problem = problem
		return tool
	}
	tool.Version = version
	directive, known := goModDirective(sourceDirectory)
	if !known {
		return tool
	}
	tool.Problem = compareGoVersions(version, directive)
	return tool
}

func diagnosePostgresTool(toolchainPath, name string) ToolStatus {
	tool := ToolStatus{Name: name}
	path, err := toolchain.Locate(toolchainPath, name)
	if err != nil {
		tool.Problem = err.Error()
		return tool
	}
	tool.Path = path
	version, problem := toolVersion(path, "--version")
	if problem != "" {
		tool.Problem = problem
		return tool
	}
	tool.Version = version
	return tool
}

func toolVersion(path string, arguments ...string) (string, string) {
	ctx, cancel := context.WithTimeout(context.Background(), toolVersionTimeout)
	defer cancel()
	output, err := exec.CommandContext(ctx, path, arguments...).CombinedOutput()
	text := strings.TrimSpace(string(output))
	if err != nil {
		if ctx.Err() == context.DeadlineExceeded {
			return "", "the version check timed out"
		}
		if text != "" {
			return "", "the version check failed: " + firstLine(text)
		}
		return "", "the version check failed"
	}
	if text == "" {
		return "", "the version check printed nothing"
	}
	return firstLine(text), ""
}

func firstLine(text string) string {
	line, _, _ := strings.Cut(text, "\n")
	return strings.TrimSpace(line)
}

// goModDirective reads the go directive of the source tree the agent builds
// from; an unknown or missing source reports no directive.
func goModDirective(directory string) (string, bool) {
	if directory == "" {
		return "", false
	}
	contents, err := os.ReadFile(filepath.Join(directory, "go.mod"))
	if err != nil {
		return "", false
	}
	for _, line := range strings.Split(string(contents), "\n") {
		fields := strings.Fields(strings.TrimSpace(line))
		if len(fields) == 2 && fields[0] == "go" {
			return fields[1], true
		}
	}
	return "", false
}

func compareGoVersions(reported, directive string) string {
	found := goVersionPattern.FindStringSubmatch(reported)
	if found == nil {
		return fmt.Sprintf("the go version %q cannot be read", reported)
	}
	required := goDirectivePattern.FindStringSubmatch(directive)
	if required == nil {
		return ""
	}
	foundParts := versionParts(found[1:])
	requiredParts := versionParts(required[1:])
	for index := range requiredParts {
		if foundParts[index] == requiredParts[index] {
			continue
		}
		if foundParts[index] < requiredParts[index] {
			return fmt.Sprintf("go %s is older than go.mod requires go %s", reported, directive)
		}
		return ""
	}
	return ""
}

func versionParts(groups []string) [3]int {
	parts := [3]int{}
	for index := 0; index < len(groups) && index < len(parts); index++ {
		parts[index], _ = strconv.Atoi(groups[index])
	}
	return parts
}
