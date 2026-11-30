package replayschema

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const (
	pythonInterpreter = "/home/akm/Chatgpt/EOL_Game/.toolchain/bin/python3"
	pythonSpec        = "testdata/replay_report_schema_v1.json"
	pythonChecker     = "testdata/check_schema.py"
)

func TestParityWithPythonChecker(t *testing.T) {
	skipWithoutPython(t)
	for _, directory := range []string{"testdata/valid", "testdata/invalid"} {
		for _, path := range fixturePaths(t, directory) {
			t.Run(filepath.Base(path), func(t *testing.T) {
				assertParity(t, readFixture(t, path))
			})
		}
	}
}

func TestParityOnSchemaEdges(t *testing.T) {
	skipWithoutPython(t)
	base := readFixture(t, "testdata/valid/memoir.json")
	star := []byte(`"star":0`)
	cases := []struct {
		name string
		raw  []byte
	}{
		{name: "star_above_range", raw: bytes.Replace(base, star, []byte(`"star":4`), 1)},
		{name: "star_float", raw: bytes.Replace(base, star, []byte(`"star":0.0`), 1)},
		{name: "star_boolean", raw: bytes.Replace(base, star, []byte(`"star":true`), 1)},
		{name: "star_null", raw: bytes.Replace(base, star, []byte(`"star":null`), 1)},
		{name: "star_nonfinite", raw: bytes.Replace(base, star, []byte(`"star":1e999`), 1)},
		{name: "unknown_member", raw: bytes.Replace(base, star, []byte(`"star":0,"bogus":1`), 1)},
		{name: "duplicate_member", raw: bytes.Replace(base, star, []byte(`"star":0,"star":0`), 1)},
		{name: "depth_above_budget", raw: wrapInArrays(base, acceptedSchema.budgets.MaxDepth)},
		{name: "nodes_above_budget", raw: []byte("[" + strings.Repeat("0,", acceptedSchema.budgets.MaxNodes) + "0]")},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			assertParity(t, testCase.raw)
		})
	}
}

func assertParity(t *testing.T, raw []byte) {
	t.Helper()
	pythonAccepted, output := pythonVerdict(t, raw)
	goAccepted := Validate(raw) == nil
	if pythonAccepted != goAccepted {
		t.Fatalf("verdict mismatch: go=%v python=%v (%s)", goAccepted, pythonAccepted, strings.TrimSpace(output))
	}
}

func pythonVerdict(t *testing.T, raw []byte) (bool, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "report.json")
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatalf("write parity fixture: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	command := exec.CommandContext(ctx, pythonInterpreter, "-I", pythonChecker, pythonSpec, "--fixture", path)
	output, err := command.CombinedOutput()
	if err == nil {
		return true, string(output)
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		return false, string(output)
	}
	t.Fatalf("run python checker: %v: %s", err, output)
	return false, ""
}

func TestParityOnVocabularyEdges(t *testing.T) {
	skipWithoutPython(t)
	t.Run("fighter_index_zero", func(t *testing.T) {
		raw := bytes.ReplaceAll(readFixture(t, "testdata/valid/memoir.json"), []byte(`"A|1"`), []byte(`"A|0"`))
		assertParity(t, raw)
	})
	t.Run("fighter_index_five_digits", func(t *testing.T) {
		raw := bytes.ReplaceAll(readFixture(t, "testdata/valid/memoir.json"), []byte(`"A|1"`), []byte(`"A|10000"`))
		assertParity(t, raw)
	})
	t.Run("frame_key_seven_digits", func(t *testing.T) {
		document := decodeFixture(t, largestFixture)
		walkState := fighterMap(t, document, "A|1")["walk_state"].(map[string]any)
		for key, value := range walkState {
			delete(walkState, key)
			walkState["1234567"] = value
			break
		}
		assertParity(t, encodeFixture(t, document))
	})
	t.Run("records_key_with_space", func(t *testing.T) {
		document := decodeFixture(t, largestFixture)
		fighterMap(t, document, "A|1")["hero"].(map[string]any)["inscript_items"] = map[string]any{"bad key": float64(1)}
		assertParity(t, encodeFixture(t, document))
	})
	t.Run("records_depth_nine", func(t *testing.T) {
		document := decodeFixture(t, largestFixture)
		var nested any = float64(1)
		for range 9 {
			nested = []any{nested}
		}
		fighterMap(t, document, "A|1")["hero"].(map[string]any)["inscript_items"] = nested
		assertParity(t, encodeFixture(t, document))
	})
	t.Run("records_string_1025", func(t *testing.T) {
		document := decodeFixture(t, largestFixture)
		fighterMap(t, document, "A|1")["hero"].(map[string]any)["inscript_items"] = strings.Repeat("a", 1025)
		assertParity(t, encodeFixture(t, document))
	})
}

func wrapInArrays(raw []byte, levels int) []byte {
	body := make([]byte, 0, len(raw)+2*levels)
	for range levels {
		body = append(body, '[')
	}
	body = append(body, raw...)
	for range levels {
		body = append(body, ']')
	}
	return body
}

func skipWithoutPython(t *testing.T) {
	t.Helper()
	if _, err := os.Stat(pythonInterpreter); err != nil {
		t.Skipf("python interpreter is not available at %s", pythonInterpreter)
	}
}
