package agentapi

import (
	"encoding/json"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// guiScriptFiles returns the GUI's own ES modules (the vendored Tabler bundle
// is not one of them).
func guiScriptFiles(t *testing.T) map[string]string {
	t.Helper()
	scripts := map[string]string{}
	err := fs.WalkDir(guiAssets, "guiassets", func(name string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() || strings.Contains(name, "/vendor/") || path.Ext(name) != ".js" {
			return nil
		}
		contents, readErr := guiAssets.ReadFile(name)
		if readErr != nil {
			return readErr
		}
		scripts[name] = string(contents)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(scripts) == 0 {
		t.Fatal("no GUI scripts are embedded")
	}
	return scripts
}

func TestGUIIndexAndAssetsCarryTheStrictPolicy(t *testing.T) {
	handler, _, _ := newForwardingHandler(t)
	cases := map[string]string{
		"/":            "text/html; charset=utf-8",
		"/gui/app.css": "text/css; charset=utf-8",
		"/gui/app.js":  "text/javascript; charset=utf-8",
	}
	for targetPath, contentType := range cases {
		recorder := serveAgent(handler, http.MethodGet, targetPath, "", "")
		if recorder.Code != http.StatusOK {
			t.Fatalf("%s: status = %d, body = %s", targetPath, recorder.Code, recorder.Body)
		}
		if recorder.Header().Get("Content-Security-Policy") != contentSecurityPolicy {
			t.Fatalf("%s: policy = %q", targetPath, recorder.Header().Get("Content-Security-Policy"))
		}
		if recorder.Header().Get("X-Content-Type-Options") != "nosniff" {
			t.Fatalf("%s: missing nosniff", targetPath)
		}
		if recorder.Header().Get("Content-Type") != contentType {
			t.Fatalf("%s: content type = %q", targetPath, recorder.Header().Get("Content-Type"))
		}
		if recorder.Body.Len() == 0 {
			t.Fatalf("%s: empty body", targetPath)
		}
	}
	index := serveAgent(handler, http.MethodGet, "/", "", "")
	for _, reference := range []string{`/gui/app.css`, `/gui/app.js`} {
		if !strings.Contains(index.Body.String(), reference) {
			t.Fatalf("index does not reference %s", reference)
		}
	}
}

// BR8: the browser asks for /favicon.ico before any session exists, so it must
// answer without a token.
func TestGUIFaviconNeedsNoSession(t *testing.T) {
	handler, _, _ := newForwardingHandler(t)
	recorder := serveAgent(handler, http.MethodGet, "/favicon.ico", "", "")
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body)
	}
	if contentType := recorder.Header().Get("Content-Type"); contentType != "image/x-icon" {
		t.Fatalf("content type = %q", contentType)
	}
	if recorder.Body.Len() == 0 {
		t.Fatal("the favicon body is empty")
	}
}

func TestGUIIndexRefusesUnknownAndNonGet(t *testing.T) {
	handler, _, session := newForwardingHandler(t)
	for _, target := range []string{
		"/gui/missing.js",
		"/gui/../app.js",
		"/gui/%2e%2e/app.js",
		"/gui/..%2Fapp.js",
		"/gui/vendor/../../app.js",
		"/gui/README.md",
	} {
		if recorder := serveAgent(handler, http.MethodGet, target, session, ""); recorder.Code != http.StatusNotFound {
			t.Fatalf("%s: status = %d", target, recorder.Code)
		}
	}
	if recorder := serveAgent(handler, http.MethodPost, "/", session, `{}`); recorder.Code != http.StatusNotFound {
		t.Fatalf("POST index: %d", recorder.Code)
	}
}

func newGUIResHandler(t *testing.T) (Handler, string) {
	t.Helper()
	handler, _, session := newForwardingHandler(t)
	otaRoot := t.TempDir()
	resRoot := t.TempDir()
	settings, err := json.Marshal(map[string]any{"lazy_fetch": "auto", "res_path": resRoot})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(otaRoot, "settings.json"), settings, 0o600); err != nil {
		t.Fatal(err)
	}
	handler.OTARoot = otaRoot
	return handler, session
}

func writePicture(t *testing.T, directory, relative string) string {
	t.Helper()
	path := filepath.Join(directory, filepath.FromSlash(relative))
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte{0x89, 'P', 'N', 'G'}, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestGUIResServesAnImageForASession(t *testing.T) {
	handler, session := newGUIResHandler(t)
	roots, err := handler.resRoots()
	if err != nil {
		t.Fatal(err)
	}
	writePicture(t, roots[0], "res/web/images/item.png")

	if recorder := serveAgent(handler, http.MethodGet, "/agent/v1/res/res/web/images/item.png", "", ""); recorder.Code != http.StatusUnauthorized {
		t.Fatalf("without a session: %d %s", recorder.Code, recorder.Body)
	}
	recorder := serveAgent(handler, http.MethodGet, "/agent/v1/res/res/web/images/item.png", session, "")
	if recorder.Code != http.StatusOK {
		t.Fatalf("with a session: %d %s", recorder.Code, recorder.Body)
	}
	if recorder.Header().Get("Content-Type") != "image/png" {
		t.Fatalf("content type = %q", recorder.Header().Get("Content-Type"))
	}
	if recorder.Header().Get("Content-Security-Policy") != contentSecurityPolicy {
		t.Fatalf("res route has no strict policy")
	}
	if recorder.Body.String() != string([]byte{0x89, 'P', 'N', 'G'}) {
		t.Fatalf("body = %q", recorder.Body)
	}
}

// BR11: the configurable-event tab text uses the client's own font, served
// from the same res base as the pictures.
func TestGUIResServesTheClientFont(t *testing.T) {
	handler, session := newGUIResHandler(t)
	roots, err := handler.resRoots()
	if err != nil {
		t.Fatal(err)
	}
	writePicture(t, roots[0], "res/fonts/main_font.ttf")
	recorder := serveAgent(handler, http.MethodGet, "/agent/v1/res/res/fonts/main_font.ttf", session, "")
	if recorder.Code != http.StatusOK {
		t.Fatalf("font status = %d, body = %s", recorder.Code, recorder.Body)
	}
	if recorder.Header().Get("Content-Type") != "font/ttf" {
		t.Fatalf("font content type = %q", recorder.Header().Get("Content-Type"))
	}
}

func TestGUIResRefusesEscapesAndNonImages(t *testing.T) {
	handler, session := newGUIResHandler(t)
	roots, err := handler.resRoots()
	if err != nil {
		t.Fatal(err)
	}
	resRoot := roots[0]
	writePicture(t, resRoot, "res/good.png")
	writePicture(t, resRoot, "res/notes.txt")
	outside := t.TempDir()
	outsidePicture := writePicture(t, outside, "outside.png")
	if err := os.Symlink(outsidePicture, filepath.Join(resRoot, "res", "escaped.png")); err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		name   string
		target string
		status int
	}{
		{name: "parent traversal", target: "/agent/v1/res/../secret.png", status: http.StatusBadRequest},
		{name: "encoded traversal", target: "/agent/v1/res/%2e%2e/secret.png", status: http.StatusBadRequest},
		{name: "encoded slash traversal", target: "/agent/v1/res/..%2Fsecret.png", status: http.StatusBadRequest},
		{name: "backslash traversal", target: "/agent/v1/res/..%5Csecret.png", status: http.StatusBadRequest},
		{name: "absolute", target: "/agent/v1/res//etc/passwd", status: http.StatusBadRequest},
		{name: "symlink out", target: "/agent/v1/res/res/escaped.png", status: http.StatusNotFound},
		{name: "missing", target: "/agent/v1/res/res/missing.png", status: http.StatusNotFound},
		{name: "not an image", target: "/agent/v1/res/res/notes.txt", status: http.StatusBadRequest},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			recorder := serveAgent(handler, http.MethodGet, testCase.target, session, "")
			if recorder.Code != testCase.status {
				t.Fatalf("%s: status = %d, body = %s", testCase.target, recorder.Code, recorder.Body)
			}
			if strings.Contains(recorder.Body.String(), "outside") {
				t.Fatalf("%s leaked an outside file", testCase.target)
			}
		})
	}
}

func newGUIResHandlerWithApk(t *testing.T) (Handler, string, string, string) {
	t.Helper()
	handler, _, session := newForwardingHandler(t)
	otaRoot := t.TempDir()
	resRoot := t.TempDir()
	apkRoot := t.TempDir()
	settings, err := json.Marshal(map[string]any{"lazy_fetch": "auto", "res_path": resRoot, "apk_res_path": apkRoot})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(otaRoot, "settings.json"), settings, 0o600); err != nil {
		t.Fatal(err)
	}
	handler.OTARoot = otaRoot
	return handler, session, resRoot, apkRoot
}

// TestGUIResFallsBackToApkResPath proves the second root serves icons the OTA
// res tree does not carry, res_path wins when both have the path, and the
// symlink escape rule covers the second root too.
func TestGUIResFallsBackToApkResPath(t *testing.T) {
	handler, session, resRoot, apkRoot := newGUIResHandlerWithApk(t)
	writePicture(t, apkRoot, "res/icons/from_apk.png")
	if err := os.MkdirAll(filepath.Join(resRoot, "res", "icons"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(resRoot, "res", "icons", "both.png"), []byte("res-path"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(apkRoot, "res", "icons", "both.png"), []byte("apk-path"), 0o600); err != nil {
		t.Fatal(err)
	}
	outside := writePicture(t, t.TempDir(), "outside.png")
	if err := os.Symlink(outside, filepath.Join(apkRoot, "res", "icons", "escaped.png")); err != nil {
		t.Fatal(err)
	}

	recorder := serveAgent(handler, http.MethodGet, "/agent/v1/res/res/icons/from_apk.png", session, "")
	if recorder.Code != http.StatusOK {
		t.Fatalf("apk root fallback: %d %s", recorder.Code, recorder.Body)
	}
	recorder = serveAgent(handler, http.MethodGet, "/agent/v1/res/res/icons/both.png", session, "")
	if recorder.Code != http.StatusOK || recorder.Body.String() != "res-path" {
		t.Fatalf("res_path must win: %d %q", recorder.Code, recorder.Body)
	}
	if recorder = serveAgent(handler, http.MethodGet, "/agent/v1/res/res/icons/escaped.png", session, ""); recorder.Code != http.StatusNotFound {
		t.Fatalf("apk root symlink out: %d", recorder.Code)
	}
}

// TestGUIResReadsTheRecoveredTreeFirst proves recovered_res_path, the single
// asset base, wins over res_path when both carry the picture.
func TestGUIResReadsTheRecoveredTreeFirst(t *testing.T) {
	handler, session := newGUIResHandler(t)
	resRoot := t.TempDir()
	recoveredRoot := t.TempDir()
	settings, err := json.Marshal(map[string]any{"lazy_fetch": "auto", "res_path": resRoot, "recovered_res_path": recoveredRoot})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(handler.OTARoot, "settings.json"), settings, 0o600); err != nil {
		t.Fatal(err)
	}
	for root, content := range map[string]string{resRoot: "res-path", recoveredRoot: "recovered"} {
		if err := os.MkdirAll(filepath.Join(root, "web", "images"), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, "web", "images", "both.png"), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	recorder := serveAgent(handler, http.MethodGet, "/agent/v1/res/images/both.png", session, "")
	if recorder.Code != http.StatusOK || recorder.Body.String() != "recovered" {
		t.Fatalf("recovered_res_path must win: %d %q", recorder.Code, recorder.Body)
	}
}

// TestGUIResServesTheWritableWebAlias proves a lazily downloaded file under
// res/web/<rest> is served for the catalogue path <rest>, the plain file wins
// when both exist, and the escape guard covers the alias too (G33).
func TestGUIResServesTheWritableWebAlias(t *testing.T) {
	handler, session := newGUIResHandler(t)
	roots, err := handler.resRoots()
	if err != nil {
		t.Fatal(err)
	}
	resRoot := roots[0]
	writePicture(t, resRoot, "web/images/icon/item.png")
	if err := os.MkdirAll(filepath.Join(resRoot, "images", "icon"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(resRoot, "web", "images", "icon"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(resRoot, "images", "icon", "plain.png"), []byte("plain"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(resRoot, "web", "images", "icon", "plain.png"), []byte("alias"), 0o600); err != nil {
		t.Fatal(err)
	}
	outside := writePicture(t, t.TempDir(), "outside.png")
	if err := os.Symlink(outside, filepath.Join(resRoot, "web", "images", "icon", "escaped.png")); err != nil {
		t.Fatal(err)
	}

	recorder := serveAgent(handler, http.MethodGet, "/agent/v1/res/images/icon/item.png", session, "")
	if recorder.Code != http.StatusOK || recorder.Body.String() != string([]byte{0x89, 'P', 'N', 'G'}) {
		t.Fatalf("web alias: %d %q", recorder.Code, recorder.Body)
	}
	recorder = serveAgent(handler, http.MethodGet, "/agent/v1/res/images/icon/plain.png", session, "")
	if recorder.Code != http.StatusOK || recorder.Body.String() != "plain" {
		t.Fatalf("plain path must win: %d %q", recorder.Code, recorder.Body)
	}
	recorder = serveAgent(handler, http.MethodGet, "/agent/v1/res/images/icon/escaped.png", session, "")
	if recorder.Code != http.StatusNotFound {
		t.Fatalf("web alias symlink out: %d", recorder.Code)
	}
}

func TestGUIResUnconfiguredResPathIsNotFound(t *testing.T) {
	handler, session := newGUIResHandler(t)
	handler.OTARoot = t.TempDir()
	recorder := serveAgent(handler, http.MethodGet, "/agent/v1/res/res/good.png", session, "")
	if recorder.Code != http.StatusNotFound {
		t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body)
	}
}

func TestSameOriginBrowserRequestIsAllowed(t *testing.T) {
	handler, _, _ := newForwardingHandler(t)
	request := httptest.NewRequest(http.MethodPost, "/agent/v1/login", strings.NewReader(`{"password":"test password"}`))
	request.Host = handler.Listen
	request.RemoteAddr = "127.0.0.1:5000"
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Origin", "http://"+handler.Listen)
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusOK {
		t.Fatalf("same-origin login: %d %s", recorder.Code, recorder.Body)
	}
	if !strings.Contains(recorder.Body.String(), `"token"`) {
		t.Fatalf("login body = %s", recorder.Body)
	}
}

func TestGUIIndexHasTheAccountMenuPasswordModalAndLogout(t *testing.T) {
	contents, err := guiAssets.ReadFile("guiassets/index.html")
	if err != nil {
		t.Fatal(err)
	}
	index := string(contents)
	for _, identifier := range []string{
		`id="account-menu"`,
		`id="account-button"`,
		`id="change-password-button"`,
		`id="logout-button"`,
		`id="password-modal"`,
		`id="password-form"`,
		`id="current-password"`,
		`id="new-password"`,
		`id="repeat-password"`,
	} {
		if !strings.Contains(index, identifier) {
			t.Fatalf("index.html lacks %s", identifier)
		}
	}
}

func TestEmbeddedGUIBuildsEveryModuleCommandAndRead(t *testing.T) {
	scripts := guiScriptFiles(t)
	fragments := []string{
		"for (const module of modules)",
		"for (const command of commands)",
		"for (const read of reads)",
		"for (const field of command.fields || [])",
		"for (const field of read.fields || [])",
		"field.required",
		"field.enum",
		"field.minimum",
		"field.maximum",
		"command.class === \"maintenance\"",
	}
	for _, fragment := range fragments {
		found := false
		for _, script := range scripts {
			if strings.Contains(script, fragment) {
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("the GUI no longer derives its forms from the registry: missing %q", fragment)
		}
	}
}

func TestEmbeddedGUIRefersOnlyToAgentEndpoints(t *testing.T) {
	scripts := guiScriptFiles(t)
	requestPattern := regexp.MustCompile(`(?:fetch|request)\(\s*"([^"]*)"`)
	namedEndpoint := false
	for name, script := range scripts {
		for _, match := range requestPattern.FindAllStringSubmatch(script, -1) {
			namedEndpoint = true
			if !strings.HasPrefix(match[1], "/agent/v1/") {
				t.Fatalf("%s calls %q, which is not an agent endpoint", name, match[1])
			}
		}
	}
	if !namedEndpoint {
		t.Fatal("the GUI scripts name no agent endpoint")
	}
	index, err := guiAssets.ReadFile("guiassets/index.html")
	if err != nil {
		t.Fatal(err)
	}
	// The inline SVG namespace is a name, not a fetched resource (G37).
	const svgNamespace = "http://www.w3.org/2000/svg"
	for name, script := range scripts {
		script = strings.ReplaceAll(script, svgNamespace, "")
		for _, forbidden := range []string{"http://", "https://", "//cdn."} {
			if strings.Contains(script, forbidden) {
				t.Fatalf("%s references an external resource: %s", name, forbidden)
			}
		}
	}
	for _, forbidden := range []string{"http://", "https://", "//cdn."} {
		if strings.Contains(string(index), forbidden) {
			t.Fatalf("the GUI page references an external resource: %s", forbidden)
		}
	}
}

// TestGUIVendoredAssetsAreEmbeddedAndServed proves every vendored stylesheet and
// script is compiled in, reachable at its /gui/ path and carries the strict
// policy. A vendored file may be referenced by the page or by a page module
// that loads it on demand.
func TestGUIVendoredAssetsAreEmbeddedAndServed(t *testing.T) {
	handler, _, _ := newForwardingHandler(t)
	index, err := guiAssets.ReadFile("guiassets/index.html")
	if err != nil {
		t.Fatal(err)
	}
	references := string(index)
	for _, script := range guiScriptFiles(t) {
		references += script
	}
	served := 0
	err = fs.WalkDir(guiAssets, "guiassets/vendor", func(name string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			return nil
		}
		contentType, serveable := guiContentTypes[strings.ToLower(path.Ext(name))]
		if !serveable {
			return nil
		}
		targetPath := "/gui/" + strings.TrimPrefix(name, guiAssetsRoot)
		if !strings.Contains(references, targetPath) {
			t.Fatalf("no GUI page or module references the vendored file %s", targetPath)
		}
		recorder := serveAgent(handler, http.MethodGet, targetPath, "", "")
		if recorder.Code != http.StatusOK {
			t.Fatalf("%s: status = %d", targetPath, recorder.Code)
		}
		if recorder.Header().Get("Content-Security-Policy") != contentSecurityPolicy {
			t.Fatalf("%s: missing the strict policy", targetPath)
		}
		if recorder.Header().Get("Content-Type") != contentType {
			t.Fatalf("%s: content type = %q", targetPath, recorder.Header().Get("Content-Type"))
		}
		if recorder.Body.Len() == 0 {
			t.Fatalf("%s: empty body", targetPath)
		}
		served++
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if served < 2 {
		t.Fatalf("expected the vendored Tabler css and js, served %d files", served)
	}
}

// TestGUIComponentsAreEmbeddedAndServed proves the shared components and their
// test page are compiled in, reachable under /gui/ and carry the strict policy.
func TestGUIComponentsAreEmbeddedAndServed(t *testing.T) {
	handler, _, _ := newForwardingHandler(t)
	required := []string{
		"guiassets/components.html",
		"guiassets/components/confirm_action.js",
		"guiassets/components/demo.js",
		"guiassets/components/duration_picker.js",
		"guiassets/components/modal.js",
		"guiassets/components/path_picker.js",
		"guiassets/components/player_picker.js",
		"guiassets/components/resource_picker.js",
		"guiassets/components/server_picker.js",
	}
	for _, name := range required {
		if _, err := guiAssets.ReadFile(name); err != nil {
			t.Fatalf("the GUI no longer embeds %s", name)
		}
	}
	served := 0
	err := fs.WalkDir(guiAssets, "guiassets/components", func(name string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if entry.IsDir() {
			return nil
		}
		contentType, serveable := guiContentTypes[strings.ToLower(path.Ext(name))]
		if !serveable {
			t.Fatalf("%s has no serveable content type", name)
		}
		targetPath := "/gui/" + strings.TrimPrefix(name, guiAssetsRoot)
		recorder := serveAgent(handler, http.MethodGet, targetPath, "", "")
		if recorder.Code != http.StatusOK {
			t.Fatalf("%s: status = %d", targetPath, recorder.Code)
		}
		if recorder.Header().Get("Content-Security-Policy") != contentSecurityPolicy {
			t.Fatalf("%s: missing the strict policy", targetPath)
		}
		if recorder.Header().Get("Content-Type") != contentType {
			t.Fatalf("%s: content type = %q", targetPath, recorder.Header().Get("Content-Type"))
		}
		if recorder.Body.Len() == 0 {
			t.Fatalf("%s: empty body", targetPath)
		}
		served++
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if served < len(required)-1 {
		t.Fatalf("served %d component files, want at least %d", served, len(required)-1)
	}

	recorder := serveAgent(handler, http.MethodGet, "/gui/components.html", "", "")
	if recorder.Code != http.StatusOK {
		t.Fatalf("components page: status = %d", recorder.Code)
	}
	if recorder.Header().Get("Content-Security-Policy") != contentSecurityPolicy {
		t.Fatalf("components page: missing the strict policy")
	}
	if recorder.Header().Get("Content-Type") != "text/html; charset=utf-8" {
		t.Fatalf("components page: content type = %q", recorder.Header().Get("Content-Type"))
	}
	page := recorder.Body.String()
	for _, reference := range []string{"/gui/app.css", "/gui/components/demo.js", "/gui/vendor/tabler-1.7.3/tabler.min.css"} {
		if !strings.Contains(page, reference) {
			t.Fatalf("components page does not reference %s", reference)
		}
	}
	for _, identifier := range []string{
		`id="components-view"`, `id="login-form"`,
		`id="open-server-picker"`, `id="server-output"`,
		`id="open-player-picker"`, `id="player-output"`,
		`id="open-resource-picker"`, `id="resource-output"`,
		`id="open-duration-picker"`, `id="duration-output"`,
		`id="open-confirm-action"`, `id="confirm-output"`,
	} {
		if !strings.Contains(page, identifier) {
			t.Fatalf("components page lacks %s", identifier)
		}
	}
	if len(regexp.MustCompile(`<script[^>]*>`).FindAllString(page, -1)) == 0 {
		t.Fatal("the components page carries no script")
	}
	for _, tag := range regexp.MustCompile(`<script[^>]*>`).FindAllString(page, -1) {
		if !strings.Contains(tag, "src=") {
			t.Fatalf("the components page carries an inline script tag: %s", tag)
		}
	}
}

// TestGUIPagesAreEmbeddedAndServed proves every page module is compiled in,
// reachable under /gui/pages/ with its content type and the strict policy, and
// exports the renderPage entry the shell loads.
func TestGUIPagesAreEmbeddedAndServed(t *testing.T) {
	handler, _, _ := newForwardingHandler(t)
	required := []string{
		"guiassets/pages/accounts.js",
		"guiassets/pages/backups.js",
		"guiassets/pages/battle_simulation.js",
		"guiassets/pages/dashboard.js",
		"guiassets/pages/events.js",
		"guiassets/pages/gm.js",
		"guiassets/pages/logs.js",
		"guiassets/pages/mail.js",
		"guiassets/pages/notices.js",
		"guiassets/pages/ota.js",
		"guiassets/pages/players.js",
		"guiassets/pages/rewards.js",
		"guiassets/pages/server.js",
		"guiassets/pages/skinshop.js",
		"guiassets/pages/settings.js",
		"guiassets/pages/world.js",
	}
	for _, name := range required {
		contents, err := guiAssets.ReadFile(name)
		if err != nil {
			t.Fatalf("the GUI no longer embeds %s", name)
		}
		if !strings.Contains(string(contents), "export function renderPage(container") {
			t.Fatalf("%s does not export renderPage(container, ...)", name)
		}
	}
	served := 0
	err := fs.WalkDir(guiAssets, "guiassets/pages", func(name string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if entry.IsDir() {
			return nil
		}
		contentType, serveable := guiContentTypes[strings.ToLower(path.Ext(name))]
		if !serveable {
			t.Fatalf("%s has no serveable content type", name)
		}
		targetPath := "/gui/" + strings.TrimPrefix(name, guiAssetsRoot)
		recorder := serveAgent(handler, http.MethodGet, targetPath, "", "")
		if recorder.Code != http.StatusOK {
			t.Fatalf("%s: status = %d", targetPath, recorder.Code)
		}
		if recorder.Header().Get("Content-Security-Policy") != contentSecurityPolicy {
			t.Fatalf("%s: missing the strict policy", targetPath)
		}
		if recorder.Header().Get("Content-Type") != contentType {
			t.Fatalf("%s: content type = %q", targetPath, recorder.Header().Get("Content-Type"))
		}
		if recorder.Body.Len() == 0 {
			t.Fatalf("%s: empty body", targetPath)
		}
		served++
		return nil
	})
	if err != nil {
		t.Fatalf("walk the pages: %v", err)
	}
	if served < len(required) {
		t.Fatalf("served %d page files, want at least %d", served, len(required))
	}
}

// TestGUIOTAPublishAndBackupControlsKeepTheirFix proves the four owner-reported
// operator glitches stay wired: the publish hint and active style, the page
// reload after a lane action, the exclusive restore/select controls, and the
// streaming restore request.
func TestGUIOTAPublishAndBackupControlsKeepTheirFix(t *testing.T) {
	ota, err := guiAssets.ReadFile("guiassets/pages/ota.js")
	if err != nil {
		t.Fatal(err)
	}
	for _, fragment := range []string{"ota-publish-hint-", "btn-warning", "refreshPublish", "reloadPage"} {
		if !strings.Contains(string(ota), fragment) {
			t.Fatalf("ota.js lost %q", fragment)
		}
	}
	backups, err := guiAssets.ReadFile("guiassets/pages/backups.js")
	if err != nil {
		t.Fatal(err)
	}
	for _, fragment := range []string{"stream: true", "input[type=radio]"} {
		if !strings.Contains(string(backups), fragment) {
			t.Fatalf("backups.js lost %q", fragment)
		}
	}
	expandable, err := guiAssets.ReadFile("guiassets/components/expandable_list.js")
	if err != nil {
		t.Fatal(err)
	}
	for _, fragment := range []string{
		`control.type = mode === "single" ? "radio" : "checkbox";`,
		`control.addEventListener("click", (event) => event.stopPropagation());`,
	} {
		if !strings.Contains(string(expandable), fragment) {
			t.Fatalf("expandable_list.js lost %q", fragment)
		}
	}
	styles, err := guiAssets.ReadFile("guiassets/app.css")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(styles), "cursor: not-allowed") {
		t.Fatal("app.css lost the disabled-button cursor")
	}
}

// TestGUIIndexReferencesOnlySameOriginAssets keeps the page free of a CDN and
// of inline script, so the CSP stays self-only.

// TestGUIExpandableListCarriesTheC1Behaviour proves the shared list keeps the
// C1 obligations: exclusive open rows, lazy detail built once, selection reset
// on an action switch, action enabled state and paging.
func TestGUIExpandableListCarriesTheC1Behaviour(t *testing.T) {
	contents, err := guiAssets.ReadFile("guiassets/components/expandable_list.js")
	if err != nil {
		t.Fatal(err)
	}
	list := string(contents)
	required := []struct {
		behaviour string
		fragment  string
	}{
		{"exclusive open rows", `details.setAttribute("name", listIdentifier);`},
		{"lazy detail built once", `if (view.detailState !== "idle") {`},
		{"detail state marked before the call", `view.detailState = "loading";`},
		{"selection reset on action switch", `function chooseAction(action) {`},
		{"cleared selection", `selectedIndexes.clear();`},
		{"controls rebuilt for the chosen action", `applySelectionMode();`},
		{"action enabled state", `entry.button.disabled = busy || !selectionFits(entry.action);`},
		{"paging load more", `actionButton("Load more", false, listIdentifier + "-load-more");`},
		{"paging cursor", `nextAfter = answer && typeof answer.next === "string" ? answer.next : "";`},
		{"one alert paragraph", `const failure = errorParagraph();`},
		{"labelled selection control", `control.setAttribute("aria-label", "Select " + view.summary.title);`},
		{"popup uses the wide modal", `wide: true,`},
		{"popup mounts the shared list", `mountExpandableList(dialog.body, Object.assign({}, settings, { popup: true }));`},
	}
	for _, item := range required {
		if !strings.Contains(list, item.fragment) {
			t.Fatalf("expandable_list.js lost the %s wiring %q", item.behaviour, item.fragment)
		}
	}
}

// TestGUICollapsibleSectionRemembersItsOpenState proves C2 keeps one session
// storage value per page and id.
func TestGUICollapsibleSectionRemembersItsOpenState(t *testing.T) {
	contents, err := guiAssets.ReadFile("guiassets/components/section.js")
	if err != nil {
		t.Fatal(err)
	}
	section := string(contents)
	for _, fragment := range []string{
		`const storageKey = storagePrefix + ":" + page + ":" + identifier;`,
		`element.className = "card section-card";`,
		`element.open = stored === null ? settings.open === true : stored;`,
		`element.addEventListener("toggle", () => writeOpenState(storageKey, element.open));`,
		`sessionStorage.setItem(storageKey, open ? "open" : "closed");`,
	} {
		if !strings.Contains(section, fragment) {
			t.Fatalf("section.js lost %q", fragment)
		}
	}
}

// TestGUIBackupsUsesTheSharedListAndRecordedFacts proves the G44 page composes
// the shared list and section, and BR10 names old manifests "not recorded".
func TestGUIBackupsUsesTheSharedListAndRecordedFacts(t *testing.T) {
	contents, err := guiAssets.ReadFile("guiassets/pages/backups.js")
	if err != nil {
		t.Fatal(err)
	}
	page := string(contents)
	for _, fragment := range []string{
		`import { mountExpandableList, openListPopup } from "../components/expandable_list.js";`,
		`import { collapsibleSection } from "../components/section.js";`,
		`collapsibleSection("Schedule and retention"`,
		`collapsibleSection("Automatic snapshots"`,
		`openListPopup({`,
		`title: "Manual snapshots"`,
		`manualOrder`,
		`"Pin / Unpin"`,
		`"Restore one player"`,
		`openPlayerPicker({ title: "Restore one player", single: true })`,
		`"The player's current data is saved to player_exports first. "`,
		`"Prune"`,
		`stream: true`,
		`return presentText(value, "not recorded");`,
	} {
		if !strings.Contains(page, fragment) {
			t.Fatalf("backups.js lost %q", fragment)
		}
	}
	for _, fragment := range []string{`presentText(entry.backend_version, "unknown")`, `presentNumber(entry.migration, "unknown")`} {
		if strings.Contains(page, fragment) {
			t.Fatalf("backups.js still calls an unrecorded manifest fact unknown: %q", fragment)
		}
	}
}

func TestGUIIndexReferencesOnlySameOriginAssets(t *testing.T) {
	contents, err := guiAssets.ReadFile("guiassets/index.html")
	if err != nil {
		t.Fatal(err)
	}
	index := string(contents)
	references := regexp.MustCompile(`(?:src|href)="([^"]*)"`).FindAllStringSubmatch(index, -1)
	if len(references) == 0 {
		t.Fatal("the page references no scripts or stylesheets")
	}
	for _, reference := range references {
		if !strings.HasPrefix(reference[1], "/") || strings.HasPrefix(reference[1], "//") {
			t.Fatalf("the page references %q outside the agent origin", reference[1])
		}
	}
	for _, tag := range regexp.MustCompile(`<script[^>]*>`).FindAllString(index, -1) {
		if !strings.Contains(tag, "src=") {
			t.Fatalf("the page carries an inline script tag: %s", tag)
		}
	}
	if strings.Contains(scriptDirective(contentSecurityPolicy), "unsafe-inline") {
		t.Fatal("the GUI policy allows inline script")
	}
	if !strings.Contains(contentSecurityPolicy, "style-src 'self' 'unsafe-inline'") {
		t.Fatalf("the GUI policy lost the xterm style exception: %s", contentSecurityPolicy)
	}
	if !strings.Contains(contentSecurityPolicy, "script-src 'self'") {
		t.Fatalf("the GUI policy is not self-only for scripts: %s", contentSecurityPolicy)
	}
}

// TestGUIBrowserReviewFixesKeepTheirWiring proves the BR3/BR5/BR6/BR7/BR9/BR11
// fixes stay wired after later page edits.
func TestGUIBrowserReviewFixesKeepTheirWiring(t *testing.T) {
	ota, err := guiAssets.ReadFile("guiassets/pages/ota.js")
	if err != nil {
		t.Fatal(err)
	}
	for _, fragment := range []string{"blockedStale", "stagedRollback", "stage it again with the rollback acknowledgement", "publishHint.hidden = allowed || blockedStale"} {
		if !strings.Contains(string(ota), fragment) {
			t.Fatalf("ota.js lost the stale-publish guard %q", fragment)
		}
	}

	advanced, err := guiAssets.ReadFile("guiassets/advanced.js")
	if err != nil {
		t.Fatal(err)
	}
	for _, fragment := range []string{"prefillSources", "/agent/v1/reads/ota.status", "body.settings_invalid", "setControlValue"} {
		if !strings.Contains(string(advanced), fragment) {
			t.Fatalf("advanced.js lost the settings prefill %q", fragment)
		}
	}

	dashboard, err := guiAssets.ReadFile("guiassets/pages/dashboard.js")
	if err != nil {
		t.Fatal(err)
	}
	for _, fragment := range []string{"serverURLCard", "dashboard-server-url-copy", "isLocalPingTarget", "dashboard-local-ports", "cloudflareText", "versionNote"} {
		if !strings.Contains(string(dashboard), fragment) {
			t.Fatalf("dashboard.js lost the BR6/BR7 fix %q", fragment)
		}
	}

	players, err := guiAssets.ReadFile("guiassets/pages/players.js")
	if err != nil {
		t.Fatal(err)
	}
	for _, fragment := range []string{"../target_picker.js", "players-logout-target", "reset-target", "logoutTargetValue"} {
		if !strings.Contains(string(players), fragment) {
			t.Fatalf("players.js lost the shared target picker %q", fragment)
		}
	}
	if strings.Contains(string(players), "radioChoice(") {
		t.Fatal("players.js still builds its own scope radios")
	}

	staging, err := guiAssets.ReadFile("guiassets/pages/events_configurable.js")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(staging), "assetBasePath + \"fonts/main_font.ttf\"") {
		t.Fatal("events_configurable.js no longer reads the font from the shared asset base")
	}
	pictures, err := guiAssets.ReadFile("guiassets/pictures.js")
	if err != nil {
		t.Fatal(err)
	}
	for _, fragment := range []string{"export const assetBasePath", "pictureRequests", "requestPicture"} {
		if !strings.Contains(string(pictures), fragment) {
			t.Fatalf("pictures.js lost the cached asset base %q", fragment)
		}
	}
}

// TestGUIEventsScheduleOffersTheStagedRuns proves the events page lists the
// staged runs of the ticked event and sends the chosen run_id, leaving it out
// when the picker is blank (I11A_SKIN_EVENT_BUILDER_V1 rule 7).
func TestGUIEventsScheduleOffersTheStagedRuns(t *testing.T) {
	contents, err := guiAssets.ReadFile("guiassets/pages/events.js")
	if err != nil {
		t.Fatal(err)
	}
	events := string(contents)
	for _, fragment := range []string{
		`const commandRunList = "events.run.list";`,
		`String(run.activity_id) === identifier`,
		`select.disabled = runs.length === 0;`,
		`if (targets[index].runID !== null) {`,
		`payload.run_id = targets[index].runID;`,
		`"run #" + entity.run_id`,
		`runSuffix(row.group.run_id)`,
	} {
		if !strings.Contains(events, fragment) {
			t.Fatalf("events.js lost the staged-run schedule wiring %q", fragment)
		}
	}
	staging, err := guiAssets.ReadFile("guiassets/pages/events_configurable.js")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(staging), "options.onRunStaged()") {
		t.Fatal("events_configurable.js no longer refreshes the schedule run picker after staging")
	}
}

// TestGUIEventsPageShowsTheOverviewAssetsAndCustomEvents proves the G39, G40,
// G41 and BR12 wiring: the overview counts and three list buttons, the shared
// expandable list with the asset filter and row actions, the asset status read,
// the schedule prefill, and the Custom events section with its preview.
func TestGUIEventsPageShowsTheOverviewAssetsAndCustomEvents(t *testing.T) {
	contents, err := guiAssets.ReadFile("guiassets/pages/events.js")
	if err != nil {
		t.Fatal(err)
	}
	page := string(contents)
	for _, fragment := range []string{
		`const readAssetStatus = "/agent/v1/reads/events.asset_status";`,
		`import { mountExpandableList, openListPopup } from "../components/expandable_list.js";`,
		`import { collapsibleSection } from "../components/section.js";`,
		`id = "events-active-count"`,
		`"events-running"`,
		`"events-scheduled"`,
		`"events-catalogue"`,
		`" of " + ready + " active"`,
		`"Running (" + liveRows("RUNNING").length + ")"`,
		`"Scheduled (" + liveRows("SCHEDULED").length + ")"`,
		`"Catalogue (" + state.definitions.length + ")"`,
		`text: "Complete only"`,
		`text: "With gaps"`,
		`return entry.verdict === "COMPLETE";`,
		`return entry.verdict === "GAPS";`,
		`if (entry.verdict === "COMPLETE") {`,
		`label: "Schedule",`,
		`run: (selected) => prefillSchedule(selected[0].definition.activity_id),`,
		`box.checked = true;`,
		`commandCancel = "events.cancel";`,
		`cancelOccurrence`,
		`extendOccurrence`,
		`endOccurrenceNow`,
		`makeOccurrencePermanent`,
		`"days left"`,
		`"starts in"`,
		`needs publish `,
		`pictureElement("images/activities/" + identifier + ".png")`,
		`collapsibleSection("Custom events"`,
		`mountConfigurableEvents(formHost, pageContext, {`,
		`template: row.template,`,
		`embedded: true,`,
		`identifierPrefix: prefix,`,
		`label: "1149 · Double Skin Consume",`,
		`label: "1185 · Academy Supermarket",`,
		`openTemplatePreview`,
		`pictureElement(slot.path)`,
		`onMounted: (instance, modal) => {`,
	} {
		if !strings.Contains(page, fragment) {
			t.Fatalf("events.js lacks the G39/G40/G41 wiring %q", fragment)
		}
	}

	staging, err := guiAssets.ReadFile("guiassets/pages/events_configurable.js")
	if err != nil {
		t.Fatal(err)
	}
	configurable := string(staging)
	for _, fragment := range []string{
		`const embedded = options.embedded === true;`,
		`const identifierPrefix = typeof options.identifierPrefix === "string"`,
		`function identifier(name) {`,
		`identifier("events-run-rows")`,
		`identifier("events-run-tab")`,
		`identifier("events-market-rows")`,
		`identifier(side + "-zoom")`,
		`if (selectedTemplate === academyTemplateID) {`,
		`drawTab(tabCanvas, tabWidth, tabHeight, false);`,
		`[["left", canvases.left], ["right", canvases.right], ["tab", tabCanvas], ["selected_tab", selectedCanvas]]`,
	} {
		if !strings.Contains(configurable, fragment) {
			t.Fatalf("events_configurable.js lacks the G41 embedded-form wiring %q", fragment)
		}
	}

	expandable, err := guiAssets.ReadFile("guiassets/components/expandable_list.js")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(expandable), "settings.onMounted(mounted, dialog);") {
		t.Fatal("expandable_list.js does not expose the mounted list and dialog to the page")
	}
}

// TestGUIBattleSimulationPageKeepsTheRouteSwitchIntact proves the page stays
// wired to the shared route read and the two operator commands: the table only
// lists server-resolved modes, a change is staged and applied with the revision
// it was read at, a stale revision reloads and says so, the always-client modes
// are named, and the bench line points at the CLI. It also proves the shell
// registers the page in the nav.
func TestGUIBattleSimulationPageKeepsTheRouteSwitchIntact(t *testing.T) {
	contents, err := guiAssets.ReadFile("guiassets/pages/battle_simulation.js")
	if err != nil {
		t.Fatal(err)
	}
	page := string(contents)
	for _, fragment := range []string{
		`const routeStatusRead = "/agent/v1/reads/tuning.combat_route.status";`,
		`const routeRevisionsRead = "/agent/v1/reads/tuning.combat_route.revisions";`,
		`const routeSetCommand = "/agent/v1/commands/tuning.combat_route.set";`,
		`const routeRestoreCommand = "/agent/v1/commands/tuning.combat_route.restore";`,
		`const routeResetCommand = "/agent/v1/commands/tuning.combat_route.reset";`,
		`const benchStartCommand = "/agent/v1/commands/combat.client_bench.start";`,
		`const benchStatusRead = "/agent/v1/reads/combat.client_bench.status";`,
		`const staleRevisionCode = "OPERATOR_REVISION_STALE";`,
		`const fallbackNone = "NONE";`,
		`input.name = "battle-fallback";`,
		`payload.fallback = value;`,
		`showFallback(fallback);`,
		`" · fallback "`,
		`" · client failures without a fallback: "`,
		`Array.isArray(jobs.last_reasons)`,
		`expected_revision: revision,`,
		`mode.simulation === serverSimulation`,
		`row.configured === autoRoute`,
		`"automatic (now "`,
		`routeChoice(row, "AUTO", "Automatic")`,
		`input.disabled = !row.client_capable;`,
		`payload.modes[key] = route;`,
		`"All on server"`,
		`"All on the player's phone"`,
		`"Custom per mode"`,
		`battleRouteGroup(state.status.modes)`,
		`if (input.value === battleRouteCustom) {`,
		`void applyAllModes(input.value);`,
		`const route = group === battleRouteServer ? "SERVER" : "CLIENT";`,
		`for (const mode of switchableModes()) {`,
		`payload.modes[mode.mode] = route;`,
		`editableDocument()`,
		`delete payload.modes[entry.mode];`,
		`Array.isArray(state.status.unregistered)`,
		`benchAccountLabel.htmlFor = "battle-simulation-bench-account";`,
		`benchPerModeLabel.htmlFor = "battle-simulation-bench-per-mode";`,
		`benchForm.append(benchAccountLabel, benchAccount, benchPerModeLabel, benchPerMode, benchStart, benchRefresh);`,
		`"These modes already run the battle on the player's device and cannot be changed: "`,
		`"battle-simulation-bench-results"`,
		`"battle-simulation-bench-refresh"`,
		`"battle-simulation-revisions"`,
		`"battle-simulation-jobs"`,
		`"Last admission refusals (newest first): "`,
		`"Bench excluded: "`,
		`benchStatusRead + "?bench_id=" + encodeURIComponent(benchID)`,
		`payload: { account_id: account, per_mode: perMode }`,
		`title: "Reset to shipped defaults"`,
		`summary: changeSummary(changes)`,
		`reset.disabled = false;`,
	} {
		if !strings.Contains(page, fragment) {
			t.Fatalf("battle_simulation.js lost %q", fragment)
		}
	}
	shell, err := guiAssets.ReadFile("guiassets/shell.js")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(shell), `{ id: "battle_simulation", label: "Battle simulation engine", group: "Game" }`) {
		t.Fatal("shell.js no longer registers the Battle simulation engine page")
	}
}

// TestGUISkinShopPageKeepsTheOverlayWiring pins the Skin Shop page: it reads
// the overlay, the resolved catalogue and the history, writes the whole
// document at the revision it was read at, and restores or resets through the
// existing tuning commands.
func TestGUISkinShopPageKeepsTheOverlayWiring(t *testing.T) {
	contents, err := guiAssets.ReadFile("guiassets/pages/skinshop.js")
	if err != nil {
		t.Fatal(err)
	}
	page := string(contents)
	for _, fragment := range []string{
		`const currentRead = "/agent/v1/reads/tuning.skinshop.get";`,
		`const catalogueRead = "/agent/v1/reads/tuning.skinshop.catalog";`,
		`const revisionsRead = "/agent/v1/reads/tuning.skinshop.revisions";`,
		`const setCommand = "/agent/v1/commands/tuning.skinshop.set";`,
		`const restoreCommand = "/agent/v1/commands/tuning.skinshop.restore";`,
		`const resetCommand = "/agent/v1/commands/tuning.skinshop.reset";`,
		`const staleRevisionCode = "OPERATOR_REVISION_STALE";`,
		`const modes = ["stock_only", "all_skins", "manual", "auto_rotate"];`,
		`const stockOnlyCurrencies = [9, 10];`,
		`rotationGroup.hidden = !automatic;`,
		`expected_revision: revision,`,
		`payload: payload,`,
		`"skinshop-mode"`,
		`"skinshop-global-discount"`,
		`"skinshop-only-visible"`,
		`"skinshop-only-overridden"`,
		`"skinshop-apply"`,
		`"skinshop-reset"`,
		`"skinshop-revisions"`,
		`title: "Reset the skin shop to factory"`,
		`title: "Restore skin shop revision "`,
	} {
		if !strings.Contains(page, fragment) {
			t.Fatalf("skinshop.js lost %q", fragment)
		}
	}
	shell, err := guiAssets.ReadFile("guiassets/shell.js")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(shell), `{ id: "skinshop", label: "Skin Shop", group: "Game" }`) {
		t.Fatal("shell.js no longer registers the Skin Shop page")
	}
}

// TestGUIWordingKeepsInternalValuesOffTheScreen pins BR18: the battle routes,
// job states, revision commands and raw ISO timestamps read as operator words
// and local time, the set uuid lives in a title, sizes read in KB or MB with
// the byte count in a title, and the stale-staged note appears once per lane.
func TestGUIWordingKeepsInternalValuesOffTheScreen(t *testing.T) {
	battle, err := guiAssets.ReadFile("guiassets/pages/battle_simulation.js")
	if err != nil {
		t.Fatal(err)
	}
	page := string(battle)
	for _, fragment := range []string{
		`ISSUED: "waiting for the phone",`,
		`UPLOADED: "simulated on the phone",`,
		`FALLBACK: "fell back to the server",`,
		`SERVER: "server",`,
		`CLIENT: "player's phone",`,
		`AUTO: "automatic",`,
		`factory: "Shipped defaults",`,
		`routeText(row.effective)`,
		`jobStateText(count.state)`,
		`applied.append(formatTime(revision.applied_at));`,
		`time.append(formatTime(row.at));`,
		`refusals.map(formatTimeText)`,
		`command.title = revision.command;`,
		`formatTimeText(auto.reset_at_restart)`,
	} {
		if !strings.Contains(page, fragment) {
			t.Fatalf("battle_simulation.js lost the BR18 wording %q", fragment)
		}
	}
	if strings.Contains(page, "revision.command, revision.applied_at") {
		t.Fatal("battle_simulation.js still prints the raw revision command and ISO timestamp")
	}

	notices, err := guiAssets.ReadFile("guiassets/pages/notices.js")
	if err != nil {
		t.Fatal(err)
	}
	page = string(notices)
	for _, fragment := range []string{
		`formatTime(view.starts_at)`,
		`line.title = "set " + view.set_id;`,
		`"Start date (YYYY-MM-DD, for example 2026-12-06)"`,
	} {
		if !strings.Contains(page, fragment) {
			t.Fatalf("notices.js lost the BR18 wording %q", fragment)
		}
	}
	for _, lost := range []string{`"set " + view.set_id + " · "`, "format UNKNOWN"} {
		if strings.Contains(page, lost) {
			t.Fatalf("notices.js still shows the internal value %q", lost)
		}
	}

	ota, err := guiAssets.ReadFile("guiassets/pages/ota.js")
	if err != nil {
		t.Fatal(err)
	}
	page = string(ota)
	for _, fragment := range []string{
		`formatBytes(bytes)`,
		`cell.title = String(bytes) + " bytes";`,
		`publishHint.hidden = allowed || blockedStale;`,
	} {
		if !strings.Contains(page, fragment) {
			t.Fatalf("ota.js lost the BR18 wording %q", fragment)
		}
	}
	if strings.Contains(page, `return Number(size) + " bytes";`) {
		t.Fatal("ota.js still prints a size in raw bytes")
	}
}

// TestGUIFormatBytesReadsAsKBOrMB evaluates the shared size helper the OTA page
// prints: a byte count reads as KB, MB or GB (BR18).
func TestGUIFormatBytesReadsAsKBOrMB(t *testing.T) {
	contents, err := guiAssets.ReadFile("guiassets/components/format.js")
	if err != nil {
		t.Fatal(err)
	}
	directory := t.TempDir()
	if err := os.WriteFile(filepath.Join(directory, "format.mjs"), contents, 0o600); err != nil {
		t.Fatal(err)
	}
	script := `
import { formatBytes } from "./format.mjs";
const cases = [
  [0, "unknown"],
  [512, "512 bytes"],
  [1536, "1.5 KB"],
  [1048576, "1 MB"],
  [220200960, "210 MB"],
  [1610612736, "1.5 GB"],
];
for (const [input, want] of cases) {
  const got = formatBytes(input);
  if (got !== want) {
    console.error("formatBytes", input, "=", got, "want", want);
    process.exit(1);
  }
}
`
	command := exec.Command("node", "--input-type=module", "-e", script)
	command.Dir = directory
	if output, err := command.CombinedOutput(); err != nil {
		t.Fatalf("formatBytes test failed: %v\n%s", err, output)
	}
}

// TestGUIBattleRouteGroupShowsCustomWhenMixed evaluates the page's pure switch
// helper: server when every switchable mode is SERVER, client when every one is
// CLIENT, and custom for a mixed document, AUTO or an empty set.
func TestGUIBattleRouteGroupShowsCustomWhenMixed(t *testing.T) {
	contents, err := guiAssets.ReadFile("guiassets/pages/battle_route_group.js")
	if err != nil {
		t.Fatal(err)
	}
	directory := t.TempDir()
	if err := os.WriteFile(filepath.Join(directory, "battle_route_group.mjs"), contents, 0o600); err != nil {
		t.Fatal(err)
	}
	script := `
import { battleRouteGroup } from "./battle_route_group.mjs";
const server = (configured) => ({ simulation: "SERVER", client_capable: true, configured });
const cases = [
  { modes: [server("SERVER"), server("SERVER")], want: "server" },
  { modes: [server("CLIENT"), server("CLIENT")], want: "client" },
  { modes: [server("SERVER"), server("CLIENT")], want: "custom" },
  { modes: [server("AUTO"), server("SERVER")], want: "custom" },
  { modes: [server("SERVER"), { simulation: "CLIENT", client_capable: true, configured: "CLIENT" }], want: "server" },
  { modes: [{ simulation: "SERVER", client_capable: false, configured: "SERVER" }], want: "custom" },
  { modes: [], want: "custom" },
];
for (const item of cases) {
  const got = battleRouteGroup(item.modes);
  if (got !== item.want) {
    console.error("battleRouteGroup", JSON.stringify(item.modes), "=", got, "want", item.want);
    process.exit(1);
  }
}
`
	command := exec.Command("node", "--input-type=module", "-e", script)
	command.Dir = directory
	if output, err := command.CombinedOutput(); err != nil {
		t.Fatalf("battle route group test failed: %v\n%s", err, output)
	}
}

// TestGUITerminalUsesOnePasswordModal proves the page owns one password dialog,
// closes it when the login view appears, and styles a viewport backdrop (BR4).
func TestGUITerminalUsesOnePasswordModal(t *testing.T) {
	contents, err := guiAssets.ReadFile("guiassets/pages/terminal.js")
	if err != nil {
		t.Fatal(err)
	}
	page := string(contents)
	for _, fragment := range []string{
		`dialog.id = "terminal-password-dialog";`,
		`function showPasswordPrompt() {`,
		`if (dialog.open || state.terminalID !== "") {`,
		`if (loginView !== null && loginView.hidden === false) {`,
		`loginObserver.observe(loginView, { attributes: true, attributeFilter: ["hidden"] });`,
		`closePasswordPrompt();`,
		`connect.id = "terminal-connect";`,
		`connect.addEventListener("click", () => {`,
		"It runs gxb-operator commands only; it is not a system shell.",
	} {
		if !strings.Contains(page, fragment) {
			t.Fatalf("terminal.js lost the single password modal wiring %q", fragment)
		}
	}
	if strings.Count(page, "dialog.showModal()") != 1 {
		t.Fatalf("terminal.js opens the password dialog from %d places, want one", strings.Count(page, "dialog.showModal()"))
	}
	if strings.Contains(page, "dialogPassword.value = \"\";\n  showPasswordPrompt();") {
		t.Fatal("terminal.js still opens the password dialog when the page loads")
	}
	styles, err := guiAssets.ReadFile("guiassets/app.css")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(styles), "#terminal-password-dialog::backdrop") {
		t.Fatal("app.css does not style the terminal password backdrop")
	}
}

// TestGUIEventsConfigurableOffersAcademyMarket proves the composer exposes the
// 1185 academy_market template, its shipped goods table and its code-only
// validate/stage flow beside the existing 1149 skin template.
func TestGUIEventsConfigurableOffersAcademyMarket(t *testing.T) {
	contents, err := guiAssets.ReadFile("guiassets/pages/events_configurable.js")
	if err != nil {
		t.Fatal(err)
	}
	page := string(contents)
	for _, fragment := range []string{
		"const academyTemplateID = \"academy_market\";",
		"\"1185 · Academy Supermarket\"",
		"templateSelect.id = identifier(\"events-run-template\");",
		"rowsHost.id = identifier(\"events-market-rows\");",
		"template: academyTemplateID,",
		"activity_id: academyActivityID,",
		"market_rows: market.rows.map",
		"openResourcePicker({ title: \"Pick a market item\"",
		"heroToggle.type = \"checkbox\";",
		"heroToggle.checked = row.hero === true;",
		"row.hero = heroToggle.checked;",
		"Reset to shipped defaults",
		"Add slot",
		"Build and publish a code OTA release carrying this run, then schedule 1185 with run_id ",
		"options.onRunStaged()",
	} {
		if !strings.Contains(page, fragment) {
			t.Fatalf("events_configurable.js lost the academy market wiring %q", fragment)
		}
	}
}

// scriptDirective returns the script-src directive of a policy string.
func scriptDirective(policy string) string {
	start := strings.Index(policy, "script-src")
	if start < 0 {
		return ""
	}
	directive := policy[start:]
	if end := strings.Index(directive, ";"); end >= 0 {
		directive = directive[:end]
	}
	return directive
}

// TestGUIOperatorReviewFixesKeepTheirWiring proves the 2026-12-05 owner review
// fixes stay in the pages: the dashboard paints the facts first and lost its
// Refresh button (G33), Backups saves through an Apply button (G34), the player
// summary names a failed read (G36), the OTA asset lists stay collapsed (G37),
// and Mail previews live with a two-step Send (G38).
func TestGUIOperatorReviewFixesKeepTheirWiring(t *testing.T) {
	dashboard, err := guiAssets.ReadFile("guiassets/pages/dashboard.js")
	if err != nil {
		t.Fatal(err)
	}
	page := string(dashboard)
	if strings.Contains(page, `id = "dashboard-refresh"`) || strings.Contains(page, `actionButton("Refresh"`) {
		t.Fatal("dashboard.js brought the Refresh button back")
	}
	if !strings.Contains(page, "await loadSummary(overview, details, status);") ||
		!strings.Contains(page, "await loadPings(pings);") {
		t.Fatal("dashboard.js no longer loads the facts before the graphs")
	}
	if strings.Index(page, "await loadSummary(") > strings.Index(page, "await loadPings(") {
		t.Fatal("dashboard.js requests the graphs before the facts")
	}
	if !strings.Contains(page, "dashboard-refresh-seconds") {
		t.Fatal("dashboard.js lost the auto-refresh interval control")
	}

	backups, err := guiAssets.ReadFile("guiassets/pages/backups.js")
	if err != nil {
		t.Fatal(err)
	}
	page = string(backups)
	for _, fragment := range []string{
		`apply.id = "backup-settings-apply";`,
		`/agent/v1/backup/schedule`,
		`/agent/v1/backup/keep`,
		`"Saved: " + storedSettingsText()`,
		`"backup-settings-stored"`,
	} {
		if !strings.Contains(page, fragment) {
			t.Fatalf("backups.js lost the Apply wiring %q", fragment)
		}
	}
	if strings.Contains(page, "settings.schedule.addEventListener(\"change\"") ||
		strings.Contains(page, "settings.keep.addEventListener(\"change\"") {
		t.Fatal("backups.js still saves a radio on change instead of on Apply")
	}

	players, err := guiAssets.ReadFile("guiassets/pages/players.js")
	if err != nil {
		t.Fatal(err)
	}
	page = string(players)
	for _, fragment := range []string{
		"The player summary could not be read: ",
		`player.wallet_error`,
		"Identity shown; the wallet and VIP read failed: ",
		`const setLevelCommand = "/agent/v1/commands/player.set_level";`,
		`const setVIPCommand = "/agent/v1/commands/player.set_vip";`,
		"players-progression-level",
		"players-progression-vip",
		"temporal:energy",
	} {
		if !strings.Contains(page, fragment) {
			t.Fatalf("players.js lost the summary failure message %q", fragment)
		}
	}

	ota, err := guiAssets.ReadFile("guiassets/pages/ota.js")
	if err != nil {
		t.Fatal(err)
	}
	page = string(ota)
	for _, fragment := range []string{
		`collapsed: true,`,
		`document.createElement(section.collapsed ? "details" : "section")`,
		`section.collapsed ? "summary" : "h4"`,
	} {
		if !strings.Contains(page, fragment) {
			t.Fatalf("ota.js lost the collapsed asset list %q", fragment)
		}
	}

	mail, err := guiAssets.ReadFile("guiassets/pages/mail.js")
	if err != nil {
		t.Fatal(err)
	}
	page = string(mail)
	if strings.Contains(page, "Mail overview") {
		t.Fatal("mail.js still renders the separate overview block")
	}
	for _, fragment := range []string{
		`"mail-preview"`,
		`"mail-preview-title"`,
		`"mail-preview-body"`,
		`"mail-preview-meta"`,
		"Press Send again to confirm.",
		"will be sent to ",
		`const confirmSendLabel = "Confirm send";`,
		"resetConfirmation()",
		`createInput(sendCard.body, "mail-reason", "Reason (required)", "text")`,
		`body: { reason, semantic_key: entryKey, payload }`,
		"pendingConfirmation.semanticKey",
	} {
		if !strings.Contains(page, fragment) {
			t.Fatalf("mail.js lost the live preview or two-step send %q", fragment)
		}
	}
}
func TestGUIT0091OperatorPagesKeepTheirWiring(t *testing.T) {
	shell, err := guiAssets.ReadFile("guiassets/shell.js")
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range []string{
		`{ id: "accounts", label: "Accounts", group: "Game" }`,
		`{ id: "world", label: "Guilds & World", group: "Game" }`,
	} {
		if !strings.Contains(string(shell), entry) {
			t.Fatalf("shell.js lost the page entry %q", entry)
		}
	}

	gm, err := guiAssets.ReadFile("guiassets/pages/gm.js")
	if err != nil {
		t.Fatal(err)
	}
	for _, fragment := range []string{
		`const inboxRead = "/agent/v1/reads/gm.list";`,
		`const answerCommand = "/agent/v1/commands/gm.answer";`,
		`const catcherCommand = "/agent/v1/commands/gm.catcher_mode";`,
		"body.questions",
		"body.catcher_mode",
		"body.allow_list",
		"The stored list is loaded from the server",
		"body.next_cursor",
		"payload: { question_id: row.question_id, text: answer }",
		"payload.players = players;",
		"replaces it",
	} {
		if !strings.Contains(string(gm), fragment) {
			t.Fatalf("gm.js lost the T0087 inbox wiring %q", fragment)
		}
	}
	for _, forbidden := range []string{"answerFieldPattern", "catcherModeFieldPattern", "planned", "MID "} {
		if strings.Contains(string(gm), forbidden) {
			t.Fatalf("gm.js still carries the old guessing or internal wording %q", forbidden)
		}
	}

	server, err := guiAssets.ReadFile("guiassets/pages/server.js")
	if err != nil {
		t.Fatal(err)
	}
	for _, fragment := range []string{
		`const renameCommand = "/agent/v1/commands/server.rename";`,
		`const createCommand = "/agent/v1/commands/server.create";`,
		`const retireCommand = "/agent/v1/commands/server.retire";`,
		"confirmText: name",
		"payload: { server_id: serverID, confirm_name: confirmation.inputValue }",
		"payload: { name, visible: create.visible.checked }",
		"names: changed.map",
		"OPERATOR_SERVER_MINIMUM_VISIBLE",
		"at least four visible servers must remain",
		"A pre-retire snapshot is taken automatically",
		"The pre-retire snapshot is ",
		`"Time zone"`,
		"entry.time_zone",
		"noRowsRow(5",
		`const diagnoseRead = "/agent/v1/reads/server.diagnose";`,
		"server-diagnose",
		"server-diagnose-report",
		"server-database",
		`databaseCommandPrefix + command`,
		`"database.status"`,
		`"database.start"`,
		`"database.stop"`,
		"apk_rebuild_required",
		`rebuild ? "warning" : "success"`,
	} {
		if !strings.Contains(string(server), fragment) {
			t.Fatalf("server.js lost the BR14 wiring %q", fragment)
		}
	}

	accounts, err := guiAssets.ReadFile("guiassets/pages/accounts.js")
	if err != nil {
		t.Fatal(err)
	}
	for _, fragment := range []string{
		`const loginsRead = "/agent/v1/reads/accounts.logins";`,
		`const setPasswordCommand = "/agent/v1/commands/accounts.set_password";`,
		`const cloneCommand = "/agent/v1/commands/accounts.clone";`,
		`password.type = "password";`,
		`repeat.type = "password";`,
		"password.value = \"\";",
		"payload: { login: presentText(row.login, \"\"), password: value }",
		"source_player_id: Number(clone.source.player_id)",
	} {
		if !strings.Contains(string(accounts), fragment) {
			t.Fatalf("accounts.js lost the BR15 wiring %q", fragment)
		}
	}

	world, err := guiAssets.ReadFile("guiassets/pages/world.js")
	if err != nil {
		t.Fatal(err)
	}
	for _, fragment := range []string{
		`const guildsRead = "/agent/v1/reads/guild.list";`,
		`const guildPointsCommand = "/agent/v1/commands/guild.set_points";`,
		`const worldBossCommand = "/agent/v1/commands/worldboss.set_cycle";`,
		`const adventureCommand = "/agent/v1/commands/adventure.trigger";`,
		"const activityPointsMaximum = 280000;",
		"const bossIDs = [10011, 10012, 10013, 10014, 10015];",
		"const adventureIDs = [10001, 10002, 10003, 10004, 10005, 10006];",
		"payload.all = true",
		"payload.server = Number(scope.server_ids[0])",
		"payload.adventure_id = eventID",
		"loses its courage and progress",
	} {
		if !strings.Contains(string(world), fragment) {
			t.Fatalf("world.js lost the BR16 wiring %q", fragment)
		}
	}

	players, err := guiAssets.ReadFile("guiassets/pages/players.js")
	if err != nil {
		t.Fatal(err)
	}
	for _, fragment := range []string{
		`const renameCommand = "/agent/v1/commands/player.rename";`,
		"payload: { player_id: playerID, name }",
		"button.textContent = \"Rename\";",
	} {
		if !strings.Contains(string(players), fragment) {
			t.Fatalf("players.js lost the BR15 rename action %q", fragment)
		}
	}

	dashboard, err := guiAssets.ReadFile("guiassets/pages/dashboard.js")
	if err != nil {
		t.Fatal(err)
	}
	for _, fragment := range []string{"paintLoadingPlaceholder(overview)", "spinner-border"} {
		if !strings.Contains(string(dashboard), fragment) {
			t.Fatalf("dashboard.js lost the BR17 loading placeholder %q", fragment)
		}
	}

	confirm, err := guiAssets.ReadFile("guiassets/components/confirm_action.js")
	if err != nil {
		t.Fatal(err)
	}
	for _, fragment := range []string{"settings.confirmText", "inputValue", "Type "} {
		if !strings.Contains(string(confirm), fragment) {
			t.Fatalf("confirm_action.js lost the typed-confirm support %q", fragment)
		}
	}

	expandable, err := guiAssets.ReadFile("guiassets/components/expandable_list.js")
	if err != nil {
		t.Fatal(err)
	}
	for _, fragment := range []string{"numberOrTextInput", "filterControls", "filter.type"} {
		if !strings.Contains(string(expandable), fragment) {
			t.Fatalf("expandable_list.js lost the text-filter support %q", fragment)
		}
	}
}

// TestGUIT0096OperatorLeftoversKeepTheirWiring proves the 2026-12-06 leftovers
// stay fixed: one rename surface on the server list (BR20), a single-choice
// clone server and the shared paged login list (BR21), and command wording on
// the terminal card and the OTA release check (BR22).
func TestGUIT0096OperatorLeftoversKeepTheirWiring(t *testing.T) {
	server, err := guiAssets.ReadFile("guiassets/pages/server.js")
	if err != nil {
		t.Fatal(err)
	}
	page := string(server)
	for _, fragment := range []string{
		`server-rename-save-all`,
		`server-row-rename-`,
		`names: changed.map`,
		`rename: (entry) => renameOne(list, entry, loadServers)`,
	} {
		if !strings.Contains(page, fragment) {
			t.Fatalf("server.js lost the one-surface rename wiring %q", fragment)
		}
	}
	if strings.Contains(page, "Rename servers") || strings.Contains(page, `id = "server-rename";`) {
		t.Fatal("server.js brought the separate Rename servers form back")
	}

	settings, err := guiAssets.ReadFile("guiassets/pages/settings.js")
	if err != nil {
		t.Fatal(err)
	}
	page = string(settings)
	for _, forbidden := range []string{"serverRenameCommand", "settings-server-table", "Server names"} {
		if strings.Contains(page, forbidden) {
			t.Fatalf("settings.js still carries a rename copy %q", forbidden)
		}
	}

	accounts, err := guiAssets.ReadFile("guiassets/pages/accounts.js")
	if err != nil {
		t.Fatal(err)
	}
	page = string(accounts)
	for _, fragment := range []string{
		"mountExpandableList(logins.body",
		`parameters.set("limit"`,
		"body.next_after",
		"multiple: false",
	} {
		if !strings.Contains(page, fragment) {
			t.Fatalf("accounts.js lost the shared paged login list %q", fragment)
		}
	}

	picker, err := guiAssets.ReadFile("guiassets/components/server_picker.js")
	if err != nil {
		t.Fatal(err)
	}
	page = string(picker)
	for _, fragment := range []string{
		`const inputType = multiple ? "checkbox" : "radio";`,
		"box.name = groupName;",
	} {
		if !strings.Contains(page, fragment) {
			t.Fatalf("server_picker.js lost the single-choice radio %q", fragment)
		}
	}

	terminal, err := guiAssets.ReadFile("guiassets/pages/terminal.js")
	if err != nil {
		t.Fatal(err)
	}
	page = string(terminal)
	for _, fragment := range []string{
		`const cliUsageRead = "/agent/v1/reads/agent.cli.usage";`,
		"body.commands",
		"body.usage",
		`list.id = "terminal-command-list";`,
	} {
		if !strings.Contains(page, fragment) {
			t.Fatalf("terminal.js lost the live Commands card %q", fragment)
		}
	}
	if strings.Contains(page, `document.createElement("details")`) {
		t.Fatal("terminal.js still hides the Commands card in a closed details block")
	}

	ota, err := guiAssets.ReadFile("guiassets/pages/ota.js")
	if err != nil {
		t.Fatal(err)
	}
	page = string(ota)
	if !strings.Contains(page, `"Asks the release registry whether any lane holds this exact version."`) {
		t.Fatal("ota.js lost the operator wording of the release check")
	}
	if strings.Contains(page, `"Asks ota.release `) {
		t.Fatal("ota.js still names the ota.release command on screen")
	}
}

// TestPlayersInventoryPanelWiresTheM5Command keeps the players page inventory
// panel, its logout choice and the grant shortcut from drifting off the
// registered reads and commands.
func TestPlayersInventoryPanelWiresTheM5Command(t *testing.T) {
	players, err := guiAssets.ReadFile("guiassets/pages/players.js")
	if err != nil {
		t.Fatal(err)
	}
	page := string(players)
	for _, fragment := range []string{
		`const inventoryRead = "/agent/v1/reads/player.inventory";`,
		`const removeItemsCommand = "/agent/v1/commands/player.remove_items";`,
		"logout: state.inventoryLogout.checked",
		"players-inventory-logout",
		"players-inventory-grant",
		`body.state === "DONE"`,
		"rewards.prefillGrantPlayers",
	} {
		if !strings.Contains(page, fragment) {
			t.Fatalf("players.js lost the inventory panel wiring %q", fragment)
		}
	}
	if strings.Contains(page, `if (state === "DONE" || state === "FAILED")`) {
		t.Fatal("players.js still tests the undefined state in awaitBulkProgress")
	}

	rewards, err := guiAssets.ReadFile("guiassets/pages/rewards.js")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(rewards), "export function prefillGrantPlayers(players)") {
		t.Fatal("rewards.js does not export the grant prefill")
	}
}

// TestPlayersHeroCardWiresTheM5HeroEdit keeps the players page Heroes card on
// the registered player.heroes read and player.hero.set command.
func TestPlayersHeroCardWiresTheM5HeroEdit(t *testing.T) {
	players, err := guiAssets.ReadFile("guiassets/pages/players.js")
	if err != nil {
		t.Fatal(err)
	}
	page := string(players)
	for _, fragment := range []string{
		`const heroesRead = "/agent/v1/reads/player.heroes";`,
		`const heroSetCommand = "/agent/v1/commands/player.hero.set";`,
		`"players-heroes-apply"`,
		`target: { player_ids: [playerID] },`,
		"Awakening is not editable here: it follows objective progress.",
		"The player sees the change after relog.",
	} {
		if !strings.Contains(page, fragment) {
			t.Fatalf("players.js lost the Heroes card wiring %q", fragment)
		}
	}
}

// TestGUITuningResetAllCardKeepsTheConfirmation pins F3 ruling 5: the tuning
// tab offers Reset all to factory behind the typed phrase, with a reason, and
// renders the per-overlay revision table the reply carries.
func TestGUITuningResetAllCardKeepsTheConfirmation(t *testing.T) {
	contents, err := guiAssets.ReadFile("guiassets/advanced.js")
	if err != nil {
		t.Fatal(err)
	}
	script := string(contents)
	for _, fragment := range []string{
		`const tuningResetAllCommand = "tuning.reset_all";`,
		`const tuningResetAllConfirmation = "RESET ALL TUNINGS";`,
		`confirmText: tuningResetAllConfirmation`,
		`"Reset all to factory"`,
		`payload: { confirm: confirmation.inputValue }`,
		`Array.isArray(result.overlays)`,
		`buildTable(overlays)`,
	} {
		if !strings.Contains(script, fragment) {
			t.Fatalf("advanced.js lost the tuning reset-all binding %q", fragment)
		}
	}
}
