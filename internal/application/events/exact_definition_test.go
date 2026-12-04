package events

import (
	"context"
	"errors"
	"testing"

	domainevents "gxb.local/backend/v2/internal/domain/events"
	"gxb.local/backend/v2/internal/foundation/tx"
)

type hardeningDefinitionStore struct {
	record *DefinitionRecord
	err    error
	calls  int
}

func (store *hardeningDefinitionStore) DefinitionTx(context.Context, tx.Queryer, int64, int64) (*DefinitionRecord, error) {
	store.calls++
	return store.record, store.err
}

func hardeningModules(t *testing.T, activityID int64, catalogue CatalogueReadiness) Modules {
	t.Helper()
	modules, err := NewModules(append(CoreModules(), Module{ActivityID: activityID, Archetype: domainevents.ArchetypeTieredClaim, Catalogue: catalogue})...)
	if err != nil {
		t.Fatal(err)
	}
	return modules
}

// TestExactDefinitionTxLoadsTheExactPinnedRevision is A1/X3: the shared helper
// reads the requested revision once, checks the pinned catalogue and performs
// no write or ActiveRevision fallback.
func TestExactDefinitionTxLoadsTheExactPinnedRevision(t *testing.T) {
	catalogue := &extensionCatalogue{}
	modules := hardeningModules(t, 5000, catalogue)
	record := &DefinitionRecord{ActivityID: 5000, Revision: 7, ContentRevision: "rev-a",
		Body: domainevents.Definition{ActivityID: 5000, Revision: 7, Archetype: domainevents.ArchetypeTieredClaim}}
	store := &hardeningDefinitionStore{record: record}
	got, err := ExactDefinitionTx(context.Background(), &memoQueryer{}, store, modules, 5000, 7)
	if err != nil {
		t.Fatal(err)
	}
	if got != record || store.calls != 1 {
		t.Fatalf("record = %+v calls %d", got, store.calls)
	}
	if revisions := catalogue.revisions; len(revisions) != 1 || revisions[0] != "rev-a" {
		t.Fatalf("catalogue saw %v, want the definition pin", revisions)
	}
}

func TestExactDefinitionTxRefusalsAndErrors(t *testing.T) {
	catalogue := &extensionCatalogue{}
	modules := hardeningModules(t, 5000, catalogue)
	pinned := &DefinitionRecord{ActivityID: 5000, Revision: 7, ContentRevision: "rev-a"}
	noPin := &DefinitionRecord{ActivityID: 5000, Revision: 7}
	infrastructure := errors.New("definition store unavailable")
	catalogueFault := errors.New("catalogue store unavailable")
	for name, test := range map[string]struct {
		queryer  tx.Queryer
		store    DefinitionReader
		modules  Modules
		revision int64
		wantErr  error
	}{
		"nil store":              {&memoQueryer{}, nil, modules, 7, ErrUnavailable},
		"nil query":              {nil, &hardeningDefinitionStore{record: pinned}, modules, 7, ErrUnavailable},
		"zero revision":          {&memoQueryer{}, &hardeningDefinitionStore{record: pinned}, modules, 0, ErrClaimRejected},
		"missing definition":     {&memoQueryer{}, &hardeningDefinitionStore{}, modules, 7, ErrClaimRejected},
		"missing catalogue":      {&memoQueryer{}, &hardeningDefinitionStore{record: pinned}, coreModules(t), 7, ErrClaimRejected},
		"empty content revision": {&memoQueryer{}, &hardeningDefinitionStore{record: noPin}, modules, 7, ErrClaimRejected},
		"definition store fault": {&memoQueryer{}, &hardeningDefinitionStore{err: infrastructure}, modules, 7, infrastructure},
		"catalogue pin missing":  {&memoQueryer{}, &hardeningDefinitionStore{record: pinned}, hardeningModules(t, 5000, &extensionCatalogue{err: ErrCatalogueMissing}), 7, ErrClaimRejected},
		"catalogue store fault":  {&memoQueryer{}, &hardeningDefinitionStore{record: pinned}, hardeningModules(t, 5000, &extensionCatalogue{err: catalogueFault}), 7, catalogueFault},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := ExactDefinitionTx(context.Background(), test.queryer, test.store, test.modules, 5000, test.revision)
			if !errors.Is(err, test.wantErr) {
				t.Fatalf("err = %v, want %v", err, test.wantErr)
			}
		})
	}
	if len(catalogue.revisions) != 0 {
		t.Fatalf("a refusal checked a catalogue: %v", catalogue.revisions)
	}
}
