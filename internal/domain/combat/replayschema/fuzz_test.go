package replayschema

import (
	"errors"
	"strings"
	"testing"
)

func FuzzValidate(f *testing.F) {
	for _, directory := range []string{"testdata/valid", "testdata/invalid"} {
		for _, path := range fixturePaths(f, directory) {
			f.Add(readFixture(f, path))
		}
	}
	f.Fuzz(func(t *testing.T, raw []byte) {
		err := Validate(raw)
		limits := acceptedSchema.budgets
		if err == nil {
			if len(raw) > limits.MaxBytes {
				t.Fatalf("accepted %d bytes, over the %d byte budget", len(raw), limits.MaxBytes)
			}
			return
		}
		var failure *Error
		if !errors.As(err, &failure) {
			t.Fatalf("untyped error %T: %v", err, err)
		}
		if failure.Rule == "" {
			t.Fatalf("rejection without a rule: %v", failure)
		}
		if !strings.HasPrefix(failure.Path, "$") {
			t.Fatalf("rejection path %q does not start at the root", failure.Path)
		}
		if len(raw) > limits.MaxBytes && failure.Rule != RuleBudget {
			t.Fatalf("over-budget body rejected by rule %s, want %s", failure.Rule, RuleBudget)
		}
	})
}
