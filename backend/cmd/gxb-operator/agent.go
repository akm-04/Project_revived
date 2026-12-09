package main

import (
	"context"
	"errors"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"gxb.local/backend/v2/internal/adapters/agentapi"
	"gxb.local/backend/v2/internal/adapters/operatorclient"
	"gxb.local/backend/v2/internal/adapters/otacorpus"
	"gxb.local/backend/v2/internal/adapters/pgtoolchain"
	"gxb.local/backend/v2/internal/adapters/processcontrol"
	appoperator "gxb.local/backend/v2/internal/application/operator"
	"gxb.local/backend/v2/internal/application/operatoragent"
	"gxb.local/backend/v2/internal/application/operatormedia"
	"gxb.local/backend/v2/internal/content/combatcorpus"
)

func runAgent(root string, args []string) error {
	if len(args) != 0 {
		return errors.New("agent takes no arguments besides --root")
	}
	config, err := operatoragent.LoadConfig(root)
	if err != nil {
		return err
	}
	logsDirectory := filepath.Join(root, operatoragent.LogsDirectoryName)
	operationsDirectory := filepath.Join(root, operatoragent.OperationsDirectory)
	backupDirectory := config.BackupDirectory(root)
	directories := []string{logsDirectory, operationsDirectory}
	if backupDirectory != "" {
		directories = append(directories, backupDirectory)
	}
	for _, directory := range directories {
		if err := os.MkdirAll(directory, 0o700); err != nil {
			return err
		}
	}
	logWriter := operatoragent.NewDatedLogWriter(logsDirectory, operatoragent.ToolLogPrefix, time.Now)
	defer logWriter.Close()
	toolLog := operatoragent.NewToolLog(logWriter, time.Now)
	setupReport := operatoragent.CheckSetup(root)
	setupOutcome := "incomplete"
	if setupReport.Ready {
		setupOutcome = "ok"
	}
	toolLog.Write("setup", "check", setupOutcome, map[string]any{"items": setupReport.Items})
	terminalService := operatoragent.NewTerminalService(toolLog, time.Now)
	if executable, err := os.Executable(); err == nil {
		terminalService.Environment = operatoragent.TerminalEnvironmentWithCLI(os.Environ(), filepath.Dir(executable), root)
		terminalService.CommandPath = executable
	}
	defer terminalService.Shutdown()
	operations := operatoragent.NewOperations(operationsDirectory, toolLog, time.Now)
	if err := operations.Recover(); err != nil {
		return err
	}
	tokens := &operatoragent.TokenHolder{}
	mediaPath := operatormedia.MediaPath(root, config.MediaPath)
	backend := processcontrol.New(processcontrol.Options{
		Binary:          config.Backend.Binary,
		EnvFile:         config.Backend.EnvFile,
		OperatorAddr:    config.Backend.OperatorAddr,
		OTARoot:         config.OTARoot,
		Root:            root,
		LogsDirectory:   logsDirectory,
		ReadyTimeout:    config.Backend.ReadyTimeout(),
		StopGrace:       config.Backend.StopGrace(),
		NoticeMediaRoot: mediaPath,
	})
	operator := operatorclient.New(config.Backend.OperatorAddr, tokens)
	logService := &operatoragent.LogService{
		Directory:       logsDirectory,
		DatabaseLogPath: config.DatabaseLogPath(root),
		Operator:        operator,
		Now:             time.Now,
	}
	backendGuard := &operatoragent.BackendGuard{}
	backupTools, toolsErr := pgtoolchain.Resolve(config.ToolchainPath)
	var tools operatoragent.DatabaseTools
	if toolsErr == nil {
		tools = backupTools
	}
	backupInterval := config.BackupInterval()
	backup := &operatoragent.BackupService{
		Directory:       backupDirectory,
		Root:            root,
		Keep:            config.BackupKeepValue(),
		Schedule:        &backupInterval,
		EnvironmentFile: config.Backend.EnvFile,
		Tools:           tools,
		ToolsError:      toolsErr,
		Operator:        operator,
		Backend:         backend,
		Tokens:          tokens,
		Operations:      operations,
		Guard:           backendGuard,
		Log:             toolLog,
		Journal:         operator,
		Now:             time.Now,
		ConfigRoot:      root,
	}
	// Run recovery even without tools: a pending journal must fail closed
	// rather than let a new restore overwrite it (A-222).
	if err := backup.RecoverRestore(context.Background()); err != nil {
		toolLog.Write("backup", "recover", "failed", map[string]any{"error": err.Error()})
	}
	corpus, err := combatcorpus.Load()
	if err != nil {
		return err
	}
	buildOperation := operatoragent.Build{Root: root, Operator: operator, Operations: operations, Corpus: otacorpus.Source{Corpus: corpus}}
	settings := &operatoragent.SettingsService{Root: root, OTARoot: config.OTARoot, MediaPath: mediaPath}
	pings := operatoragent.NewPingSampler(operatoragent.PingPlan{
		Config: config,
		ServerURL: func() (string, string) {
			values, err := settings.Values()
			if err != nil {
				return "", ""
			}
			return values.ServerURL, values.ServerURLSource
		},
		PublicURLs: func() operatoragent.PublicURLs {
			values, err := settings.Values()
			if err != nil {
				return config.PublicURLs
			}
			return values.PublicURLs
		},
	}, time.Now)
	databaseControl := &operatoragent.DatabaseControl{
		Config:          config.Database,
		Root:            root,
		LogPath:         config.DatabaseLogPath(root),
		EnvironmentFile: config.Backend.EnvFile,
		ToolchainPath:   config.ToolchainPath,
		Backend:         backend,
		Tools:           tools,
		Log:             toolLog,
		Now:             time.Now,
	}
	publicEngineURL, _ := operatoragent.ReadEnvValue(config.Backend.EnvFile, operatoragent.PublicEngineURLKey)
	// G35: resolve the URL the backend actually uses, not only the env file
	// entry, so an uploaded picture works whenever the server has a public URL.
	media := &operatormedia.Service{MediaPath: mediaPath, PublicEngineURL: publicEngineURL, PublicURL: func() string {
		values, err := settings.Values()
		if err != nil {
			return ""
		}
		return values.ServerURL
	}}
	diagnostics := &operatoragent.Diagnostics{
		Root:     root,
		Database: databaseControl,
		Backend:  backend,
		Operator: operator,
		Pings:    pings,
		Now:      time.Now,
	}
	moduleCatalog := operatoragent.ModuleCatalog{Backend: operator, Local: []appoperator.Module{operatoragent.ServerModule(), operatoragent.AgentOTAModule(), operatoragent.AgentSettingsModule(), operatoragent.AgentAPKModule(), operatoragent.DashboardModule(), operatoragent.BackupModule(), operatoragent.AgentLogsModule(), operatoragent.DatabaseModule()}}
	dashboard := operatoragent.Dashboard{
		Backend:    backend,
		Operator:   operator,
		Version:    operator,
		PublicURLs: config.PublicURLs,
		Settings:   settings,
		Backups:    backup,
		Setup:      func() operatoragent.SetupReport { return operatoragent.CheckSetup(root) },
		Now:        time.Now,
	}
	handler := agentapi.Handler{
		Credentials: operatoragent.NewCredentials(root),
		Sessions:    operatoragent.NewSessions(time.Now),
		Backend:     backend,
		Operator:    operator,
		Maintenance: operatoragent.Maintenance{Backend: backend, Operator: operator, Tokens: tokens, Operations: operations, Guard: backendGuard, Root: root, Database: databaseControl},
		Backup:      backup,
		Operations:  operations,
		Build:       buildOperation,
		APKBuild:    operatoragent.APKBuild{Root: root, Operations: operations},
		Modules:     moduleCatalog,
		Dashboard:   dashboard,
		ToolLog:     toolLog,
		Logs:        logService,
		Settings:    settings,
		Paths:       &operatoragent.PathsService{Root: root, Backend: backend},
		Files:       &operatoragent.FileBrowser{Root: root},
		Pings:       pings,
		Database:    databaseControl,
		Diagnose:    diagnostics,
		Media:       media,
		OTARoot:     config.OTARoot,
		Listen:      config.Listen,
		Terminal:    terminalService,
	}
	listener, err := net.Listen("tcp", config.Listen)
	if err != nil {
		return err
	}
	server := &http.Server{Handler: handler, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 5 * time.Minute, WriteTimeout: 30 * time.Minute, IdleTimeout: time.Minute}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	go operatoragent.RunLogRetention(ctx, logsDirectory, config.ToolLogRetentionDays(), time.Now, time.Hour)
	go operatoragent.RunBackupSchedule(ctx, backup)
	go pings.Run(ctx)
	toolLog.Write("agent", "start", "ok", map[string]any{"listen": config.Listen})
	if err := agentapi.Serve(ctx, server, listener, backend, operations, toolLog); err != nil {
		return err
	}
	toolLog.Write("agent", "stop", "ok", nil)
	return nil
}
