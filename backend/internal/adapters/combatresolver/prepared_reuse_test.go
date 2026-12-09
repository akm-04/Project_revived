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

// TestPreparedRunnerRebindsEveryPhaseOfAJob proves one warmed reference serves
// mixed jobs cleanly (T51 A-262): a region-award transform followed by a plain
// job, the plain job followed by the transform, two different transforms and a
// failed job followed by a good job all answer exactly what a fresh machine
// answers for the same prepared input and seed. Before the captured input table
// was emptied on rebind, the plain job inherited the previous job's transform
// (819 frames instead of 787 and different report bytes).
func TestPreparedRunnerRebindsEveryPhaseOfAJob(t *testing.T) {
	corpus, err := combatcorpus.Load()
	if err != nil {
		t.Fatal(err)
	}
	fixtures := map[string]combat.Snapshot{
		"region award": func() combat.Snapshot {
			snapshot := regionArenaAward(t)
			snapshot.EntropyPolicy = combat.ClientEntropyPolicyVersion
			return snapshot
		}(),
		"plain": func() combat.Snapshot {
			snapshot := templateSnapshot(t, []combat.Actor{TemplateHero(t, 10001001, 3, 20, 2)}, []combat.Actor{TemplateHero(t, 10001002, 3, 20, 2)})
			snapshot.EntropyPolicy = combat.ClientEntropyPolicyVersion
			return snapshot
		}(),
		"playoff": func() combat.Snapshot {
			snapshot := templateSnapshot(t, []combat.Actor{TemplateHero(t, 10001001, 3, 20, 2)}, []combat.Actor{TemplateHero(t, 10001002, 3, 20, 2)})
			snapshot.Battle.CampaignType = 45
			snapshot.Battle.Context = &combat.BattleContext{Transform: "REGION_ARENA_PLAYOFFS_AWAKE_V1"}
			snapshot.EntropyPolicy = combat.ClientEntropyPolicyVersion
			return snapshot
		}(),
	}
	seed := [6]uint32{9, 8, 7, 6, 5, 4}
	prepared := map[string]combat.PreparedInput{}
	fresh := map[string]Result{}
	for name, snapshot := range fixtures {
		input, err := PrepareInput(snapshot)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		prepared[name] = input
		fresh[name], err = ResolvePrepared(corpus, input.Canonical, seed)
		if err != nil {
			t.Fatalf("%s fresh reference: %v", name, err)
		}
	}
	runner, err := NewPreparedRunner(corpus)
	if err != nil {
		t.Fatal(err)
	}
	defer runner.Close()
	order := []string{"region award", "plain", "plain", "playoff", "plain", "region award", "plain"}
	for position, name := range order {
		got, err := runner.Resolve(prepared[name].Canonical, seed)
		if err != nil {
			t.Fatalf("job %d (%s): %v", position, name, err)
		}
		want := fresh[name]
		if !bytes.Equal(got.Report, want.Report) || got.Outcome != want.Outcome ||
			got.EntropyDraws != want.EntropyDraws || got.EntropyReseeds != want.EntropyReseeds {
			t.Fatalf("job %d (%s) on the warmed VM diverged from a fresh machine: frames=%d want=%d reports_equal=%v",
				position, name, got.Outcome.Frames, want.Outcome.Frames, bytes.Equal(got.Report, want.Report))
		}
		// A failed job between good jobs must not leave state behind either.
		if _, err = runner.Resolve([]byte(`{"os_time":"not a number"}`), seed); err == nil {
			t.Fatalf("job %d: a malformed prepared input was accepted", position)
		}
	}
}
