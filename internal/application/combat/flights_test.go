package combat

import (
	"bytes"
	"log"
	"strings"
	"testing"

	d "gxb.local/backend/v2/internal/domain/combat"
	"gxb.local/backend/v2/internal/foundation/ids"
)

// TestDeferredFlightLogsProgrammingError proves the detached flight's only
// reaction to the typed deferral is the programming-error log; the error is
// stored verbatim and never converted.
func TestDeferredFlightLogsProgrammingError(t *testing.T) {
	var captured bytes.Buffer
	previous := log.Writer()
	log.SetOutput(&captured)
	defer log.SetOutput(previous)

	logDeferredFlight(&d.ClientBattleRequiredError{Jobs: []d.ClientJob{{}}}, ids.UUID{1})
	if !strings.Contains(captured.String(), "programming error") {
		t.Fatalf("deferral not logged: %q", captured.String())
	}
	captured.Reset()
	logDeferredFlight(d.ErrResolverRetryable, ids.UUID{1})
	if captured.Len() != 0 {
		t.Fatalf("retryable logged as a deferral: %q", captured.String())
	}
}
