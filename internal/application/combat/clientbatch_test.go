package combat

import (
	"errors"
	"testing"

	"gxb.local/backend/v2/internal/foundation/ids"
)

// TestOrderedAttemptsKeepsCallerOrderAndDropsDuplicates is the wave-2a batch
// identity rule: rounds leave in the caller's round order, duplicate and zero
// attempt ids never produce a second job.
func TestOrderedAttemptsKeepsCallerOrderAndDropsDuplicates(t *testing.T) {
	first, second, third := ids.UUID{3}, ids.UUID{1}, ids.UUID{2}
	ordered := orderedAttempts([]ids.UUID{first, ids.UUID{}, second, first, third, second})
	want := []ids.UUID{first, second, third}
	if len(ordered) != len(want) {
		t.Fatalf("ordered %v", ordered)
	}
	for index := range want {
		if ordered[index] != want[index] {
			t.Fatalf("ordered %v, want %v", ordered, want)
		}
	}
	if len(orderedAttempts(nil)) != 0 || len(orderedAttempts([]ids.UUID{{}})) != 0 {
		t.Fatal("an empty batch produced an attempt")
	}
}

type batchFailure struct {
	attempt ids.UUID
	err     error
}

// TestAttemptResolveErrorsListsEveryFailure proves a joined batch keeps each
// attempt's own failure, so a caller of independent attempts can act per
// attempt and errors.Is still reaches the resolver error inside.
func TestAttemptResolveErrorsListsEveryFailure(t *testing.T) {
	permanent := errors.New("resolver permanent")
	failures := []error{
		&AttemptResolveError{AttemptID: ids.UUID{1}, Err: permanent},
		&AttemptResolveError{AttemptID: ids.UUID{2}, Err: errors.Join(errors.New("other"), permanent)},
	}
	found := AttemptResolveErrors(errors.Join(failures...))
	wantFirst, wantSecond := ids.UUID{1}, ids.UUID{2}
	if len(found) != 2 || found[0].AttemptID != wantFirst || found[1].AttemptID != wantSecond {
		t.Fatalf("failures %+v", found)
	}
	if !errors.Is(errors.Join(failures...), permanent) {
		t.Fatal("the joined batch lost its resolver error")
	}
	if len(AttemptResolveErrors(nil)) != 0 {
		t.Fatal("a nil batch error produced failures")
	}
}
