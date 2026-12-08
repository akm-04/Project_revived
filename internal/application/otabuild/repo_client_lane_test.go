package otabuild

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestClientLaneCarriesThePollCloseAndBenchLogging is I11A_OTA_RELEASE_V1
// ruling 8 for the T0077 client change: each change lives once in the backend
// repo as a scripted patch directory pinned to the stock Backend.lua, with its
// overlay and its test, and the code lane composes it into the release bytes.
// The layout and overlay checks always run; the composed bytes are checked when
// the decompiled stock tree is available (GXB_STOCK_SOURCE).
func TestClientLaneCarriesThePollCloseAndBenchLogging(t *testing.T) {
	patchesRoot := filepath.Join("..", "..", "..", "client", "ota", "patches")
	cases := []struct {
		directory string
		overlay   string
		test      string
		want      []string
	}{
		{
			directory: "backend_http_poll",
			overlay:   "backend_http_poll_overlay.lua",
			test:      "test_backend_http_poll.lua",
			want: []string{
				"function GXBHTTPPollAdapter:closeOnServer()",
				"function GXBHTTPPollTransport:closeSocket(tag)",
				"closes = tags",
			},
		},
		{
			directory: "backend_client_bench",
			overlay:   "overlay.lua",
			test:      "test_backend_client_bench.lua",
			want: []string{
				"local function gxbBenchReport(message)",
				"errorLog.add",
				"push refused bench=",
			},
		},
	}
	// CLIENT_BENCH_V2: the run summary is no longer an upload of its own; its
	// failure is logged by the battle overlay that owns the 9903 send.
	battleOverlay, err := readPatchOverlay(filepath.Join(patchesRoot, "backend_client_battle"), "overlay.lua")
	if err != nil {
		t.Fatalf("backend_client_battle: %v", err)
	}
	if !strings.Contains(string(battleOverlay), "delivery_summary_failed") {
		t.Fatalf("backend_client_battle overlay is missing %q", "delivery_summary_failed")
	}
	for _, testCase := range cases {
		directory := filepath.Join(patchesRoot, testCase.directory)
		definition, err := readPatchDefinition(filepath.Join(directory, "patch.json"))
		if err != nil {
			t.Fatalf("%s: %v", testCase.directory, err)
		}
		if definition.Target != "app/common/network/Backend.lua" || definition.Kind != "insert_before_final_return" {
			t.Fatalf("%s: target %q kind %q", testCase.directory, definition.Target, definition.Kind)
		}
		overlay, err := readPatchOverlay(directory, definition.Insert)
		if err != nil {
			t.Fatalf("%s: %v", testCase.directory, err)
		}
		for _, want := range testCase.want {
			if !strings.Contains(string(overlay), want) {
				t.Fatalf("%s overlay is missing %q", testCase.directory, want)
			}
		}
		if _, err := os.Stat(filepath.Join(directory, "tests", testCase.test)); err != nil {
			t.Fatalf("%s test: %v", testCase.directory, err)
		}
	}

	stockRoot := os.Getenv("GXB_STOCK_SOURCE")
	if stockRoot == "" {
		return
	}
	files := map[string][]byte{}
	if _, err := collectPatches(patchesRoot, stockSource{root: stockRoot}, files); err != nil {
		t.Fatalf("repository patches: %v", err)
	}
	composed := string(files["app/common/network/Backend.lua"])
	for _, want := range []string{
		"function GXBHTTPPollAdapter:closeOnServer()",
		"function GXBHTTPPollTransport:closeSocket(tag)",
		"local function gxbBenchReport(message)",
	} {
		if !strings.Contains(composed, want) {
			t.Fatalf("composed code lane is missing %q", want)
		}
	}
}
