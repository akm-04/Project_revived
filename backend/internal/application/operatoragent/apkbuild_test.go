package operatoragent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const apkSuccessScript = `#!/usr/bin/env bash
set -euo pipefail
echo "engine=$1 sdk=$2 build=$3"
mkdir -p "$3/signed"
printf 'signed apk\n' > "$3/signed/x-aligned-debugSigned.apk"
`

const apkPasswordScript = `#!/usr/bin/env bash
set -euo pipefail
echo "engine=$1 sdk=$2 build=$3"
echo "keystore=$APK_KEYSTORE alias=$APK_KEYSTORE_ALIAS ks_pass=$APK_KEYSTORE_PASS key_pass=$APK_KEY_PASS"
mkdir -p "$3/signed"
printf 'signed apk\n' > "$3/signed/x-aligned-debugSigned.apk"
`

const apkFailureScript = `#!/usr/bin/env bash
set -euo pipefail
echo "engine=$1 sdk=$2 build=$3"
exit 3
`

type apkFixture struct {
	root       string
	config     Config
	operations *Operations
	logOutput  *bytes.Buffer
}

// newAPKFixture lays out a fake app_repack folder whose script is a stub; the
// build never runs the real patch_game_v2.sh.
func newAPKFixture(t *testing.T, script string) *apkFixture {
	t.Helper()
	root := t.TempDir()
	for _, directory := range []string{
		filepath.Join(root, "app"),
		filepath.Join(root, "mods"),
		filepath.Join(root, "tools"),
		filepath.Join(root, "origin_lua", "src_32", "data", "tables"),
		filepath.Join(root, "origin_lua", "src_64", "data", "tables"),
	} {
		if err := os.MkdirAll(directory, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	writeAPKFile(t, filepath.Join(root, "app", "stock.apk"), "stock apk\n", 0o644)
	for _, abi := range []string{"src_32", "src_64"} {
		for _, relative := range apkOriginFiles {
			writeAPKFile(t, filepath.Join(root, "origin_lua", abi, relative), "-- stock\n", 0o644)
		}
	}
	writeAPKFile(t, filepath.Join(root, "tools", "apktool.jar"), "jar\n", 0o644)
	writeAPKFile(t, filepath.Join(root, "tools", "uber-apk-signer.jar"), "jar\n", 0o644)
	writeAPKFile(t, filepath.Join(root, "patch_game_v2.sh"), script, 0o755)
	writeAPKFile(t, filepath.Join(root, "patch_google_dns.py"), "print('stub')\n", 0o644)

	toolchain := fakeAPKToolchain(t, `openjdk version "17.0.9" 2023-10-17`, "Python 3.12.1")
	t.Setenv("PATH", toolchain+string(os.PathListSeparator)+os.Getenv("PATH"))

	output := &bytes.Buffer{}
	operations := NewOperations(t.TempDir(), NewToolLog(output, time.Now), time.Now)
	return &apkFixture{
		root: root,
		config: Config{
			AppRepackPath: root,
			PublicURLs: PublicURLs{
				PublicRoleAPI: "http://engine.example",
				PublicRoleSDK: "http://sdk.example",
			},
		},
		operations: operations,
		logOutput:  output,
	}
}

func (fixture *apkFixture) service() APKBuild {
	return APKBuild{Config: fixture.config, Operations: fixture.operations}
}

func writeAPKFile(t *testing.T, path, content string, mode os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), mode); err != nil {
		t.Fatal(err)
	}
}

func waitForAPKOperation(t *testing.T, operations *Operations, id string) Operation {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := operations.Wait(ctx); err != nil {
		t.Fatalf("the operation did not finish: %v", err)
	}
	operation, err := operations.Status(id)
	if err != nil {
		t.Fatal(err)
	}
	return operation
}

type apkResult struct {
	APKPath      string    `json:"apk_path"`
	EngineOrigin string    `json:"engine_origin"`
	SDKOrigin    string    `json:"sdk_origin"`
	BuildDir     string    `json:"build_dir"`
	StartedAt    time.Time `json:"started_at"`
	FinishedAt   time.Time `json:"finished_at"`
}

func TestAPKBuildRunsTheScriptAndRecordsTheSignedPath(t *testing.T) {
	fixture := newAPKFixture(t, apkSuccessScript)
	operation, err := fixture.service().Start(context.Background(), APKBuildRequest{})
	if err != nil {
		t.Fatal(err)
	}
	if operation.State != OperationRunning {
		t.Fatalf("start state = %q", operation.State)
	}
	final := waitForAPKOperation(t, fixture.operations, operation.ID)
	if final.State != OperationDone {
		t.Fatalf("state = %q, failed step = %q, error = %q", final.State, final.FailedStep, final.Error)
	}
	if len(final.Steps) != 3 || final.Steps[0].Name != "preflight" || final.Steps[1].Name != "run" || final.Steps[2].Name != "locate" {
		t.Fatalf("steps = %+v", final.Steps)
	}
	var result apkResult
	if err := json.Unmarshal(final.Result, &result); err != nil {
		t.Fatalf("result = %s (%v)", final.Result, err)
	}
	wantAPK := filepath.Join(fixture.root, "build_v2", "signed", "x-aligned-debugSigned.apk")
	if result.APKPath != wantAPK {
		t.Fatalf("apk_path = %q, want %q", result.APKPath, wantAPK)
	}
	if result.EngineOrigin != "http://engine.example" || result.SDKOrigin != "http://sdk.example/" {
		t.Fatalf("origins = %q, %q", result.EngineOrigin, result.SDKOrigin)
	}
	if result.BuildDir != filepath.Join(fixture.root, "build_v2") {
		t.Fatalf("build_dir = %q", result.BuildDir)
	}
	if result.StartedAt.IsZero() || result.FinishedAt.Before(result.StartedAt) {
		t.Fatalf("times = %v, %v", result.StartedAt, result.FinishedAt)
	}
	log := fixture.logOutput.String()
	if !strings.Contains(log, "engine=http://engine.example sdk=http://sdk.example/ build="+result.BuildDir) {
		t.Fatalf("the script did not receive the origins and build folder:\n%s", log)
	}
	if !strings.Contains(log, `"op":"apk","step":"run"`) {
		t.Fatalf("the output was not streamed under the apk channel:\n%s", log)
	}
}

func TestAPKBuildFailureNamesTheRunStepAndItsExitStatus(t *testing.T) {
	fixture := newAPKFixture(t, apkFailureScript)
	operation, err := fixture.service().Start(context.Background(), APKBuildRequest{})
	if err != nil {
		t.Fatal(err)
	}
	final := waitForAPKOperation(t, fixture.operations, operation.ID)
	if final.State != OperationFailed || final.FailedStep != "run" {
		t.Fatalf("state = %q, failed step = %q", final.State, final.FailedStep)
	}
	if !strings.Contains(final.Error, "exited with status 3") {
		t.Fatalf("error = %q", final.Error)
	}
}

func TestAPKBuildKeepsTheSigningPasswordsOutOfTheToolLog(t *testing.T) {
	fixture := newAPKFixture(t, apkPasswordScript)
	keystore := filepath.Join(fixture.root, "operator.keystore")
	writeAPKFile(t, keystore, "keystore bytes", 0o600)
	keystorePasswordFile := filepath.Join(fixture.root, "keystore.pass")
	keyPasswordFile := filepath.Join(fixture.root, "key.pass")
	writeAPKFile(t, keystorePasswordFile, "ks-secret-value\n", 0o600)
	writeAPKFile(t, keyPasswordFile, "key-secret-value\n", 0o600)
	fixture.config.KeystorePasswordFile = keystorePasswordFile
	fixture.config.KeyPasswordFile = keyPasswordFile

	operation, err := fixture.service().Start(context.Background(), APKBuildRequest{KeystorePath: keystore, KeystoreAlias: "release"})
	if err != nil {
		t.Fatal(err)
	}
	final := waitForAPKOperation(t, fixture.operations, operation.ID)
	if final.State != OperationDone {
		t.Fatalf("state = %q, failed step = %q, error = %q", final.State, final.FailedStep, final.Error)
	}
	log := fixture.logOutput.String()
	for _, secret := range []string{"ks-secret-value", "key-secret-value"} {
		if strings.Contains(log, secret) {
			t.Fatalf("the tool log leaked %q:\n%s", secret, log)
		}
	}
	if !strings.Contains(log, "alias=release") {
		t.Fatalf("the signer did not receive the alias:\n%s", log)
	}
	if !strings.Contains(log, "keystore="+keystore) {
		t.Fatalf("the signer did not receive the keystore:\n%s", log)
	}
}

func TestAPKBuildPreflightNamesEveryFailingCheck(t *testing.T) {
	tests := []struct {
		name    string
		mutate  func(t *testing.T, fixture *apkFixture)
		request APKBuildRequest
		want    []string
	}{
		{
			name:   "no app_repack folder",
			mutate: func(t *testing.T, fixture *apkFixture) { fixture.config.AppRepackPath = "" },
			want:   []string{"app_repack_path is not set"},
		},
		{
			name: "two stock APKs",
			mutate: func(t *testing.T, fixture *apkFixture) {
				writeAPKFile(t, filepath.Join(fixture.root, "app", "second.apk"), "stock\n", 0o644)
			},
			want: []string{"exactly one stock APK"},
		},
		{
			name: "missing origin Lua",
			mutate: func(t *testing.T, fixture *apkFixture) {
				if err := os.Remove(filepath.Join(fixture.root, "origin_lua", "src_32", "UpdateScene.lua")); err != nil {
					t.Fatal(err)
				}
			},
			want: []string{"origin_lua/src_32/UpdateScene.lua is missing"},
		},
		{
			name: "missing mods folder",
			mutate: func(t *testing.T, fixture *apkFixture) {
				if err := os.RemoveAll(filepath.Join(fixture.root, "mods")); err != nil {
					t.Fatal(err)
				}
			},
			want: []string{"mods/ is missing"},
		},
		{
			name: "missing signer jar",
			mutate: func(t *testing.T, fixture *apkFixture) {
				if err := os.Remove(filepath.Join(fixture.root, "tools", "uber-apk-signer.jar")); err != nil {
					t.Fatal(err)
				}
			},
			want: []string{"tools/uber-apk-signer.jar is missing"},
		},
		{
			name: "missing patch script",
			mutate: func(t *testing.T, fixture *apkFixture) {
				if err := os.Remove(filepath.Join(fixture.root, "patch_game_v2.sh")); err != nil {
					t.Fatal(err)
				}
			},
			want: []string{"patch_game_v2.sh is missing"},
		},
		{
			name:   "missing public URLs",
			mutate: func(t *testing.T, fixture *apkFixture) { fixture.config.PublicURLs = nil },
			want:   []string{"public_urls.api", "public_urls.sdk"},
		},
		{
			name: "java older than 17",
			mutate: func(t *testing.T, fixture *apkFixture) {
				t.Setenv("PATH", fakeAPKToolchain(t, `java version "1.8.0_381"`, "Python 3.12.1")+string(os.PathListSeparator)+os.Getenv("PATH"))
			},
			want: []string{"java", "older than 17"},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			fixture := newAPKFixture(t, apkSuccessScript)
			test.mutate(t, fixture)
			_, err := fixture.service().Start(context.Background(), test.request)
			if err == nil {
				t.Fatal("the build started")
			}
			var refusal *Refusal
			if !errors.As(err, &refusal) || refusal.Code != CodeAPKPreflight {
				t.Fatalf("error = %v", err)
			}
			for _, want := range test.want {
				if !strings.Contains(refusal.Message, want) {
					t.Fatalf("message %q does not name %q", refusal.Message, want)
				}
			}
		})
	}
}

// fakeAPKToolchain writes java and python3 scripts into a fresh folder and
// returns it; the caller puts it first on PATH.
func fakeAPKToolchain(t *testing.T, javaVersion, pythonVersion string) string {
	t.Helper()
	directory := t.TempDir()
	writeAPKFile(t, filepath.Join(directory, "java"), "#!/usr/bin/env bash\necho '"+javaVersion+"' >&2\n", 0o755)
	writeAPKFile(t, filepath.Join(directory, "python3"), "#!/usr/bin/env bash\necho '"+pythonVersion+"'\n", 0o755)
	return directory
}

func TestAPKBuildKeystorePreflightChecksAliasAndPasswordFiles(t *testing.T) {
	fixture := newAPKFixture(t, apkSuccessScript)
	keystore := filepath.Join(fixture.root, "operator.keystore")
	writeAPKFile(t, keystore, "keystore bytes", 0o600)
	_, err := fixture.service().Start(context.Background(), APKBuildRequest{KeystorePath: keystore})
	if err == nil {
		t.Fatal("a keystore without alias or password files started")
	}
	for _, want := range []string{"keystore_alias is required", "keystore_password_file is not set", "key_password_file is not set"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("error %q does not name %q", err, want)
		}
	}

	loose := filepath.Join(fixture.root, "loose.pass")
	writeAPKFile(t, loose, "secret\n", 0o644)
	fixture.config.KeystorePasswordFile = loose
	fixture.config.KeyPasswordFile = loose
	_, err = fixture.service().Start(context.Background(), APKBuildRequest{KeystorePath: keystore, KeystoreAlias: "release"})
	if err == nil || !strings.Contains(err.Error(), "mode 0600") {
		t.Fatalf("a 0644 password file was accepted: %v", err)
	}
}

func TestValidateSecretFileRequiresOwnerOnlyMode(t *testing.T) {
	path := filepath.Join(t.TempDir(), "password")
	writeAPKFile(t, path, "secret\n", 0o600)
	if err := validateSecretFile("keystore_password_file", path); err != nil {
		t.Fatalf("0600 file refused: %v", err)
	}
	if err := os.Chmod(path, 0o640); err != nil {
		t.Fatal(err)
	}
	if err := validateSecretFile("keystore_password_file", path); err == nil {
		t.Fatal("0640 file accepted")
	}
}
