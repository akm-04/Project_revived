// Package luacompile compiles client Lua text into the LuaJIT 2.1.0-beta3
// bytecode dumps the stock client loads (I11A_OTA_RELEASE_V1 ruling 8 rules
// a-c): one canonical driver, compile_tree.lua, run once per ABI.
//
// The stock src_32 tree is a default LuaJIT build (dump flags 0x02 stripped;
// ours keep debug info so 0x00 unstripped) and src_64 is a GC64 build (flags
// 0x0a stripped; ours 0x08 unstripped), so each prefix needs its own compiler.
// The dump carries the chunk name "<abi prefix><relative path>", the name the
// client's text loader puts in its error logs.
//
// Configuration: Compile reads the compiler path from the environment on every
// call, so the build image wires the toolchain without a code change:
//
//	GXB_LUAJIT_32  default (non-GC64) LuaJIT 2.1.0-beta3 build for src_32
//	GXB_LUAJIT_64  GC64 LuaJIT 2.1.0-beta3 build for src_64
//	GXB_LUAJIT, GXB_LUAJIT_GC64  accepted fallbacks for the two keys above
//
// A missing compiler, a compiler whose probe dump has another version or flags,
// a source that does not compile and a dump that does not load back are all
// errors: the caller fails the build closed.
package luacompile

import (
	"bytes"
	"context"
	_ "embed"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"sort"
	"strings"
)

// ABIs the client ships.
const (
	ABI32 = "32"
	ABI64 = "64"
)

// Refusals the build maps to its own failure kinds.
var (
	ErrCompilerUnavailable = errors.New("luacompile: the LuaJIT compiler is not configured")
	ErrCompilerMismatch    = errors.New("luacompile: the LuaJIT compiler writes another dump format")
	ErrCompileFailed       = errors.New("luacompile: a client Lua file did not compile")
	ErrInvalidPath         = errors.New("luacompile: invalid relative path")
)

//go:embed compile_tree.lua
var compileTreeSource string

// compilerSpec pins one ABI's environment keys, probe flags and chunk prefix.
type compilerSpec struct {
	environmentKeys []string
	expectFlags     string
	prefix          string
}

var compilerSpecs = map[string]compilerSpec{
	ABI32: {
		environmentKeys: []string{"GXB_LUAJIT_32", "GXB_LUAJIT"},
		expectFlags:     "00",
		prefix:          "src_32/",
	},
	ABI64: {
		environmentKeys: []string{"GXB_LUAJIT_64", "GXB_LUAJIT_GC64"},
		expectFlags:     "08",
		prefix:          "src_64/",
	},
}

// Compile compiles every file for one ABI and returns the dump at the same
// relative path. An empty input returns an empty result without needing a
// compiler.
func Compile(ctx context.Context, abi string, files map[string][]byte) (map[string][]byte, error) {
	spec, ok := compilerSpecs[abi]
	if !ok {
		return nil, fmt.Errorf("%w: unknown ABI %q", ErrInvalidPath, abi)
	}
	if len(files) == 0 {
		return map[string][]byte{}, nil
	}
	compiler, err := compilerPath(spec)
	if err != nil {
		return nil, err
	}
	paths := make([]string, 0, len(files))
	for relative := range files {
		if err := checkRelative(relative); err != nil {
			return nil, err
		}
		paths = append(paths, relative)
	}
	sort.Strings(paths)

	workRoot, err := os.MkdirTemp("", "gxb-luacompile-")
	if err != nil {
		return nil, fmt.Errorf("luacompile: work directory: %w", err)
	}
	defer os.RemoveAll(workRoot)
	inputRoot := filepath.Join(workRoot, "input")
	outputRoot := filepath.Join(workRoot, "output")
	for _, relative := range paths {
		inputPath := filepath.Join(inputRoot, filepath.FromSlash(relative))
		if err := os.MkdirAll(filepath.Dir(inputPath), 0o755); err != nil {
			return nil, fmt.Errorf("luacompile: input directory: %w", err)
		}
		if err := os.WriteFile(inputPath, files[relative], 0o644); err != nil {
			return nil, fmt.Errorf("luacompile: write input %s: %w", relative, err)
		}
		if err := os.MkdirAll(filepath.Dir(filepath.Join(outputRoot, filepath.FromSlash(relative))), 0o755); err != nil {
			return nil, fmt.Errorf("luacompile: output directory: %w", err)
		}
	}
	driver := filepath.Join(workRoot, "compile_tree.lua")
	if err := os.WriteFile(driver, []byte(compileTreeSource), 0o644); err != nil {
		return nil, fmt.Errorf("luacompile: write driver: %w", err)
	}

	command := exec.CommandContext(ctx, compiler, "-joff", driver, spec.expectFlags, inputRoot, outputRoot, spec.prefix)
	command.Stdin = strings.NewReader(strings.Join(paths, "\n") + "\n")
	var output bytes.Buffer
	command.Stdout = &output
	command.Stderr = &output
	runError := command.Run()
	if runError != nil {
		return nil, compileError(ctx, runError, output.String())
	}

	compiled := make(map[string][]byte, len(paths))
	for _, relative := range paths {
		content, err := os.ReadFile(filepath.Join(outputRoot, filepath.FromSlash(relative)))
		if err != nil {
			return nil, fmt.Errorf("%w: %s: %v", ErrCompileFailed, relative, err)
		}
		expected := dumpFlags(spec.expectFlags)
		if len(content) < 5 || content[0] != 0x1b || content[1] != 'L' || content[2] != 'J' || content[3] != 2 || content[4] != expected {
			return nil, fmt.Errorf("%w: %s has no LuaJIT 2.1.0-beta3 dump header with flags 0x%02x", ErrCompileFailed, relative, expected)
		}
		compiled[relative] = content
	}
	return compiled, nil
}

// compilerPath picks the first configured environment key.
func compilerPath(spec compilerSpec) (string, error) {
	for _, key := range spec.environmentKeys {
		if value := strings.TrimSpace(os.Getenv(key)); value != "" {
			info, err := os.Stat(value)
			if err != nil || !info.Mode().IsRegular() {
				return "", fmt.Errorf("%w: %s=%s is not an executable file", ErrCompilerUnavailable, key, value)
			}
			return value, nil
		}
	}
	return "", fmt.Errorf("%w: set %s", ErrCompilerUnavailable, strings.Join(spec.environmentKeys, " or "))
}

// compileError turns the driver's exit into the right refusal kind.
func compileError(ctx context.Context, runError error, output string) error {
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("%w: %v", ErrCompileFailed, err)
	}
	message := strings.TrimSpace(output)
	if strings.Contains(output, "COMPILER_MISMATCH") {
		return fmt.Errorf("%w: %s", ErrCompilerMismatch, message)
	}
	return fmt.Errorf("%w: %v: %s", ErrCompileFailed, runError, message)
}

// checkRelative refuses a path that could escape the work tree or lose bytes
// on the driver's one-path-per-line stdin: a control character could split or
// rewrite a line, and edge whitespace is what the driver used to trim.
func checkRelative(relative string) error {
	if relative != strings.TrimSpace(relative) {
		return fmt.Errorf("%w: %q has leading or trailing whitespace", ErrInvalidPath, relative)
	}
	for index := 0; index < len(relative); index++ {
		if value := relative[index]; value < 0x20 || value == 0x7f {
			return fmt.Errorf("%w: %q has a control character", ErrInvalidPath, relative)
		}
	}
	cleaned := path.Clean(strings.ReplaceAll(relative, "\\", "/"))
	if cleaned == "." || cleaned != relative || strings.HasPrefix(cleaned, "../") || strings.HasPrefix(cleaned, "/") {
		return fmt.Errorf("%w: %q", ErrInvalidPath, relative)
	}
	return nil
}

// dumpFlags parses a one-byte hex flag value.
func dumpFlags(hex string) byte {
	var value byte
	for _, character := range hex {
		value <<= 4
		switch {
		case character >= '0' && character <= '9':
			value |= byte(character - '0')
		case character >= 'a' && character <= 'f':
			value |= byte(character-'a') + 10
		}
	}
	return value
}
