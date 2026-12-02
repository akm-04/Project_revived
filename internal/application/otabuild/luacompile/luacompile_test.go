package luacompile

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// requireCompilers returns the two configured compilers, or skips when the
// build image has not set them (the only legitimate skip for these tests).
func requireCompilers(t *testing.T) (string, string) {
	t.Helper()
	first, err := compilerPath(compilerSpecs[ABI32])
	if err != nil {
		t.Skipf("LuaJIT compilers unset: %v", err)
	}
	second, err := compilerPath(compilerSpecs[ABI64])
	if err != nil {
		t.Skipf("LuaJIT compilers unset: %v", err)
	}
	return first, second
}

// dumpHeader returns version, flags and the unstripped chunk name of a dump.
func dumpHeader(t *testing.T, content []byte) (byte, byte, string) {
	t.Helper()
	if len(content) < 5 || content[0] != 0x1b || content[1] != 'L' || content[2] != 'J' {
		t.Fatalf("no LuaJIT dump header: %x", content[:min(8, len(content))])
	}
	if content[4]&0x02 != 0 {
		t.Fatalf("dump is stripped (flags 0x%02x): debug info must stay", content[4])
	}
	if content[4]&0x80 != 0 {
		t.Fatal("a multi-byte flag value needs the ULEB reader, not this helper")
	}
	offset := 5
	nameLength := 0
	for {
		if offset >= len(content) {
			t.Fatal("truncated chunk-name length")
		}
		value := content[offset]
		offset++
		nameLength |= int(value&0x7f) << (7 * (offset - 6))
		if value&0x80 == 0 {
			break
		}
	}
	if offset+nameLength > len(content) {
		t.Fatal("chunk name runs past the dump")
	}
	return content[3], content[4], string(content[offset : offset+nameLength])
}

func TestCompileWritesTheABIDumpAndChunkName(t *testing.T) {
	requireCompilers(t)
	source := map[string][]byte{"app/example/Fixture.lua": []byte("local value = 1\nreturn value\n")}
	thirtyTwo, err := Compile(context.Background(), ABI32, source)
	if err != nil {
		t.Fatalf("compile 32: %v", err)
	}
	sixtyFour, err := Compile(context.Background(), ABI64, source)
	if err != nil {
		t.Fatalf("compile 64: %v", err)
	}
	version, flags, name := dumpHeader(t, thirtyTwo["app/example/Fixture.lua"])
	if version != 2 || flags != 0x00 || name != "@src_32/app/example/Fixture.lua" {
		t.Fatalf("src_32 dump = version %d flags 0x%02x name %q", version, flags, name)
	}
	version, flags, name = dumpHeader(t, sixtyFour["app/example/Fixture.lua"])
	if version != 2 || flags != 0x08 || name != "@src_64/app/example/Fixture.lua" {
		t.Fatalf("src_64 dump = version %d flags 0x%02x name %q", version, flags, name)
	}
	if bytes.Equal(thirtyTwo["app/example/Fixture.lua"], sixtyFour["app/example/Fixture.lua"]) {
		t.Fatal("the two ABIs produced one dump; src_64 must be a GC64 dump")
	}
}

func TestCompiledChunkKeepsFileAndLineInErrors(t *testing.T) {
	compiler, _ := requireCompilers(t)
	compiled, err := Compile(context.Background(), ABI32, map[string][]byte{
		"app/example/Broken.lua": []byte("local value = 1\nerror('boom')\n"),
	})
	if err != nil {
		t.Fatalf("compile: %v", err)
	}
	directory := t.TempDir()
	dumpPath := directory + "/Broken.lua"
	if err := os.WriteFile(dumpPath, compiled["app/example/Broken.lua"], 0o644); err != nil {
		t.Fatal(err)
	}
	command := exec.Command(compiler, "-joff", "-e", "local f=assert(loadfile(os.getenv('GXB_LUACOMPILE_DUMP'))); local ok, failure = pcall(f); assert(not ok); io.write(tostring(failure))")
	command.Env = append(os.Environ(), "GXB_LUACOMPILE_DUMP="+dumpPath)
	output, runErr := command.CombinedOutput()
	if runErr != nil {
		t.Fatalf("load and run the dump: %v: %s", runErr, output)
	}
	if !strings.HasPrefix(string(output), "src_32/app/example/Broken.lua:2:") {
		t.Fatalf("error does not name the client path and line: %q", output)
	}
}

func TestCompileRefusesTheWrongCompiler(t *testing.T) {
	first, second := requireCompilers(t)
	t.Setenv("GXB_LUAJIT_32", second)
	t.Setenv("GXB_LUAJIT", second)
	_, err := Compile(context.Background(), ABI32, map[string][]byte{"a.lua": []byte("return 1\n")})
	if !errors.Is(err, ErrCompilerMismatch) {
		t.Fatalf("error = %v, want %v (compiler %s)", err, ErrCompilerMismatch, first)
	}
}

func TestCompileRefusesAMissingCompiler(t *testing.T) {
	t.Setenv("GXB_LUAJIT_32", "")
	t.Setenv("GXB_LUAJIT", "")
	_, err := Compile(context.Background(), ABI32, map[string][]byte{"a.lua": []byte("return 1\n")})
	if !errors.Is(err, ErrCompilerUnavailable) {
		t.Fatalf("error = %v, want %v", err, ErrCompilerUnavailable)
	}
}

func TestCompileRefusesASyntaxError(t *testing.T) {
	requireCompilers(t)
	_, err := Compile(context.Background(), ABI32, map[string][]byte{"a.lua": []byte("local = \n")})
	if !errors.Is(err, ErrCompileFailed) {
		t.Fatalf("error = %v, want %v", err, ErrCompileFailed)
	}
}

func TestCompileRefusesUnsafePath(t *testing.T) {
	requireCompilers(t)
	_, err := Compile(context.Background(), ABI32, map[string][]byte{"../a.lua": []byte("return 1\n")})
	if !errors.Is(err, ErrInvalidPath) {
		t.Fatalf("error = %v, want %v", err, ErrInvalidPath)
	}
}

// TestCompileRefusesPathsThatSplitTheDriverLine proves T52 A-252: a control
// character or edge whitespace would make the driver trim or rewrite a path,
// so the boundary refuses it before the work tree is even created.
func TestCompileRefusesPathsThatSplitTheDriverLine(t *testing.T) {
	requireCompilers(t)
	for _, relative := range []string{"\n../input/ok.lua", "a\rb.lua", " app/a.lua", "app/a.lua ", "app/\x7fa.lua", "app/\x01a.lua"} {
		t.Run(relative, func(t *testing.T) {
			compiled, err := Compile(context.Background(), ABI32, map[string][]byte{
				"ok.lua": []byte("return 1\n"),
				relative: []byte("return 2\n"),
			})
			if !errors.Is(err, ErrInvalidPath) {
				t.Fatalf("error = %v, want %v", err, ErrInvalidPath)
			}
			if compiled != nil {
				t.Fatalf("a refused path returned dumps: %v", compiled)
			}
		})
	}
}

// TestDriverRefusesAPathItself proves the driver does not trust its caller: a
// path with edge whitespace fails even when it reaches stdin unfiltered.
func TestDriverRefusesAPathItself(t *testing.T) {
	compiler, _ := requireCompilers(t)
	root := t.TempDir()
	inputRoot := filepath.Join(root, "input")
	outputRoot := filepath.Join(root, "output")
	for _, directory := range []string{inputRoot, outputRoot} {
		if err := os.MkdirAll(directory, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(inputRoot, "a.lua"), []byte("return 1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	driver := filepath.Join(root, "compile_tree.lua")
	if err := os.WriteFile(driver, []byte(compileTreeSource), 0o644); err != nil {
		t.Fatal(err)
	}
	command := exec.Command(compiler, "-joff", driver, "00", inputRoot, outputRoot, "")
	command.Stdin = strings.NewReader(" app/a.lua\na b.lua\r\n")
	output, err := command.CombinedOutput()
	if err == nil {
		t.Fatalf("driver accepted whitespace paths: %s", output)
	}
	if !strings.Contains(string(output), "leading or trailing whitespace") {
		t.Fatalf("driver refusal = %q", output)
	}
	if _, err := os.Stat(filepath.Join(outputRoot, "app/a.lua")); !os.IsNotExist(err) {
		t.Fatalf("driver wrote a dump for a refused path: %v", err)
	}
}

// TestDriverRefusesTraversalAndAbsolutePaths is T53 A-267: the driver must
// not join "../input/ok.lua" to its roots even when a caller passes it
// unfiltered, because that line compiles a source file and writes the dump
// over it.
func TestDriverRefusesTraversalAndAbsolutePaths(t *testing.T) {
	compiler, _ := requireCompilers(t)
	root := t.TempDir()
	inputRoot := filepath.Join(root, "input")
	outputRoot := filepath.Join(root, "output")
	for _, directory := range []string{inputRoot, outputRoot} {
		if err := os.MkdirAll(directory, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	original := []byte("return 7\n")
	if err := os.WriteFile(filepath.Join(inputRoot, "ok.lua"), original, 0o644); err != nil {
		t.Fatal(err)
	}
	driver := filepath.Join(root, "compile_tree.lua")
	if err := os.WriteFile(driver, []byte(compileTreeSource), 0o644); err != nil {
		t.Fatal(err)
	}
	command := exec.Command(compiler, "-joff", driver, "00", inputRoot, outputRoot, "")
	command.Stdin = strings.NewReader("../input/ok.lua\n/etc/passwd\n")
	output, err := command.CombinedOutput()
	if err == nil {
		t.Fatalf("driver accepted traversal and absolute paths: %s", output)
	}
	for _, refusal := range []string{"parent path component", "absolute path"} {
		if !strings.Contains(string(output), refusal) {
			t.Fatalf("driver refusal %q is missing %q", output, refusal)
		}
	}
	if content, readErr := os.ReadFile(filepath.Join(inputRoot, "ok.lua")); readErr != nil || !bytes.Equal(content, original) {
		t.Fatalf("the source changed: %q err %v", content, readErr)
	}
	if written, readErr := os.ReadDir(outputRoot); readErr != nil || len(written) != 0 {
		t.Fatalf("a refused path wrote into the output tree: %v err %v", written, readErr)
	}
}

// TestCompileIsDeterministicAcrossProcesses proves T52 A-257: two separate
// driver processes produce byte-identical unstripped dumps for one tree and
// each ABI (I11A_OTA_RELEASE_V1 ruling 8a).
func TestCompileIsDeterministicAcrossProcesses(t *testing.T) {
	requireCompilers(t)
	files := map[string][]byte{
		"app/model/Hero.lua":    []byte("local hero = {attack = 1, defence = 2, speed = 3}\nreturn function() return hero.attack, hero.speed end\n"),
		"app/example/Table.lua": []byte("local names = {alpha = 1, beta = 2, gamma = 3}\nreturn names\n"),
	}
	for _, abi := range []string{ABI32, ABI64} {
		t.Run(abi, func(t *testing.T) {
			first, err := Compile(context.Background(), abi, files)
			if err != nil {
				t.Fatalf("first compile: %v", err)
			}
			second, err := Compile(context.Background(), abi, files)
			if err != nil {
				t.Fatalf("second compile: %v", err)
			}
			for relative := range files {
				if !bytes.Equal(first[relative], second[relative]) {
					t.Fatalf("%s differs between two driver processes (%d vs %d bytes)", relative, len(first[relative]), len(second[relative]))
				}
				if first[relative][4]&0x02 != 0 {
					t.Fatalf("%s is a stripped dump (flags 0x%02x): ruling 8a keeps debug info", relative, first[relative][4])
				}
			}
		})
	}
}

func TestCompileEmptyInputNeedsNoCompiler(t *testing.T) {
	t.Setenv("GXB_LUAJIT_32", "")
	t.Setenv("GXB_LUAJIT", "")
	compiled, err := Compile(context.Background(), ABI32, map[string][]byte{})
	if err != nil || len(compiled) != 0 {
		t.Fatalf("compiled = %v err = %v", compiled, err)
	}
}
