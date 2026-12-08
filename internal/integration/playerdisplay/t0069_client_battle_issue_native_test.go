//go:build postgres

package playerdisplay_test

import (
	"bytes"
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"gxb.local/backend/v2/internal/adapters/combatresolver"
	pg "gxb.local/backend/v2/internal/adapters/postgres"
	"gxb.local/backend/v2/internal/adapters/postgres/combatstore"
	appcombat "gxb.local/backend/v2/internal/application/combat"
	appzhuge "gxb.local/backend/v2/internal/application/events/zhuge"
	app "gxb.local/backend/v2/internal/application/topfloor"
	"gxb.local/backend/v2/internal/content/combatcorpus"
	d "gxb.local/backend/v2/internal/domain/combat"
	dzhuge "gxb.local/backend/v2/internal/domain/events/zhuge"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/clientbattle"
	"gxb.local/backend/v2/internal/foundation/clock"
	"gxb.local/backend/v2/internal/foundation/ids"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/tx"
)

// t0069ClientHeader is the only ruling-3 capability declaration the server
// accepts.
func t0069ClientHeader(corpus string) string {
	return d.ClientEngineABI + ";" + corpus
}

func t0069WithHeader(header string) context.Context {
	return clientbattle.WithRequest(ctx, clientbattle.Request{HeaderValues: []string{header}})
}

// t0069Route appends one combat_route_tuning revision; the latest revision is
// in force immediately (the production command path writes the same rows).
func t0069Route(t *testing.T, p *pg.Pool, apply func(*d.RouteTuning)) {
	t.Helper()
	current, found, err := (combatstore.Store{}).RouteTuningCurrentTx(ctx, p, false)
	if err != nil || !found {
		t.Fatalf("current route tuning found=%v err=%v", found, err)
	}
	tuning := current.Tuning
	apply(&tuning)
	if err = tuning.Validate(); err != nil {
		t.Fatalf("route tuning: %v", err)
	}
	transaction := clientBattleTransaction(t, p)
	key, _ := ids.NewUUID()
	if err = (combatstore.Store{}).InsertRouteTuningTx(ctx, transaction, appcombat.RouteTuningRevision{
		Revision: current.Revision + 1, Tuning: tuning, CommandKey: "t0069-" + key.String(), Command: appcombat.CommandRouteSet, AppliedAt: time.Now().UTC(),
	}); err != nil {
		t.Fatal(err)
	}
	if err = transaction.Commit(ctx); err != nil {
		t.Fatal(err)
	}
}

// t0069ClientRoute writes the factory document's default route, not a per-mode
// entry: the tuning document accepts a mode entry only for a mode the production
// registry flags CLIENT_CAPABLE. The gate cases drive the service seam, so they
// do not depend on which production rows are flagged.
func t0069ClientRoute(t *testing.T, p *pg.Pool) {
	t.Helper()
	t0069Route(t, p, func(tuning *d.RouteTuning) {
		tuning.Default = d.RouteClient
		tuning.Fallback = d.RouteFallbackServer
		tuning.Modes = map[d.ModeKey]d.Route{}
	})
}

// t0069SlowClientRoute is the CLIENT route with the largest job window. The
// conformance upload is produced by the real resolver after the job is issued,
// and one full ZHUGE/TOP_FLOOR resolve can exceed the 30 s factory window on a
// loaded host; the gate test itself still proves the 30 s factory default.
func t0069SlowClientRoute(t *testing.T, p *pg.Pool) {
	t.Helper()
	t0069Route(t, p, func(tuning *d.RouteTuning) {
		tuning.Default = d.RouteClient
		tuning.Fallback = d.RouteFallbackServer
		tuning.Modes = map[d.ModeKey]d.Route{}
		tuning.JobDeadlineSeconds = d.MaxJobDeadlineSeconds
	})
}

func t0069ServerRoute(t *testing.T, p *pg.Pool) {
	t.Helper()
	t0069Route(t, p, func(tuning *d.RouteTuning) {
		tuning.Default = d.RouteServer
		tuning.Modes = map[d.ModeKey]d.Route{}
	})
}

func t0069Deferral(t *testing.T, err error) *d.ClientBattleRequiredError {
	t.Helper()
	var deferred *d.ClientBattleRequiredError
	if !errors.As(err, &deferred) {
		t.Fatalf("want the typed client battle deferral, got %v", err)
	}
	return deferred
}

func t0069NoDeferral(t *testing.T, err error) {
	t.Helper()
	if errors.Is(err, d.ErrClientBattleRequired) {
		t.Fatalf("an ineligible request received a job: %v", err)
	}
}

// t0069InsertAttempt stores one staged attempt over an existing frozen
// snapshot, so a gate case can vary the attempt facts without spending a
// ticket or a mode transition.
func t0069InsertAttempt(t *testing.T, p *pg.Pool, actor identity.ActorContext, snapshotHash, corpus, trust string, deadline time.Time) d.Attempt {
	t.Helper()
	id, err := ids.NewUUID()
	if err != nil {
		t.Fatal(err)
	}
	locator := d.Locator{DomainKind: "TOP_FLOOR", AuthorityScope: "t0069", DomainLocator: "t0069/" + id.String()}
	exec(t, p, "INSERT INTO combat_locator_roots(domain_kind,authority_scope,domain_locator)VALUES($1,$2,$3)", locator.DomainKind, locator.AuthorityScope, locator.DomainLocator)
	exec(t, p, `INSERT INTO combat_attempts(attempt_id,domain_kind,authority_scope,domain_locator,actor_player_id,gameplay_context_id,generation_ref,start_fingerprint,trust_profile_id,trust_profile_version,snapshot_hash,rules_corpus_version,entropy_policy_version,entropy_key_version,resolver_status,state,started_at,result_deadline,state_version,replay_response)
VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,1,$10,$11,'MRG32K3A_CLIENT_V1','test-v1','PENDING','STAGED',clock_timestamp()-interval '1 minute',$12,1,'STORED_REPORT')`,
		id.String(), locator.DomainKind, locator.AuthorityScope, locator.DomainLocator, int64(actor.PlayerID), actor.ContextID.UUID().String(),
		"t0069-generation/"+id.String(), strings.Repeat("a", 64), trust, snapshotHash, corpus, deadline)
	return t0066ReadAttempt(t, p, id)
}

// t0069SnapshotVariant stores a copy of one frozen snapshot with one fact
// changed, so a gate case can isolate that fact.
func t0069SnapshotVariant(t *testing.T, p *pg.Pool, hash string, mutate func(*d.Snapshot)) string {
	t.Helper()
	raw, err := (combatstore.Store{}).ReadSnapshotTx(ctx, p, hash)
	if err != nil {
		t.Fatal(err)
	}
	snapshot, err := d.DecodeSnapshot(raw, hash)
	if err != nil {
		t.Fatal(err)
	}
	mutate(&snapshot)
	canonical, changed, err := snapshot.Canonical()
	if err != nil {
		t.Fatal(err)
	}
	transaction := clientBattleTransaction(t, p)
	if err = (combatstore.Store{}).InsertSnapshotTx(ctx, transaction, changed, canonical); err != nil {
		t.Fatal(err)
	}
	if err = transaction.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	return changed
}

func t0069Snapshot(t *testing.T, p *pg.Pool, attempt d.Attempt) (d.Snapshot, [32]byte) {
	t.Helper()
	raw, err := (combatstore.Store{}).ReadSnapshotTx(ctx, p, attempt.SnapshotHash)
	if err != nil {
		t.Fatal(err)
	}
	snapshot, err := d.DecodeSnapshot(raw, attempt.SnapshotHash)
	if err != nil {
		t.Fatal(err)
	}
	key, err := (combatKeys{}).Key(attempt.EntropyKeyVersion)
	if err != nil {
		t.Fatal(err)
	}
	root, err := d.EntropyRoot(key, attempt.ID, attempt.SnapshotHash)
	if err != nil {
		t.Fatal(err)
	}
	return snapshot, root
}

// t0069UploadFromResolver runs the real worker path input and turns it into the
// MID 9901 UPLOADED union the client would send: the server resolver's own
// report for the job's prepared input and seed.
func t0069UploadFromResolver(t *testing.T, p *pg.Pool, job d.ClientJob, reportError bool) appcombat.ClientUpload {
	t.Helper()
	attempt := t0066ReadAttempt(t, p, job.AttemptID)
	snapshot, root := t0069Snapshot(t, p, attempt)
	corpus, err := combatcorpus.Load()
	if err != nil {
		t.Fatal(err)
	}
	output, err := combatresolver.Resolve(corpus, snapshot, root)
	if err != nil {
		t.Fatal(err)
	}
	output.Outcome.ReportError = reportError
	return appcombat.ClientUpload{AttemptID: attempt.ID, EngineABI: job.EngineABI, CorpusID: job.CorpusID, EngineMS: 250,
		Result: appcombat.ClientUploadUploaded, Outcome: output.Outcome, Report: output.Report, Draws: output.EntropyDraws, Reseeds: output.EntropyReseeds}
}

func t0069JobCount(t *testing.T, p *pg.Pool, attempt ids.UUID) int64 {
	t.Helper()
	return scalar(t, p, `SELECT count(*) FROM combat_client_jobs WHERE attempt_id=$1`, attempt.String())
}

// t0069TopFloor is one flagged, unfought TOP_FLOOR challenge: its attempt is
// staged over a genuine client-stream snapshot and its START command can be
// replayed with a new operation id.
type t0069TopFloor struct {
	pool    *pg.Pool
	service app.Service
	driver  appcombat.Service
	actor   identity.ActorContext
	command app.StartCommand
	attempt d.Attempt
	corpus  string
}

func newT0069TopFloor(t *testing.T) *t0069TopFloor {
	t.Helper()
	p := pool(t)
	server := rankingServer(t, p)
	base := topFloorService(t, p)
	driver, ok := base.Combat.(appcombat.Service)
	if !ok {
		t.Fatalf("topfloor combat service is %T", base.Combat)
	}
	driver.Modes = t0063FlaggedModes(d.ModeTopFloor)
	flagged := base
	flagged.Combat = driver
	actor, _, ref := topFloorPlayer(t, p, server)
	view, err := flagged.Load(ctx, actor, op())
	if err != nil {
		t.Fatal(err)
	}
	if err = flagged.SaveDefense(ctx, actor, []int64{ref.PartnerID}, 0, op()); err != nil {
		t.Fatal(err)
	}
	command := app.StartCommand{Formation: []int64{ref.PartnerID}, Enemy: view.Enemies[0].Occupant.TableID()}
	stalled := flagged
	stalled.Combat = stalledCombat{driver}
	if _, err = stalled.Start(ctx, actor, command, op()); err != nil {
		t.Fatalf("stalled START: %v", err)
	}
	id, trust, policy := t0063AttemptRow(t, p, int64(actor.PlayerID), "TOP_FLOOR")
	if trust != d.ServerIssuedClientOrServer.ID || policy != d.ClientEntropyPolicyVersion {
		t.Fatalf("attempt trust=%s policy=%s", trust, policy)
	}
	attemptID, err := ids.ParseUUID(id)
	if err != nil {
		t.Fatal(err)
	}
	corpus, err := combatcorpus.Load()
	if err != nil {
		t.Fatal(err)
	}
	return &t0069TopFloor{pool: p, service: flagged, driver: driver, actor: actor, command: command,
		attempt: t0066ReadAttempt(t, p, attemptID), corpus: corpus.ID()}
}

func (f *t0069TopFloor) header() context.Context {
	return t0069WithHeader(t0069ClientHeader(f.corpus))
}

func (f *t0069TopFloor) decision() appcombat.ClientBattleDecision {
	return appcombat.RequestClientBattle(f.header(), f.actor, d.ModeTopFloor)
}

// TestT0069ClientBattleIssueGateNative walks ruling 3's eligibility gate one
// condition at a time and proves issue, re-delivery, the two deadlines, the
// mid-job tuning rule, the shared device cache, restart and the background
// caller on the real store and clock.
func TestT0069ClientBattleIssueGateNative(t *testing.T) {
	f := newT0069TopFloor(t)
	store := combatstore.Store{}
	worker := &t0066CountingWorker{corpus: f.attempt.RulesCorpusID, report: []byte("{}")}
	f.driver.Worker = worker

	t.Run("eligible request issues one job and the resend redelivers it", func(t *testing.T) {
		t0069ClientRoute(t, f.pool)
		attempt := t0069InsertAttempt(t, f.pool, f.actor, f.attempt.SnapshotHash, f.attempt.RulesCorpusID, d.ServerIssuedClientOrServer.ID, time.Now().UTC().Add(time.Hour))
		decision := f.decision()
		resolved, err := f.driver.ResolveForClientBattle(f.header(), op(), attempt.ID, decision)
		deferred := t0069Deferral(t, err)
		if resolved.Attempt.ID != (ids.UUID{}) {
			t.Fatalf("deferral carried a resolved attempt %+v", resolved.Attempt)
		}
		if len(deferred.Jobs) != 1 || len(deferred.PreparedInputs) != 1 {
			t.Fatalf("deferral jobs=%d inputs=%d", len(deferred.Jobs), len(deferred.PreparedInputs))
		}
		job := deferred.Jobs[0]
		if worker.calls != 0 {
			t.Fatalf("an issued job dispatched %d workers", worker.calls)
		}
		if job.AttemptID != attempt.ID || job.Mode != string(d.ModeTopFloor) || job.EngineABI != d.ClientEngineABI ||
			job.CorpusID != f.attempt.RulesCorpusID || job.SnapshotHash != attempt.SnapshotHash ||
			job.StreamPolicy != d.ClientEntropyPolicyVersion || job.DeviceID != t0069DeviceID(f.actor) || job.State != d.ClientJobIssued {
			t.Fatalf("job %+v", job)
		}
		if job.Deadline.Sub(job.IssuedAt) != 30*time.Second {
			t.Fatalf("job deadline window = %s, want 30s", job.Deadline.Sub(job.IssuedAt))
		}
		if !job.Deadline.Before(attempt.ResultDeadline) {
			t.Fatalf("job deadline %s does not precede the attempt deadline %s", job.Deadline, attempt.ResultDeadline)
		}
		snapshot, _ := t0069Snapshot(t, f.pool, attempt)
		prepared, err := combatresolver.PrepareInput(snapshot)
		if err != nil {
			t.Fatal(err)
		}
		if prepared.Hash != job.PreparedInputHash || prepared.TransformID != job.TransformID || !bytes.Equal(prepared.Canonical, deferred.PreparedInputs[0]) {
			t.Fatalf("prepared input %s/%s does not match the job", prepared.TransformID, prepared.Hash)
		}
		if job.TransformID != d.NoBattleTransform {
			t.Fatalf("transform id %q, want the explicit no-transform id", job.TransformID)
		}
		if t0069JobCount(t, f.pool, attempt.ID) != 1 {
			t.Fatal("issue wrote no job row")
		}
		// A stock re-send with a new operation id re-delivers the same job.
		_, err = f.driver.ResolveForClientBattle(f.header(), op(), attempt.ID, f.decision())
		again := t0069Deferral(t, err)
		if again.Jobs[0] != job || !bytes.Equal(again.PreparedInputs[0], deferred.PreparedInputs[0]) {
			t.Fatalf("re-send returned a different job %+v", again.Jobs[0])
		}
		if t0069JobCount(t, f.pool, attempt.ID) != 1 || worker.calls != 0 {
			t.Fatalf("re-send rows=%d workers=%d", t0069JobCount(t, f.pool, attempt.ID), worker.calls)
		}
		// A background caller meets the same ISSUED job and gets the busy path.
		if _, err = f.driver.Resolve(ctx, op(), attempt.ID); !errors.Is(err, d.ErrNotReady) {
			t.Fatalf("background caller err=%v, want ErrNotReady", err)
		}
		// A fresh Service instance (restart) still finds the durable job.
		restarted := combatService(t, f.pool)
		restarted.Modes = t0063FlaggedModes(d.ModeTopFloor)
		_, err = restarted.ResolveForClientBattle(f.header(), op(), attempt.ID, f.decision())
		if restartedJob := t0069Deferral(t, err); restartedJob.Jobs[0] != job {
			t.Fatalf("after restart the job changed %+v", restartedJob.Jobs[0])
		}
	})

	t.Run("a job past its deadline expires and the server runs", func(t *testing.T) {
		t0069ClientRoute(t, f.pool)
		attempt := t0069InsertAttempt(t, f.pool, f.actor, f.attempt.SnapshotHash, f.attempt.RulesCorpusID, d.ServerIssuedClientOrServer.ID, time.Now().UTC().Add(time.Hour))
		expired := d.ClientJob{AttemptID: attempt.ID, Mode: string(d.ModeTopFloor), EngineABI: d.ClientEngineABI, CorpusID: f.attempt.RulesCorpusID,
			TransformID: d.NoBattleTransform, SnapshotHash: attempt.SnapshotHash, PreparedInputHash: strings.Repeat("c", 64), StreamPolicy: d.ClientEntropyPolicyVersion,
			Seed: [6]uint32{1, 2, 3, 4, 5, 6}, IssuedAt: time.Now().UTC().Add(-time.Minute), Deadline: time.Now().UTC().Add(-time.Second), State: d.ClientJobIssued, DeviceID: t0069DeviceID(f.actor)}
		transaction := clientBattleTransaction(t, f.pool)
		if err := store.InsertClientJobTx(ctx, transaction, expired); err != nil {
			t.Fatal(err)
		}
		if err := transaction.Commit(ctx); err != nil {
			t.Fatal(err)
		}
		before := worker.calls
		t0069NoDeferral(t, func() error {
			_, err := f.driver.ResolveForClientBattle(f.header(), op(), attempt.ID, f.decision())
			return err
		}())
		if worker.calls != before+1 {
			t.Fatalf("worker calls %d -> %d", before, worker.calls)
		}
		if job := t0066Job(t, f.pool, attempt.ID); job.State != d.ClientJobExpired || job.Fallback != d.ClientBattleFallbackServer {
			t.Fatalf("job %+v", job)
		}
	})

	t.Run("a result deadline inside the window stays server", func(t *testing.T) {
		t0069ClientRoute(t, f.pool)
		attempt := t0069InsertAttempt(t, f.pool, f.actor, f.attempt.SnapshotHash, f.attempt.RulesCorpusID, d.ServerIssuedClientOrServer.ID, time.Now().UTC().Add(10*time.Second))
		before := worker.calls
		if _, err := f.driver.ResolveForClientBattle(f.header(), op(), attempt.ID, f.decision()); err != nil {
			t.Fatal(err)
		}
		if worker.calls != before+1 || t0069JobCount(t, f.pool, attempt.ID) != 0 {
			t.Fatalf("near-deadline attempt workers=%d jobs=%d", worker.calls-before, t0069JobCount(t, f.pool, attempt.ID))
		}
	})

	t.Run("tuning to SERVER mid-job keeps the issued job and only affects new issues", func(t *testing.T) {
		t0069ClientRoute(t, f.pool)
		attempt := t0069InsertAttempt(t, f.pool, f.actor, f.attempt.SnapshotHash, f.attempt.RulesCorpusID, d.ServerIssuedClientOrServer.ID, time.Now().UTC().Add(time.Hour))
		deferred := t0069Deferral(t, func() error {
			_, err := f.driver.ResolveForClientBattle(f.header(), op(), attempt.ID, f.decision())
			return err
		}())
		t0069ServerRoute(t, f.pool)
		again := t0069Deferral(t, func() error {
			_, err := f.driver.ResolveForClientBattle(f.header(), op(), attempt.ID, f.decision())
			return err
		}())
		if again.Jobs[0] != deferred.Jobs[0] {
			t.Fatalf("a SERVER emergency cancelled the issued job")
		}
		fresh := t0069InsertAttempt(t, f.pool, f.actor, f.attempt.SnapshotHash, f.attempt.RulesCorpusID, d.ServerIssuedClientOrServer.ID, time.Now().UTC().Add(time.Hour))
		before := worker.calls
		if _, err := f.driver.ResolveForClientBattle(f.header(), op(), fresh.ID, f.decision()); err != nil {
			t.Fatal(err)
		}
		if worker.calls != before+1 || t0069JobCount(t, f.pool, fresh.ID) != 0 {
			t.Fatalf("SERVER tuning issued a job")
		}
	})

	t.Run("AUTO needs evidence before it sends a job", func(t *testing.T) {
		t0069Route(t, f.pool, func(tuning *d.RouteTuning) {
			tuning.Default = d.RouteAuto
			tuning.Modes = map[d.ModeKey]d.Route{}
		})
		samples := appcombat.NewRouteSamples(time.Now().UTC())
		f.driver.Samples = samples
		defer func() { f.driver.Samples = nil }()
		cold := t0069InsertAttempt(t, f.pool, f.actor, f.attempt.SnapshotHash, f.attempt.RulesCorpusID, d.ServerIssuedClientOrServer.ID, time.Now().UTC().Add(time.Hour))
		before := worker.calls
		if _, err := f.driver.ResolveForClientBattle(f.header(), op(), cold.ID, f.decision()); err != nil {
			t.Fatal(err)
		}
		if worker.calls != before+1 || t0069JobCount(t, f.pool, cold.ID) != 0 {
			t.Fatal("AUTO without samples issued a job")
		}
		samples.ObserveAdmissionRefusal(time.Now().UTC().Add(-time.Second))
		warm := t0069InsertAttempt(t, f.pool, f.actor, f.attempt.SnapshotHash, f.attempt.RulesCorpusID, d.ServerIssuedClientOrServer.ID, time.Now().UTC().Add(time.Hour))
		t0069Deferral(t, func() error {
			_, err := f.driver.ResolveForClientBattle(f.header(), op(), warm.ID, f.decision())
			return err
		}())
	})
}

func t0069DeviceID(actor identity.ActorContext) string {
	return actor.AccountID.UUID().String()
}

// TestT0069ClientBattleIneligibleNative turns every ruling-3 condition off on
// its own and proves the request stays SERVER: a worker runs, no job is stored
// and no typed deferral is returned.
func TestT0069ClientBattleIneligibleNative(t *testing.T) {
	f := newT0069TopFloor(t)
	t0069ClientRoute(t, f.pool)
	worker := &t0066CountingWorker{corpus: f.attempt.RulesCorpusID, report: []byte("{}")}
	f.driver.Worker = worker
	goodHeader := t0069ClientHeader(f.corpus)

	regular := func(t *testing.T) d.Attempt {
		return t0069InsertAttempt(t, f.pool, f.actor, f.attempt.SnapshotHash, f.attempt.RulesCorpusID, d.ServerIssuedClientOrServer.ID, time.Now().UTC().Add(time.Hour))
	}
	decide := func(t *testing.T, carriage context.Context, actor identity.ActorContext, mode d.ModeKey) appcombat.ClientBattleDecision {
		return appcombat.RequestClientBattle(carriage, actor, mode)
	}
	headerContext := func(values ...string) context.Context {
		return clientbattle.WithRequest(ctx, clientbattle.Request{HeaderValues: values})
	}

	cases := []struct {
		name  string
		setup func(t *testing.T) (d.Attempt, appcombat.Service, context.Context, appcombat.ClientBattleDecision)
	}{
		{"missing header", func(t *testing.T) (d.Attempt, appcombat.Service, context.Context, appcombat.ClientBattleDecision) {
			attempt := regular(t)
			return attempt, f.driver, ctx, decide(t, ctx, f.actor, d.ModeTopFloor)
		}},
		{"two headers", func(t *testing.T) (d.Attempt, appcombat.Service, context.Context, appcombat.ClientBattleDecision) {
			attempt := regular(t)
			carriage := headerContext(goodHeader, goodHeader)
			return attempt, f.driver, carriage, decide(t, carriage, f.actor, d.ModeTopFloor)
		}},
		{"oversized header", func(t *testing.T) (d.Attempt, appcombat.Service, context.Context, appcombat.ClientBattleDecision) {
			attempt := regular(t)
			carriage := headerContext(goodHeader + strings.Repeat("0", 12))
			return attempt, f.driver, carriage, decide(t, carriage, f.actor, d.ModeTopFloor)
		}},
		{"malformed header", func(t *testing.T) (d.Attempt, appcombat.Service, context.Context, appcombat.ClientBattleDecision) {
			attempt := regular(t)
			carriage := headerContext("GXB_CLIENT_ENGINE_V1;not-a-corpus")
			return attempt, f.driver, carriage, decide(t, carriage, f.actor, d.ModeTopFloor)
		}},
		{"engine abi outside the set", func(t *testing.T) (d.Attempt, appcombat.Service, context.Context, appcombat.ClientBattleDecision) {
			attempt := regular(t)
			carriage := headerContext("GXB_CLIENT_ENGINE_V2;" + f.corpus)
			return attempt, f.driver, carriage, decide(t, carriage, f.actor, d.ModeTopFloor)
		}},
		{"declared corpus is not the deployed one", func(t *testing.T) (d.Attempt, appcombat.Service, context.Context, appcombat.ClientBattleDecision) {
			attempt := regular(t)
			carriage := headerContext("GXB_CLIENT_ENGINE_V1;" + strings.Repeat("b", 64))
			return attempt, f.driver, carriage, decide(t, carriage, f.actor, d.ModeTopFloor)
		}},
		{"attempt corpus is not the deployed one", func(t *testing.T) (d.Attempt, appcombat.Service, context.Context, appcombat.ClientBattleDecision) {
			attempt := t0069InsertAttempt(t, f.pool, f.actor, f.attempt.SnapshotHash, strings.Repeat("d", 64), d.ServerIssuedClientOrServer.ID, time.Now().UTC().Add(time.Hour))
			carriage := headerContext(goodHeader)
			return attempt, f.driver, carriage, decide(t, carriage, f.actor, d.ModeTopFloor)
		}},
		{"another actor", func(t *testing.T) (d.Attempt, appcombat.Service, context.Context, appcombat.ClientBattleDecision) {
			attempt := regular(t)
			other := f.actor
			other.PlayerID++
			carriage := headerContext(goodHeader)
			return attempt, f.driver, carriage, decide(t, carriage, other, d.ModeTopFloor)
		}},
		{"another gameplay context", func(t *testing.T) (d.Attempt, appcombat.Service, context.Context, appcombat.ClientBattleDecision) {
			attempt := regular(t)
			other := f.actor
			contextID, err := identity.ContextIDFrom(uuid())
			if err != nil {
				t.Fatal(err)
			}
			other.ContextID = contextID
			carriage := headerContext(goodHeader)
			return attempt, f.driver, carriage, decide(t, carriage, other, d.ModeTopFloor)
		}},
		{"mode of another family", func(t *testing.T) (d.Attempt, appcombat.Service, context.Context, appcombat.ClientBattleDecision) {
			attempt := regular(t)
			carriage := headerContext(goodHeader)
			return attempt, f.driver, carriage, decide(t, carriage, f.actor, d.ModeZhugeEnemy)
		}},
		{"device marked failing", func(t *testing.T) (d.Attempt, appcombat.Service, context.Context, appcombat.ClientBattleDecision) {
			attempt := regular(t)
			driver := f.driver
			driver.Devices = appcombat.NewDeviceFailureCache(clock.System{})
			for index := 0; index < appcombat.ClientBattleDeviceFailureStreak; index++ {
				driver.Devices.Observe(t0069DeviceID(f.actor), d.ClientJobDeclined)
			}
			carriage := headerContext(goodHeader)
			return attempt, driver, carriage, decide(t, carriage, f.actor, d.ModeTopFloor)
		}},
		{"mode is not client capable", func(t *testing.T) (d.Attempt, appcombat.Service, context.Context, appcombat.ClientBattleDecision) {
			attempt := regular(t)
			driver := f.driver
			// The production rows for the qualified wave-1 modes are flagged;
			// this case turns capability off for every key in the seam.
			driver.Modes = func(key d.ModeKey) (d.ModeRegistration, bool) {
				registration, found := d.LookupMode(key)
				registration.ClientCapable = false
				return registration, found
			}
			carriage := headerContext(goodHeader)
			return attempt, driver, carriage, decide(t, carriage, f.actor, d.ModeTopFloor)
		}},
		{"HMAC stream policy", func(t *testing.T) (d.Attempt, appcombat.Service, context.Context, appcombat.ClientBattleDecision) {
			snapshotHash := t0069SnapshotVariant(t, f.pool, f.attempt.SnapshotHash, func(snapshot *d.Snapshot) {
				snapshot.EntropyPolicy = d.EntropyPolicyVersion
			})
			attempt := t0069InsertAttempt(t, f.pool, f.actor, snapshotHash, f.attempt.RulesCorpusID, d.ServerIssuedClientOrServer.ID, time.Now().UTC().Add(time.Hour))
			carriage := headerContext(goodHeader)
			return attempt, f.driver, carriage, decide(t, carriage, f.actor, d.ModeTopFloor)
		}},
		{"snapshot corpus is not the deployed one", func(t *testing.T) (d.Attempt, appcombat.Service, context.Context, appcombat.ClientBattleDecision) {
			snapshotHash := t0069SnapshotVariant(t, f.pool, f.attempt.SnapshotHash, func(snapshot *d.Snapshot) {
				snapshot.CorpusID = strings.Repeat("e", 64)
			})
			attempt := t0069InsertAttempt(t, f.pool, f.actor, snapshotHash, f.attempt.RulesCorpusID, d.ServerIssuedClientOrServer.ID, time.Now().UTC().Add(time.Hour))
			carriage := headerContext(goodHeader)
			return attempt, f.driver, carriage, decide(t, carriage, f.actor, d.ModeTopFloor)
		}},
		{"legacy server report trust", func(t *testing.T) (d.Attempt, appcombat.Service, context.Context, appcombat.ClientBattleDecision) {
			attempt := t0069InsertAttempt(t, f.pool, f.actor, f.attempt.SnapshotHash, f.attempt.RulesCorpusID, d.ServerReport.ID, time.Now().UTC().Add(time.Hour))
			carriage := headerContext(goodHeader)
			return attempt, f.driver, carriage, decide(t, carriage, f.actor, d.ModeTopFloor)
		}},
		{"deadline inside the job window", func(t *testing.T) (d.Attempt, appcombat.Service, context.Context, appcombat.ClientBattleDecision) {
			attempt := t0069InsertAttempt(t, f.pool, f.actor, f.attempt.SnapshotHash, f.attempt.RulesCorpusID, d.ServerIssuedClientOrServer.ID, time.Now().UTC().Add(10*time.Second))
			carriage := headerContext(goodHeader)
			return attempt, f.driver, carriage, decide(t, carriage, f.actor, d.ModeTopFloor)
		}},
		{"no prepared input builder", func(t *testing.T) (d.Attempt, appcombat.Service, context.Context, appcombat.ClientBattleDecision) {
			attempt := regular(t)
			driver := f.driver
			driver.Prepare = nil
			carriage := headerContext(goodHeader)
			return attempt, driver, carriage, decide(t, carriage, f.actor, d.ModeTopFloor)
		}},
	}
	for _, testCase := range cases {
		testCase := testCase
		t.Run(testCase.name, func(t *testing.T) {
			attempt, driver, carriage, decision := testCase.setup(t)
			before := worker.calls
			_, err := driver.ResolveForClientBattle(carriage, op(), attempt.ID, decision)
			if errors.Is(err, d.ErrClientBattleRequired) {
				t.Fatalf("ineligible request received a job: %v", err)
			}
			// A retired corpus is today's permanent SERVER failure; every other
			// case must run the worker and resolve.
			if err != nil && !errors.Is(err, d.ErrResolverPermanent) {
				t.Fatalf("ineligible request errored outside the server path: %v", err)
			}
			if err == nil && worker.calls != before+1 {
				t.Fatalf("worker calls %d -> %d", before, worker.calls)
			}
			if rows := t0069JobCount(t, f.pool, attempt.ID); rows != 0 {
				t.Fatalf("ineligible request stored %d jobs", rows)
			}
		})
	}
}

// TestT0069TopFloorClientBattleFullPathNative is section 4's full path on the
// real TOP_FLOOR request: the START issues a job, the real resolver's output is
// uploaded as the client report, and a stock re-send with a NEW operation id
// settles once and answers that report.
func TestT0069TopFloorClientBattleFullPathNative(t *testing.T) {
	f := newT0069TopFloor(t)
	t0069SlowClientRoute(t, f.pool)
	if _, err := f.service.Start(f.header(), f.actor, f.command, op()); err == nil {
		t.Fatal("the eligible START did not defer")
	} else {
		t0069Deferral(t, err)
	}
	attempt := t0066ReadAttempt(t, f.pool, f.attempt.ID)
	job := t0066Job(t, f.pool, attempt.ID)
	if job.State != d.ClientJobIssued {
		t.Fatalf("job %+v", job)
	}
	ticketsAfterStart := scalar(t, f.pool, `SELECT tickets_left FROM top_floor_players WHERE player_id=$1`, int64(f.actor.PlayerID))
	uploaded := t0069UploadFromResolver(t, f.pool, job, false)
	state, err := f.driver.UploadClientResult(f.header(), f.actor, f.actor.ContextID.UUID(), uploaded)
	if err != nil || state != appcombat.ClientUploadStored {
		t.Fatalf("upload state=%q err=%v", state, err)
	}
	settled, err := f.service.Start(f.header(), f.actor, f.command, op())
	if err != nil {
		t.Fatalf("stock re-send: %v", err)
	}
	if !bytes.Equal(settled.Report, uploaded.Report) {
		t.Fatalf("settled report differs from the uploaded one")
	}
	if settled.Win != (uploaded.Outcome.Star > 0) {
		t.Fatalf("the settled view win=%v does not match the uploaded star %d", settled.Win, uploaded.Outcome.Star)
	}
	if again := scalar(t, f.pool, `SELECT tickets_left FROM top_floor_players WHERE player_id=$1`, int64(f.actor.PlayerID)); again != ticketsAfterStart {
		t.Fatalf("re-send consumed a ticket: %d -> %d", ticketsAfterStart, again)
	}
	resolved := t0066ReadAttempt(t, f.pool, attempt.ID)
	if resolved.State != d.Terminal {
		t.Fatalf("attempt %+v", resolved)
	}
	stored, report, err := (combatstore.Store{}).ReadResolutionTx(ctx, f.pool, resolved.ResolutionHash)
	if err != nil || stored.Producer != d.ProducerClientEngineV1 || stored.EvidenceVersion != d.ResolutionEvidenceV2 ||
		stored.EngineABI != d.ClientEngineABI || !bytes.Equal(report, uploaded.Report) {
		t.Fatalf("stored resolution %+v err=%v", stored, err)
	}
	if fights := scalar(t, f.pool, `SELECT fights FROM top_floor_players WHERE player_id=$1`, int64(f.actor.PlayerID)); fights != 1 {
		t.Fatalf("settled fights = %d, want 1", fights)
	}
	// The status read joins the same durable table and labels the window.
	status, err := (appcombat.RouteStatusService{Runner: tx.Runner{DB: f.pool}, Operations: operation.Factory{Clock: clock.System{}},
		Store: combatstore.Store{}, Samples: appcombat.NewRouteSamples(time.Now().UTC()), Jobs: combatstore.Store{}, Devices: f.driver.Devices}).Status(ctx)
	if err != nil || !status.Jobs.Available || status.Jobs.Note != "within job retention" {
		t.Fatalf("job status %+v err=%v", status.Jobs, err)
	}
	if !status.Devices.ProcessLocal || status.Devices.Capacity != appcombat.ClientBattleDeviceFailureCapacity {
		t.Fatalf("device status %+v", status.Devices)
	}
	uploadedCount := int64(0)
	for _, count := range status.Jobs.Counts {
		if count.State == "UPLOADED" && count.Producer == d.ProducerClientEngineV1 {
			uploadedCount = count.Count
		}
	}
	if uploadedCount < 1 {
		t.Fatalf("status uploaded count = %d, want at least this job", uploadedCount)
	}
	// A lost acknowledgement is idempotent and a settled replay answers the same report.
	if state, err = f.driver.UploadClientResult(f.header(), f.actor, f.actor.ContextID.UUID(), uploaded); err != nil || state != appcombat.ClientUploadIdempotent {
		t.Fatalf("lost-ack replay state=%q err=%v", state, err)
	}
	replay, err := f.service.Start(f.header(), f.actor, f.command, op())
	if err != nil || !bytes.Equal(replay.Report, uploaded.Report) {
		t.Fatalf("settled replay err=%v", err)
	}
}

// TestT0069ClientBattleReportErrorRoundTrip proves report_error true and false
// survive the full upload path unchanged (A244) and that equal stars with
// different frames are different identities.
func TestT0069ClientBattleReportErrorRoundTrip(t *testing.T) {
	f := newT0069TopFloor(t)
	t0069SlowClientRoute(t, f.pool)
	for _, reportError := range []bool{false, true} {
		reportError := reportError
		t.Run(map[bool]string{false: "report_error false", true: "report_error true"}[reportError], func(t *testing.T) {
			attempt := t0069InsertAttempt(t, f.pool, f.actor, f.attempt.SnapshotHash, f.attempt.RulesCorpusID, d.ServerIssuedClientOrServer.ID, time.Now().UTC().Add(time.Hour))
			deferral := t0069Deferral(t, func() error {
				_, err := f.driver.ResolveForClientBattle(f.header(), op(), attempt.ID, f.decision())
				return err
			}())
			job := deferral.Jobs[0]
			uploaded := t0069UploadFromResolver(t, f.pool, job, reportError)
			state, err := f.driver.UploadClientResult(f.header(), f.actor, f.actor.ContextID.UUID(), uploaded)
			if err != nil || state != appcombat.ClientUploadStored {
				t.Fatalf("upload state=%q err=%v", state, err)
			}
			resolved := t0066ReadAttempt(t, f.pool, attempt.ID)
			stored, _, err := (combatstore.Store{}).ReadResolutionTx(ctx, f.pool, resolved.ResolutionHash)
			if err != nil || stored.Outcome.ReportError != reportError {
				t.Fatalf("stored report_error=%v err=%v", stored.Outcome.ReportError, err)
			}
			replay, err := f.driver.ResolveForClientBattle(f.header(), op(), attempt.ID, f.decision())
			if err != nil || replay.Resolution.Outcome.ReportError != reportError {
				t.Fatalf("replayed report_error err=%v", err)
			}
		})
	}
	t.Run("equal star different frames are different identities", func(t *testing.T) {
		first := t0069InsertAttempt(t, f.pool, f.actor, f.attempt.SnapshotHash, f.attempt.RulesCorpusID, d.ServerIssuedClientOrServer.ID, time.Now().UTC().Add(time.Hour))
		second := t0069InsertAttempt(t, f.pool, f.actor, f.attempt.SnapshotHash, f.attempt.RulesCorpusID, d.ServerIssuedClientOrServer.ID, time.Now().UTC().Add(time.Hour))
		firstJob := t0069Deferral(t, func() error {
			_, err := f.driver.ResolveForClientBattle(f.header(), op(), first.ID, f.decision())
			return err
		}()).Jobs[0]
		secondJob := t0069Deferral(t, func() error {
			_, err := f.driver.ResolveForClientBattle(f.header(), op(), second.ID, f.decision())
			return err
		}()).Jobs[0]
		firstUpload := t0069UploadFromResolver(t, f.pool, firstJob, false)
		secondUpload := t0069UploadFromResolver(t, f.pool, secondJob, false)
		firstUpload.Outcome.Star, firstUpload.Outcome.Frames = 1, 100
		secondUpload.Outcome.Star, secondUpload.Outcome.Frames = 1, 101
		for _, uploaded := range []appcombat.ClientUpload{firstUpload, secondUpload} {
			if state, err := f.driver.UploadClientResult(f.header(), f.actor, f.actor.ContextID.UUID(), uploaded); err != nil || state != appcombat.ClientUploadStored {
				t.Fatalf("upload state=%q err=%v", state, err)
			}
		}
		firstHash := t0066ReadAttempt(t, f.pool, first.ID).ResolutionHash
		secondHash := t0066ReadAttempt(t, f.pool, second.ID).ResolutionHash
		if firstHash == "" || secondHash == "" || firstHash == secondHash {
			t.Fatalf("equal star different frames shared identity %q %q", firstHash, secondHash)
		}
	})
}

// t0069ZhugeBattle drives the production 1109 setup until a generated map holds
// a type-7 battle dialog, then opens that dialog exactly as MID 2197/2198 do.
func t0069ZhugeBattle(t *testing.T) (appzhuge.Service, appcombat.Service, identity.ActorContext, appzhuge.EndDialogRequest, *pg.Pool) {
	t.Helper()
	p := pool(t)
	revision := zhugeActiveBundle(t, p)
	service, claims, modules := zhugeNativeDependencies(t, p)
	combat := combatService(t, p)
	combat.Modes = t0063FlaggedModes(d.ModeZhugeEnemy)
	service.Combat = combat
	service.BattleCounts = libraryService(p, p)
	occurrence := zhugeNativeOccurrence(t, p, zhugeNativeServer, modules)
	a := bornActorOn(t, p, zhugeNativeServer)
	zhugeNativeLevel(t, p, a)
	bornHero(t, p, a, revision, 10001008, 10001008)
	fixture := zhugeNativeFixtureFor(t, p, a, service, claims, modules)
	catalog := zhugeCatalog(t)
	var cell, eventID, dialogID int64
	for attempt := 0; attempt < 12 && cell == 0; attempt++ {
		requireZhugeReply(t, 2182, fixture.zhuge.Dispatch(ctx, playtestRequest(a, 2182, map[string]any{})))
		requireZhugeReply(t, 2176, fixture.zhuge.Dispatch(ctx, playtestRequest(a, 2176, map[string]any{"partner_ids": "10001008"})))
		state := zhugeStoredState(t, p, a, occurrence)
		cell, eventID, dialogID = zhugeBattleCell(t, state, catalog)
		if cell == 0 {
			continue
		}
		requireZhugeReply(t, 2181, fixture.zhuge.Dispatch(ctx, playtestRequest(a, 2181, map[string]any{"index": cell})))
	}
	if cell == 0 {
		t.Fatal("twelve generated maps carried no type 7 maze event")
	}
	requireZhugeReply(t, 2197, fixture.zhuge.Dispatch(ctx, playtestRequest(a, 2197, map[string]any{"index": cell, "event_id": eventID, "dialog_id": dialogID})))
	request := appzhuge.EndDialogRequest{EventID: eventID, DialogID: dialogID, Index: cell, Params: dzhuge.EndDialogParams{Team: []int64{10001008}}}
	return service, combat, a, request, p
}

// TestT0069ZhugeClientBattleFullPathNative is section 4's full path on the real
// ZHUGE_ENEMY request: MID 2198 type 7 defers with a job, the server resolver's
// own output for the pinned input and seed uploads as the client report, and a
// NEW-operation re-send settles the event exactly once.
func TestT0069ZhugeClientBattleFullPathNative(t *testing.T) {
	service, combat, actor, request, p := t0069ZhugeBattle(t)
	corpus, err := combatcorpus.Load()
	if err != nil {
		t.Fatal(err)
	}
	t0069SlowClientRoute(t, p)
	header := t0069WithHeader(t0069ClientHeader(corpus.ID()))
	_, err = service.EndDialog(header, actor, request, op())
	deferred := t0069Deferral(t, err)
	if len(deferred.Jobs) != 1 || deferred.Jobs[0].Mode != string(d.ModeZhugeEnemy) {
		t.Fatalf("deferral %+v", deferred)
	}
	job := deferred.Jobs[0]
	attempt := t0066ReadAttempt(t, p, job.AttemptID)
	snapshot, root := t0069Snapshot(t, p, attempt)
	prepared, err := combatresolver.PrepareInput(snapshot)
	if err != nil {
		t.Fatal(err)
	}
	if prepared.Hash != job.PreparedInputHash || prepared.TransformID != job.TransformID || !bytes.Equal(prepared.Canonical, deferred.PreparedInputs[0]) {
		t.Fatalf("prepared input %s/%s does not match the issued job", prepared.TransformID, prepared.Hash)
	}
	if job.TransformID != "ZHUGE_TEAM_TEMPLATE_V1" {
		t.Fatalf("zhuge transform id %q", job.TransformID)
	}
	output, err := combatresolver.Resolve(corpus, snapshot, root)
	if err != nil {
		t.Fatal(err)
	}
	upload := appcombat.ClientUpload{AttemptID: attempt.ID, EngineABI: job.EngineABI, CorpusID: job.CorpusID, EngineMS: 300,
		Result: appcombat.ClientUploadUploaded, Outcome: output.Outcome, Report: output.Report, Draws: output.EntropyDraws, Reseeds: output.EntropyReseeds}
	state, err := combat.UploadClientResult(header, actor, actor.ContextID.UUID(), upload)
	if err != nil || state != appcombat.ClientUploadStored {
		t.Fatalf("upload state=%q err=%v", state, err)
	}
	resend := op()
	reply, err := service.EndDialog(header, actor, request, resend)
	if err != nil {
		t.Fatalf("stock re-send: %v", err)
	}
	if report, _ := reply["battle_report"].(string); report != string(output.Report) {
		t.Fatalf("settled battle_report differs from the uploaded report (%d bytes)", len(report))
	}
	if count := scalar(t, p, `SELECT count FROM library_hero_battle_counts WHERE player_id=$1 AND partner_id=10001008`, int64(actor.PlayerID)); count != 1 {
		t.Fatalf("Girls Log battle count after settlement = %d, want 1", count)
	}
	if resolved := t0066ReadAttempt(t, p, attempt.ID); resolved.State != d.Terminal {
		t.Fatalf("attempt after settlement %+v", resolved)
	}
	replayed, err := service.EndDialog(header, actor, request, resend)
	if err != nil || replayed["battle_report"] != reply["battle_report"] {
		t.Fatalf("lost-ack replay err=%v", err)
	}
	if count := scalar(t, p, `SELECT count FROM library_hero_battle_counts WHERE player_id=$1 AND partner_id=10001008`, int64(actor.PlayerID)); count != 1 {
		t.Fatalf("a replayed operation counted the battle again: %d", count)
	}
}

// t0069CannedUpload is one schema-valid UPLOADED result for the interleaving
// cases whose subject is the persisted state machine, not the resolver output.
func t0069CannedUpload(t *testing.T, job d.ClientJob, engineMS int64) appcombat.ClientUpload {
	t.Helper()
	report, err := os.ReadFile("../../../internal/domain/combat/replayschema/testdata/valid/top_floor_native.json")
	if err != nil {
		t.Fatal(err)
	}
	return appcombat.ClientUpload{AttemptID: job.AttemptID, EngineABI: job.EngineABI, CorpusID: job.CorpusID, EngineMS: engineMS,
		Result: appcombat.ClientUploadUploaded, Outcome: d.Outcome{Star: 1, Frames: 144}, Report: report, Draws: 9, Reseeds: 2}
}

func t0069DeclinedUpload(job d.ClientJob) appcombat.ClientUpload {
	return appcombat.ClientUpload{AttemptID: job.AttemptID, EngineABI: job.EngineABI, CorpusID: job.CorpusID, EngineMS: 90,
		Result: appcombat.ClientUploadDeclined, DeclineReason: d.DeclineTimeout}
}

// TestT0069TopFloorClientBattleInterleavingsNative walks the ruling-5
// interleavings through UploadClientResult on jobs the real request gate
// issued: decline before upload, expiry before upload, a foreign upload, and
// the shared ruling-6 device cache fed by all three transitions.
func TestT0069TopFloorClientBattleInterleavingsNative(t *testing.T) {
	f := newT0069TopFloor(t)
	t0069ClientRoute(t, f.pool)
	worker := &t0066CountingWorker{corpus: f.attempt.RulesCorpusID, report: []byte("{}")}
	f.driver.Worker = worker
	issueWith := func(t *testing.T, driver appcombat.Service) d.ClientJob {
		t.Helper()
		attempt := t0069InsertAttempt(t, f.pool, f.actor, f.attempt.SnapshotHash, f.attempt.RulesCorpusID, d.ServerIssuedClientOrServer.ID, time.Now().UTC().Add(time.Hour))
		deferred := t0069Deferral(t, func() error {
			_, err := driver.ResolveForClientBattle(f.header(), op(), attempt.ID, f.decision())
			return err
		}())
		return deferred.Jobs[0]
	}

	t.Run("a decline falls back and a late upload is refused", func(t *testing.T) {
		job := issueWith(t, f.driver)
		if state, err := f.driver.UploadClientResult(f.header(), f.actor, f.actor.ContextID.UUID(), t0069DeclinedUpload(job)); err != nil || state != appcombat.ClientUploadStateDeclined {
			t.Fatalf("decline state=%q err=%v", state, err)
		}
		if saved := t0066Job(t, f.pool, job.AttemptID); saved.State != d.ClientJobDeclined || saved.Fallback != d.ClientBattleFallbackServer {
			t.Fatalf("declined job %+v", saved)
		}
		before := worker.calls
		resolved, err := f.driver.ResolveForClientBattle(f.header(), op(), job.AttemptID, f.decision())
		if err != nil || worker.calls != before+1 || resolved.Attempt.State != d.ResolutionReady {
			t.Fatalf("fallback resolve err=%v calls=%d state=%s", err, worker.calls-before, resolved.Attempt.State)
		}
		if _, err = f.driver.UploadClientResult(f.header(), f.actor, f.actor.ContextID.UUID(), t0069CannedUpload(t, job, 100)); !errors.Is(err, appcombat.ErrClientBattleExpired) {
			t.Fatalf("upload after the server resolution err=%v, want expired", err)
		}
	})

	t.Run("an expired job refuses a result and the server runs", func(t *testing.T) {
		job := issueWith(t, f.driver)
		exec(t, f.pool, "UPDATE combat_client_jobs SET issued_at=clock_timestamp()-interval '2 minutes',deadline=clock_timestamp()-interval '1 second' WHERE attempt_id=$1", job.AttemptID.String())
		if _, err := f.driver.UploadClientResult(f.header(), f.actor, f.actor.ContextID.UUID(), t0069CannedUpload(t, job, 100)); !errors.Is(err, appcombat.ErrClientBattleExpired) {
			t.Fatalf("late upload err=%v, want expired", err)
		}
		if saved := t0066Job(t, f.pool, job.AttemptID); saved.State != d.ClientJobExpired || saved.Fallback != d.ClientBattleFallbackServer {
			t.Fatalf("expired job %+v", saved)
		}
		before := worker.calls
		if _, err := f.driver.ResolveForClientBattle(f.header(), op(), job.AttemptID, f.decision()); err != nil || worker.calls != before+1 {
			t.Fatalf("expired fallback err=%v calls=%d", err, worker.calls-before)
		}
	})

	t.Run("a foreign upload changes nothing and the owner still uploads", func(t *testing.T) {
		job := issueWith(t, f.driver)
		uploaded := t0069CannedUpload(t, job, 100)
		other := f.actor
		other.PlayerID++
		if _, err := f.driver.UploadClientResult(f.header(), other, f.actor.ContextID.UUID(), uploaded); !errors.Is(err, appcombat.ErrClientBattleForbidden) {
			t.Fatalf("foreign upload err=%v, want forbidden", err)
		}
		if saved := t0066Job(t, f.pool, job.AttemptID); saved.State != d.ClientJobIssued || saved.Fallback != "" {
			t.Fatalf("foreign upload changed the job %+v", saved)
		}
		if state, err := f.driver.UploadClientResult(f.header(), f.actor, f.actor.ContextID.UUID(), uploaded); err != nil || state != appcombat.ClientUploadStored {
			t.Fatalf("owner upload state=%q err=%v", state, err)
		}
		resolved, err := f.driver.ResolveForClientBattle(f.header(), op(), job.AttemptID, f.decision())
		if err != nil || !bytes.Equal(resolved.Report, uploaded.Report) || resolved.Attempt.State != d.ResolutionReady {
			t.Fatalf("stored replay err=%v state=%s", err, resolved.Attempt.State)
		}
	})

	t.Run("the shared device cache observes declines, uploads and expiries", func(t *testing.T) {
		driver := f.driver
		driver.Devices = appcombat.NewDeviceFailureCache(clock.System{})
		device := t0069DeviceID(f.actor)
		decline := func(t *testing.T) {
			t.Helper()
			job := issueWith(t, driver)
			if state, err := driver.UploadClientResult(f.header(), f.actor, f.actor.ContextID.UUID(), t0069DeclinedUpload(job)); err != nil || state != appcombat.ClientUploadStateDeclined {
				t.Fatalf("decline state=%q err=%v", state, err)
			}
		}
		decline(t)
		decline(t)
		if driver.Devices.Failing(device) {
			t.Fatal("two declines marked the device failing")
		}
		uploaded := issueWith(t, driver)
		if state, err := driver.UploadClientResult(f.header(), f.actor, f.actor.ContextID.UUID(), t0069CannedUpload(t, uploaded, 80)); err != nil || state != appcombat.ClientUploadStored {
			t.Fatalf("upload state=%q err=%v", state, err)
		}
		decline(t)
		decline(t)
		if driver.Devices.Failing(device) {
			t.Fatal("an upload did not reset the decline streak")
		}
		decline(t)
		if !driver.Devices.Failing(device) {
			t.Fatal("three consecutive declines did not mark the device failing")
		}
		blocked := t0069InsertAttempt(t, f.pool, f.actor, f.attempt.SnapshotHash, f.attempt.RulesCorpusID, d.ServerIssuedClientOrServer.ID, time.Now().UTC().Add(time.Hour))
		before := worker.calls
		if _, err := driver.ResolveForClientBattle(f.header(), op(), blocked.ID, f.decision()); err != nil || worker.calls != before+1 || t0069JobCount(t, f.pool, blocked.ID) != 0 {
			t.Fatalf("a failing device received a job: err=%v calls=%d", err, worker.calls-before)
		}

		expiring := f.driver
		expiring.Devices = appcombat.NewDeviceFailureCache(clock.System{})
		for index := 0; index < appcombat.ClientBattleDeviceFailureStreak; index++ {
			job := issueWith(t, expiring)
			exec(t, f.pool, "UPDATE combat_client_jobs SET issued_at=clock_timestamp()-interval '2 minutes',deadline=clock_timestamp()-interval '1 second' WHERE attempt_id=$1", job.AttemptID.String())
			if _, err := expiring.UploadClientResult(f.header(), f.actor, f.actor.ContextID.UUID(), t0069CannedUpload(t, job, 100)); !errors.Is(err, appcombat.ErrClientBattleExpired) {
				t.Fatalf("expiry %d err=%v, want expired", index, err)
			}
		}
		if !expiring.Devices.Failing(device) {
			t.Fatal("three consecutive expiries did not mark the device failing")
		}
	})
}
