package operatoragent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
)

// APKBuildKind is the long operation kind of `apk build` (S3b).
const APKBuildKind = "apk.build"

// maxAPKLogLine bounds one streamed script line, so a runaway tool cannot
// bloat the tool log.
const maxAPKLogLine = 4000

// The eight origin-bearing Lua files patch_game_v2.sh replaces; the preflight
// checks every one in both stock source trees.
var apkOriginFiles = []string{
	"UpdateScene.lua",
	"UpdateScene_64.lua",
	filepath.Join("data", "tables", "misc.lua"),
	filepath.Join("data", "tables", "misc1.lua"),
}

// APKBuildRequest is the agent API, CLI and GUI request of `apk build`.
// Passwords are never fields: with KeystorePath set they come from the
// password files named in agent.json.
type APKBuildRequest struct {
	KeystorePath  string `json:"keystore_path,omitempty"`
	KeystoreAlias string `json:"keystore_alias,omitempty"`
	BuildDir      string `json:"build_dir,omitempty"`
	Reason        string `json:"reason,omitempty"`
	SemanticKey   string `json:"semantic_key,omitempty"`
}

// APKOperationStarter starts the APK build long operation and returns it at
// once.
type APKOperationStarter interface {
	Start(context.Context, APKBuildRequest) (Operation, error)
}

// APKBuild runs `apk build`: check the app_repack layout, run
// patch_game_v2.sh and locate the signed APK. The build never publishes or
// distributes the APK.
type APKBuild struct {
	// Config is a captured configuration; it is used only when Root is empty
	// (tests). Production sets Root, so a path changed through
	// agent.settings.set applies without an agent restart.
	Config Config
	// Root is the agent root holding agent.json.
	Root       string
	Operations *Operations
}

// config reads the build inputs at the start of each build.
func (build APKBuild) config() (Config, error) {
	if build.Root == "" {
		return build.Config, nil
	}
	return LoadConfig(build.Root)
}

// apkBuildPlan is the checked layout one build runs against.
type apkBuildPlan struct {
	Root                 string
	StockAPK             string
	EngineOrigin         string
	SDKOrigin            string
	BuildDir             string
	KeystorePath         string
	KeystoreAlias        string
	KeystorePasswordFile string
	KeyPasswordFile      string
}

// Start validates the request and the folder, then starts the operation.
// Invalid input is a permanent refusal the API answers 409 before anything
// runs.
func (build APKBuild) Start(ctx context.Context, request APKBuildRequest) (Operation, error) {
	if build.Operations == nil {
		return Operation{}, Refuse(CodeAPKPreflight, "the agent APK build is not configured")
	}
	plan, err := build.preflight(request)
	if err != nil {
		return Operation{}, err
	}
	semanticKey := request.SemanticKey
	if semanticKey == "" {
		semanticKey, err = NewToken()
		if err != nil {
			return Operation{}, err
		}
	}
	request.Reason = strings.TrimSpace(request.Reason)
	if request.Reason == "" {
		request.Reason = "apk build"
	}
	fingerprint, err := json.Marshal(request)
	if err != nil {
		return Operation{}, err
	}
	startedAt := build.Operations.Now()
	steps := []Step{
		{Name: "preflight", Run: func(context.Context) (any, error) {
			current, err := build.preflight(request)
			if err != nil {
				return nil, err
			}
			return map[string]any{
				"app_repack":    current.Root,
				"stock_apk":     current.StockAPK,
				"engine_origin": current.EngineOrigin,
				"sdk_origin":    current.SDKOrigin,
				"build_dir":     current.BuildDir,
			}, nil
		}},
		{Name: "run", Run: func(ctx context.Context) (any, error) {
			if err := runAPKScript(ctx, plan, build.Operations.Log); err != nil {
				return nil, err
			}
			return nil, nil
		}},
		{Name: "locate", Run: func(context.Context) (any, error) {
			signed, err := locateSignedAPK(plan.BuildDir)
			if err != nil {
				return nil, err
			}
			return map[string]any{
				"apk_path":      signed,
				"engine_origin": plan.EngineOrigin,
				"sdk_origin":    plan.SDKOrigin,
				"build_dir":     plan.BuildDir,
				"started_at":    startedAt,
				"finished_at":   build.Operations.Now(),
			}, nil
		}},
	}
	return build.Operations.Start(ctx, APKBuildKind, semanticKey, fingerprint, steps)
}

// preflight checks every S3b input and names every failing check in one
// refusal.
func (build APKBuild) preflight(request APKBuildRequest) (apkBuildPlan, error) {
	config, err := build.config()
	if err != nil {
		return apkBuildPlan{}, Refuse(CodeAPKPreflight, "agent.json is unreadable: "+err.Error())
	}
	return apkBuildPreflight(config, request)
}

func apkBuildPreflight(config Config, request APKBuildRequest) (apkBuildPlan, error) {
	problems := make([]string, 0)
	root := strings.TrimSpace(config.AppRepackPath)
	if root == "" {
		problems = append(problems, "app_repack_path is not set")
	} else if info, err := os.Stat(root); err != nil || !info.IsDir() {
		problems = append(problems, "app_repack_path "+root+" is not a readable folder")
		root = ""
	}
	engineOrigin, sdkOrigin := apkOrigins(config, &problems)
	plan := apkBuildPlan{
		Root:                 root,
		EngineOrigin:         engineOrigin,
		SDKOrigin:            sdkOrigin,
		KeystorePath:         strings.TrimSpace(request.KeystorePath),
		KeystoreAlias:        strings.TrimSpace(request.KeystoreAlias),
		KeystorePasswordFile: config.KeystorePasswordFile,
		KeyPasswordFile:      config.KeyPasswordFile,
	}
	plan.BuildDir = apkBuildDirectory(root, request.BuildDir, &problems)
	if root != "" {
		plan.StockAPK = apkStockFile(root, &problems)
		apkOriginTrees(root, &problems)
		apkTools(root, &problems)
	}
	if report := DiagnoseAPKTools(config.ToolchainPath); report.Problem() != "" {
		problems = append(problems, report.Problem())
	}
	apkKeystore(plan, &problems)
	if len(problems) == 0 {
		return plan, nil
	}
	return apkBuildPlan{}, Refuse(CodeAPKPreflight, "the APK build cannot start: "+strings.Join(problems, "; "))
}

// apkOrigins reads the engine and SDK origins the server currently uses. The
// script wants the SDK origin with a trailing slash.
func apkOrigins(config Config, problems *[]string) (string, string) {
	engine := strings.TrimSpace(config.PublicURLs[PublicRoleAPI])
	sdk := strings.TrimSpace(config.PublicURLs[PublicRoleSDK])
	if engine == "" {
		*problems = append(*problems, "public_urls.api (the engine origin) is not set")
	}
	if sdk == "" {
		*problems = append(*problems, "public_urls.sdk (the SDK origin) is not set")
	}
	if sdk != "" && !strings.HasSuffix(sdk, "/") {
		sdk += "/"
	}
	return engine, sdk
}

func apkBuildDirectory(root, requested string, problems *[]string) string {
	requested = strings.TrimSpace(requested)
	if requested == "" {
		if root == "" {
			return ""
		}
		return filepath.Join(root, "build_v2")
	}
	if !filepath.IsAbs(requested) {
		*problems = append(*problems, "build_dir must be absolute")
		return ""
	}
	return filepath.Clean(requested)
}

func apkStockFile(root string, problems *[]string) string {
	matches, err := filepath.Glob(filepath.Join(root, "app", "*.apk"))
	if err != nil {
		*problems = append(*problems, "app/ cannot be read: "+err.Error())
		return ""
	}
	if len(matches) != 1 {
		*problems = append(*problems, fmt.Sprintf("app/ must hold exactly one stock APK, found %d", len(matches)))
		return ""
	}
	if info, err := os.Stat(matches[0]); err != nil || !info.Mode().IsRegular() {
		*problems = append(*problems, "app/"+filepath.Base(matches[0])+" is not a regular file")
		return ""
	}
	return matches[0]
}

func apkOriginTrees(root string, problems *[]string) {
	for _, abi := range []string{"src_32", "src_64"} {
		for _, relative := range apkOriginFiles {
			path := filepath.Join(root, "origin_lua", abi, relative)
			if info, err := os.Stat(path); err != nil || !info.Mode().IsRegular() {
				*problems = append(*problems, "origin_lua/"+abi+"/"+relative+" is missing")
			}
		}
	}
	if info, err := os.Stat(filepath.Join(root, "mods")); err != nil || !info.IsDir() {
		*problems = append(*problems, "mods/ is missing")
	}
}

func apkTools(root string, problems *[]string) {
	for _, relative := range []string{
		filepath.Join("tools", "apktool.jar"),
		filepath.Join("tools", "uber-apk-signer.jar"),
		"patch_game_v2.sh",
		"patch_google_dns.py",
	} {
		path := filepath.Join(root, relative)
		if info, err := os.Stat(path); err != nil || !info.Mode().IsRegular() {
			*problems = append(*problems, relative+" is missing")
		}
	}
}

// apkKeystore checks the optional operator keystore and its password files.
// Without a keystore the signer uses its built-in debug key.
func apkKeystore(plan apkBuildPlan, problems *[]string) {
	if plan.KeystorePath == "" {
		if plan.KeystoreAlias != "" {
			*problems = append(*problems, "keystore_alias needs keystore_path")
		}
		return
	}
	if !filepath.IsAbs(plan.KeystorePath) {
		*problems = append(*problems, "keystore_path must be absolute")
	} else if info, err := os.Stat(plan.KeystorePath); err != nil || !info.Mode().IsRegular() {
		*problems = append(*problems, "keystore_path is not a readable file")
	}
	if plan.KeystoreAlias == "" {
		*problems = append(*problems, "keystore_alias is required with keystore_path")
	}
	for _, file := range []struct {
		name string
		path string
	}{
		{name: "keystore_password_file", path: plan.KeystorePasswordFile},
		{name: "key_password_file", path: plan.KeyPasswordFile},
	} {
		if file.path == "" {
			*problems = append(*problems, file.name+" is not set in agent.json")
			continue
		}
		if err := validateSecretFile(file.name, file.path); err != nil {
			*problems = append(*problems, err.Error())
		}
	}
}

// runAPKScript runs patch_game_v2.sh with the origins and build folder as its
// three arguments, streaming every output line to the apk channel of the tool
// log. A keystore passes the signer's key through the environment only.
func runAPKScript(ctx context.Context, plan apkBuildPlan, log *ToolLog) error {
	command := exec.CommandContext(ctx, "bash", filepath.Join(plan.Root, "patch_game_v2.sh"), plan.EngineOrigin, plan.SDKOrigin, plan.BuildDir)
	command.Dir = plan.Root
	secrets := make([]string, 0, 2)
	environment := os.Environ()
	if plan.KeystorePath != "" {
		keystorePassword, err := readPasswordFile(plan.KeystorePasswordFile)
		if err != nil {
			return err
		}
		keyPassword, err := readPasswordFile(plan.KeyPasswordFile)
		if err != nil {
			return err
		}
		secrets = append(secrets, keystorePassword, keyPassword)
		environment = append(environment,
			"APK_KEYSTORE="+plan.KeystorePath,
			"APK_KEYSTORE_ALIAS="+plan.KeystoreAlias,
			"APK_KEYSTORE_PASS="+keystorePassword,
			"APK_KEY_PASS="+keyPassword,
		)
	}
	command.Env = environment
	stream := &apkLineWriter{log: log, secrets: secrets}
	command.Stdout = stream
	command.Stderr = stream
	err := command.Run()
	stream.Flush()
	if err == nil {
		return nil
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		return fmt.Errorf("patch_game_v2.sh exited with status %d", exit.ExitCode())
	}
	return fmt.Errorf("patch_game_v2.sh did not run: %w", err)
}

// readPasswordFile reads one password and drops only its line ending, so a
// password that contains spaces stays intact. The value is never logged.
func readPasswordFile(path string) (string, error) {
	contents, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("read a keystore password file: %w", err)
	}
	return strings.TrimRight(string(contents), "\r\n"), nil
}

// apkLineWriter splits the script's combined output into lines and masks the
// keystore passwords before each line reaches the tool log.
type apkLineWriter struct {
	log     *ToolLog
	secrets []string
	mutex   sync.Mutex
	pending string
}

func (writer *apkLineWriter) Write(data []byte) (int, error) {
	writer.mutex.Lock()
	defer writer.mutex.Unlock()
	writer.pending += string(data)
	for {
		index := strings.IndexByte(writer.pending, '\n')
		if index < 0 {
			return len(data), nil
		}
		line := strings.TrimRight(writer.pending[:index], "\r")
		writer.pending = writer.pending[index+1:]
		writer.write(line)
	}
}

func (writer *apkLineWriter) Flush() {
	writer.mutex.Lock()
	defer writer.mutex.Unlock()
	if writer.pending == "" {
		return
	}
	writer.write(writer.pending)
	writer.pending = ""
}

func (writer *apkLineWriter) write(line string) {
	for _, secret := range writer.secrets {
		if secret != "" {
			line = strings.ReplaceAll(line, secret, "***")
		}
	}
	line = MaskString(line)
	if len(line) > maxAPKLogLine {
		line = line[:maxAPKLogLine] + "…"
	}
	if writer.log == nil {
		return
	}
	writer.log.Write("apk", "run", "info", map[string]any{"line": line})
}

// locateSignedAPK finds the single signed APK the build wrote.
func locateSignedAPK(buildDir string) (string, error) {
	matches, err := filepath.Glob(filepath.Join(buildDir, "signed", "*.apk"))
	if err != nil {
		return "", fmt.Errorf("the signed folder cannot be read: %w", err)
	}
	if len(matches) != 1 {
		return "", fmt.Errorf("expected exactly one signed APK under %s, found %d", filepath.Join(buildDir, "signed"), len(matches))
	}
	absolute, err := filepath.Abs(matches[0])
	if err != nil {
		return "", err
	}
	info, err := os.Stat(absolute)
	if err != nil || !info.Mode().IsRegular() {
		return "", fmt.Errorf("the signed APK %s is not a readable file", absolute)
	}
	return absolute, nil
}
