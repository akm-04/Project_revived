package agentapi

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"gxb.local/backend/v2/internal/application/operatoragent"
)

const apkHandlerScript = `#!/usr/bin/env bash
set -euo pipefail
echo "engine=$1 sdk=$2 build=$3"
mkdir -p "$3/signed"
printf 'signed apk\n' > "$3/signed/x-aligned-debugSigned.apk"
`

// apkHandlerConfig lays out a fake app_repack folder with stub tools; the
// build never runs the real patch_game_v2.sh.
func apkHandlerConfig(t *testing.T) operatoragent.Config {
	t.Helper()
	root := t.TempDir()
	writeFile := func(path, content string, mode os.FileMode) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), mode); err != nil {
			t.Fatal(err)
		}
	}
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
	writeFile(filepath.Join(root, "app", "stock.apk"), "stock\n", 0o644)
	for _, abi := range []string{"src_32", "src_64"} {
		for _, relative := range []string{"UpdateScene.lua", "UpdateScene_64.lua", filepath.Join("data", "tables", "misc.lua"), filepath.Join("data", "tables", "misc1.lua")} {
			writeFile(filepath.Join(root, "origin_lua", abi, relative), "-- stock\n", 0o644)
		}
	}
	writeFile(filepath.Join(root, "tools", "apktool.jar"), "jar\n", 0o644)
	writeFile(filepath.Join(root, "tools", "uber-apk-signer.jar"), "jar\n", 0o644)
	writeFile(filepath.Join(root, "patch_game_v2.sh"), apkHandlerScript, 0o755)
	writeFile(filepath.Join(root, "patch_google_dns.py"), "print('stub')\n", 0o644)

	toolchain := t.TempDir()
	writeFile(filepath.Join(toolchain, "java"), "#!/usr/bin/env bash\necho 'openjdk version \"17.0.9\"' >&2\n", 0o755)
	writeFile(filepath.Join(toolchain, "python3"), "#!/usr/bin/env bash\necho 'Python 3.12.1'\n", 0o755)
	t.Setenv("PATH", toolchain+string(os.PathListSeparator)+os.Getenv("PATH"))
	return operatoragent.Config{
		AppRepackPath: root,
		PublicURLs: operatoragent.PublicURLs{
			operatoragent.PublicRoleAPI: "http://engine.example",
			operatoragent.PublicRoleSDK: "http://sdk.example",
		},
	}
}

func waitForHandlerOperation(t *testing.T, handler Handler) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := handler.Operations.Wait(ctx); err != nil {
		t.Fatalf("the operation did not finish: %v", err)
	}
}

func TestAPKBuildRouteStartsTheOperationAndReportsItsSignedPath(t *testing.T) {
	handler, session, _ := coverageHandler(t)
	config := apkHandlerConfig(t)
	handler.APKBuild = operatoragent.APKBuild{Config: config, Operations: handler.Operations}
	recorder := serveAgent(handler, http.MethodPost, apkBuildPath, session, `{}`)
	if recorder.Code != http.StatusAccepted {
		t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body)
	}
	var started struct {
		OperationID string `json:"operation_id"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &started); err != nil || started.OperationID == "" {
		t.Fatalf("start reply = %s (%v)", recorder.Body, err)
	}
	waitForHandlerOperation(t, handler)
	status := serveAgent(handler, http.MethodGet, operationPrefix+started.OperationID, session, "")
	if status.Code != http.StatusOK {
		t.Fatalf("operation status = %d, body = %s", status.Code, status.Body)
	}
	var operation operatoragent.Operation
	if err := json.Unmarshal(status.Body.Bytes(), &operation); err != nil {
		t.Fatal(err)
	}
	if operation.State != operatoragent.OperationDone {
		t.Fatalf("state = %q, error = %q", operation.State, operation.Error)
	}
	var result struct {
		APKPath string `json:"apk_path"`
	}
	if err := json.Unmarshal(operation.Result, &result); err != nil || result.APKPath == "" {
		t.Fatalf("result = %s (%v)", operation.Result, err)
	}
	want := filepath.Join(config.AppRepackPath, "build_v2", "signed", "x-aligned-debugSigned.apk")
	if result.APKPath != want {
		t.Fatalf("apk_path = %q, want %q", result.APKPath, want)
	}
}

func TestAPKBuildRouteRefusesBeforeStartingWithThePreflightCode(t *testing.T) {
	handler, session, _ := coverageHandler(t)
	handler.APKBuild = operatoragent.APKBuild{Config: operatoragent.Config{}, Operations: handler.Operations}
	recorder := serveAgent(handler, http.MethodPost, apkBuildPath, session, `{}`)
	if recorder.Code != http.StatusConflict {
		t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body)
	}
	var refusal struct {
		Code    string `json:"error_code"`
		Message string `json:"message"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &refusal); err != nil {
		t.Fatal(err)
	}
	if refusal.Code != operatoragent.CodeAPKPreflight {
		t.Fatalf("code = %q", refusal.Code)
	}
	if refusal.Message == "" {
		t.Fatal("the refusal names no failing check")
	}
}

func TestAPKBuildGenericCommandPathStartsTheBuild(t *testing.T) {
	handler, session, _ := coverageHandler(t)
	config := apkHandlerConfig(t)
	handler.APKBuild = operatoragent.APKBuild{Config: config, Operations: handler.Operations}
	recorder := serveAgent(handler, http.MethodPost, commandPrefix+"apk.build", session, `{"reason":"build the APK","semantic_key":"apk-1","payload":{}}`)
	if recorder.Code != http.StatusAccepted {
		t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body)
	}
	waitForHandlerOperation(t, handler)
}
