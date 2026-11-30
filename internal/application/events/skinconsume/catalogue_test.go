package skinconsume

import (
	"context"
	"os"
	"strings"
	"testing"

	"gxb.local/backend/v2/internal/domain/events"
	"gxb.local/backend/v2/internal/domain/events/skinrun"
	"gxb.local/backend/v2/internal/foundation/eventskinconsume"
	"gxb.local/backend/v2/internal/foundation/tx"
)

type pinnedRuns struct {
	stored *skinrun.Stored
	err    error
}

func (runs pinnedRuns) SkinRunTx(context.Context, tx.Queryer, int64) (*skinrun.Stored, error) {
	return runs.stored, runs.err
}

type pinnedContent struct {
	revision  string
	catalogue eventskinconsume.Catalog
	called    bool
}

func (content *pinnedContent) ActiveRevision(context.Context, tx.Queryer) (string, error) {
	content.called = true
	return content.revision, nil
}

func (content *pinnedContent) EventSkinconsumeCatalogTx(context.Context, tx.Queryer, string) (eventskinconsume.Catalog, error) {
	content.called = true
	return content.catalogue, nil
}

func loadStoredRun(t *testing.T) skinrun.Stored {
	t.Helper()
	raw, err := os.ReadFile("../../../../internal/domain/events/skinrun/testdata/snow_elf_run.json")
	if err != nil {
		t.Fatalf("fixture: %v", err)
	}
	definition, err := skinrun.ParseDefinition(raw)
	if err != nil {
		t.Fatal(err)
	}
	environment := skinrun.Environment{Items: map[int64]skinrun.ItemFacts{
		50001950: {ID: 50001950, Name: "Snow Elf", SubType: 8, Exists: true},
		50001529: {ID: 50001529, Name: "Manjusaka", SubType: 8, Exists: true},
		50009443: {ID: 50009443, Name: "TOP Atk Pack A", Exists: true},
		50009445: {ID: 50009445, Name: "TOP Def Pack A", Exists: true},
	}, Art: map[string]skinrun.ArtProbe{
		skinrun.RoleBackground:  {Decoded: true, SHA256: strings.Repeat("a", 64), Width: 1280, Height: 720},
		skinrun.RoleLeft:        {Decoded: true, SHA256: strings.Repeat("b", 64), Width: 832, Height: 661},
		skinrun.RoleRight:       {Decoded: true, SHA256: strings.Repeat("c", 64), Width: 832, Height: 661},
		skinrun.RoleTab:         {Decoded: true, SHA256: strings.Repeat("d", 64), Width: 199, Height: 104},
		skinrun.RoleSelectedTab: {Decoded: true, SHA256: strings.Repeat("e", 64), Width: 229, Height: 125},
	}}
	definition = skinrun.ResolveArt(skinrun.Defaults(definition, environment), environment)
	if err := skinrun.ValidateWithEnvironment(definition, environment); err != nil {
		t.Fatalf("validate fixture: %v", err)
	}
	return skinrun.Stored{RunID: 4, Template: definition.Template, ActivityID: definition.ActivityID, Name: definition.Name, Definition: definition, SHA256: "f"}
}

func TestCatalogueForUsesThePinnedRun(t *testing.T) {
	stored := loadStoredRun(t)
	content := &pinnedContent{revision: "r1"}
	child := Child{Content: content, Runs: pinnedRuns{stored: &stored}}
	runID, sha256 := stored.RunID, stored.SHA256
	occurrence := events.Occurrence{ID: 9, ActivityID: 1149, RunID: &runID, RunSHA256: &sha256}
	catalogue, err := child.catalogueFor(context.Background(), nil, occurrence)
	if err != nil {
		t.Fatalf("catalogue: %v", err)
	}
	if content.called {
		t.Fatal("a pinned run read the active content revision")
	}
	want, err := skinrun.CatalogueOf(stored.Definition)
	if err != nil {
		t.Fatal(err)
	}
	if len(catalogue.Rows) != len(want.Rows) || catalogue.Rows[1].Consume != 15820 {
		t.Fatalf("catalogue = %+v", catalogue)
	}
}

func TestCatalogueForRefusesAChangedRun(t *testing.T) {
	stored := loadStoredRun(t)
	child := Child{Content: &pinnedContent{}, Runs: pinnedRuns{stored: &stored}}
	runID, sha256 := stored.RunID, "0000000000000000000000000000000000000000000000000000000000000000"
	occurrence := events.Occurrence{ID: 9, ActivityID: 1149, RunID: &runID, RunSHA256: &sha256}
	if _, err := child.catalogueFor(context.Background(), nil, occurrence); err == nil {
		t.Fatal("a changed run sha was accepted")
	}
}

func TestCatalogueForFallsBackWithoutAPin(t *testing.T) {
	catalogue, err := skinrun.CatalogueOf(loadStoredRun(t).Definition)
	if err != nil {
		t.Fatal(err)
	}
	content := &pinnedContent{revision: "r1", catalogue: catalogue}
	child := Child{Content: content}
	if _, err := child.catalogueFor(context.Background(), nil, events.Occurrence{ID: 9, ActivityID: 1149}); err != nil {
		t.Fatalf("fallback: %v", err)
	}
	if !content.called {
		t.Fatal("an unpinned occurrence did not read the active revision")
	}
}
