//go:build postgres

package playerdisplay_test

import (
	"bytes"
	"context"
	"errors"
	"strconv"
	"testing"

	pg "gxb.local/backend/v2/internal/adapters/postgres"
	"gxb.local/backend/v2/internal/adapters/postgres/combatstore"
	app "gxb.local/backend/v2/internal/application/arena"
	appcombat "gxb.local/backend/v2/internal/application/combat"
	gen "gxb.local/backend/v2/internal/application/generation"
	"gxb.local/backend/v2/internal/content/combatcorpus"
	d "gxb.local/backend/v2/internal/domain/arena"
	cd "gxb.local/backend/v2/internal/domain/combat"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/tx"
)

// t0096ClientRoute writes the operator switch for ARENA alone, with the widest
// job window so the native's real resolver upload cannot race the factory 30 s.
func t0096ClientRoute(t *testing.T, p *pg.Pool) {
	t.Helper()
	t0069Route(t, p, func(tuning *cd.RouteTuning) {
		tuning.Default = cd.RouteServer
		tuning.Fallback = cd.RouteFallbackServer
		tuning.Modes = map[cd.ModeKey]cd.Route{cd.ModeArena: cd.RouteClient}
		tuning.JobDeadlineSeconds = cd.MaxJobDeadlineSeconds
	})
}

type t0096ArenaFixture struct {
	pool    *pg.Pool
	service app.Service
	driver  appcombat.Service
	actor   identity.ActorContext
	enemy   identity.PlayerID
	command app.FightCommand
	corpus  string
}

// newT0096ArenaFixture builds the production ARENA service over one attacker
// with a five-girl formation, one defended opponent, and the ARENA capability
// the T0096 conformance qualifies.
func newT0096ArenaFixture(t *testing.T) *t0096ArenaFixture {
	t.Helper()
	p := pool(t)
	base := arenaService(t, p)
	driver, ok := base.Combat.(appcombat.Service)
	if !ok {
		t.Fatalf("arena combat service is %T", base.Combat)
	}
	driver.Modes = t0063FlaggedModes(cd.ModeArena)
	service := base
	service.Combat = driver
	actor, _ := oneOnOnePlayer(t, p, rankingServer(t, p))
	enemy, _ := oneOnOnePlayer(t, p, rankingServer(t, p))
	if _, err := service.Info(ctx, actor, op()); err != nil {
		t.Fatal(err)
	}
	if _, err := service.Info(ctx, enemy, op()); err != nil {
		t.Fatal(err)
	}
	if _, err := service.ModifyDefence(ctx, enemy, arenaGirls(5), 0, op()); err != nil {
		t.Fatal(err)
	}
	exec(t, p, `UPDATE arena_players SET defense=jsonb_build_object('heroes','[]'::jsonb,'pet',0) WHERE player_id<>$1`, int64(enemy.PlayerID))
	corpus, err := combatcorpus.Load()
	if err != nil {
		t.Fatal(err)
	}
	return &t0096ArenaFixture{pool: p, service: service, driver: driver, actor: actor, enemy: enemy.PlayerID,
		command: app.FightCommand{Enemy: enemy.PlayerID, Formation: arenaGirls(5)}, corpus: corpus.ID()}
}

func (f *t0096ArenaFixture) header() context.Context {
	return t0069WithHeader(t0069ClientHeader(f.corpus))
}

// withWorker copies the fixture with another resolver worker, so a collision
// can hold or count the server path without touching the shared driver.
func (f *t0096ArenaFixture) withWorker(worker appcombat.Worker) app.Service {
	driver := f.driver
	driver.Worker = worker
	service := f.service
	service.Combat = driver
	return service
}

func (f *t0096ArenaFixture) commandWith(girls int) app.FightCommand {
	command := f.command
	command.Formation = arenaGirls(girls)
	return command
}

// newFight admits one fresh ARENA match into FIGHTING with a staged attempt and
// no job, the state every collision below starts from. Each fight uses its own
// formation: the settled replay is keyed by the opponent, so a repeated
// formation would answer the earlier recorded result instead of admitting.
func (f *t0096ArenaFixture) newFight(t *testing.T, command app.FightCommand) (d.Match, cd.Attempt) {
	t.Helper()
	return f.newFightWith(t, f.service, command)
}

func (f *t0096ArenaFixture) newFightWith(t *testing.T, service app.Service, command app.FightCommand) (d.Match, cd.Attempt) {
	t.Helper()
	if _, err := service.Match(ctx, f.actor, false, op()); err != nil {
		t.Fatal(err)
	}
	if err := service.Start(ctx, f.actor, op()); err != nil {
		t.Fatal(err)
	}
	admitFighting(t, f.pool, service, f.actor, command)
	m, found, err := service.Store.LatestMatchTx(ctx, f.pool, f.actor.PlayerID)
	if err != nil || !found || m.Status != d.StatusFighting {
		t.Fatalf("fighting match found=%v status=%s err=%v", found, m.Status, err)
	}
	return m, t0066ReadAttempt(t, f.pool, m.AttemptID)
}

// ageFight backdates the fighting match past the reconciler's grace so the
// background provider selects it.
func ageFight(t *testing.T, p *pg.Pool, player identity.PlayerID) {
	t.Helper()
	exec(t, p, `UPDATE arena_matches SET started_at=started_at-interval '5 minutes' WHERE attacker_id=$1 AND status='FIGHTING'`, int64(player))
}

func fightStatus(t *testing.T, p *pg.Pool, player identity.PlayerID) string {
	t.Helper()
	var status string
	if err := p.Raw().QueryRow(ctx, `SELECT status FROM arena_matches WHERE attacker_id=$1 ORDER BY started_at DESC,match_id LIMIT 1`, int64(player)).Scan(&status); err != nil {
		t.Fatal(err)
	}
	return status
}

func totalFights(t *testing.T, p *pg.Pool, player identity.PlayerID) int64 {
	t.Helper()
	return scalar(t, p, `SELECT total_fight FROM arena_players WHERE player_id=$1`, int64(player))
}

// TestT0096ArenaClientBattleForegroundNative is the capable foreground run of
// ruling 9: the authenticated FIGHT issues one job before any flight, the real
// resolver's own output uploads as the client report, and a stock re-send with
// a NEW operation id settles the match exactly once on that report.
func TestT0096ArenaClientBattleForegroundNative(t *testing.T) {
	f := newT0096ArenaFixture(t)
	t0096ClientRoute(t, f.pool)
	command := f.commandWith(5)
	_, attempt := f.newFight(t, command)
	before := totalFights(t, f.pool, f.actor.PlayerID)
	recordsBefore := scalar(t, f.pool, `SELECT count(*) FROM arena_records WHERE owner_player_id=$1`, int64(f.actor.PlayerID))

	_, err := f.service.Fight(f.header(), f.actor, command, op())
	deferred := t0069Deferral(t, err)
	job := deferred.Jobs[0]
	if len(deferred.PreparedInputs) != 1 || len(deferred.PreparedInputs[0]) == 0 {
		t.Fatalf("deferral carried %d prepared inputs", len(deferred.PreparedInputs))
	}
	if job.AttemptID != attempt.ID || job.Mode != string(cd.ModeArena) || job.EngineABI != cd.ClientEngineABI ||
		job.CorpusID != f.corpus || job.TransformID != cd.MustMode(cd.ModeArena).Transform ||
		job.SnapshotHash != attempt.SnapshotHash || job.StreamPolicy != cd.ClientEntropyPolicyVersion || job.State != cd.ClientJobIssued {
		t.Fatalf("job %+v", job)
	}
	if t0069JobCount(t, f.pool, attempt.ID) != 1 {
		t.Fatal("the capable fight did not store exactly one job")
	}
	if kept := t0066ReadAttempt(t, f.pool, attempt.ID); kept.State != cd.Staged {
		t.Fatalf("an issued job changed the attempt to %s", kept.State)
	}
	if fightStatus(t, f.pool, f.actor.PlayerID) != string(d.StatusFighting) {
		t.Fatal("the deferred fight settled before its result")
	}

	uploaded := t0069UploadFromResolver(t, f.pool, job, false)
	state, err := f.driver.UploadClientResult(f.header(), f.actor, f.actor.ContextID.UUID(), uploaded)
	if err != nil || state != appcombat.ClientUploadStored {
		t.Fatalf("upload state=%q err=%v", state, err)
	}
	reply, err := f.service.Fight(f.header(), f.actor, command, op())
	if err != nil {
		t.Fatalf("stock re-send: %v", err)
	}
	if !bytes.Equal(reply.Report, uploaded.Report) || reply.Win != (uploaded.Outcome.Star > 0) {
		t.Fatalf("settled view win=%v report bytes=%d, want the uploaded result", reply.Win, len(reply.Report))
	}
	resolved := t0066ReadAttempt(t, f.pool, attempt.ID)
	if resolved.State != cd.Terminal {
		t.Fatalf("attempt after settlement %s", resolved.State)
	}
	stored, report, err := (combatstore.Store{}).ReadResolutionTx(ctx, f.pool, resolved.ResolutionHash)
	if err != nil || stored.Producer != cd.ProducerClientEngineV1 || stored.EvidenceVersion != cd.ResolutionEvidenceV2 ||
		stored.EngineABI != cd.ClientEngineABI || !bytes.Equal(report, uploaded.Report) {
		t.Fatalf("stored resolution %+v err=%v", stored, err)
	}
	if saved := t0066Job(t, f.pool, attempt.ID); saved.State != cd.ClientJobUploaded {
		t.Fatalf("job after settlement %+v", saved)
	}
	if fightStatus(t, f.pool, f.actor.PlayerID) != string(d.StatusSettled) {
		t.Fatal("the re-sent fight did not settle the match")
	}
	if after := totalFights(t, f.pool, f.actor.PlayerID); after != before+1 {
		t.Fatalf("total_fight %d -> %d, want exactly one settlement", before, after)
	}
	records := scalar(t, f.pool, `SELECT count(*) FROM arena_records WHERE owner_player_id=$1`, int64(f.actor.PlayerID))
	if records != recordsBefore+1 {
		t.Fatalf("arena records %d -> %d", recordsBefore, records)
	}

	replay, err := f.service.Fight(f.header(), f.actor, command, op())
	if err != nil || !bytes.Equal(replay.Report, uploaded.Report) {
		t.Fatalf("settled replay err=%v", err)
	}
	if after := totalFights(t, f.pool, f.actor.PlayerID); after != before+1 {
		t.Fatalf("a settled replay settled again: total_fight %d", after)
	}
	if again := scalar(t, f.pool, `SELECT count(*) FROM arena_records WHERE owner_player_id=$1`, int64(f.actor.PlayerID)); again != records {
		t.Fatalf("a settled replay wrote another record: %d -> %d", records, again)
	}
	if state, err = f.driver.UploadClientResult(f.header(), f.actor, f.actor.ContextID.UUID(), uploaded); err != nil || state != appcombat.ClientUploadIdempotent {
		t.Fatalf("lost-ack replay state=%q err=%v", state, err)
	}
}

// TestT0096ArenaClientBattleCollisionsNative walks ruling 9's collision and
// fallback cases through the real reconciler and the real FIGHT request.
func TestT0096ArenaClientBattleCollisionsNative(t *testing.T) {
	f := newT0096ArenaFixture(t)
	t0096ClientRoute(t, f.pool)
	t.Run("background first: the reconciler flight is already running", func(t *testing.T) {
		command := f.commandWith(5)
		_, attempt := f.newFight(t, command)
		ageFight(t, f.pool, f.actor.PlayerID)
		worker := newT0066BarrierWorker(attempt.RulesCorpusID, []byte("{}"))
		raced := f.withWorker(worker)
		reconciled := make(chan error, 1)
		timed := bindTimed(t, f.pool)
		go func() {
			_, err := (app.Reconciler{Service: raced}).Reconcile(ctx, timed, 50)
			reconciled <- err
		}()
		<-worker.started
		deferred := t0069Deferral(t, func() error {
			_, err := raced.Fight(f.header(), f.actor, command, op())
			return err
		}())
		job := deferred.Jobs[0]
		if saved := t0066Job(t, f.pool, attempt.ID); saved.State != cd.ClientJobIssued || saved.AttemptID != job.AttemptID {
			t.Fatalf("the request did not issue beside the background flight: %+v", saved)
		}
		close(worker.release)
		if err := <-reconciled; !errors.Is(err, cd.ErrNotReady) {
			t.Fatalf("the background flight beside an ISSUED job: %v", err)
		}
		if kept := t0066ReadAttempt(t, f.pool, attempt.ID); kept.State != cd.Staged {
			t.Fatalf("the losing background flight changed the attempt to %s", kept.State)
		}
		if fightStatus(t, f.pool, f.actor.PlayerID) != string(d.StatusFighting) {
			t.Fatal("the background flight settled the match")
		}
		uploaded := t0069UploadFromResolver(t, f.pool, job, false)
		if state, err := f.driver.UploadClientResult(f.header(), f.actor, f.actor.ContextID.UUID(), uploaded); err != nil || state != appcombat.ClientUploadStored {
			t.Fatalf("upload state=%q err=%v", state, err)
		}
		reply, err := f.service.Fight(f.header(), f.actor, command, op())
		if err != nil || !bytes.Equal(reply.Report, uploaded.Report) {
			t.Fatalf("re-send after the collision err=%v", err)
		}
		if saved := t0066Job(t, f.pool, attempt.ID); saved.State != cd.ClientJobUploaded {
			t.Fatalf("job after settlement %+v", saved)
		}
	})

	t.Run("foreground first: the request issued, then the reconciler", func(t *testing.T) {
		command := f.commandWith(4)
		_, attempt := f.newFight(t, command)
		deferred := t0069Deferral(t, func() error {
			_, err := f.service.Fight(f.header(), f.actor, command, op())
			return err
		}())
		job := deferred.Jobs[0]
		ageFight(t, f.pool, f.actor.PlayerID)
		worker := &t0066CountingWorker{corpus: attempt.RulesCorpusID, report: []byte("{}")}
		raced := f.withWorker(worker)
		if _, err := (app.Reconciler{Service: raced}).Reconcile(ctx, bindTimed(t, f.pool), 50); !errors.Is(err, cd.ErrNotReady) {
			t.Fatalf("the reconciler beside an ISSUED job: %v", err)
		}
		if worker.calls != 0 {
			t.Fatalf("the reconciler dispatched %d workers beside the issued job", worker.calls)
		}
		if kept := t0066ReadAttempt(t, f.pool, attempt.ID); kept.State != cd.Staged {
			t.Fatalf("the reconciler changed the attempt to %s", kept.State)
		}
		if saved := t0066Job(t, f.pool, attempt.ID); saved.State != cd.ClientJobIssued {
			t.Fatalf("the reconciler moved the job: %+v", saved)
		}
		uploaded := t0069UploadFromResolver(t, f.pool, job, false)
		if state, err := f.driver.UploadClientResult(f.header(), f.actor, f.actor.ContextID.UUID(), uploaded); err != nil || state != appcombat.ClientUploadStored {
			t.Fatalf("upload state=%q err=%v", state, err)
		}
		reply, err := f.service.Fight(f.header(), f.actor, command, op())
		if err != nil || !bytes.Equal(reply.Report, uploaded.Report) {
			t.Fatalf("re-send after the collision err=%v", err)
		}
	})

	t.Run("a non-originating waiter never issues", func(t *testing.T) {
		command := f.commandWith(3)
		_, attempt := f.newFight(t, command)
		other := t0096SecondContext(t, f.pool, f.actor)
		worker := &t0066CountingWorker{corpus: attempt.RulesCorpusID, report: []byte("{}")}
		carried := f.withWorker(worker)
		reply, err := carried.Fight(f.header(), other, command, op())
		if err != nil {
			t.Fatalf("non-originating fight: %v", err)
		}
		if t0069JobCount(t, f.pool, attempt.ID) != 0 {
			t.Fatal("a non-originating waiter received a job")
		}
		if worker.calls != 1 {
			t.Fatalf("non-originating waiter dispatched %d workers, want one server run", worker.calls)
		}
		if len(reply.Report) == 0 {
			t.Fatal("non-originating waiter answered no server report")
		}
		resolved := t0066ReadAttempt(t, f.pool, attempt.ID)
		if resolved.State != cd.Terminal {
			t.Fatalf("non-originating settlement left the attempt %s", resolved.State)
		}
		stored, _, err := (combatstore.Store{}).ReadResolutionTx(ctx, f.pool, resolved.ResolutionHash)
		if err != nil || stored.Producer != cd.ProducerServerWorkerV1 || stored.StreamPolicy != cd.ClientEntropyPolicyVersion {
			t.Fatalf("non-originating resolution %+v err=%v", stored, err)
		}
	})

	t.Run("caller cancellation leaves the detached flight running", func(t *testing.T) {
		command := f.commandWith(2)
		_, attempt := f.newFight(t, command)
		before := totalFights(t, f.pool, f.actor.PlayerID)
		worker := newT0066BarrierWorker(attempt.RulesCorpusID, []byte("{}"))
		carried := f.withWorker(worker)
		request, cancel := context.WithCancel(ctx)
		abandoned := make(chan error, 1)
		go func() {
			_, err := carried.Fight(request, f.actor, command, op())
			abandoned <- err
		}()
		<-worker.started
		cancel()
		close(worker.release)
		if err := <-abandoned; err == nil {
			t.Fatal("the cancelled request reported a settled result")
		}
		kept := t0066ReadAttempt(t, f.pool, attempt.ID)
		if kept.State != cd.ResolutionReady || kept.ResolutionHash == "" {
			t.Fatalf("the cancelled caller killed the flight: attempt %s hash=%q", kept.State, kept.ResolutionHash)
		}
		reply, err := f.service.Fight(ctx, f.actor, command, op())
		if err != nil || len(reply.Report) == 0 {
			t.Fatalf("resume after cancellation err=%v", err)
		}
		if fightStatus(t, f.pool, f.actor.PlayerID) != string(d.StatusSettled) || totalFights(t, f.pool, f.actor.PlayerID) != before+1 {
			t.Fatal("the resumed request did not settle the flight's result exactly once")
		}
	})

	t.Run("the job deadline falls back to the server", func(t *testing.T) {
		command := f.commandWith(1)
		_, attempt := f.newFight(t, command)
		before := totalFights(t, f.pool, f.actor.PlayerID)
		deferred := t0069Deferral(t, func() error {
			_, err := f.service.Fight(f.header(), f.actor, command, op())
			return err
		}())
		exec(t, f.pool, `UPDATE combat_client_jobs SET issued_at=clock_timestamp()-interval '2 minutes',deadline=clock_timestamp()-interval '1 second' WHERE attempt_id=$1`, deferred.Jobs[0].AttemptID.String())
		// The server resolution can outlast one FIGHT budget (the client re-sends
		// the same fight, and each re-send joins the same flight).
		settled := false
		for tries := 0; tries < 12; tries++ {
			_, err := f.service.Fight(f.header(), f.actor, command, op())
			if errors.Is(err, app.ErrUnresolved) {
				continue
			}
			if err != nil {
				t.Fatalf("deadline fallback fight: %v", err)
			}
			settled = true
			break
		}
		if !settled {
			t.Fatal("the deadline fallback fight never settled")
		}
		if saved := t0066Job(t, f.pool, attempt.ID); saved.State != cd.ClientJobExpired || saved.Fallback != cd.ClientBattleFallbackServer {
			t.Fatalf("expired job %+v", saved)
		}
		resolved := t0066ReadAttempt(t, f.pool, attempt.ID)
		if resolved.State != cd.Terminal {
			t.Fatalf("fallback attempt %s", resolved.State)
		}
		stored, _, err := (combatstore.Store{}).ReadResolutionTx(ctx, f.pool, resolved.ResolutionHash)
		if err != nil || stored.Producer != cd.ProducerServerWorkerV1 || stored.EvidenceVersion != cd.ResolutionEvidenceV2 ||
			stored.StreamPolicy != cd.ClientEntropyPolicyVersion {
			t.Fatalf("fallback resolution %+v err=%v", stored, err)
		}
		if fightStatus(t, f.pool, f.actor.PlayerID) != string(d.StatusSettled) || totalFights(t, f.pool, f.actor.PlayerID) != before+1 {
			t.Fatal("the fallback did not settle the server result exactly once")
		}
		// The phone bench must be able to sample this mode: the settled ARENA
		// attempt is selectable and the mode is in the default bench set.
		if _, err := appcombat.BenchModeSelection([]string{string(cd.ModeArena)}); err != nil {
			t.Fatalf("ARENA is not a bench mode: %v", err)
		}
		samples, err := (combatstore.Store{}).BenchSettledAttemptsTx(ctx, f.pool, cd.MustMode(cd.ModeArena).Family, "server:"+strconv.FormatInt(int64(f.actor.LogicalServerID), 10), 1)
		if err != nil || len(samples) == 0 || samples[0].AttemptID != attempt.ID || samples[0].SnapshotHash != attempt.SnapshotHash {
			t.Fatalf("ARENA bench sample %+v err=%v", samples, err)
		}
	})

	t.Run("a legacy attempt opened before the flag stays on its server path", func(t *testing.T) {
		// A fresh defended opponent keeps this fight out of the earlier settled
		// replay, so the legacy attempt is really admitted under the pre-flag
		// registration (ruling 1's grandfathering).
		legacyEnemy, _ := oneOnOnePlayer(t, f.pool, rankingServer(t, f.pool))
		if _, err := f.service.Info(ctx, legacyEnemy, op()); err != nil {
			t.Fatal(err)
		}
		if _, err := f.service.ModifyDefence(ctx, legacyEnemy, arenaGirls(5), 0, op()); err != nil {
			t.Fatal(err)
		}
		exec(t, f.pool, `UPDATE arena_players SET defense=jsonb_build_object('heroes','[]'::jsonb,'pet',0) WHERE player_id<>$1`, int64(legacyEnemy.PlayerID))
		legacyDriver := f.driver
		legacyDriver.Modes = func(key cd.ModeKey) (cd.ModeRegistration, bool) {
			registration, found := cd.LookupMode(key)
			if found && key == cd.ModeArena {
				registration.ClientCapable = false
			}
			return registration, found
		}
		legacy := f.service
		legacy.Combat = legacyDriver
		command := f.commandWith(1)
		command.Enemy = legacyEnemy.PlayerID
		_, attempt := f.newFightWith(t, legacy, command)
		snapshot, _ := t0069Snapshot(t, f.pool, attempt)
		if attempt.TrustProfile != cd.ServerReport || snapshot.EntropyPolicy != cd.EntropyPolicyVersion {
			t.Fatalf("legacy attempt trust=%s policy=%s", attempt.TrustProfile.ID, snapshot.EntropyPolicy)
		}
		worker := &t0066CountingWorker{corpus: attempt.RulesCorpusID, report: []byte("{}")}
		carried := f.withWorker(worker)
		reply, err := carried.Fight(f.header(), f.actor, command, op())
		if err != nil || len(reply.Report) == 0 {
			t.Fatalf("legacy fight err=%v", err)
		}
		if t0069JobCount(t, f.pool, attempt.ID) != 0 {
			t.Fatal("a legacy attempt received a client job")
		}
		if worker.calls != 1 {
			t.Fatalf("legacy attempt dispatched %d workers", worker.calls)
		}
		resolved := t0066ReadAttempt(t, f.pool, attempt.ID)
		stored, _, err := (combatstore.Store{}).ReadResolutionTx(ctx, f.pool, resolved.ResolutionHash)
		if err != nil || stored.Producer != cd.ProducerServerWorkerV1 || stored.EvidenceVersion != cd.ResolutionEvidenceV1 ||
			stored.StreamPolicy != cd.EntropyPolicyVersion {
			t.Fatalf("legacy resolution %+v err=%v", stored, err)
		}
	})
}

// bindTimed is the reconcile provider's operation binder over the database
// clock, as the production composition runs it.
func bindTimed(t *testing.T, p *pg.Pool) gen.TimedOperation {
	t.Helper()
	timed, err := gen.Binder{Time: pg.AuthoritativeTime{Queryer: p}}.Bind(ctx, op())
	if err != nil {
		t.Fatal(err)
	}
	return timed
}

// t0096SecondContext makes a second authenticated session and gameplay context
// for the same player, so a waiter that does not originate the attempt passes
// the actor fence while its gameplay context differs from the attempt's frozen
// one (CLIENT_BATTLE_ROUTE_V3 ruling 3's context equality).
func t0096SecondContext(t *testing.T, p *pg.Pool, actor identity.ActorContext) identity.ActorContext {
	t.Helper()
	sessionID, contextID := uuid(), uuid()
	exec(t, p, `INSERT INTO account_sessions(session_id,account_id,auth_profile,issued_at,last_activity_at)VALUES($1,$2,'t0096-second-context',clock_timestamp()-interval '1 hour',clock_timestamp()-interval '1 hour')`,
		sessionID.String(), actor.AccountID.UUID().String())
	exec(t, p, `INSERT INTO gameplay_contexts(context_id,session_id,account_id,logical_server_id,player_id,context_generation,created_at)VALUES($1,$2,$3,$4,$5,$6,clock_timestamp())`,
		contextID.String(), sessionID.String(), actor.AccountID.UUID().String(), int32(actor.LogicalServerID), int64(actor.PlayerID), actor.ContextGeneration)
	session, err := identity.SessionIDFrom(sessionID)
	if err != nil {
		t.Fatal(err)
	}
	context, err := identity.ContextIDFrom(contextID)
	if err != nil {
		t.Fatal(err)
	}
	other := actor
	other.SessionID, other.ContextID = session, context
	return other
}

// t0132StartSnapshotStore serves the STARTED match a concurrent FIGHT read
// before the winner moved the row to FIGHTING, while every locked read still
// reaches the real store.
type t0132StartSnapshotStore struct {
	app.Store
	snapshot d.Match
}

func (s t0132StartSnapshotStore) LatestMatchTx(context.Context, tx.Queryer, identity.PlayerID) (d.Match, bool, error) {
	return s.snapshot, true, nil
}

func t0132StartedMatch(t *testing.T, f *t0096ArenaFixture, command app.FightCommand) d.Match {
	t.Helper()
	if _, err := f.service.Match(ctx, f.actor, false, op()); err != nil {
		t.Fatal(err)
	}
	if err := f.service.Start(ctx, f.actor, op()); err != nil {
		t.Fatal(err)
	}
	started, found, err := f.service.Store.LatestMatchTx(ctx, f.pool, f.actor.PlayerID)
	if err != nil || !found || started.Status != d.StatusStarted {
		t.Fatalf("started match found=%v status=%s err=%v", found, started.Status, err)
	}
	admitFighting(t, f.pool, f.service, f.actor, command)
	return started
}

// TestT0132ArenaDuplicateFightJoinsSameAttempt covers the arena half of
// CLIENT_BATTLE_DELIVERY_V1: two identical FIGHTs that both read STARTED must
// join one attempt and settle once, while different choices stay refused.
func TestT0132ArenaDuplicateFightJoinsSameAttempt(t *testing.T) {
	t.Run("identical choices join the same attempt", func(t *testing.T) {
		f := newT0096ArenaFixture(t)
		t0096ClientRoute(t, f.pool)
		command := f.commandWith(5)
		started := t0132StartedMatch(t, f, command)
		fighting, found, err := f.service.Store.LatestMatchTx(ctx, f.pool, f.actor.PlayerID)
		if err != nil || !found || fighting.Status != d.StatusFighting {
			t.Fatalf("fighting match found=%v status=%s err=%v", found, fighting.Status, err)
		}
		joined := f.service
		joined.Store = t0132StartSnapshotStore{Store: f.service.Store, snapshot: started}
		deferred := t0069Deferral(t, func() error {
			_, err := joined.Fight(f.header(), f.actor, command, op())
			return err
		}())
		if got := deferred.Jobs[0].AttemptID; got != fighting.AttemptID {
			t.Fatalf("duplicate FIGHT joined attempt %s, want %s", got, fighting.AttemptID)
		}
		if count := scalar(t, f.pool, `SELECT count(*) FROM combat_attempts WHERE domain_kind='ARENA' AND actor_player_id=$1`, int64(f.actor.PlayerID)); count != 1 {
			t.Fatalf("duplicate FIGHT created %d attempts, want one", count)
		}
		before := totalFights(t, f.pool, f.actor.PlayerID)
		recordsBefore := scalar(t, f.pool, `SELECT count(*) FROM arena_records WHERE owner_player_id=$1`, int64(f.actor.PlayerID))
		uploaded := t0069UploadFromResolver(t, f.pool, deferred.Jobs[0], false)
		if state, err := f.driver.UploadClientResult(f.header(), f.actor, f.actor.ContextID.UUID(), uploaded); err != nil || state != appcombat.ClientUploadStored {
			t.Fatalf("upload state=%q err=%v", state, err)
		}
		reply, err := f.service.Fight(f.header(), f.actor, command, op())
		if err != nil || !bytes.Equal(reply.Report, uploaded.Report) {
			t.Fatalf("settling re-send err=%v", err)
		}
		if after := totalFights(t, f.pool, f.actor.PlayerID); after != before+1 {
			t.Fatalf("duplicate FIGHT settled %d times, want one", after-before)
		}
		if after := scalar(t, f.pool, `SELECT count(*) FROM arena_records WHERE owner_player_id=$1`, int64(f.actor.PlayerID)); after != recordsBefore+1 {
			t.Fatalf("duplicate FIGHT wrote %d records, want one", after-recordsBefore)
		}
	})

	t.Run("different choices stay refused", func(t *testing.T) {
		f := newT0096ArenaFixture(t)
		t0096ClientRoute(t, f.pool)
		started := t0132StartedMatch(t, f, f.commandWith(5))
		joined := f.service
		joined.Store = t0132StartSnapshotStore{Store: f.service.Store, snapshot: started}
		if _, err := joined.Fight(f.header(), f.actor, f.commandWith(4), op()); !errors.Is(err, d.ErrRefused) {
			t.Fatalf("different choices err=%v, want refused", err)
		}
		if count := scalar(t, f.pool, `SELECT count(*) FROM combat_attempts WHERE domain_kind='ARENA' AND actor_player_id=$1`, int64(f.actor.PlayerID)); count != 1 {
			t.Fatalf("a refused duplicate created %d attempts", count)
		}
	})
}
