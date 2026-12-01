package combatresolver

import (
	"bytes"
	"testing"
	"time"

	"gxb.local/backend/v2/internal/content/combatcorpus"
	"gxb.local/backend/v2/internal/domain/combat"
)

// TestPreparedRunnerReuseIsClean proves one warmed VM serves several reference
// jobs and every rebind produces exactly what a fresh machine produces, so the
// harness can pay the corpus warm-up once per run (the stock client runs many
// battles in one VM).
func TestPreparedRunnerReuseIsClean(t *testing.T) {
	corpus, err := combatcorpus.Load()
	if err != nil {
		t.Fatal(err)
	}
	teams := [][2][]combat.Actor{
		{{TemplateHero(t, 10001001, 3, 20, 2)}, {TemplateHero(t, 10001002, 3, 20, 2)}},
		{{TemplateHero(t, 10001040, 4, 30, 3)}, {TemplateHero(t, 10001003, 5, 40, 4)}},
	}
	seeds := [][6]uint32{{1, 2, 3, 4, 5, 6}, {7, 8, 9, 10, 11, 12}}
	type job struct {
		prepared combat.PreparedInput
		seed     [6]uint32
	}
	jobs := make([]job, 0, len(teams))
	for index, team := range teams {
		snapshot := templateSnapshot(t, team[0], team[1])
		snapshot.EntropyPolicy = combat.ClientEntropyPolicyVersion
		prepared, err := PrepareInput(snapshot)
		if err != nil {
			t.Fatal(err)
		}
		jobs = append(jobs, job{prepared: prepared, seed: seeds[index]})
	}
	runner, err := NewPreparedRunner(corpus)
	if err != nil {
		t.Fatal(err)
	}
	defer runner.Close()
	for index, item := range jobs {
		started := time.Now()
		got, err := runner.Resolve(item.prepared.Canonical, item.seed)
		if err != nil {
			t.Fatal(err)
		}
		t.Logf("job %d on the warmed VM %s", index, time.Since(started))
		want, err := ResolvePrepared(corpus, item.prepared.Canonical, item.seed)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(got.Report, want.Report) || got.Outcome != want.Outcome ||
			got.EntropyDraws != want.EntropyDraws || got.EntropyReseeds != want.EntropyReseeds {
			t.Fatalf("job %d on a reused VM diverged from a fresh machine", index)
		}
	}
}
