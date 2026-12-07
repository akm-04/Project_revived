package operatoragent

import (
	"context"
	"errors"
	"net"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// PgCtlExecutable is the PostgreSQL control program the managed database uses.
const PgCtlExecutable = "pg_ctl"

const (
	databaseStartTimeoutSeconds = 60
	// databaseStatusNotRunningExit is pg_ctl status's documented "no server
	// running" exit code; every other non-zero exit is a real failure.
	databaseStatusNotRunningExit = 3
	databaseProbeTimeout         = 10 * time.Second
	databaseSQLProbeStatement    = "SELECT 1"
)

// DatabasePing is the S2 TCP/SQL reachability probe of the backend DSN. Only
// host:port is reported; credentials never leave the DSN.
type DatabasePing struct {
	Address string `json:"address,omitempty"`
	TCP     bool   `json:"tcp"`
	SQL     bool   `json:"sql"`
	Message string `json:"message,omitempty"`
}

// DatabaseStatus is database.status and the diagnose database section.
type DatabaseStatus struct {
	Managed bool         `json:"managed"`
	Running bool         `json:"running"`
	DataDir string       `json:"data_dir,omitempty"`
	PgCtl   string       `json:"pg_ctl,omitempty"`
	LogPath string       `json:"log_path,omitempty"`
	Detail  string       `json:"detail,omitempty"`
	Ping    DatabasePing `json:"ping"`
}

// DatabaseControl runs the local PostgreSQL service through pg_ctl (S2/S4).
// agent.json's database block is the opt-in: without it every action refuses
// with AGENT_DATABASE_UNMANAGED, because the database is managed outside the
// tool. It never opens a database connection itself: the SQL ping is the
// existing psql tool from the pg toolchain.
type DatabaseControl struct {
	Config *DatabaseConfig
	// Root is the agent root; the default -l log lives under its logs folder.
	Root string
	// LogPath is the resolved database log file (config.DatabaseLogPath).
	LogPath         string
	EnvironmentFile string
	ToolchainPath   string
	Backend         BackendControl
	Tools           DatabaseTools
	Log             *ToolLog
	// LookupEnvironment reads the agent process environment; nil means
	// os.Getenv. Tests set it so a real DSN in the environment cannot leak in.
	LookupEnvironment func(string) string
	Now               func() time.Time
}

// Managed reports whether agent.json opted the database into tool control.
func (control *DatabaseControl) Managed() bool {
	return control != nil && control.Config != nil && control.Config.DataDir != ""
}

// Status reports the pg_ctl state and then probes the backend DSN.
func (control *DatabaseControl) Status(ctx context.Context) (DatabaseStatus, error) {
	if err := control.requireManaged(); err != nil {
		return DatabaseStatus{}, err
	}
	pgCtl, err := control.pgCtlPath()
	if err != nil {
		return DatabaseStatus{}, err
	}
	status := DatabaseStatus{
		Managed: true,
		DataDir: control.Config.DataDir,
		PgCtl:   pgCtl,
		LogPath: control.logPath(),
	}
	started := control.now()
	output, running, err := control.statusRunning(ctx, pgCtl)
	outcome := "ok"
	if err != nil {
		outcome = "failed"
	} else if !running {
		outcome = "stopped"
	}
	control.logAction("status", outcome, started, map[string]any{
		"pg_ctl":   pgCtl,
		"data_dir": control.Config.DataDir,
		"running":  running,
	})
	if err != nil {
		return status, err
	}
	status.Running = running
	status.Detail = firstLine(output)
	status.Ping = control.probe(ctx)
	return status, nil
}

// Start runs pg_ctl start -w and returns the resulting status with the ping.
func (control *DatabaseControl) Start(ctx context.Context) (DatabaseStatus, error) {
	if err := control.requireManaged(); err != nil {
		return DatabaseStatus{}, err
	}
	if err := control.ensureLogDirectory(); err != nil {
		return DatabaseStatus{}, err
	}
	pgCtl, err := control.pgCtlPath()
	if err != nil {
		return DatabaseStatus{}, err
	}
	started := control.now()
	output, runErr := control.run(ctx, pgCtl, "start", "-D", control.Config.DataDir, "-l", control.logPath(), "-w", "-t", strconv.Itoa(databaseStartTimeoutSeconds))
	control.logAction("start", outcomeWordFor(runErr), started, map[string]any{
		"pg_ctl":   pgCtl,
		"data_dir": control.Config.DataDir,
		"log_path": control.logPath(),
	})
	if runErr != nil {
		return DatabaseStatus{}, Refuse(CodeDatabaseFailed, "pg_ctl start failed: "+MaskString(commandFailureText(output, runErr)))
	}
	return DatabaseStatus{
		Managed: true,
		Running: true,
		DataDir: control.Config.DataDir,
		PgCtl:   pgCtl,
		LogPath: control.logPath(),
		Detail:  firstLine(output),
		Ping:    control.probe(ctx),
	}, nil
}

// Stop runs pg_ctl stop -m fast; a running backend refuses the stop unless the
// operator forces it, because the backend would lose its database.
func (control *DatabaseControl) Stop(ctx context.Context, force bool) error {
	if err := control.requireManaged(); err != nil {
		return err
	}
	if !force && control.Backend != nil && control.Backend.Status().Running {
		return Refuse(CodeDatabaseBackendRunning, "the backend is running, so the database was not stopped; stop the backend first or force the stop")
	}
	pgCtl, err := control.pgCtlPath()
	if err != nil {
		return err
	}
	started := control.now()
	output, runErr := control.run(ctx, pgCtl, "stop", "-D", control.Config.DataDir, "-m", "fast", "-w")
	control.logAction("stop", outcomeWordFor(runErr), started, map[string]any{
		"pg_ctl":   pgCtl,
		"data_dir": control.Config.DataDir,
		"forced":   force,
	})
	if runErr != nil {
		return Refuse(CodeDatabaseFailed, "pg_ctl stop failed: "+MaskString(commandFailureText(output, runErr)))
	}
	return nil
}

// Restart runs pg_ctl restart -m fast; server.restart_all calls it after the
// backend stopped.
func (control *DatabaseControl) Restart(ctx context.Context) error {
	if err := control.requireManaged(); err != nil {
		return err
	}
	if err := control.ensureLogDirectory(); err != nil {
		return err
	}
	pgCtl, err := control.pgCtlPath()
	if err != nil {
		return err
	}
	started := control.now()
	output, runErr := control.run(ctx, pgCtl, "restart", "-D", control.Config.DataDir, "-l", control.logPath(), "-m", "fast", "-w", "-t", strconv.Itoa(databaseStartTimeoutSeconds))
	control.logAction("restart", outcomeWordFor(runErr), started, map[string]any{
		"pg_ctl":   pgCtl,
		"data_dir": control.Config.DataDir,
		"log_path": control.logPath(),
	})
	if runErr != nil {
		return Refuse(CodeDatabaseFailed, "pg_ctl restart failed: "+MaskString(commandFailureText(output, runErr)))
	}
	return nil
}

// Probe answers the DSN's TCP and SQL reachability without pg_ctl, so the
// diagnose report still checks a database the tool does not manage.
func (control *DatabaseControl) Probe(ctx context.Context) DatabasePing {
	return control.probe(ctx)
}

func (control *DatabaseControl) requireManaged() error {
	if !control.Managed() {
		return Refuse(CodeDatabaseUnmanaged, "PostgreSQL is managed outside this tool: agent.json has no database block")
	}
	return nil
}

func (control *DatabaseControl) now() time.Time {
	if control.Now == nil {
		return time.Now()
	}
	return control.Now()
}

func (control *DatabaseControl) logPath() string {
	if control.LogPath != "" {
		return control.LogPath
	}
	return filepath.Join(control.Root, LogsDirectoryName, DatabaseLogFileName)
}

func (control *DatabaseControl) ensureLogDirectory() error {
	if err := os.MkdirAll(filepath.Dir(control.logPath()), 0o700); err != nil {
		return Temporarily(CodeDatabaseFailed, "the database log folder cannot be created: "+err.Error())
	}
	return nil
}

// pgCtlPath resolves the configured pg_ctl, then <toolchain_path>/bin/pg_ctl,
// then PATH.
func (control *DatabaseControl) pgCtlPath() (string, error) {
	if control.Config != nil && control.Config.PgCtl != "" {
		return control.Config.PgCtl, nil
	}
	if control.ToolchainPath != "" {
		candidate := filepath.Join(control.ToolchainPath, "bin", PgCtlExecutable)
		if isRegularFile(candidate) {
			return candidate, nil
		}
	}
	path, err := exec.LookPath(PgCtlExecutable)
	if err != nil {
		return "", Refuse(CodeDatabaseFailed, PgCtlExecutable+" is not in <toolchain_path>/bin or on PATH")
	}
	return path, nil
}

func (control *DatabaseControl) statusRunning(ctx context.Context, pgCtl string) (string, bool, error) {
	command := exec.CommandContext(ctx, pgCtl, "status", "-D", control.Config.DataDir)
	output, err := command.CombinedOutput()
	text := strings.TrimSpace(string(output))
	if err == nil {
		return text, true, nil
	}
	var exitError *exec.ExitError
	if errors.As(err, &exitError) && exitError.ExitCode() == databaseStatusNotRunningExit {
		return text, false, nil
	}
	return text, false, Refuse(CodeDatabaseFailed, "pg_ctl status failed: "+MaskString(commandFailureText(text, err)))
}

func (control *DatabaseControl) run(ctx context.Context, pgCtl string, arguments ...string) (string, error) {
	output, err := exec.CommandContext(ctx, pgCtl, arguments...).CombinedOutput()
	return strings.TrimSpace(string(output)), err
}

func (control *DatabaseControl) probe(ctx context.Context) DatabasePing {
	ping := DatabasePing{}
	dsn, err := control.dsn()
	if err != nil {
		ping.Message = "the backend DSN is not available, so no TCP or SQL ping ran"
		return ping
	}
	reasons := make([]string, 0, 2)
	if address, known := dsnAddress(dsn); known {
		ping.Address = address
		connection, dialErr := net.DialTimeout("tcp", address, databaseProbeTimeout)
		if dialErr != nil {
			reasons = append(reasons, "TCP "+address+" did not answer")
		} else {
			_ = connection.Close()
			ping.TCP = true
		}
	}
	if control.Tools == nil {
		reasons = append(reasons, "the pg toolchain is unavailable, so the SQL ping was skipped")
	} else {
		probeContext, cancel := context.WithTimeout(ctx, databaseProbeTimeout)
		_, queryErr := control.Tools.Query(probeContext, dsn, databaseSQLProbeStatement)
		cancel()
		if queryErr != nil {
			reasons = append(reasons, "the SQL ping failed: "+MaskString(firstLine(queryErr.Error())))
		} else {
			ping.SQL = true
		}
	}
	ping.Message = strings.Join(reasons, "; ")
	return ping
}

func (control *DatabaseControl) dsn() (string, error) {
	lookup := control.LookupEnvironment
	if lookup == nil {
		lookup = os.Getenv
	}
	return readDatabaseDSN(control.EnvironmentFile, lookup)
}

func (control *DatabaseControl) logAction(step, outcome string, startedAt time.Time, detail map[string]any) {
	if control.Log == nil {
		return
	}
	detail["duration_ms"] = control.now().Sub(startedAt).Milliseconds()
	control.Log.Write("database", step, outcome, detail)
}

func outcomeWordFor(err error) string {
	if err != nil {
		return "failed"
	}
	return "ok"
}

func commandFailureText(output string, err error) string {
	if line := firstLine(output); line != "" {
		return line
	}
	return err.Error()
}

// dsnAddress resolves only the TCP host:port of a DSN; a Unix-socket DSN has
// no TCP target. Credentials and the database name are never returned.
func dsnAddress(dsn string) (string, bool) {
	if strings.Contains(dsn, "://") {
		parsed, err := url.Parse(dsn)
		if err != nil || parsed.Hostname() == "" {
			return "", false
		}
		port := parsed.Port()
		if port == "" {
			port = "5432"
		}
		return net.JoinHostPort(parsed.Hostname(), port), true
	}
	host, port := "", ""
	for _, field := range strings.Fields(dsn) {
		key, value, found := strings.Cut(field, "=")
		if !found {
			continue
		}
		value = strings.Trim(value, "'\"")
		switch key {
		case "host":
			host = value
		case "port":
			port = value
		}
	}
	if host == "" || strings.HasPrefix(host, "/") {
		return "", false
	}
	if comma := strings.IndexByte(host, ','); comma >= 0 {
		host = host[:comma]
	}
	if port == "" {
		port = "5432"
	}
	return net.JoinHostPort(host, port), true
}
