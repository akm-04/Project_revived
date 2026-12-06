package operatoragent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/url"
	"path/filepath"

	"gxb.local/backend/v2/internal/application/operator"
	"gxb.local/backend/v2/internal/application/otabuild"
	apprelease "gxb.local/backend/v2/internal/application/otarelease"
	domain "gxb.local/backend/v2/internal/domain/otarelease"
)

// OTABuildKind is the long operation kind of `ota build`.
const OTABuildKind = "ota.build"

// BuildRequest is the agent API / CLI request of `ota build`.
type BuildRequest struct {
	Lane        string `json:"lane"`
	Version     string `json:"version"`
	Rollback    bool   `json:"rollback"`
	LazyRefresh bool   `json:"lazy_refresh,omitempty"`
	Reason      string `json:"reason,omitempty"`
	SemanticKey string `json:"semantic_key,omitempty"`
	// RunID layers one staged configurable skin-event run over the release
	// (I11A_SKIN_EVENT_BUILDER_V1 rule 5). Zero builds an ordinary release.
	RunID int64 `json:"run_id,omitempty"`
}

// OTAOperationStarter starts the build long operation and returns it at once.
type OTAOperationStarter interface {
	Start(context.Context, BuildRequest) (Operation, error)
}

// Build runs `ota build`: read the backend status, build the lane offline, then
// register the finished build. It never publishes (I11A_1_PLAN "L4c
// decisions").
type Build struct {
	// Config is a captured configuration; it is used only when Root is empty
	// (tests). Production sets Root, so every build reads agent.json again.
	Config Config
	// Root is the agent root holding agent.json.
	Root       string
	Operator   OperatorClient
	Operations *Operations
	// Corpus is the pinned battle corpus source the code lane ships; the agent
	// composition supplies it from the embedded corpus owner.
	Corpus otabuild.CorpusSource
}

// config reads the build inputs at the start of each build, so a path changed
// through agent.paths.set applies without an agent restart.
func (build Build) config() (Config, error) {
	if build.Root == "" {
		return build.Config, nil
	}
	return LoadConfig(build.Root)
}

type buildFingerprint struct {
	Lane        string `json:"lane"`
	Version     string `json:"version"`
	Rollback    bool   `json:"rollback"`
	LazyRefresh bool   `json:"lazy_refresh"`
	RunID       int64  `json:"run_id,omitempty"`
}

type otaStatusReply struct {
	Revision int64 `json:"revision"`
	Active   struct {
		Code    *string  `json:"code"`
		Assets  *string  `json:"assets"`
		Catalog []string `json:"catalog"`
	} `json:"active"`
	Built []struct {
		Version string `json:"version"`
		Lane    string `json:"lane"`
	} `json:"built"`
}

// highestVersion is the lane's highest built-or-active version.
func (status otaStatusReply) highestVersion(lane domain.Lane) (domain.Version, bool) {
	highest := domain.Version{}
	seen := false
	consider := func(text string) {
		parsed, err := domain.ParseVersion(text)
		if err != nil {
			return
		}
		if !seen || parsed.Compare(highest) > 0 {
			highest = parsed
			seen = true
		}
	}
	status.eachActive(lane, consider)
	for _, release := range status.Built {
		if release.Lane == string(lane) {
			consider(release.Version)
		}
	}
	return highest, seen
}

// activeVersion is the lane's highest ACTIVE version; a rollback is measured
// against it, not against a staged number (T6).
func (status otaStatusReply) activeVersion(lane domain.Lane) (domain.Version, bool) {
	highest := domain.Version{}
	seen := false
	status.eachActive(lane, func(text string) {
		parsed, err := domain.ParseVersion(text)
		if err != nil {
			return
		}
		if !seen || parsed.Compare(highest) > 0 {
			highest = parsed
			seen = true
		}
	})
	return highest, seen
}

func (status otaStatusReply) eachActive(lane domain.Lane, visit func(string)) {
	switch lane {
	case domain.LaneCode:
		if status.Active.Code != nil {
			visit(*status.Active.Code)
		}
	case domain.LaneAssets:
		if status.Active.Assets != nil {
			visit(*status.Active.Assets)
		}
	case domain.LaneCatalog:
		for _, text := range status.Active.Catalog {
			visit(text)
		}
	}
}

// readStatus reads ota.status once for the next-version rule.
func (build Build) readStatus(ctx context.Context) (otaStatusReply, error) {
	response, err := build.Operator.Read(ctx, "ota.status", "")
	if err != nil {
		return otaStatusReply{}, err
	}
	if response.Status != 200 {
		return otaStatusReply{}, &BackendRefusal{Status: response.Status, Body: response.Body}
	}
	var status otaStatusReply
	if err := json.Unmarshal(response.Body, &status); err != nil {
		return otaStatusReply{}, fmt.Errorf("ota.status replied no release list: %w", err)
	}
	return status, nil
}

// resolveBuildVersion applies G23 (amends G14): an empty version is the lane's
// next last-component increment over its highest built-or-active release. A
// typed version keeps the client's x.y.z comparison rule and the lane's
// major.minor on every path, forward or rollback; the active number is refused,
// and a lower number is a rollback that needs the acknowledgement. Stage never
// publishes.
func resolveBuildVersion(status otaStatusReply, lane domain.Lane, requested string, rollback bool) (domain.Version, error) {
	var supplied domain.Version
	hasSupplied := requested != ""
	if hasSupplied {
		parsed, err := domain.ParseVersion(requested)
		if err != nil {
			return domain.Version{}, Refuse(CodeBuildVersionInvalid, err.Error())
		}
		supplied = parsed
	}
	highest, exists := status.highestVersion(lane)
	active, hasActive := status.activeVersion(lane)
	if hasSupplied && exists {
		// G23: the lane's line is the active release's x.y, else the highest
		// built one; a changed line reads as a new APK to the client.
		line := highest
		if hasActive {
			line = active
		}
		if !supplied.SameLine(line) {
			return domain.Version{}, Refuse(CodeBuildVersionNotNext, fmt.Sprintf("keep %d.%d and change only the last number", line.Major, line.Minor))
		}
	}
	if rollback && !hasSupplied {
		return domain.Version{}, Refuse(CodeBuildVersionInvalid, "a rollback needs the version to step down to")
	}
	if !hasSupplied {
		if !exists {
			return domain.Version{}, Refuse(CodeBuildNoBaseline, "the lane has no built or active release; supply the first version")
		}
		if highest.Patch == math.MaxInt64 {
			return domain.Version{}, Refuse(CodeBuildVersionInvalid, "the lane's last number is at the maximum integer; supply a version by hand")
		}
		return domain.Version{Major: highest.Major, Minor: highest.Minor, Patch: highest.Patch + 1}, nil
	}
	if hasActive {
		switch supplied.Compare(active) {
		case 0:
			return domain.Version{}, Refuse(CodeBuildVersionNotNext, "the release number is already active")
		case -1:
			if !rollback {
				return domain.Version{}, Refuse(CodeBuildRollbackRequired, "the release number is below the active "+active.String()+": "+domain.RollbackWarning)
			}
			return supplied, nil
		}
	}
	if rollback {
		if hasActive {
			return domain.Version{}, Refuse(CodeBuildVersionInvalid, "a rollback version must be below the active "+active.String())
		}
		if exists && supplied.Compare(highest) >= 0 {
			return domain.Version{}, Refuse(CodeBuildVersionInvalid, "a rollback version must be below the lane's current "+highest.String())
		}
		return supplied, nil
	}
	return supplied, nil
}

// releaseStatusReply is the ota.release answer: Lane and State are set only when
// the number exists (OA-10).
type releaseStatusReply struct {
	Exists bool   `json:"exists"`
	Lane   string `json:"lane"`
	State  string `json:"state"`
}

// reusableByRollback reports whether OA-10 lets a rollback take the number over:
// the existing release is SUPERSEDED or WITHDRAWN, never ACTIVE or BUILT.
func (reply releaseStatusReply) reusableByRollback() bool {
	return reply.State == string(domain.StateSuperseded) || reply.State == string(domain.StateWithdrawn)
}

// releaseStatus asks the backend's exact-version read. Any failure fails the
// step closed, so a release that the bounded status list omits (WITHDRAWN,
// SUPERSEDED or past its bound) can still not be built twice (L4f fix 2).
func (build Build) releaseStatus(ctx context.Context, version string) (releaseStatusReply, error) {
	response, err := build.Operator.Read(ctx, "ota.release", "version="+url.QueryEscape(version))
	if err != nil {
		return releaseStatusReply{}, err
	}
	if response.Status != 200 {
		if response.Status == 409 {
			return releaseStatusReply{}, &BackendRefusal{Status: response.Status, Body: response.Body}
		}
		return releaseStatusReply{}, fmt.Errorf("ota.release answered HTTP %d", response.Status)
	}
	var reply releaseStatusReply
	if err := json.Unmarshal(response.Body, &reply); err != nil {
		return releaseStatusReply{}, fmt.Errorf("ota.release replied no release status: %w", err)
	}
	return reply, nil
}

// usedNumberRefusal is the backend's OA-10 refusal text for a number that may
// not be reused, so the agent stops the doomed build before writing an artifact.
func usedNumberRefusal(release releaseStatusReply) error {
	return Refuse(CodeVersionExists, fmt.Sprintf("the release number is already used by the %s release (%s)", release.Lane, release.State))
}

// assetsSidecarPath names the active assets release's res sidecar; the build
// wrote it beside the volumes as <version>-<sha256[:12]>.zip.res.json.
func assetsSidecarPath(otaRoot, version string) (string, error) {
	matches, err := filepath.Glob(filepath.Join(otaRoot, "updates", "assets", version+"-*.zip.res.json"))
	if err != nil {
		return "", Refuse(CodeBuildConfig, "the active assets sidecar cannot be found: "+err.Error())
	}
	if len(matches) != 1 {
		return "", Refuse(CodeBuildConfig, fmt.Sprintf("the active assets release %s has no single res sidecar (%d found)", version, len(matches)))
	}
	return matches[0], nil
}

// Start validates the request, mints or reuses the semantic key and starts the
// operation. Invalid input is a permanent refusal the API answers 409.
func (build Build) Start(ctx context.Context, request BuildRequest) (Operation, error) {
	if build.Operations == nil || build.Operator == nil {
		return Operation{}, Refuse(CodeBuildConfig, "the agent build is not configured")
	}
	lane, err := domain.ParseLane(request.Lane)
	if err != nil {
		return Operation{}, Refuse(CodeBuildLaneInvalid, err.Error())
	}
	config, err := build.config()
	if err != nil {
		return Operation{}, Refuse(CodeBuildConfig, "agent.json is unreadable: "+err.Error())
	}
	if err := requireSetup(checkConfigSetup(config), setupKeysBuild...); err != nil {
		return Operation{}, err
	}
	if request.LazyRefresh && lane != domain.LaneCode {
		return Operation{}, Refuse(CodeBuildInputInvalid, "lazy refresh is only an input of the code lane")
	}
	status, err := build.readStatus(ctx)
	if err != nil {
		return Operation{}, err
	}
	version, err := resolveBuildVersion(status, lane, request.Version, request.Rollback)
	if err != nil {
		return Operation{}, err
	}
	fingerprint, err := json.Marshal(buildFingerprint{Lane: string(lane), Version: version.String(), Rollback: request.Rollback, LazyRefresh: request.LazyRefresh, RunID: request.RunID})
	if err != nil {
		return Operation{}, err
	}
	semanticKey := request.SemanticKey
	if semanticKey == "" {
		semanticKey = build.Operations.ReusableKey(OTABuildKind, fingerprint)
	}
	if semanticKey == "" {
		semanticKey, err = NewToken()
		if err != nil {
			return Operation{}, err
		}
	}
	reason := request.Reason
	if reason == "" {
		reason = "ota build " + version.String()
	}

	var built otabuild.Result
	assetsVersion := ""
	steps := []Step{
		{Name: "read ota.status", Run: func(ctx context.Context) (any, error) {
			current, err := build.readStatus(ctx)
			if err != nil {
				return nil, err
			}
			if current.Active.Assets != nil {
				assetsVersion = *current.Active.Assets
			}
			release, err := build.releaseStatus(ctx, version.String())
			if err != nil {
				return nil, err
			}
			if release.Exists && !(request.Rollback && release.reusableByRollback()) {
				return nil, usedNumberRefusal(release)
			}
			return map[string]any{"revision": current.Revision}, nil
		}},
		{Name: "build", Run: func(ctx context.Context) (any, error) {
			input := otabuild.Input{
				Lane:          string(lane),
				Version:       version.String(),
				Rollback:      request.Rollback,
				StockBaseline: config.StockBaseline,
				StockSource:   config.StockSource,
				StockCatalog:  config.StockCatalog,
				ClientTree:    config.ClientTree,
				Origins:       config.Origins,
				UpdatesDir:    filepath.Join(config.OTARoot, "updates", string(lane)),
				StagingDir:    filepath.Join(config.OTARoot, "staging"),
				Corpus:        build.Corpus,
			}
			if request.LazyRefresh {
				if assetsVersion == "" {
					return nil, Refuse(CodeBuildNoAssetsRelease, "there is no ACTIVE assets release to refresh")
				}
				sidecar, err := assetsSidecarPath(config.OTARoot, assetsVersion)
				if err != nil {
					return nil, err
				}
				input.LazyRefresh = true
				input.AssetsSidecar = sidecar
			}
			settings, err := apprelease.SettingsFile{Root: config.OTARoot}.Load()
			if err != nil {
				return nil, Refuse(CodeBuildConfig, "settings.json is unreadable: "+err.Error())
			}
			input.VolumeByteLimit = settings.VolumeLimitBytes()
			input.ResPath = settings.ResPath
			input.RecoveredResPath = settings.RecoveredResPath
			if request.RunID > 0 {
				overlay, err := build.materializeRunOverlay(ctx, config, request.RunID)
				if err != nil {
					return nil, err
				}
				defer overlay.Cleanup()
				if lane == domain.LaneAssets {
					input.AssetsRunOverlay = overlay.AssetsDir
				} else {
					input.CodeRunOverlay = overlay.CodeDir
				}
				stamp := overlay.Stamp
				input.Run = &stamp
			}
			if lane == domain.LaneCode {
				input.PriorPaths, err = priorReleasePaths(config.OTARoot)
				if err != nil {
					return nil, Refuse(CodeBuildConfig, "the release ledger is unreadable: "+err.Error())
				}
			}
			result, err := otabuild.Build(ctx, input)
			if err != nil {
				return nil, buildRefusal(err)
			}
			built = result
			return map[string]any{"report": result.Report}, nil
		}},
		{Name: "register_build", Run: func(ctx context.Context) (any, error) {
			payload, err := json.Marshal(built.Request)
			if err != nil {
				return nil, err
			}
			response, err := build.Operator.Command(ctx, OperatorRequest{
				Name: "ota.register_build",
				Envelope: operator.Envelope{
					Principal:   "root",
					Role:        operator.RoleRoot,
					Scope:       "global",
					Reason:      reason,
					SemanticKey: semanticKey,
				},
				Payload: payload,
			})
			if err != nil {
				return nil, err
			}
			if response.Status < 200 || response.Status >= 300 {
				return nil, &BackendRefusal{Status: response.Status, Body: response.Body}
			}
			return map[string]any{"release": json.RawMessage(response.Body), "report": built.Report}, nil
		}},
	}
	return build.Operations.Start(ctx, OTABuildKind, semanticKey, fingerprint, steps)
}

// priorReleasePaths is every client path any registered code-lane release
// shipped, read from the file-only release ledger (S1). The build restores a
// missing one from stock, so a removed patch cannot strand its old copy. An
// unreadable ledger or manifest refuses the build rather than skipping a path.
func priorReleasePaths(otaRoot string) ([]string, error) {
	document, err := apprelease.NewStateFile(otaRoot).Load()
	if err != nil {
		return nil, err
	}
	paths := make([]string, 0)
	for _, stored := range document.Releases {
		if stored.Lane != string(domain.LaneCode) {
			continue
		}
		release, err := domain.ParseRelease(stored.RawRelease)
		if err != nil {
			return nil, fmt.Errorf("release %s: %w", stored.Version, err)
		}
		for _, entry := range release.Manifest {
			paths = append(paths, entry.Path)
		}
	}
	return paths, nil
}

// buildRefusalCodes maps every otabuild refusal kind to one stable AGENT_* code.
var buildRefusalCodes = []struct {
	kind error
	code string
}{
	{otabuild.ErrInvalidLane, CodeBuildLaneInvalid},
	{otabuild.ErrInvalidVersion, CodeBuildVersionInvalid},
	{otabuild.ErrInvalidInput, CodeBuildInputInvalid},
	{otabuild.ErrEmptyPackage, CodeBuildEmpty},
	{otabuild.ErrDuplicatePath, CodeBuildDuplicatePath},
	{otabuild.ErrUpdateSceneForbidden, CodeBuildForbiddenFile},
	{otabuild.ErrOriginMismatch, CodeBuildOriginMismatch},
	{otabuild.ErrOriginsMissing, CodeBuildOriginsMissing},
	{otabuild.ErrAbiMismatch, CodeBuildAbiMismatch},
	{otabuild.ErrStockHashMismatch, CodeBuildStockMismatch},
	{otabuild.ErrPatchKind, CodeBuildPatchKind},
	{otabuild.ErrInvalidPatch, CodeBuildPatchInvalid},
	{otabuild.ErrPatchAnchor, CodeBuildPatchAnchor},
	{otabuild.ErrVolumeLimit, CodeBuildVolumeLimit},
	{otabuild.ErrTargetExists, CodeBuildTargetExists},
	{otabuild.ErrCatalogInvalid, CodeBuildCatalogInvalid},
	{otabuild.ErrResPathMissing, CodeBuildResPathMissing},
	{otabuild.ErrRecoveredResPathMissing, CodeBuildRecoveredResPathMissing},
	{otabuild.ErrNoExactAssets, CodeBuildNoExactAssets},
	{otabuild.ErrAssetCollision, CodeBuildAssetCollision},
	{otabuild.ErrClientLuaCompile, CodeBuildConfig},
}

func buildRefusal(err error) error {
	if errors.Is(err, otabuild.ErrBuildIO) {
		return Temporarily(CodeBuildIO, err.Error())
	}
	for _, entry := range buildRefusalCodes {
		if errors.Is(err, entry.kind) {
			return Refuse(entry.code, err.Error())
		}
	}
	return err
}
