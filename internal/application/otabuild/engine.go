package otabuild

import (
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// EngineABI names the exact battle engine a client release carries
// (CLIENT_BATTLE_ROUTE_V3 ruling 8). Changing any engine file under
// engine/ or client/ota/src/app/gxb/battle/ bumps this id; the pinned digest
// test in engine_test.go refuses a silent change.
const EngineABI = "GXB_CLIENT_ENGINE_V14"

// engineDir is the client path every engine file ships under, in both stock
// prefixes.
const engineDir = "app/gxb/battle"

// corpusDir is the dedicated release path for the exact corpus bytes the
// server resolver runs (T0072): the decompiled module sources and the canonical
// table payloads, never the APK's LuaJIT bytecode.
const corpusDir = "app/gxb/battle_corpus"

// engineSourceNames are the client engine files the operator's client tree
// ships unchanged (the OTA hook, sandbox, runner and deterministic math).
var engineSourceNames = []string{"env.lua", "loader.lua", "runner.lua", "selftest.lua", "bootstrap.lua", "detmath.lua"}

//go:embed engine
var engineFS embed.FS

// EngineFile is one shipped engine file at its client-relative path.
type EngineFile struct {
	Path    string
	Content []byte
}

// isEnginePath reports a client path the generated battle engine owns; a run
// overlay may never replace it, because the manifest's digest would no longer
// describe the shipped bytes. The corpus sources are part of that digest.
func isEnginePath(clientPath string) bool {
	if clientPath == engineDir || strings.HasPrefix(clientPath, engineDir+"/") {
		return true
	}
	return clientPath == corpusDir || strings.HasPrefix(clientPath, corpusDir+"/")
}

func (file EngineFile) sha256() string {
	sum := sha256.Sum256(file.Content)
	return hex.EncodeToString(sum[:])
}

// EngineBinding is the release row's engine block: the ABI, corpus and engine
// digest the release digest is bound to. A client reads manifest.lua from the
// package and compares the same values.
type EngineBinding struct {
	ABI          string `json:"abi"`
	CorpusID     string `json:"corpus_id"`
	EngineDigest string `json:"engine_digest"`
}

// EngineBundle is one code release's battle engine: the generated copies plus
// the client engine files the client tree already ships.
type EngineBundle struct {
	Binding   EngineBinding
	Manifest  []byte
	Generated []EngineFile
	Shipped   []EngineFile
	Files     []EngineFile
}

// CorpusSource is the narrow read port over the pinned battle corpus a code
// release ships (CLIENT_BATTLE_ROUTE_V3 ruling 8): the manifest identity, each
// module's source text and each data table's canonical payload. The composition
// edge supplies it from the embedded corpus owner; the build never imports the
// content layer.
type CorpusSource interface {
	ID() string
	SourceArchiveSHA256() string
	// ModuleSources maps each corpus module name to the source path it ships at.
	ModuleSources() map[string]string
	Module(name string) (string, bool)
	TableNames() []string
	TablePayload(name string) ([]byte, error)
}

// embeddedEngineFiles reads the engine sources the backend embeds for the
// release, keyed by their client path.
func embeddedEngineFiles() ([]EngineFile, error) {
	var files []EngineFile
	err := fs.WalkDir(engineFS, "engine", func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if entry.IsDir() {
			return nil
		}
		relative := strings.TrimPrefix(path, "engine/")
		content, readErr := engineFS.ReadFile(path)
		if readErr != nil {
			return readErr
		}
		files = append(files, EngineFile{Path: engineDir + "/" + relative, Content: content})
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("otabuild: engine sources: %w", err)
	}
	sort.Slice(files, func(left, right int) bool { return files[left].Path < files[right].Path })
	return files, nil
}

// readShippedEngineFiles reads the five client engine files from the client
// tree. A code build refuses a tree that cannot ship a complete engine, and it
// refuses an unlisted file under the engine directory so the digest and the
// manifest always cover every shipped battle source.
func readShippedEngineFiles(clientTree string) ([]EngineFile, error) {
	source := filepath.Join(clientTree, "src", filepath.FromSlash(engineDir))
	entries, err := os.ReadDir(source)
	if err != nil {
		return nil, fmt.Errorf("%w: battle engine directory: %v", ErrInvalidInput, err)
	}
	allowed := make(map[string]bool, len(engineSourceNames))
	for _, name := range engineSourceNames {
		allowed[name] = true
	}
	for _, entry := range entries {
		if entry.IsDir() || !allowed[entry.Name()] {
			return nil, fmt.Errorf("%w: unlisted battle engine source %q", ErrInvalidInput, entry.Name())
		}
	}
	files := make([]EngineFile, 0, len(engineSourceNames))
	for _, name := range engineSourceNames {
		content, err := os.ReadFile(filepath.Join(source, name))
		if err != nil {
			return nil, fmt.Errorf("%w: battle engine source %s: %v", ErrInvalidInput, name, err)
		}
		files = append(files, EngineFile{Path: engineDir + "/" + name, Content: content})
	}
	return files, nil
}

// engineDigest hashes the length-prefixed path and bytes of every engine file
// in path order. The manifest is excluded because it carries the digest.
func engineDigest(files []EngineFile) string {
	ordered := append([]EngineFile{}, files...)
	sort.Slice(ordered, func(left, right int) bool { return ordered[left].Path < ordered[right].Path })
	hash := sha256.New()
	for _, file := range ordered {
		fmt.Fprintf(hash, "%d:%s%d:", len(file.Path), file.Path, len(file.Content))
		hash.Write(file.Content)
	}
	return hex.EncodeToString(hash.Sum(nil))
}

// corpusSourceFiles returns the exact corpus bytes the server resolver runs:
// every module's decompiled source text and every data table's canonical
// payload bytes, at the release path the device reads.
func corpusSourceFiles(corpus CorpusSource) ([]EngineFile, error) {
	sources := corpus.ModuleSources()
	tables := corpus.TableNames()
	files := make([]EngineFile, 0, len(sources)+len(tables))
	for name, sourcePath := range sources {
		source, ok := corpus.Module(name)
		if !ok {
			return nil, fmt.Errorf("otabuild: corpus module %s is missing", name)
		}
		files = append(files, EngineFile{Path: corpusDir + "/modules/" + sourcePath, Content: []byte(source)})
	}
	for _, name := range tables {
		payload, err := corpus.TablePayload(name)
		if err != nil {
			return nil, fmt.Errorf("otabuild: corpus table %s: %w", name, err)
		}
		files = append(files, EngineFile{Path: corpusDir + "/tables/" + name + ".json", Content: payload})
	}
	sort.Slice(files, func(left, right int) bool { return files[left].Path < files[right].Path })
	return files, nil
}

// EngineBundle assembles one release's engine. It fails closed when a client
// engine file is missing or the pinned corpus cannot load.
func BuildEngineBundle(clientTree string, corpus CorpusSource) (EngineBundle, error) {
	if corpus == nil {
		return EngineBundle{}, fmt.Errorf("%w: the battle engine corpus source is required", ErrInvalidInput)
	}
	generated, err := embeddedEngineFiles()
	if err != nil {
		return EngineBundle{}, err
	}
	corpusFiles, err := corpusSourceFiles(corpus)
	if err != nil {
		return EngineBundle{}, err
	}
	generated = append(generated, corpusFiles...)
	sort.Slice(generated, func(left, right int) bool { return generated[left].Path < generated[right].Path })
	shipped, err := readShippedEngineFiles(clientTree)
	if err != nil {
		return EngineBundle{}, err
	}
	files := make([]EngineFile, 0, len(generated)+len(shipped))
	files = append(files, generated...)
	files = append(files, shipped...)
	sort.Slice(files, func(left, right int) bool { return files[left].Path < files[right].Path })
	for index := 1; index < len(files); index++ {
		if files[index-1].Path == files[index].Path {
			return EngineBundle{}, fmt.Errorf("%w: engine path %s is shipped twice", ErrDuplicatePath, files[index].Path)
		}
	}
	digest := engineDigest(files)
	manifest, err := engineManifest(corpus, digest, files)
	if err != nil {
		return EngineBundle{}, err
	}
	bundle := EngineBundle{
		Binding:   EngineBinding{ABI: EngineABI, CorpusID: corpus.ID(), EngineDigest: digest},
		Manifest:  manifest,
		Generated: append(append([]EngineFile{}, generated...), EngineFile{Path: engineDir + "/manifest.lua", Content: manifest}),
		Shipped:   shipped,
		Files:     files,
	}
	return bundle, nil
}

// engineManifest writes app/gxb/battle/manifest.lua: the ABI, the corpus the
// job's corpus_id must name, the engine digest, the stock module allowlist and
// every shipped engine file hash. The release digest covers these bytes.
func engineManifest(corpus CorpusSource, digest string, files []EngineFile) ([]byte, error) {
	sources := corpus.ModuleSources()
	modules := make([]string, 0, len(sources))
	for name := range sources {
		modules = append(modules, name)
	}
	sort.Strings(modules)
	transforms := make([]string, 0, len(files))
	for _, file := range files {
		prefix := engineDir + "/transforms/"
		if !strings.HasPrefix(file.Path, prefix) {
			continue
		}
		transforms = append(transforms, strings.TrimSuffix(strings.TrimPrefix(file.Path, prefix), ".lua"))
	}
	sort.Strings(transforms)
	tables := append([]string{}, corpus.TableNames()...)
	sort.Strings(tables)
	var builder strings.Builder
	builder.WriteString("-- Generated by ota build; do not edit. " + EngineABI + " (CLIENT_BATTLE_ROUTE_V3 ruling 8).\n")
	builder.WriteString("return {\n")
	fmt.Fprintf(&builder, "\tengine_abi = %q,\n", EngineABI)
	fmt.Fprintf(&builder, "\tcorpus_id = %q,\n", corpus.ID())
	fmt.Fprintf(&builder, "\tsource_archive_sha256 = %q,\n", corpus.SourceArchiveSHA256())
	fmt.Fprintf(&builder, "\tengine_digest = %q,\n", digest)
	builder.WriteString("\tmodules = {\n")
	for _, name := range modules {
		fmt.Fprintf(&builder, "\t\t[%q] = true,\n", name)
	}
	builder.WriteString("\t},\n\ttransforms = {\n")
	for _, id := range transforms {
		fmt.Fprintf(&builder, "\t\t%q,\n", id)
	}
	builder.WriteString("\t},\n\ttables = {\n")
	for _, name := range tables {
		fmt.Fprintf(&builder, "\t\t%q,\n", name)
	}
	builder.WriteString("\t},\n\tfiles = {\n")
	for _, file := range files {
		fmt.Fprintf(&builder, "\t\t{ path = %q, sha256 = %q },\n", file.Path, file.sha256())
	}
	builder.WriteString("\t},\n}\n")
	return []byte(builder.String()), nil
}

// engineEntries adds the generated engine files to a code package and returns
// the release row's engine block.
func engineEntries(clientTree string, files map[string][]byte, corpus CorpusSource) (*EngineBinding, error) {
	bundle, err := BuildEngineBundle(clientTree, corpus)
	if err != nil {
		return nil, err
	}
	for _, file := range bundle.Generated {
		if err := addPackageFile(files, file.Path, file.Content); err != nil {
			return nil, err
		}
	}
	return &bundle.Binding, nil
}
