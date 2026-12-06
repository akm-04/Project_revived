package operatoragent

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
)

const (
	// PlayerDataBinaryEnvironment names the gxb-player-data executable when it
	// is not on PATH or beside the agent.
	PlayerDataBinaryEnvironment = "GXB_PLAYER_DATA_BINARY"
	// PlayerDataRootEnvironment is the backend root holding the generated
	// player restore plan.
	PlayerDataRootEnvironment = "GXB_PLAYER_DATA_ROOT"

	playerDataPlanRelativePath = "docs/data/PLAYER_RESTORE_PLAN.json"
	playerExportsDirectoryName = "player_exports"
	// playerDataRefusalExitCode is the tool's own refusal answer.
	playerDataRefusalExitCode = 3
)

// PlayerDataTool runs the gxb-player-data export and restore modes for one
// player. The agent never opens the database itself (I11A_ARCHITECTURE_V1
// section 1), so this child process is its only path to a player's rows.
type PlayerDataTool interface {
	ExportPlayer(ctx context.Context, planPath, dsn string, playerID int64, destination string) error
	RestorePlayer(ctx context.Context, planPath, dsn string, playerID int64, source string) error
}

// PlayerDataExecutable is the gxb-player-data child process.
type PlayerDataExecutable struct {
	Path        string
	Environment []string
}

// ExportPlayer writes one player's export document to destination.
func (tool PlayerDataExecutable) ExportPlayer(ctx context.Context, planPath, dsn string, playerID int64, destination string) error {
	return tool.run(ctx, dsn, "-mode", "export", "-plan", planPath, "-player", strconv.FormatInt(playerID, 10), "-out", destination)
}

// RestorePlayer applies one export document to the player.
func (tool PlayerDataExecutable) RestorePlayer(ctx context.Context, planPath, dsn string, playerID int64, source string) error {
	return tool.run(ctx, dsn, "-mode", "restore", "-plan", planPath, "-player", strconv.FormatInt(playerID, 10), "-in", source)
}

// PlayerDataExitError is a child exit that is not a clean success. The tool
// answers its own refusals with exit code 3.
type PlayerDataExitError struct {
	ExitCode int
	Output   string
}

func (err *PlayerDataExitError) Error() string {
	if err.Output == "" {
		return "gxb-player-data exited with status " + strconv.Itoa(err.ExitCode)
	}
	return "gxb-player-data exited with status " + strconv.Itoa(err.ExitCode) + ": " + err.Output
}

func (tool PlayerDataExecutable) run(ctx context.Context, dsn string, arguments ...string) error {
	if tool.Path == "" {
		return errors.New("gxb-player-data was not found")
	}
	command := exec.CommandContext(ctx, tool.Path, arguments...)
	environment := make([]string, 0, len(tool.Environment)+1)
	for _, value := range tool.Environment {
		if strings.HasPrefix(value, PostgresDSNVariable+"=") {
			continue
		}
		environment = append(environment, value)
	}
	environment = append(environment, PostgresDSNVariable+"="+dsn)
	command.Env = environment
	var stderr bytes.Buffer
	command.Stderr = &stderr
	if err := command.Run(); err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			return &PlayerDataExitError{ExitCode: exit.ExitCode(), Output: strings.TrimSpace(stderr.String())}
		}
		return err
	}
	return nil
}

// ResolvePlayerDataBinary finds gxb-player-data: the configured path, the
// environment, PATH, then the agent's own folder.
func ResolvePlayerDataBinary(configured string) (string, error) {
	for _, candidate := range []string{configured, os.Getenv(PlayerDataBinaryEnvironment)} {
		if trimmed := strings.TrimSpace(candidate); trimmed != "" {
			return trimmed, nil
		}
	}
	if path, err := exec.LookPath("gxb-player-data"); err == nil {
		return path, nil
	}
	executable, err := os.Executable()
	if err != nil {
		return "", err
	}
	candidate := filepath.Join(filepath.Dir(executable), "gxb-player-data")
	if info, err := os.Stat(candidate); err == nil && !info.IsDir() {
		return candidate, nil
	}
	return "", fmt.Errorf("gxb-player-data was not found; set %s", PlayerDataBinaryEnvironment)
}

// playerData resolves the tool the player restore runs.
func (service *BackupService) playerData() (PlayerDataTool, error) {
	if service.PlayerData != nil {
		return service.PlayerData, nil
	}
	path, err := ResolvePlayerDataBinary(service.PlayerDataBinary)
	if err != nil {
		return nil, Refuse(CodeBackupToolsMissing, err.Error())
	}
	environment := os.Environ()
	if root := service.profileMediaRoot(); root != "" && os.Getenv("GXB_PROFILE_MEDIA_ROOT") == "" {
		environment = append(environment, "GXB_PROFILE_MEDIA_ROOT="+root)
	}
	return PlayerDataExecutable{Path: path, Environment: environment}, nil
}

// profileMediaRoot reads the profile media root the player restore needs to
// verify referenced blobs; the backend env file is the deployment's own source.
func (service *BackupService) profileMediaRoot() string {
	if value := os.Getenv("GXB_PROFILE_MEDIA_ROOT"); value != "" {
		return value
	}
	if service.EnvironmentFile == "" {
		return ""
	}
	value, err := ReadEnvValue(service.EnvironmentFile, "GXB_PROFILE_MEDIA_ROOT")
	if err != nil {
		return ""
	}
	return strings.TrimSpace(value)
}

// playerDataRoot resolves the backend root holding the restore plan: the
// configured value, the agent environment, then the backend env file.
func (service *BackupService) playerDataRoot() string {
	if service.PlayerDataRoot != "" {
		return service.PlayerDataRoot
	}
	if value := strings.TrimSpace(os.Getenv(PlayerDataRootEnvironment)); value != "" {
		return value
	}
	if service.EnvironmentFile == "" {
		return ""
	}
	value, err := ReadEnvValue(service.EnvironmentFile, PlayerDataRootEnvironment)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(value)
}

// playerDataPlanPath resolves the generated restore plan the tool consumes.
func (service *BackupService) playerDataPlanPath() (string, error) {
	root := service.playerDataRoot()
	if root == "" {
		return "", Refuse(CodeBackupToolsMissing, "the player restore plan root is not configured; set "+PlayerDataRootEnvironment)
	}
	path := filepath.Join(root, filepath.FromSlash(playerDataPlanRelativePath))
	if !isRegularFile(path) {
		return "", Refuse(CodeBackupToolsMissing, "the player restore plan is missing at "+path)
	}
	return path, nil
}
