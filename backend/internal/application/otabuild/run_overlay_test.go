package otabuild

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"gxb.local/backend/v2/internal/domain/otarelease"
)

func writeRunFile(t *testing.T, root, relative string, content []byte) {
	t.Helper()
	target := filepath.Join(root, filepath.FromSlash(relative))
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(target, content, 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestApplyCodeRunOverlayLayersSourceAndPatch(t *testing.T) {
	stockRoot := t.TempDir()
	stock := []byte("return {\n\trows = {\n\t\t{\"99990011\", \"stock\"},\n\t\t{\"other\", \"keep\"}\n\t}\n}\n")
	writeRunFile(t, stockRoot, "data/tables/gift.lua", stock)
	stockFile := filepath.Join(stockRoot, "data", "tables", "gift.lua")
	if err := os.WriteFile(stockFile, stock, 0o644); err != nil {
		t.Fatal(err)
	}
	overlayRoot := t.TempDir()
	table := []byte("return {}\n")
	writeRunFile(t, overlayRoot, "src/data/tables/activity_skin_consume_set.lua", table)
	patchDirectory := filepath.Join(overlayRoot, "patches", "run_gift")
	if err := os.MkdirAll(patchDirectory, 0o755); err != nil {
		t.Fatal(err)
	}
	definition := `{
  "target": "data/tables/gift.lua",
  "stock_sha256": "` + sha256Hex(stock) + `",
  "kind": "replace_exact",
  "anchor": "\t\t{\"99990011\", \"stock\"}",
  "insert": "overlay.lua",
  "substitutions": {},
  "origin": "skinrun"
}`
	if err := os.WriteFile(filepath.Join(patchDirectory, "patch.json"), []byte(definition), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(patchDirectory, "overlay.lua"), []byte("\t\t{\"99990011\", \"run\"}"), 0o644); err != nil {
		t.Fatal(err)
	}
	files := map[string][]byte{"data/tables/gift.lua": append([]byte(nil), stock...)}
	if err := applyCodeRunOverlay(overlayRoot, stockSource{root: stockRoot}, files); err != nil {
		t.Fatalf("overlay: %v", err)
	}
	if !bytes.Equal(files["data/tables/activity_skin_consume_set.lua"], table) {
		t.Fatal("the whole table was not layered")
	}
	patched := string(files["data/tables/gift.lua"])
	if !bytes.Contains([]byte(patched), []byte("\"run\"")) || bytes.Contains([]byte(patched), []byte("\"stock\"")) {
		t.Fatalf("the gift patch did not replace the stock row: %s", patched)
	}
}

func TestReadAssetsRunOverlayAndReplaceBytes(t *testing.T) {
	root := t.TempDir()
	content := []byte("png")
	writeRunFile(t, root, "web/windows/activities/1149/1149.png", content)
	overlay, err := readAssetsRunOverlay(root)
	if err != nil {
		t.Fatalf("read overlay: %v", err)
	}
	if !bytes.Equal(overlay["res/web/windows/activities/1149/1149.png"], content) {
		t.Fatalf("overlay = %v", overlay)
	}
	stock := []byte("stock")
	files := []assetFile{{
		source: "ignored", relative: "web/windows/activities/1149/1149.png",
		catalogPath: "res/web/windows/activities/1149/1149.png", archiveName: "res/windows/activities/1149/1149.png",
		size: int64(len(stock)), md5: md5Hex(stock),
	}}
	replaced, err := applyAssetsRunOverlay(files, overlay)
	if err != nil {
		t.Fatalf("apply: %v", err)
	}
	if len(replaced) != 1 || !bytes.Equal(replaced[0].content, content) || replaced[0].md5 != md5Hex(content) {
		t.Fatalf("replaced = %+v", replaced)
	}
}

func TestBuildRequestRecordsTheRunStamp(t *testing.T) {
	stamp := &otarelease.RunStamp{RunID: 7, SHA256: sha256Hex([]byte("run"))}
	request, err := buildRequest(otarelease.LaneCode, otarelease.Version{Major: 1, Minor: 631, Patch: 9}, false, nil, digestSet{md5: sha256Hex([]byte("m"))[:32], sha256: sha256Hex([]byte("s"))}, 0, nil, stamp, nil)
	if err != nil {
		t.Fatalf("build request: %v", err)
	}
	parsed, err := otarelease.ParseRunStamp(request.Manifest)
	if err != nil || parsed == nil || parsed.RunID != 7 || parsed.SHA256 != stamp.SHA256 {
		t.Fatalf("run stamp = %+v, %v", parsed, err)
	}
}

func TestRunStampOfRefusesOverlayWithoutStamp(t *testing.T) {
	if err := runStampOf(Input{CodeRunOverlay: "/tmp/x"}); err == nil {
		t.Fatal("an overlay without a stamp was accepted")
	}
	bad := &otarelease.RunStamp{RunID: 0, SHA256: "x"}
	if err := runStampOf(Input{Run: bad}); err == nil {
		t.Fatal("an invalid stamp was accepted")
	}
}
