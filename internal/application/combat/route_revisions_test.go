package combat

import (
	"testing"
	"time"
)

func TestRouteRevisionsResultIsNewestFirstAndBounded(t *testing.T) {
	at := time.Unix(1700000000, 0).UTC()
	revisions := []RouteTuningRevision{
		{Revision: 2, Command: CommandRouteSet, AppliedAt: at},
		{Revision: 9, Command: CommandRouteRestore, RestoredFrom: 4, AppliedAt: at},
		{Revision: 5, Command: CommandRouteReset, AppliedAt: at},
	}
	result := routeRevisionsResult(revisions, 2)
	if len(result.Revisions) != 2 {
		t.Fatalf("revisions=%+v", result.Revisions)
	}
	if result.Revisions[0].Revision != 9 || result.Revisions[1].Revision != 5 {
		t.Fatalf("order=%+v", result.Revisions)
	}
	if result.Revisions[0].RestoredFrom != 4 || result.Revisions[0].Command != CommandRouteRestore {
		t.Fatalf("row=%+v", result.Revisions[0])
	}
	unbounded := routeRevisionsResult(revisions, 0)
	if len(unbounded.Revisions) != 3 || unbounded.Revisions[2].Revision != 2 {
		t.Fatalf("unbounded=%+v", unbounded.Revisions)
	}
}
