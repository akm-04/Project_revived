package otabuild

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"testing"

	"gxb.local/backend/v2/internal/content/combatcorpus"
	"gxb.local/backend/v2/internal/domain/combat"
	"gxb.local/backend/v2/internal/domain/otarelease"
)

// A client release whose engine id the server does not accept would route
// every client battle to SERVER (E14B shipped V5 with the server still on V4).
func TestEngineABIMatchesServerAcceptedClientEngine(t *testing.T) {
	if EngineABI != combat.ClientEngineABI {
		t.Fatalf("otabuild.EngineABI %q != combat.ClientEngineABI %q: bump both together", EngineABI, combat.ClientEngineABI)
	}
}

// The runner declares its own EngineABI and the device refuses a manifest that
// drifted from it; a release whose runner still says the old ABI would send a
// capability header the server refuses.
func TestRunnerDeclaredEngineABIMatchesServer(t *testing.T) {
	source, err := os.ReadFile(filepath.Join(repoClientTree(t), "src", "app", "gxb", "battle", "runner.lua"))
	if err != nil {
		t.Fatal(err)
	}
	match := regexp.MustCompile("runnerModule\\.EngineABI = \"([^\"]+)\"").FindStringSubmatch(string(source))
	if match == nil {
		t.Fatal("runner.lua declares no runnerModule.EngineABI")
	}
	if match[1] != EngineABI {
		t.Fatalf("runner.lua EngineABI %q != otabuild.EngineABI %q", match[1], EngineABI)
	}
	if match[1] != combat.ClientEngineABI {
		t.Fatalf("runner.lua EngineABI %q != combat.ClientEngineABI %q", match[1], combat.ClientEngineABI)
	}
}

// repoRoot is the backend tree the test's client/ota tree lives in.
func repoClientTree(t *testing.T) string {
	t.Helper()
	return filepath.Join("..", "..", "..", "client", "ota")
}

// repoCombatResolver is the server staging tree the embedded copies mirror.
func repoCombatResolver(t *testing.T) string {
	t.Helper()
	return filepath.Join("..", "..", "adapters", "combatresolver")
}

func engineTestFiles(t *testing.T) []EngineFile {
	t.Helper()
	files, err := embeddedEngineFiles()
	if err != nil {
		t.Fatal(err)
	}
	return files
}

// TestEngineCopiesMatchServerFiles proves the release engine bytes are the
// server's driver, prepare, transforms, MRG stream and self-test vectors
// (CLIENT_BATTLE_ROUTE_V3 "one source").
func TestEngineCopiesMatchServerFiles(t *testing.T) {
	server := repoCombatResolver(t)
	wanted := map[string]string{
		"app/gxb/battle/driver.lua":            filepath.Join(server, "driver.lua"),
		"app/gxb/battle/prepare.lua":           filepath.Join(server, "prepare.lua"),
		"app/gxb/battle/stream_mrg32k3a.lua":   filepath.Join(server, "clientengine", "stream_mrg32k3a.lua"),
		"app/gxb/battle/selftest_check.lua":    filepath.Join(server, "clientengine", "testdata", "mrg32k3a_check.lua"),
		"app/gxb/battle/selftest_vectors.json": filepath.Join(server, "clientengine", "testdata", "mrg32k3a_vectors.json"),
	}
	serverTransforms, err := os.ReadDir(filepath.Join(server, "transforms"))
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range serverTransforms {
		if strings.HasSuffix(entry.Name(), ".lua") {
			wanted["app/gxb/battle/transforms/"+entry.Name()] = filepath.Join(server, "transforms", entry.Name())
		}
	}
	seen := map[string]bool{}
	for _, file := range engineTestFiles(t) {
		path, isServerFile := wanted[file.Path]
		if !isServerFile {
			continue
		}
		seen[file.Path] = true
		content, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("%s: %v", file.Path, err)
		}
		if !bytes.Equal(file.Content, content) {
			t.Fatalf("%s differs from %s", file.Path, path)
		}
	}
	for path := range wanted {
		if !seen[path] {
			t.Fatalf("the release engine lacks %s", path)
		}
	}
}

// TestEngineCorpusSourcesMatchServerCorpus proves the OTA release ships the
// exact bytes the server resolver runs (CLIENT_BATTLE_ROUTE_V3 ruling 8): every
// corpus module source and every canonical table payload, at the dedicated
// release path, with the manifest hash the corpus pins.
func TestEngineCorpusSourcesMatchServerCorpus(t *testing.T) {
	bundle, err := BuildEngineBundle(repoClientTree(t), buildCorpus(t))
	if err != nil {
		t.Fatal(err)
	}
	corpus, err := combatcorpus.Load()
	if err != nil {
		t.Fatal(err)
	}
	shipped := map[string][]byte{}
	for _, file := range bundle.Files {
		shipped[file.Path] = file.Content
	}
	corpusPaths := 0
	for _, record := range corpus.Manifest().Modules {
		source, ok := corpus.Module(record.Name)
		if !ok {
			t.Fatalf("corpus module %s is missing", record.Name)
		}
		path := corpusDir + "/modules/" + record.SourcePath
		content, ok := shipped[path]
		if !ok {
			t.Fatalf("the release lacks %s", path)
		}
		if !bytes.Equal(content, []byte(source)) {
			t.Fatalf("%s differs from the server resolver's source", path)
		}
		corpusPaths++
	}
	for _, record := range corpus.Manifest().Tables {
		payload, err := corpus.TablePayload(record.Name)
		if err != nil {
			t.Fatal(err)
		}
		path := corpusDir + "/tables/" + record.Name + ".json"
		content, ok := shipped[path]
		if !ok {
			t.Fatalf("the release lacks %s", path)
		}
		if !bytes.Equal(content, payload) {
			t.Fatalf("%s differs from the server resolver's payload", path)
		}
		if got := sha256Hex(content); got != record.PayloadSHA256 {
			t.Fatalf("%s hashes %s, corpus pins %s", path, got, record.PayloadSHA256)
		}
		var decoded combatcorpus.Table
		if err := json.Unmarshal(content, &decoded); err != nil {
			t.Fatal(err)
		}
		server, err := corpus.Table(record.Name)
		if err != nil {
			t.Fatal(err)
		}
		if decoded.Kind != server.Kind || len(decoded.Rows) != len(server.Rows) {
			t.Fatalf("%s decodes %s/%d rows, server seam gives %s/%d", path, decoded.Kind, len(decoded.Rows), server.Kind, len(server.Rows))
		}
		corpusPaths++
	}
	count := 0
	for path := range shipped {
		if strings.HasPrefix(path, corpusDir+"/") {
			count++
		}
	}
	if count != corpusPaths {
		t.Fatalf("the release carries %d corpus files, the manifest names %d", count, corpusPaths)
	}
	files := map[string][]byte{}
	for _, file := range bundle.Generated {
		if err := addPackageFile(files, file.Path, file.Content); err != nil {
			t.Fatal(err)
		}
	}
	packaged, err := packageEntries(context.Background(), files)
	if err != nil {
		t.Fatal(err)
	}
	packagedCorpus := 0
	for _, entry := range packaged {
		if strings.HasPrefix(entry.path, "src_32/"+corpusDir+"/") || strings.HasPrefix(entry.path, "src_64/"+corpusDir+"/") {
			packagedCorpus++
		}
	}
	if packagedCorpus != 2*corpusPaths {
		t.Fatalf("corpus files shipped %d times under both prefixes, want %d", packagedCorpus, 2*corpusPaths)
	}
}

// TestRunOverlayCannotReplaceTheBattleEngine keeps the engine digest honest: a
// skin-event run may not swap an engine file after the manifest recorded it.
func TestRunOverlayCannotReplaceTheBattleEngine(t *testing.T) {
	for _, clientPath := range []string{"app/gxb/battle/driver.lua", "app/gxb/battle_corpus/tables/attr.json"} {
		root := t.TempDir()
		writeTestFile(t, filepath.Join(root, "src", filepath.FromSlash(clientPath)), []byte("return {}\n"))
		if err := applyCodeRunOverlay(root, stockSource{}, map[string][]byte{}); !errors.Is(err, ErrInvalidInput) {
			t.Fatalf("run overlay %s error = %v, want %v", clientPath, err, ErrInvalidInput)
		}
	}
}

// TestEngineClientSourcesMatchTheClientTree proves the five client engine
// files the build reads from the operator tree are the committed ones.
func TestEngineClientSourcesMatchTheClientTree(t *testing.T) {
	bundle, err := BuildEngineBundle(repoClientTree(t), buildCorpus(t))
	if err != nil {
		t.Fatal(err)
	}
	committed := filepath.Join(repoClientTree(t), "src", "app", "gxb", "battle")
	for _, file := range bundle.Shipped {
		content, err := os.ReadFile(filepath.Join(committed, filepath.Base(file.Path)))
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(file.Content, content) {
			t.Fatalf("%s differs from the committed client tree", file.Path)
		}
	}
	if len(bundle.Shipped) != len(engineSourceNames) {
		t.Fatalf("shipped engine sources = %d, want %d", len(bundle.Shipped), len(engineSourceNames))
	}
	// The engine digest covers every shipped battle file; a file under the
	// engine directory that the list misses would ship outside the manifest.
	entries, err := os.ReadDir(committed)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if entry.IsDir() || !slices.Contains(engineSourceNames, entry.Name()) {
			t.Fatalf("battle engine directory carries unlisted %q", entry.Name())
		}
	}
}

type enginePin struct {
	EngineABI    string            `json:"engine_abi"`
	EngineDigest string            `json:"engine_digest"`
	Files        map[string]string `json:"files"`
}

func enginePinPath(abi string) string {
	return filepath.Join("testdata", "engine_"+strings.ToLower(abi)+".json")
}

// TestEngineDigestPinned fails when an engine file changes without bumping
// EngineABI. To bump: add the new engine_<abi>.json pin in the same commit.
func TestEngineDigestPinned(t *testing.T) {
	bundle, err := BuildEngineBundle(repoClientTree(t), buildCorpus(t))
	if err != nil {
		t.Fatal(err)
	}
	if os.Getenv("GXB_ENGINE_DIGEST_WRITE") == "1" {
		if _, err := os.Stat(enginePinPath(bundle.Binding.ABI)); err == nil {
			t.Fatalf("%s already pins %s: bump EngineABI for an engine change", enginePinPath(bundle.Binding.ABI), bundle.Binding.ABI)
		}
		pin := enginePin{EngineABI: bundle.Binding.ABI, EngineDigest: bundle.Binding.EngineDigest, Files: map[string]string{}}
		for _, file := range bundle.Files {
			pin.Files[file.Path] = file.sha256()
		}
		encoded, err := json.MarshalIndent(pin, "", "  ")
		if err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll("testdata", 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(enginePinPath(bundle.Binding.ABI), append(encoded, '\n'), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	raw, err := os.ReadFile(enginePinPath(EngineABI))
	if err != nil {
		t.Fatalf("%v (run with GXB_ENGINE_DIGEST_WRITE=1 after an ABI bump)", err)
	}
	var pin enginePin
	if err := json.Unmarshal(raw, &pin); err != nil {
		t.Fatal(err)
	}
	if pin.EngineABI != EngineABI {
		t.Fatalf("pin names %s, engine is %s", pin.EngineABI, EngineABI)
	}
	if pin.EngineDigest != bundle.Binding.EngineDigest {
		var changed []string
		for _, file := range bundle.Files {
			if pin.Files[file.Path] != file.sha256() {
				changed = append(changed, file.Path)
			}
		}
		sort.Strings(changed)
		t.Fatalf("engine digest %s, pinned %s; changed files: %v", bundle.Binding.EngineDigest, pin.EngineDigest, changed)
	}
	for _, file := range bundle.Files {
		if pin.Files[file.Path] != file.sha256() {
			t.Fatalf("%s changed without an ABI bump", file.Path)
		}
	}
	if len(pin.Files) != len(bundle.Files) {
		t.Fatalf("pin lists %d files, engine has %d", len(pin.Files), len(bundle.Files))
	}
	// Every file is covered: mutating any one changes the digest.
	for index := range bundle.Files {
		mutated := append([]EngineFile{}, bundle.Files...)
		mutated[index].Content = append(append([]byte{}, mutated[index].Content...), 10)
		if engineDigest(mutated) == bundle.Binding.EngineDigest {
			t.Fatalf("%s is outside the engine digest", mutated[index].Path)
		}
	}
}

// TestEngineManifestAndReleaseBinding proves the manifest carries the ABI,
// the corpus id Rules.ID(), the pinned engine digest and every file hash, and
// that the generated entries land under both stock prefixes and in the release
// row's engine block.
func TestEngineManifestAndReleaseBinding(t *testing.T) {
	bundle, err := BuildEngineBundle(repoClientTree(t), buildCorpus(t))
	if err != nil {
		t.Fatal(err)
	}
	loaded, err := combatcorpus.Load()
	if err != nil {
		t.Fatal(err)
	}
	corpus := loaded.ID()
	manifest := string(bundle.Manifest)
	for _, want := range []string{
		`engine_abi = "` + EngineABI + `"`,
		`corpus_id = "` + corpus + `"`,
		`engine_digest = "` + bundle.Binding.EngineDigest + `"`,
		`"app/gxb/battle/driver.lua"`,
		`"TOP_FLOOR_TASK_V1"`,
		`"ZHUGE_TEAM_TEMPLATE_V1"`,
		`"attr",`,
		`"monster",`,
	} {
		if !strings.Contains(manifest, want) {
			t.Fatalf("manifest lacks %s", want)
		}
	}
	files := map[string][]byte{}
	for _, file := range bundle.Generated {
		if err := addPackageFile(files, file.Path, file.Content); err != nil {
			t.Fatal(err)
		}
	}
	packaged, err := packageEntries(context.Background(), files)
	if err != nil {
		t.Fatal(err)
	}
	paths := make([]string, 0, len(packaged))
	for _, entry := range packaged {
		paths = append(paths, entry.path)
	}
	for _, prefix := range []string{"src_32/", "src_64/"} {
		if !slices.Contains(paths, prefix+"app/gxb/battle/manifest.lua") {
			t.Fatalf("%s carries no manifest.lua", prefix)
		}
		if !slices.Contains(paths, prefix+"app/gxb/battle/driver.lua") {
			t.Fatalf("%s carries no driver.lua", prefix)
		}
		if !slices.Contains(paths, prefix+corpusDir+"/modules/framework/functions.lua") {
			t.Fatalf("%s carries no corpus module source", prefix)
		}
		if !slices.Contains(paths, prefix+corpusDir+"/tables/attr.json") {
			t.Fatalf("%s carries no corpus table payload", prefix)
		}
	}
	request, err := buildRequest(otarelease.LaneCode, otarelease.Version{Major: 1, Minor: 631, Patch: 2}, false, nil, digestSet{md5: strings.Repeat("a", 32), sha256: strings.Repeat("b", 64)}, 1, nil, nil, &bundle.Binding)
	if err != nil {
		t.Fatalf("build request: %v", err)
	}
	var document struct {
		Engine *EngineBinding `json:"engine"`
	}
	if err := json.Unmarshal(request.Manifest, &document); err != nil {
		t.Fatal(err)
	}
	if document.Engine == nil || *document.Engine != bundle.Binding {
		t.Fatalf("release engine block = %+v", document.Engine)
	}
}

// facadeReadinessModules is the population the device facade probes before it
// advertises the capability (client/ota/src/app/gxb/battle_device.lua).
func facadeReadinessModules(t *testing.T) []string {
	t.Helper()
	source, err := os.ReadFile(filepath.Join(repoClientTree(t), "src", "app", "gxb", "battle_device.lua"))
	if err != nil {
		t.Fatal(err)
	}
	text := string(source)
	start := strings.Index(text, "local readinessModules = {")
	if start < 0 {
		t.Fatal("the device facade has no readinessModules")
	}
	end := strings.Index(text[start:], "\n}")
	if end < 0 {
		t.Fatal("the readinessModules list is unterminated")
	}
	names := regexp.MustCompile(`"([^"]+)"`).FindAllStringSubmatch(text[start:start+end], -1)
	list := make([]string, 0, len(names))
	for _, match := range names {
		list = append(list, match[1])
	}
	return list
}

// TestDeviceFacadeReadinessCoversEveryBattleRequire keeps the facade's probe a
// data list under a completeness test (PROVENANCE_AND_COVERAGE_V1 Law C): every
// module the shipped bootstrap, driver and prepare require must be probed and
// must be a corpus module, and the probe may not carry a module outside the
// corpus.
func TestDeviceFacadeReadinessCoversEveryBattleRequire(t *testing.T) {
	readiness := facadeReadinessModules(t)
	corpus, err := combatcorpus.Load()
	if err != nil {
		t.Fatal(err)
	}
	known := map[string]bool{}
	for _, record := range corpus.Manifest().Modules {
		known[record.Name] = true
	}
	have := map[string]bool{}
	for _, name := range readiness {
		if !known[name] {
			t.Fatalf("readiness module %q is not in the corpus manifest", name)
		}
		if have[name] {
			t.Fatalf("readiness module %q is listed twice", name)
		}
		have[name] = true
	}
	required := map[string]bool{}
	requirePattern := regexp.MustCompile(`require\(\s*"([^"]+)"`)
	for _, name := range []string{"bootstrap.lua", "driver.lua", "prepare.lua"} {
		source, err := os.ReadFile(filepath.Join(repoCombatResolver(t), name))
		if err != nil {
			t.Fatal(err)
		}
		for _, match := range requirePattern.FindAllStringSubmatch(string(source), -1) {
			if strings.HasPrefix(match[1], "gxb.battle.") {
				continue
			}
			required[match[1]] = true
		}
	}
	for name := range required {
		if !have[name] {
			t.Fatalf("the device facade does not probe required module %q", name)
		}
	}
	for name := range have {
		if !required[name] {
			t.Fatalf("the device facade probes %q, which the battle sources never require", name)
		}
	}
}
