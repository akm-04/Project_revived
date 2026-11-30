package combat

import (
	"errors"
	"fmt"
	"testing"

	d "gxb.local/backend/v2/internal/domain/combat"
)

// TestIsClientBattleRequired proves the shared helper recognizes the typed
// deferral through wrapping and never confuses it with the admission or
// resolver sentinels.
func TestIsClientBattleRequired(t *testing.T) {
	deferred := &d.ClientBattleRequiredError{Jobs: []d.ClientJob{{Mode: "TOP_FLOOR"}}}
	joined := errors.Join(errors.New("other"), fmt.Errorf("site: %w", deferred))
	if !IsClientBattleRequired(deferred) || !IsClientBattleRequired(joined) {
		t.Fatal("deferral not recognized")
	}
	if IsClientBattleRequired(nil) || IsClientBattleRequired(d.ErrInvalid) {
		t.Fatal("non-deferral recognized")
	}
	for _, other := range []error{ErrWorkerSaturated, d.ErrResolverRetryable, d.ErrResolverPermanent, d.ErrNotReady} {
		if IsClientBattleRequired(other) {
			t.Fatalf("admission or resolver sentinel %v recognized as deferral", other)
		}
		if errors.Is(deferred, other) {
			t.Fatalf("deferral matches %v", other)
		}
	}
}
