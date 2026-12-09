package combat

import (
	"fmt"
	"testing"
	"time"
)

// TestCloseSiblingOfFailedRunClosesUnresolvedSiblings proves the closed-run
// seam accepts a Staged or ResolutionReady sibling but never reopens a
// terminal attempt; the ordinary Close still refuses a live ready round.
func TestCloseSiblingOfFailedRunClosesUnresolvedSiblings(t *testing.T) {
	start := time.Unix(1700000000, 0).UTC()
	at := start.Add(30 * time.Second)
	base := fixtureAttemptEnvelope(start)

	failed, err := base.FailResolution(true, "CLIENT_BATTLE_FAILED:deadline")
	if err != nil {
		t.Fatal(err)
	}
	closed, err := failed.CloseSiblingOfFailedRun("RUN_FAILED", "closed-1", at)
	if err != nil || closed.State != Terminal || closed.TerminalKind != "RUN_FAILED" {
		t.Fatalf("staged sibling closed as %+v err=%v", closed, err)
	}

	ready, err := base.Resolve(fmt.Sprintf("%064x", 8))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = ready.Close("RUN_FAILED", "closed-2", at); err == nil {
		t.Fatal("ordinary Close accepted a live ready round")
	}
	closed, err = ready.CloseSiblingOfFailedRun("RUN_FAILED", "closed-2", at)
	if err != nil || closed.State != Terminal {
		t.Fatalf("ready sibling closed as %+v err=%v", closed, err)
	}

	if _, err = closed.CloseSiblingOfFailedRun("RUN_FAILED", "closed-3", at); err == nil {
		t.Fatal("terminal attempt reopened")
	}
	if _, err = failed.CloseSiblingOfFailedRun("", "closed-4", at); err == nil {
		t.Fatal("empty kind accepted")
	}
	if _, err = failed.CloseSiblingOfFailedRun("RUN_FAILED", "", at); err == nil {
		t.Fatal("empty receipt accepted")
	}
}
