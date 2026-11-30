package operatoragent

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestReadRunResFileTriesEachRootInOrder(t *testing.T) {
	recovered, res := t.TempDir(), t.TempDir()
	relative := "windows/activities/1149/1149.plist"
	for root, content := range map[string]string{recovered: "recovered", res: "res-path"} {
		target := filepath.Join(root, "web", filepath.FromSlash(relative))
		if err := os.MkdirAll(filepath.Dir(target), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(target, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	content, err := readRunResFile([]string{recovered, res}, relative)
	if err != nil || string(content) != "recovered" {
		t.Fatalf("first root must win: %q %v", content, err)
	}
	content, err = readRunResFile([]string{t.TempDir(), res}, relative)
	if err != nil || string(content) != "res-path" {
		t.Fatalf("second root fallback: %q %v", content, err)
	}
	if _, err := readRunResFile([]string{t.TempDir()}, relative); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("missing file: %v", err)
	}
	if _, err := readRunResFile([]string{recovered}, "app/main.lua"); err == nil {
		t.Fatal("a path off the allow-list was read")
	}
}
