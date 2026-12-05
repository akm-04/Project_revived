package operatoragent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"gxb.local/backend/v2/internal/application/events/runbuilder"
	"gxb.local/backend/v2/internal/application/operator"
	"gxb.local/backend/v2/internal/application/operatormedia"
	apprelease "gxb.local/backend/v2/internal/application/otarelease"
	"gxb.local/backend/v2/internal/domain/events/skinrun"
	domain "gxb.local/backend/v2/internal/domain/otarelease"
)

// stagedRunOverlay is one materialised run: two overlay trees plus the stamp
// the release manifest records.
type stagedRunOverlay struct {
	CodeDir   string
	AssetsDir string
	Stamp     domain.RunStamp
	Cleanup   func()
}

// materializeRunOverlay loads one staged run, recompiles it, reads the exact
// art it pinned and writes the code and assets overlay trees otabuild layers
// over its package. The run overlay itself is never written to the res tree or
// the asset repository.
func (build Build) materializeRunOverlay(ctx context.Context, config Config, runID int64) (*stagedRunOverlay, error) {
	if build.Operator == nil {
		return nil, Refuse(CodeBuildConfig, "the agent operator client is not configured")
	}
	token, err := NewToken()
	if err != nil {
		return nil, err
	}
	payload, err := json.Marshal(map[string]any{"run_id": runID})
	if err != nil {
		return nil, err
	}
	response, err := build.Operator.Command(ctx, OperatorRequest{
		Name: "events.run.show",
		Envelope: operator.Envelope{
			Principal: "root", Role: operator.RoleRoot, Scope: "global",
			Reason: "read the staged skin-event run for ota build", SemanticKey: "events-run-show-" + token,
		},
		Payload: payload,
	})
	if err != nil {
		return nil, err
	}
	if response.Status != 200 {
		return nil, Refuse(CodeBuildInputInvalid, fmt.Sprintf("events.run.show %d: %s", runID, refusalMessage(response.Body)))
	}
	var reply struct {
		State  string             `json:"state"`
		Result runbuilder.RunView `json:"result"`
	}
	if err := json.Unmarshal(response.Body, &reply); err != nil {
		return nil, Refuse(CodeBuildInputInvalid, "the staged run reply is unreadable: "+err.Error())
	}
	if reply.State != "APPLIED" || reply.Result.RunID != runID {
		return nil, Refuse(CodeBuildInputInvalid, fmt.Sprintf("events.run.show %d did not return the staged run", runID))
	}
	definition := reply.Result.Definition
	compiled, err := skinrun.CompileStored(definition)
	if err != nil {
		return nil, Refuse(CodeBuildInputInvalid, err.Error())
	}
	template, err := skinrun.TemplateOf(definition.Template)
	if err != nil {
		return nil, Refuse(CodeBuildInputInvalid, err.Error())
	}
	var overlay runbuilder.Overlay
	if template.CodeOnly {
		overlay, err = runbuilder.Materialize(runbuilder.OverlayInput{Template: template, Definition: definition, Compiled: compiled})
	} else {
		overlay, err = buildFullRunOverlay(build, config, definition, compiled, template)
	}
	if err != nil {
		if refusal, ok := err.(*Refusal); ok {
			return nil, refusal
		}
		return nil, Refuse(CodeBuildInputInvalid, err.Error())
	}
	if err := os.MkdirAll(filepath.Join(config.OTARoot, "staging"), 0o755); err != nil {
		return nil, Refuse(CodeBuildConfig, "the staging folder: "+err.Error())
	}
	directory, err := os.MkdirTemp(filepath.Join(config.OTARoot, "staging"), "run-*")
	if err != nil {
		return nil, Refuse(CodeBuildConfig, "the run overlay folder: "+err.Error())
	}
	cleanup := func() { _ = os.RemoveAll(directory) }
	codeDirectory := filepath.Join(directory, "code")
	if err := writeOverlayFiles(codeDirectory, overlay.Code); err != nil {
		cleanup()
		return nil, Refuse(CodeBuildInputInvalid, err.Error())
	}
	assetsDirectory := ""
	if len(overlay.Assets) > 0 {
		assetsDirectory = filepath.Join(directory, "assets")
		if err := writeOverlayFiles(assetsDirectory, overlay.Assets); err != nil {
			cleanup()
			return nil, Refuse(CodeBuildInputInvalid, err.Error())
		}
	}
	stamp := domain.RunStamp{RunID: reply.Result.RunID, SHA256: reply.Result.SHA256}
	if err := stamp.Validate(); err != nil {
		cleanup()
		return nil, Refuse(CodeBuildInputInvalid, err.Error())
	}
	return &stagedRunOverlay{CodeDir: codeDirectory, AssetsDir: assetsDirectory, Stamp: stamp, Cleanup: cleanup}, nil
}

// buildFullRunOverlay reads the pinned art and the 1149 atlas and materialises
// the templates that need an assets lane.
func buildFullRunOverlay(build Build, config Config, definition skinrun.Definition, compiled skinrun.Compiled, template skinrun.Template) (runbuilder.Overlay, error) {
	settings, err := apprelease.SettingsFile{Root: config.OTARoot}.Load()
	if err != nil {
		return runbuilder.Overlay{}, Refuse(CodeBuildConfig, "settings.json is unreadable: "+err.Error())
	}
	// The recovered tree is the single asset base, so it is read first.
	resPaths := []string{}
	for _, configured := range []string{settings.RecoveredResPath, settings.ResPath} {
		if configured != "" {
			resPaths = append(resPaths, configured)
		}
	}
	if len(resPaths) == 0 {
		return runbuilder.Overlay{}, Refuse(CodeBuildConfig, "settings.json has no res_path for the run art")
	}
	art := make(map[string][]byte, len(skinrun.Roles))
	mediaDirectory := operatormedia.MediaPath(build.rootDirectory(), config.MediaPath)
	for _, role := range skinrun.Roles {
		ref, _ := definition.Art.RefOf(role)
		var content []byte
		switch {
		case ref.Media != "":
			content, err = os.ReadFile(filepath.Join(mediaDirectory, ref.Media))
		case ref.Path != "":
			content, err = readRunResFile(resPaths, ref.Path)
		default:
			return runbuilder.Overlay{}, Refuse(CodeBuildInputInvalid, fmt.Sprintf("art %s has no reference", role))
		}
		if err != nil {
			return runbuilder.Overlay{}, Refuse(CodeBuildInputInvalid, fmt.Sprintf("art %s: %v", role, err))
		}
		art[role] = content
	}
	currentPNG, err := readRunResFile(resPaths, "windows/activities/1149/1149.png")
	if err != nil {
		return runbuilder.Overlay{}, Refuse(CodeBuildInputInvalid, "the current 1149 atlas: "+err.Error())
	}
	currentPlist, err := readRunResFile(resPaths, "windows/activities/1149/1149.plist")
	if err != nil {
		return runbuilder.Overlay{}, Refuse(CodeBuildInputInvalid, "the current 1149 plist: "+err.Error())
	}
	return runbuilder.Materialize(runbuilder.OverlayInput{
		Template: template, Definition: definition, Compiled: compiled,
		CurrentPNG: currentPNG, CurrentPlist: currentPlist, Art: art,
	})
}

func (build Build) rootDirectory() string {
	if build.Root != "" {
		return build.Root
	}
	return "."
}

func writeOverlayFiles(directory string, files map[string][]byte) error {
	for relative, content := range files {
		target := filepath.Join(directory, filepath.FromSlash(relative))
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(target, content, 0o644); err != nil {
			return err
		}
	}
	return nil
}

// readRunResFile reads one allow-listed file from the res tree, plain or under
// its res/web alias, refusing a symlink that leaves the root.
func readRunResFile(resPaths []string, relative string) ([]byte, error) {
	if !skinrun.ResPathAllowed(relative, skinrun.ActivitySkinConsume) {
		return nil, fmt.Errorf("the res path is not on the run art allow-list")
	}
	for _, resPath := range resPaths {
		root, err := filepath.EvalSymlinks(resPath)
		if err != nil {
			continue
		}
		content, err := readUnderRunResRoot(root, relative)
		if !errors.Is(err, os.ErrNotExist) {
			return content, err
		}
	}
	return nil, os.ErrNotExist
}

func readUnderRunResRoot(root, relative string) ([]byte, error) {
	for _, base := range []string{root, filepath.Join(root, "web")} {
		candidate, resolveErr := filepath.EvalSymlinks(filepath.Join(base, filepath.FromSlash(relative)))
		if resolveErr != nil || !withinRunResRoot(candidate, root) {
			continue
		}
		info, err := os.Stat(candidate)
		if err != nil || !info.Mode().IsRegular() {
			continue
		}
		return os.ReadFile(candidate)
	}
	return nil, os.ErrNotExist
}

func withinRunResRoot(candidate, root string) bool {
	return candidate == root || strings.HasPrefix(candidate, root+string(os.PathSeparator))
}

func refusalMessage(body []byte) string {
	var document struct {
		ErrorCode string `json:"error_code"`
		Message   string `json:"message"`
	}
	if err := json.Unmarshal(body, &document); err == nil && document.Message != "" {
		return document.ErrorCode + ": " + document.Message
	}
	if len(body) > 300 {
		return string(body[:300])
	}
	return string(body)
}
