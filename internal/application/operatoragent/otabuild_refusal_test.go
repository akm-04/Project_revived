package operatoragent

import (
	"errors"
	"fmt"
	"testing"

	"gxb.local/backend/v2/internal/application/otabuild"
)

// TestBuildRefusalSplitsClientLuaFaults proves T52 A-256 at the refusal code:
// a toolchain fault names configuration, a source fault names the input.
func TestBuildRefusalSplitsClientLuaFaults(t *testing.T) {
	for _, testCase := range []struct {
		name    string
		failure error
		want    string
	}{
		{"toolchain", fmt.Errorf("%w: %v", otabuild.ErrClientLuaCompile, errors.New("no compiler")), CodeBuildConfig},
		{"source", fmt.Errorf("%w: %v", otabuild.ErrInvalidInput, errors.New("syntax error")), CodeBuildInputInvalid},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			refusal, ok := buildRefusal(testCase.failure).(*Refusal)
			if !ok {
				t.Fatalf("refusal = %v, want a permanent Refusal", refusal)
			}
			if refusal.Code != testCase.want {
				t.Fatalf("code = %s, want %s", refusal.Code, testCase.want)
			}
		})
	}
}
