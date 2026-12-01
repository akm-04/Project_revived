package combatreference

import (
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"gxb.local/backend/v2/internal/content/combatcorpus"
	d "gxb.local/backend/v2/internal/domain/combat"
)

// TestReferenceReportsTheRunPhaseOnAWarmVM is T51 A-260: the reference answers
// the phone's boundary (prepared input bound, warm VM, battle run only), so its
// wall and process-CPU rows are the resolver's run measurement and a second job
// on the same warmed reference reproduces the same identity.
func TestReferenceReportsTheRunPhaseOnAWarmVM(t *testing.T) {
	corpus, err := combatcorpus.Load()
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join("..", "combatresolver", "testdata", "i9_10_topfloor_manchong_mirror.json"))
	if err != nil {
		t.Fatal(err)
	}
	snapshot, err := d.DecodeSnapshot(raw, fmt.Sprintf("%x", sha256.Sum256(raw)))
	if err != nil {
		t.Fatal(err)
	}
	snapshot.EntropyPolicy = d.ClientEntropyPolicyVersion
	factory := Factory{Corpus: corpus}
	prepared, err := factory.PrepareInput(snapshot)
	if err != nil {
		t.Fatal(err)
	}
	runner, err := factory.NewRun()
	if err != nil {
		t.Fatal(err)
	}
	defer runner.Close()
	seed := [6]uint32{4, 3, 2, 1, 9, 8}
	first, err := runner.Resolve(prepared.Canonical, seed)
	if err != nil {
		t.Fatal(err)
	}
	if first.WallMS < 0 || first.ProcessCPUS < 0 {
		t.Fatalf("durations wall=%d cpu=%d", first.WallMS, first.ProcessCPUS)
	}
	if first.ReportSHA256 == "" || len(first.Report) == 0 || first.Outcome.Frames == 0 {
		t.Fatalf("reference has no result %+v", first.Outcome)
	}
	second, err := runner.Resolve(prepared.Canonical, seed)
	if err != nil {
		t.Fatal(err)
	}
	if second.ReportSHA256 != first.ReportSHA256 || second.Outcome != first.Outcome ||
		second.Draws != first.Draws || second.Reseeds != first.Reseeds {
		t.Fatalf("the warmed reference is not reproducible: %+v %+v", first.Outcome, second.Outcome)
	}
}
