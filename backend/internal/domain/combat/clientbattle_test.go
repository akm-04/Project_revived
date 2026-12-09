package combat

import (
	"errors"
	"fmt"
	"testing"
	"time"

	"gxb.local/backend/v2/internal/foundation/ids"
)

func clientBattleJob() ClientJob {
	return ClientJob{
		AttemptID:         ids.UUID{0x01},
		Mode:              string(ModeTopFloor),
		EngineABI:         "GXB_CLIENT_ENGINE_V1",
		CorpusID:          "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef",
		TransformID:       "resolver-input/v1",
		SnapshotHash:      "1123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef",
		PreparedInputHash: "2123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef",
		StreamPolicy:      ClientEntropyPolicyVersion,
		Seed:              [6]uint32{1, 2, 3, 4, 5, 6},
		Deadline:          time.Unix(1_800_000_000, 0).UTC(),
	}
}

// TestClientBattleRequiredIsTypedDeferral proves the deferral matches its own
// sentinel through %w and errors.Join and never matches a resolver or NotReady
// sentinel.
func TestClientBattleRequiredIsTypedDeferral(t *testing.T) {
	job := clientBattleJob()
	deferred := &ClientBattleRequiredError{Jobs: []ClientJob{job}}
	if !errors.Is(deferred, ErrClientBattleRequired) {
		t.Fatal("direct deferral does not match ErrClientBattleRequired")
	}
	wrapped := fmt.Errorf("topfloor: %w", fmt.Errorf("handler: %w", deferred))
	joined := errors.Join(errors.New("other"), wrapped)
	if !errors.Is(joined, ErrClientBattleRequired) {
		t.Fatal("joined deferral does not match ErrClientBattleRequired")
	}
	var carried *ClientBattleRequiredError
	if !errors.As(joined, &carried) || len(carried.Jobs) != 1 || carried.Jobs[0] != job {
		t.Fatalf("joined deferral jobs %+v", carried)
	}
	for _, other := range []error{ErrResolverRetryable, ErrResolverPermanent, ErrNotReady, ErrInvalid, ErrClassUnavailable} {
		if errors.Is(deferred, other) || errors.Is(joined, other) {
			t.Fatalf("deferral matches %v", other)
		}
	}
	if errors.Is(ErrClientBattleRequired, ErrResolverRetryable) || errors.Is(ErrResolverRetryable, ErrClientBattleRequired) {
		t.Fatal("sentinels cross-match")
	}
}
