package combatresolver

import (
	"bytes"
	"crypto/sha256"
	"testing"

	"gxb.local/backend/v2/internal/content/combatcorpus"
	"gxb.local/backend/v2/internal/domain/combat"
)

// TestResolvePreparedMatchesResolveOnTheSameInputAndSeed is the harness's
// correctness anchor: the reference runner over the prepared input and the
// pinned seed produces exactly what the server path produces from the frozen
// snapshot and the root that seed came from.
func TestResolvePreparedMatchesResolveOnTheSameInputAndSeed(t *testing.T) {
	corpus, err := combatcorpus.Load()
	if err != nil {
		t.Fatal(err)
	}
	snapshot := templateSnapshot(t, []combat.Actor{TemplateHero(t, 10001001, 3, 20, 2), TemplateHero(t, 10001040, 3, 20, 2)}, []combat.Actor{TemplateHero(t, 10001002, 3, 20, 2)})
	snapshot.EntropyPolicy = combat.ClientEntropyPolicyVersion
	prepared, err := PrepareInput(snapshot)
	if err != nil {
		t.Fatal(err)
	}
	root := sha256.Sum256([]byte("bench-reference-root"))
	seed := combat.ClientSeed(root)
	want, err := Resolve(corpus, snapshot, root)
	if err != nil {
		t.Fatal(err)
	}
	got, err := ResolvePrepared(corpus, prepared.Canonical, seed)
	if err != nil {
		t.Fatal(err)
	}
	if got.Outcome != want.Outcome || !bytes.Equal(got.Report, want.Report) ||
		got.EntropyDraws != want.EntropyDraws || got.EntropyReseeds != want.EntropyReseeds {
		t.Fatalf("prepared run diverged: got %+v draws=%d reseeds=%d, want %+v draws=%d reseeds=%d",
			got.Outcome, got.EntropyDraws, got.EntropyReseeds, want.Outcome, want.EntropyDraws, want.EntropyReseeds)
	}
	if combat.ReportHash(got.Report) != combat.ReportHash(want.Report) {
		t.Fatal("report hash differs")
	}
}

// TestResolvePreparedIsSeedSensitiveAndRefusesBadInput keeps the reference from
// passing for the wrong reason (an ignored seed) and refuses a shape the client
// could never send.
func TestResolvePreparedIsSeedSensitiveAndRefusesBadInput(t *testing.T) {
	corpus, err := combatcorpus.Load()
	if err != nil {
		t.Fatal(err)
	}
	snapshot := templateSnapshot(t, []combat.Actor{TemplateHero(t, 10001001, 3, 20, 2)}, []combat.Actor{TemplateHero(t, 10001002, 3, 20, 2)})
	snapshot.EntropyPolicy = combat.ClientEntropyPolicyVersion
	prepared, err := PrepareInput(snapshot)
	if err != nil {
		t.Fatal(err)
	}
	first, err := ResolvePrepared(corpus, prepared.Canonical, [6]uint32{1, 2, 3, 4, 5, 6})
	if err != nil {
		t.Fatal(err)
	}
	second, err := ResolvePrepared(corpus, prepared.Canonical, [6]uint32{7, 8, 9, 10, 11, 12})
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Equal(first.Report, second.Report) && first.EntropyDraws == second.EntropyDraws && first.EntropyReseeds == second.EntropyReseeds {
		t.Fatal("the seed is not part of the reference run")
	}
	repeated, err := ResolvePrepared(corpus, prepared.Canonical, [6]uint32{1, 2, 3, 4, 5, 6})
	if err != nil || !bytes.Equal(first.Report, repeated.Report) || first.Outcome != repeated.Outcome ||
		first.EntropyDraws != repeated.EntropyDraws || first.EntropyReseeds != repeated.EntropyReseeds {
		t.Fatalf("the same seed repeated did not reproduce: %v", err)
	}
	if _, err = ResolvePrepared(corpus, []byte("[]"), [6]uint32{1}); err == nil {
		t.Fatal("a non-object prepared input was accepted")
	}
	if _, err = ResolvePrepared(corpus, []byte(`{"os_time":"x"}`), [6]uint32{1}); err == nil {
		t.Fatal("a non-numeric os_time was accepted")
	}
	if _, err = ResolvePrepared(nil, prepared.Canonical, [6]uint32{1}); err == nil {
		t.Fatal("a nil corpus was accepted")
	}
}

// TestPreparedRunnerAcceptsANilCompletion keeps the observer contract's nil
// branch explicit: a hook that returns no completion still observes the run
// once and changes nothing.
func TestPreparedRunnerAcceptsANilCompletion(t *testing.T) {
	corpus, err := combatcorpus.Load()
	if err != nil {
		t.Fatal(err)
	}
	snapshot := templateSnapshot(t, []combat.Actor{TemplateHero(t, 10001001, 3, 20, 2)}, []combat.Actor{TemplateHero(t, 10001002, 3, 20, 2)})
	snapshot.EntropyPolicy = combat.ClientEntropyPolicyVersion
	prepared, err := PrepareInput(snapshot)
	if err != nil {
		t.Fatal(err)
	}
	runner, err := NewPreparedRunner(corpus)
	if err != nil {
		t.Fatal(err)
	}
	defer runner.Close()
	seed := [6]uint32{1, 2, 3, 4, 5, 6}
	calls := 0
	observed, err := runner.ResolveObserved(prepared.Canonical, seed, func() func() {
		calls++
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if calls != 1 {
		t.Fatalf("observer calls = %d, want 1", calls)
	}
	plain, err := runner.Resolve(prepared.Canonical, seed)
	if err != nil {
		t.Fatal(err)
	}
	if observed.Outcome != plain.Outcome || !bytes.Equal(observed.Report, plain.Report) ||
		observed.EntropyDraws != plain.EntropyDraws || observed.EntropyReseeds != plain.EntropyReseeds {
		t.Fatal("a nil completion changed the deterministic result")
	}
}

// TestPreparedRunnerObservesOnlyTheEngineRun is the harness's measurement
// boundary: the hook opens after the prepared input is bound (a binding failure
// never calls it), the completion runs once after the engine returns or fails,
// and observation does not change the deterministic result.
func TestPreparedRunnerObservesOnlyTheEngineRun(t *testing.T) {
	corpus, err := combatcorpus.Load()
	if err != nil {
		t.Fatal(err)
	}
	snapshot := templateSnapshot(t, []combat.Actor{TemplateHero(t, 10001001, 3, 20, 2)}, []combat.Actor{TemplateHero(t, 10001002, 3, 20, 2)})
	snapshot.EntropyPolicy = combat.ClientEntropyPolicyVersion
	prepared, err := PrepareInput(snapshot)
	if err != nil {
		t.Fatal(err)
	}
	runner, err := NewPreparedRunner(corpus)
	if err != nil {
		t.Fatal(err)
	}
	defer runner.Close()
	seed := [6]uint32{1, 2, 3, 4, 5, 6}
	var events []string
	observed, err := runner.ResolveObserved(prepared.Canonical, seed, func() func() {
		events = append(events, "start")
		return func() { events = append(events, "end") }
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 2 || events[0] != "start" || events[1] != "end" {
		t.Fatalf("observer calls = %v", events)
	}
	plain, err := runner.Resolve(prepared.Canonical, seed)
	if err != nil {
		t.Fatal(err)
	}
	if observed.Outcome != plain.Outcome || !bytes.Equal(observed.Report, plain.Report) ||
		observed.EntropyDraws != plain.EntropyDraws || observed.EntropyReseeds != plain.EntropyReseeds {
		t.Fatal("observation changed the deterministic result")
	}

	events = nil
	_, err = runner.ResolveObserved([]byte(`{"os_time":"x"}`), seed, func() func() {
		events = append(events, "start")
		return func() { events = append(events, "end") }
	})
	if err == nil {
		t.Fatal("a non-numeric os_time was accepted")
	}
	if len(events) != 0 {
		t.Fatalf("a binding failure was measured: %v", events)
	}

	events = nil
	_, err = runner.ResolveObserved([]byte(`{"os_time":0}`), seed, func() func() {
		events = append(events, "start")
		return func() { events = append(events, "end") }
	})
	if err == nil {
		t.Fatal("a prepared input without players ran")
	}
	if len(events) != 2 || events[0] != "start" || events[1] != "end" {
		t.Fatalf("an engine failure did not complete the observation: %v", events)
	}
}
