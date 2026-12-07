//go:build postgres

package playerdisplay_test

import (
	"bytes"
	"context"
	"errors"
	"strconv"
	"testing"
	"time"

	pg "gxb.local/backend/v2/internal/adapters/postgres"
	"gxb.local/backend/v2/internal/adapters/postgres/combatstore"
	"gxb.local/backend/v2/internal/adapters/stockruntime"
	app "gxb.local/backend/v2/internal/application/championsleague"
	appcombat "gxb.local/backend/v2/internal/application/combat"
	"gxb.local/backend/v2/internal/content/combatcorpus"
	d "gxb.local/backend/v2/internal/domain/championsleague"
	cd "gxb.local/backend/v2/internal/domain/combat"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/ids"
	"gxb.local/backend/v2/internal/foundation/operation"
)

// t0098ClientRoute writes the operator switch for CHAMPIONS_LEAGUE alone with
// the widest job window, so the native's real upload cannot race the factory
// 30 s on a loaded host. The stored default stays SERVER.
func t0098ClientRoute(t *testing.T, p *pg.Pool) {
	t.Helper()
	t0069Route(t, p, func(tuning *cd.RouteTuning) {
		tuning.Default = cd.RouteServer
		tuning.Fallback = cd.RouteFallbackServer
		tuning.Modes = map[cd.ModeKey]cd.Route{cd.ModeChampionsLeague: cd.RouteClient}
		tuning.JobDeadlineSeconds = cd.MaxJobDeadlineSeconds
	})
}

func t0098ServerRoute(t *testing.T, p *pg.Pool) {
	t.Helper()
	t0069Route(t, p, func(tuning *cd.RouteTuning) {
		tuning.Default = cd.RouteServer
		tuning.Modes = map[cd.ModeKey]cd.Route{}
	})
}

// t0098League is one CHAMPIONS_LEAGUE fixture whose combat driver is the
// production service with the mode's conformance flag.
type t0098League struct {
	pool    *pg.Pool
	service app.Service
	driver  appcombat.Service
	clock   *leagueClock
	catalog d.Catalog
	actor   identity.ActorContext
	enemy   identity.ActorContext
	hero    int64
	corpus  string
}

func newT0098League(t *testing.T) *t0098League {
	t.Helper()
	p := pool(t)
	base, clock, cat, a, b, hero, _ := leagueActors(t, p)
	return newT0098LeagueFrom(t, p, base, clock, cat, a, b, hero)
}

func newT0098LeagueFrom(t *testing.T, p *pg.Pool, base app.Service, clock *leagueClock, cat d.Catalog, a, b identity.ActorContext, hero int64) *t0098League {
	t.Helper()
	driver, ok := base.Combat.(appcombat.Service)
	if !ok {
		t.Fatalf("league combat service is %T", base.Combat)
	}
	driver.Modes = t0063FlaggedModes(cd.ModeChampionsLeague)
	service := base
	service.Combat = driver
	corpus, err := combatcorpus.Load()
	if err != nil {
		t.Fatal(err)
	}
	return &t0098League{pool: p, service: service, driver: driver, clock: clock, catalog: cat, actor: a, enemy: b, hero: hero, corpus: corpus.ID()}
}

func (f *t0098League) header() context.Context {
	return t0069WithHeader(t0069ClientHeader(f.corpus))
}

// withWorker copies the fixture with another resolver worker, so a collision
// can hold or count the server path without touching the shared driver.
func (f *t0098League) withWorker(worker appcombat.Worker) app.Service {
	driver := f.driver
	driver.Worker = worker
	service := f.service
	service.Combat = driver
	return service
}

func (f *t0098League) command() app.Command {
	return app.Command{Kind: "FIGHT", Enemy: f.enemy.PlayerID, Lineup: d.Lineup{Heroes: []int64{f.hero}}}
}

// advance moves the league clock past the defender's timed protection window,
// so a later subtest may challenge the same opponent again.
func (f *t0098League) advance(t *testing.T) {
	t.Helper()
	f.clock.Set(t0098Clock(t, f).Add(time.Hour))
}

func (f *t0098League) selectEnemy(t *testing.T) {
	t.Helper()
	leagueDo(t, f.service, f.actor, app.Command{Kind: "ENEMY", Enemy: f.enemy.PlayerID})
}

func t0098Match(t *testing.T, s app.Service, p *pg.Pool, attempt ids.UUID) d.Match {
	t.Helper()
	var raw string
	if err := p.Raw().QueryRow(ctx, "SELECT match_id::text FROM league_matches WHERE attempt_id=$1", attempt.String()).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	id, err := ids.ParseUUID(raw)
	if err != nil {
		t.Fatal(err)
	}
	m, found, err := s.Store.MatchTx(ctx, p, id)
	if err != nil || !found {
		t.Fatalf("match %s found=%v err=%v", raw, found, err)
	}
	return m
}

// ageDefenderProtection clears the timed protection window and the ProtectedBy
// pointer, so a refusal can only be the durable FIGHTING-match fence.
func ageDefenderProtection(t *testing.T, p *pg.Pool, defender identity.PlayerID) {
	t.Helper()
	exec(t, p, "UPDATE league_players SET payload=jsonb_set(jsonb_set(payload,'{LastAttacked}','\"2000-01-01T00:00:00Z\"'),'{ProtectedBy}','\"00000000-0000-0000-0000-000000000000\"') WHERE player_id=$1", int64(defender))
}

// t0098FightingAttempt is the attempt of the player's unresolved league match.
func t0098FightingAttempt(t *testing.T, p *pg.Pool, pid identity.PlayerID) ids.UUID {
	t.Helper()
	var raw string
	if err := p.Raw().QueryRow(ctx, "SELECT attempt_id::text FROM league_matches WHERE attacker=$1 AND payload->>'Status'='FIGHTING' ORDER BY wire_id DESC LIMIT 1", int64(pid)).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	id, err := ids.ParseUUID(raw)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func t0098Player(t *testing.T, s app.Service, p *pg.Pool, pid identity.PlayerID) d.Player {
	t.Helper()
	players, err := s.Store.PlayersTx(ctx, p, false)
	if err != nil {
		t.Fatal(err)
	}
	player, ok := findLeaguePlayer(players, pid)
	if !ok {
		t.Fatalf("league player %d missing", pid)
	}
	return player
}

func findLeaguePlayer(players []d.Player, pid identity.PlayerID) (d.Player, bool) {
	for _, player := range players {
		if player.ID == pid {
			return player, true
		}
	}
	return d.Player{}, false
}

// t0098Issue is one authenticated FIGHT request; it returns the typed deferral.
func t0098Issue(t *testing.T, s app.Service, c context.Context, a identity.ActorContext, cmd app.Command, op operation.Context) *cd.ClientBattleRequiredError {
	t.Helper()
	_, err := s.Execute(c, a, cmd, op)
	return t0069Deferral(t, err)
}

// t0098Settle re-sends the stock FIGHT until its reply carries the report; a
// spent request budget answers an empty report and the client re-sends.
func t0098Settle(t *testing.T, s app.Service, c context.Context, a identity.ActorContext, cmd app.Command) app.Reply {
	t.Helper()
	for tries := 0; tries < 20; tries++ {
		reply, err := s.Execute(c, a, cmd, op())
		if errors.Is(err, cd.ErrClientBattleRequired) {
			continue
		}
		if err != nil {
			t.Fatalf("stock re-send: %v", err)
		}
		if len(reply.Report) > 0 {
			return reply
		}
	}
	t.Fatal("the fight never answered a report")
	return app.Reply{}
}

// TestT0098LeagueClientBattleForegroundNative is the capable foreground run of
// CLIENT_BATTLE_ROUTE_V3 section 4: the authenticated FIGHT issues one job
// before any flight, the receipt re-send and a NEW operation re-send both reach
// finish again, the real resolver's output uploads as the client report, and
// the match settles exactly once on it.
func TestT0098LeagueClientBattleForegroundNative(t *testing.T) {
	f := newT0098League(t)
	t0098ClientRoute(t, f.pool)
	f.selectEnemy(t)
	cmd := f.command()
	fightsBefore := t0098Player(t, f.service, f.pool, f.actor.PlayerID).Fights

	operationContext := op()
	deferred := t0098Issue(t, f.service, f.header(), f.actor, cmd, operationContext)
	job := deferred.Jobs[0]
	if len(deferred.PreparedInputs) != 1 || len(deferred.PreparedInputs[0]) == 0 {
		t.Fatalf("deferral carried %d prepared inputs", len(deferred.PreparedInputs))
	}
	if job.AttemptID.IsZero() || job.Mode != string(cd.ModeChampionsLeague) || job.EngineABI != cd.ClientEngineABI ||
		job.CorpusID != f.corpus || job.TransformID != cd.NoBattleTransform ||
		job.StreamPolicy != cd.ClientEntropyPolicyVersion || job.State != cd.ClientJobIssued {
		t.Fatalf("job %+v", job)
	}
	match := t0098Match(t, f.service, f.pool, job.AttemptID)
	if match.Status != "FIGHTING" {
		t.Fatalf("deferred match status %s", match.Status)
	}
	attempt := t0066ReadAttempt(t, f.pool, job.AttemptID)
	if attempt.TrustProfile != cd.ServerIssuedClientOrServer || attempt.SnapshotHash != job.SnapshotHash {
		t.Fatalf("attempt trust=%s snapshot=%s", attempt.TrustProfile.ID, attempt.SnapshotHash)
	}
	snapshot, _ := t0069Snapshot(t, f.pool, attempt)
	if snapshot.EntropyPolicy != cd.ClientEntropyPolicyVersion {
		t.Fatalf("attempt stream policy %s", snapshot.EntropyPolicy)
	}
	if t0069JobCount(t, f.pool, job.AttemptID) != 1 {
		t.Fatal("the capable fight did not store exactly one job")
	}

	// The stock re-send during ISSUED: the same operation answers the persisted
	// receipt, a new one resumes the persisted Match, and both re-deliver the
	// same job without a second row.
	redelivered := t0098Issue(t, f.service, f.header(), f.actor, cmd, operationContext)
	if redelivered.Jobs[0] != job {
		t.Fatalf("receipt re-send re-delivered %+v", redelivered.Jobs[0])
	}
	redelivered = t0098Issue(t, f.service, f.header(), f.actor, cmd, op())
	if redelivered.Jobs[0] != job {
		t.Fatalf("new-operation re-send re-delivered %+v", redelivered.Jobs[0])
	}
	if t0069JobCount(t, f.pool, job.AttemptID) != 1 {
		t.Fatal("a re-send stored a second job")
	}
	if kept := t0066ReadAttempt(t, f.pool, job.AttemptID); kept.State != cd.Staged || kept.TrustProfile != cd.ServerIssuedClientOrServer {
		t.Fatalf("an issued job changed the attempt to %s", kept.State)
	}

	uploaded := t0069UploadFromResolver(t, f.pool, job, false)
	state, err := f.driver.UploadClientResult(f.header(), f.actor, f.actor.ContextID.UUID(), uploaded)
	if err != nil || state != appcombat.ClientUploadStored {
		t.Fatalf("upload state=%q err=%v", state, err)
	}
	reply := t0098Settle(t, f.service, f.header(), f.actor, cmd)
	if !bytes.Equal(reply.Report, uploaded.Report) || reply.Match.Win != (uploaded.Outcome.Star > 0) {
		t.Fatalf("settled view win=%v report bytes=%d, want the uploaded result", reply.Match.Win, len(reply.Report))
	}
	settled := t0098Match(t, f.service, f.pool, job.AttemptID)
	if settled.Status != "SETTLED" || settled.ID != match.ID || settled.Attempt != match.Attempt {
		t.Fatalf("settlement changed the match: %+v", settled)
	}
	resolved := t0066ReadAttempt(t, f.pool, job.AttemptID)
	if resolved.State != cd.Terminal {
		t.Fatalf("attempt after settlement %s", resolved.State)
	}
	stored, report, err := (combatstore.Store{}).ReadResolutionTx(ctx, f.pool, resolved.ResolutionHash)
	if err != nil || stored.Producer != cd.ProducerClientEngineV1 || stored.EvidenceVersion != cd.ResolutionEvidenceV2 ||
		stored.EngineABI != cd.ClientEngineABI || !bytes.Equal(report, uploaded.Report) {
		t.Fatalf("stored resolution %+v err=%v", stored, err)
	}
	if saved := t0066Job(t, f.pool, job.AttemptID); saved.State != cd.ClientJobUploaded {
		t.Fatalf("job after settlement %+v", saved)
	}
	if after := t0098Player(t, f.service, f.pool, f.actor.PlayerID).Fights; after != fightsBefore+1 {
		t.Fatalf("league fights %d -> %d, want exactly one settlement", fightsBefore, after)
	}
	if matches := leagueScalar(t, f.pool, "SELECT count(*) FROM league_matches WHERE attacker=$1", int64(f.actor.PlayerID)); matches != 1 {
		t.Fatalf("the re-send started another match: %d", matches)
	}

	replay := t0098Settle(t, f.service, f.header(), f.actor, cmd)
	if !bytes.Equal(replay.Report, uploaded.Report) {
		t.Fatal("a settled replay answered another report")
	}
	if after := t0098Player(t, f.service, f.pool, f.actor.PlayerID).Fights; after != fightsBefore+1 {
		t.Fatalf("a settled replay settled again: fights %d", after)
	}
	if state, err = f.driver.UploadClientResult(f.header(), f.actor, f.actor.ContextID.UUID(), uploaded); err != nil || state != appcombat.ClientUploadIdempotent {
		t.Fatalf("lost-ack replay state=%q err=%v", state, err)
	}

	// The settled attempt is a bench sample: the mode is in the default bench
	// set and the family's competition scope returns the settled attempt.
	if _, err := appcombat.BenchModeSelection([]string{string(cd.ModeChampionsLeague)}); err != nil {
		t.Fatalf("CHAMPIONS_LEAGUE is not a bench mode: %v", err)
	}
	samples, err := (combatstore.Store{}).BenchSettledAttemptsTx(ctx, f.pool, cd.MustMode(cd.ModeChampionsLeague).Family, "server:"+strconv.FormatInt(int64(f.actor.LogicalServerID), 10), int(cd.BenchMaxPerMode))
	if err != nil {
		t.Fatal(err)
	}
	sampled := false
	for _, sample := range samples {
		if sample.AttemptID == job.AttemptID && sample.SnapshotHash == job.SnapshotHash {
			sampled = true
		}
	}
	if !sampled {
		t.Fatalf("CHAMPIONS_LEAGUE bench sample missing from %+v", samples)
	}
}

// TestT0098LeagueClientBattleCollisionsNative walks ruling 9's collision cases
// through the real season reconciler and the real FIGHT request.
func TestT0098LeagueClientBattleCollisionsNative(t *testing.T) {
	f := newT0098League(t)
	t0098ClientRoute(t, f.pool)
	t.Run("background first: the reconciler flight is already running", func(t *testing.T) {
		leagueDo(t, f.service, f.actor, app.Command{Kind: "ENEMY", Enemy: f.enemy.PlayerID})
		cmd := f.command()
		// Admit the match without a job: the background worker fails retryably,
		// leaving the attempt STAGED and the match FIGHTING.
		if _, err := f.withWorker(t0063RetryableWorker{}).Execute(ctx, f.actor, cmd, op()); !errors.Is(err, cd.ErrResolverRetryable) {
			t.Fatalf("retryable admission: %v", err)
		}
		attemptID := t0098FightingAttempt(t, f.pool, f.actor.PlayerID)
		match := t0098Match(t, f.service, f.pool, attemptID)
		worker := newT0066BarrierWorker(t0066ReadAttempt(t, f.pool, attemptID).RulesCorpusID, []byte("{}"))
		raced := f.withWorker(worker)
		reconciled := make(chan error, 1)
		timed := bindTimed(t, f.pool)
		go func() {
			_, err := (app.Reconciler{Service: raced}).Reconcile(ctx, timed, 50)
			reconciled <- err
		}()
		<-worker.started
		deferred := t0098Issue(t, raced, f.header(), f.actor, cmd, op())
		if saved := t0066Job(t, f.pool, match.Attempt); saved.State != cd.ClientJobIssued || saved.AttemptID != deferred.Jobs[0].AttemptID {
			t.Fatalf("the request did not issue beside the background flight: %+v", saved)
		}
		close(worker.release)
		<-reconciled
		if kept := t0066ReadAttempt(t, f.pool, match.Attempt); kept.State != cd.Staged {
			t.Fatalf("the losing background flight changed the attempt to %s", kept.State)
		}
		if t0098Match(t, f.service, f.pool, match.Attempt).Status != "FIGHTING" {
			t.Fatal("the background flight settled the match")
		}
		uploaded := t0069UploadFromResolver(t, f.pool, deferred.Jobs[0], false)
		if state, err := f.driver.UploadClientResult(f.header(), f.actor, f.actor.ContextID.UUID(), uploaded); err != nil || state != appcombat.ClientUploadStored {
			t.Fatalf("upload state=%q err=%v", state, err)
		}
		reply := t0098Settle(t, f.service, f.header(), f.actor, cmd)
		if !bytes.Equal(reply.Report, uploaded.Report) {
			t.Fatal("re-send after the collision answered another report")
		}
		if saved := t0066Job(t, f.pool, match.Attempt); saved.State != cd.ClientJobUploaded {
			t.Fatalf("job after settlement %+v", saved)
		}
	})

	t.Run("foreground first: the request issued, then the reconciler", func(t *testing.T) {
		f.advance(t)
		leagueDo(t, f.service, f.actor, app.Command{Kind: "ENEMY", Enemy: f.enemy.PlayerID})
		cmd := f.command()
		deferred := t0098Issue(t, f.service, f.header(), f.actor, cmd, op())
		attempt := t0066ReadAttempt(t, f.pool, deferred.Jobs[0].AttemptID)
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
		uploaded := t0069UploadFromResolver(t, f.pool, deferred.Jobs[0], false)
		if state, err := f.driver.UploadClientResult(f.header(), f.actor, f.actor.ContextID.UUID(), uploaded); err != nil || state != appcombat.ClientUploadStored {
			t.Fatalf("upload state=%q err=%v", state, err)
		}
		reply := t0098Settle(t, f.service, f.header(), f.actor, cmd)
		if !bytes.Equal(reply.Report, uploaded.Report) {
			t.Fatal("re-send after the collision answered another report")
		}
	})

	t.Run("a non-originating waiter never issues", func(t *testing.T) {
		f.advance(t)
		leagueDo(t, f.service, f.actor, app.Command{Kind: "ENEMY", Enemy: f.enemy.PlayerID})
		cmd := f.command()
		if _, err := f.withWorker(t0063RetryableWorker{}).Execute(ctx, f.actor, cmd, op()); !errors.Is(err, cd.ErrResolverRetryable) {
			t.Fatalf("retryable admission: %v", err)
		}
		attemptID := t0098FightingAttempt(t, f.pool, f.actor.PlayerID)
		other := t0096SecondContext(t, f.pool, f.actor)
		worker := &t0066CountingWorker{corpus: t0066ReadAttempt(t, f.pool, attemptID).RulesCorpusID, report: []byte("{}")}
		carried := f.withWorker(worker)
		reply := t0098Settle(t, carried, f.header(), other, cmd)
		if t0069JobCount(t, f.pool, attemptID) != 0 {
			t.Fatal("a non-originating waiter received a job")
		}
		if worker.calls != 1 {
			t.Fatalf("non-originating waiter dispatched %d workers, want one server run", worker.calls)
		}
		if len(reply.Report) == 0 {
			t.Fatal("non-originating waiter answered no server report")
		}
		resolved := t0066ReadAttempt(t, f.pool, attemptID)
		if resolved.State != cd.Terminal {
			t.Fatalf("non-originating settlement left the attempt %s", resolved.State)
		}
		stored, _, err := (combatstore.Store{}).ReadResolutionTx(ctx, f.pool, resolved.ResolutionHash)
		if err != nil || stored.Producer != cd.ProducerServerWorkerV1 || stored.StreamPolicy != cd.ClientEntropyPolicyVersion {
			t.Fatalf("non-originating resolution %+v err=%v", stored, err)
		}
	})
}

// TestT0098LeagueClientBattleRolloverNative is the design's rollover case and
// Sol T53 A-265: a job issued in the old season, uploaded after the rollover,
// still settles the original Match; the terminal is CLOSED (LEAGUE_VOID), the
// new season receives no points, and the stock client receives a refusal rather
// than a battle it can never finish.
func TestT0098LeagueClientBattleRolloverNative(t *testing.T) {
	f := newT0098League(t)
	t0098ClientRoute(t, f.pool)
	f.selectEnemy(t)
	cmd := f.command()
	season := f.catalog.SeasonAt(t0098Clock(t, f))
	deferred := t0098Issue(t, f.service, f.header(), f.actor, cmd, op())
	job := deferred.Jobs[0]
	issued := t0098Match(t, f.service, f.pool, job.AttemptID)
	if issued.Season != season.Number || issued.Status != "FIGHTING" {
		t.Fatalf("issued match season %d status %s, want season %d FIGHTING", issued.Season, issued.Status, season.Number)
	}
	if defender := t0098Player(t, f.service, f.pool, f.enemy.PlayerID); defender.ProtectedBy != issued.ID {
		t.Fatalf("the defender is not protected by the pending match: %+v", defender.ProtectedBy)
	}

	// The rollover runs inside the next request; the upload from the issued job
	// arrives after it and is still accepted under the original Match.
	f.clock.Set(f.catalog.SeasonNumbered(issued.Season).NextAt)
	uploaded := t0069UploadFromResolver(t, f.pool, job, false)
	if state, err := f.driver.UploadClientResult(f.header(), f.actor, f.actor.ContextID.UUID(), uploaded); err != nil || state != appcombat.ClientUploadStored {
		t.Fatalf("upload after rollover state=%q err=%v", state, err)
	}

	if _, err := f.service.Execute(f.header(), f.actor, cmd, op()); !errors.Is(err, d.ErrClosed) {
		t.Fatalf("an old-season match must answer its closed terminal, got %v", err)
	}
	closed := t0098Match(t, f.service, f.pool, job.AttemptID)
	if closed.ID != issued.ID || closed.Attempt != issued.Attempt || closed.Status != "CLOSED" {
		t.Fatalf("the rollover did not settle under the original match: %+v", closed)
	}
	if player := t0098Player(t, f.service, f.pool, f.actor.PlayerID); player.Season != issued.Season+1 || player.Points != f.catalog.InitialPoints || player.Fights != 0 {
		t.Fatalf("old-season points reached the new season: season %d points %d fights %d", player.Season, player.Points, player.Fights)
	}
	resolved := t0066ReadAttempt(t, f.pool, job.AttemptID)
	if resolved.State != cd.Terminal || resolved.TerminalKind != "LEAGUE_VOID" {
		t.Fatalf("void terminal %s/%s", resolved.State, resolved.TerminalKind)
	}
	if matches := leagueScalar(t, f.pool, "SELECT count(*) FROM league_matches WHERE attacker=$1", int64(f.actor.PlayerID)); matches != 1 {
		t.Fatalf("the rollover re-pinned a match: %d rows", matches)
	}

	// The stock client's delivered terminal is the refusal (HTTP 409), never a
	// 200 battle with no report_key (which would make it re-send for ever).
	dispatcher := stockruntime.LeagueDispatcher{Authority: leagueMIDAuthority{f.actor}, Service: f.service}
	response := leagueMID(dispatcher, f.actor, 2802, map[string]any{"enemy_id": int64(f.enemy.PlayerID), "formation": strconv.FormatInt(f.hero, 10)})
	if response.HTTPStatus != 409 {
		t.Fatalf("MID 2802 for a voided match answered %d %#v", response.HTTPStatus, response.Body)
	}
}

// TestT0098LeagueClientBattleRestDaysNative proves the pending resume happens
// before fresh admission and before the season-open refusal: between the season
// close and the rollover the same FIGHT still reaches finish, re-delivers the
// issued job, and then settles the original match as CLOSED.
func TestT0098LeagueClientBattleRestDaysNative(t *testing.T) {
	f := newT0098League(t)
	t0098ClientRoute(t, f.pool)
	f.selectEnemy(t)
	cmd := f.command()
	deferred := t0098Issue(t, f.service, f.header(), f.actor, cmd, op())
	job := deferred.Jobs[0]
	issued := t0098Match(t, f.service, f.pool, job.AttemptID)
	f.clock.Set(f.catalog.SeasonNumbered(issued.Season).ClosesAt.Add(time.Second))

	redelivered := t0098Issue(t, f.service, f.header(), f.actor, cmd, op())
	if redelivered.Jobs[0] != job {
		t.Fatalf("the rest-day re-send re-delivered %+v", redelivered.Jobs[0])
	}
	uploaded := t0069UploadFromResolver(t, f.pool, job, false)
	if state, err := f.driver.UploadClientResult(f.header(), f.actor, f.actor.ContextID.UUID(), uploaded); err != nil || state != appcombat.ClientUploadStored {
		t.Fatalf("rest-day upload state=%q err=%v", state, err)
	}
	if _, err := f.service.Execute(f.header(), f.actor, cmd, op()); !errors.Is(err, d.ErrClosed) {
		t.Fatalf("a closed-season match must answer its closed terminal, got %v", err)
	}
	if closed := t0098Match(t, f.service, f.pool, job.AttemptID); closed.Status != "CLOSED" {
		t.Fatalf("rest-day terminal %s", closed.Status)
	}
}

func t0098Clock(t *testing.T, f *t0098League) time.Time {
	t.Helper()
	at, err := f.clock.Now(ctx)
	if err != nil {
		t.Fatal(err)
	}
	return at
}

// TestT0098LeagueActiveMatchProtectionNative is Sol T53 A-265 c: the defender's
// protection is a durable fact tied to the unfinished match, not only the timed
// window, and it ends with the terminal - including the SERVER fallback at the
// job deadline.
func TestT0098LeagueActiveMatchProtectionNative(t *testing.T) {
	f := newT0098League(t)
	third, thirdHero := leaguePlayer(t, f.pool, rankingServer(t, f.pool), 100)
	leagueDo(t, f.service, third, app.Command{Kind: "INFO"})
	leagueDo(t, f.service, third, app.Command{Kind: "DEFENSE", Lineup: d.Lineup{Heroes: []int64{thirdHero}}})
	challenge := func() error {
		leagueDo(t, f.service, third, app.Command{Kind: "ENEMY", Enemy: f.enemy.PlayerID})
		_, err := f.service.Execute(ctx, third, app.Command{Kind: "FIGHT", Enemy: f.enemy.PlayerID, Lineup: d.Lineup{Heroes: []int64{thirdHero}}}, op())
		return err
	}

	t.Run("the durable fence outlives the timed window", func(t *testing.T) {
		t0098ServerRoute(t, f.pool)
		f.selectEnemy(t)
		if _, err := f.withWorker(t0063RetryableWorker{}).Execute(ctx, f.actor, f.command(), op()); !errors.Is(err, cd.ErrResolverRetryable) {
			t.Fatalf("retryable admission: %v", err)
		}
		// Age the timed window away and clear ProtectedBy, as a rollover does.
		ageDefenderProtection(t, f.pool, f.enemy.PlayerID)
		if err := challenge(); !errors.Is(err, d.ErrRefused) {
			t.Fatalf("a third player attacked a defender with a pending match: %v", err)
		}
		if reply := t0098Settle(t, f.service, ctx, f.actor, f.command()); len(reply.Report) == 0 {
			t.Fatal("the pending match did not settle")
		}
		if err := challenge(); err != nil {
			t.Fatalf("after the terminal the defender stayed protected: %v", err)
		}
	})

	t.Run("the fence holds through the server fallback at the job deadline", func(t *testing.T) {
		f.advance(t)
		t0098ClientRoute(t, f.pool)
		f.selectEnemy(t)
		deferred := t0098Issue(t, f.service, f.header(), f.actor, f.command(), op())
		ageDefenderProtection(t, f.pool, f.enemy.PlayerID)
		if err := challenge(); !errors.Is(err, d.ErrRefused) {
			t.Fatalf("an issued job left the defender open: %v", err)
		}
		exec(t, f.pool, "UPDATE combat_client_jobs SET issued_at=clock_timestamp()-interval '2 minutes',deadline=clock_timestamp()-interval '1 second' WHERE attempt_id=$1", deferred.Jobs[0].AttemptID.String())
		if reply := t0098Settle(t, f.service, f.header(), f.actor, f.command()); len(reply.Report) == 0 {
			t.Fatal("the deadline fallback did not settle")
		}
		if saved := t0066Job(t, f.pool, deferred.Jobs[0].AttemptID); saved.State != cd.ClientJobExpired || saved.Fallback != cd.ClientBattleFallbackServer {
			t.Fatalf("expired job %+v", saved)
		}
		if err := challenge(); err != nil {
			t.Fatalf("the fallback terminal left the defender protected: %v", err)
		}
	})
}

// TestT0098LeagueRemainingLifetimeNative is Sol T53 A-265 d: the issue gate
// measures the job window against the attempt's remaining lifetime, not only
// against ResultSeconds. A league attempt whose result deadline is already
// inside the job window refuses the job through the same seam the FIGHT request
// uses, and resolves on the server.
func TestT0098LeagueRemainingLifetimeNative(t *testing.T) {
	f := newT0098League(t)
	t0098ClientRoute(t, f.pool)
	if window := cd.ClientJobWindow(cd.MaxJobDeadlineSeconds); window >= time.Duration(d.ResultSeconds)*time.Second {
		t.Fatalf("job window %s leaves no league result deadline", window)
	}
	f.selectEnemy(t)
	if _, err := f.withWorker(t0063RetryableWorker{}).Execute(ctx, f.actor, f.command(), op()); !errors.Is(err, cd.ErrResolverRetryable) {
		t.Fatalf("retryable admission: %v", err)
	}
	source := t0066ReadAttempt(t, f.pool, t0098FightingAttempt(t, f.pool, f.actor.PlayerID))
	attempt := t0098NearDeadlineAttempt(t, f.pool, f.actor, source)
	decision := appcombat.RequestClientBattle(f.header(), f.actor, cd.ModeChampionsLeague)
	flight, err := f.driver.ResolveDetachedForClientBattle(f.header(), op(), attempt.ID, decision)
	if err != nil {
		t.Fatalf("an attempt inside the job window issued: %v", err)
	}
	<-flight.Done
	if flight.Err != nil {
		t.Fatalf("the refused attempt's server resolve: %v", flight.Err)
	}
	if t0069JobCount(t, f.pool, attempt.ID) != 0 {
		t.Fatal("a job was issued past the attempt's remaining lifetime")
	}
	resolved := t0066ReadAttempt(t, f.pool, attempt.ID)
	if resolved.State != cd.ResolutionReady || resolved.ResolutionHash == "" {
		t.Fatalf("the refused attempt did not resolve: %s", resolved.State)
	}
	stored, _, err := (combatstore.Store{}).ReadResolutionTx(ctx, f.pool, resolved.ResolutionHash)
	if err != nil || stored.Producer != cd.ProducerServerWorkerV1 || stored.StreamPolicy != cd.ClientEntropyPolicyVersion {
		t.Fatalf("remaining-lifetime resolution %+v err=%v", stored, err)
	}
}

// t0098NearDeadlineAttempt stages one ACADEMY_LEAGUE attempt whose result
// deadline is inside the widest job window, over the fixture's own frozen
// snapshot, so only the remaining-lifetime fact differs.
func t0098NearDeadlineAttempt(t *testing.T, p *pg.Pool, actor identity.ActorContext, source cd.Attempt) cd.Attempt {
	t.Helper()
	id := uuid()
	locator := "fight:" + id.String()
	exec(t, p, "INSERT INTO combat_locator_roots(domain_kind,authority_scope,domain_locator)VALUES('ACADEMY_LEAGUE','GLOBAL',$1)", locator)
	exec(t, p, `INSERT INTO combat_attempts(attempt_id,domain_kind,authority_scope,domain_locator,actor_player_id,gameplay_context_id,generation_ref,start_fingerprint,trust_profile_id,trust_profile_version,snapshot_hash,rules_corpus_version,entropy_policy_version,entropy_key_version,resolver_status,state,started_at,result_deadline,state_version,replay_response)
VALUES($1,'ACADEMY_LEAGUE','GLOBAL',$2,$3,$4,$5,$6,$7,$8,$9,$10,'MRG32K3A_CLIENT_V1',$11,'PENDING','STAGED',clock_timestamp(),clock_timestamp()+interval '30 seconds',1,'STORED_REPORT')`,
		id.String(), locator, int64(actor.PlayerID), actor.ContextID.UUID().String(), source.GenerationRef,
		source.StartFingerprint, source.TrustProfile.ID, source.TrustProfile.Version, source.SnapshotHash,
		source.RulesCorpusID, source.EntropyKeyVersion)
	return t0066ReadAttempt(t, p, id)
}

func t0098SettledAttempt(t *testing.T, p *pg.Pool, pid identity.PlayerID) ids.UUID {
	t.Helper()
	var raw string
	if err := p.Raw().QueryRow(ctx, "SELECT attempt_id::text FROM league_matches WHERE attacker=$1 AND payload->>'Status'='SETTLED' ORDER BY wire_id DESC LIMIT 1", int64(pid)).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	id, err := ids.ParseUUID(raw)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

// newT0098LeaguePast is the same fixture in numbered season 1, so the fight's
// ResultDeadline (ResultSeconds after the admission) is already spent.
func newT0098LeaguePast(t *testing.T) *t0098League {
	t.Helper()
	p := pool(t)
	leagueReset(t, p)
	cat := leagueCatalog(t, p)
	at := cat.SeasonNumbered(1).OpensAt.Add(10 * time.Hour)
	clock := &leagueClock{at: at}
	service := leagueService(t, p, clock)
	a, ha := leaguePlayer(t, p, rankingServer(t, p), 100)
	b, hb := leaguePlayer(t, p, rankingServer(t, p), 100)
	for _, pid := range []identity.PlayerID{a.PlayerID, b.PlayerID} {
		exec(t, p, "UPDATE player_function_eligibility SET eligible_at=$2 WHERE player_id=$1", int64(pid), at.Add(-time.Hour))
	}
	for _, x := range []struct {
		a identity.ActorContext
		h int64
	}{{a, ha}, {b, hb}} {
		leagueDo(t, service, x.a, app.Command{Kind: "INFO"})
		leagueDo(t, service, x.a, app.Command{Kind: "DEFENSE", Lineup: d.Lineup{Heroes: []int64{x.h}}})
	}
	return newT0098LeagueFrom(t, p, service, clock, cat, a, b, ha)
}

// TestT0098LeagueLegacyAttemptNative is section 4's pre-flag cutover: an attempt
// admitted before the CHAMPIONS_LEAGUE flag keeps its ServerReport trust and
// legacy stream, is refused every job, and settles on its original server path.
func TestT0098LeagueLegacyAttemptNative(t *testing.T) {
	f := newT0098League(t)
	t0098ClientRoute(t, f.pool)
	legacy := f.driver
	legacy.Modes = func(key cd.ModeKey) (cd.ModeRegistration, bool) {
		registration, found := cd.LookupMode(key)
		if found && key == cd.ModeChampionsLeague {
			registration.ClientCapable = false
		}
		return registration, found
	}
	legacy.Worker = t0063RetryableWorker{}
	preflag := f.service
	preflag.Combat = legacy
	leagueDo(t, preflag, f.actor, app.Command{Kind: "ENEMY", Enemy: f.enemy.PlayerID})
	if _, err := preflag.Execute(ctx, f.actor, f.command(), op()); !errors.Is(err, cd.ErrResolverRetryable) {
		t.Fatalf("pre-flag admission: %v", err)
	}
	attempt := t0066ReadAttempt(t, f.pool, t0098FightingAttempt(t, f.pool, f.actor.PlayerID))
	snapshot, _ := t0069Snapshot(t, f.pool, attempt)
	if attempt.TrustProfile != cd.ServerReport || snapshot.EntropyPolicy != cd.EntropyPolicyVersion {
		t.Fatalf("legacy attempt trust=%s policy=%s", attempt.TrustProfile.ID, snapshot.EntropyPolicy)
	}
	reply := t0098Settle(t, f.service, f.header(), f.actor, f.command())
	if len(reply.Report) == 0 {
		t.Fatal("the legacy attempt did not settle on the server")
	}
	if t0069JobCount(t, f.pool, attempt.ID) != 0 {
		t.Fatal("a legacy attempt received a client job")
	}
	resolved := t0066ReadAttempt(t, f.pool, attempt.ID)
	stored, _, err := (combatstore.Store{}).ReadResolutionTx(ctx, f.pool, resolved.ResolutionHash)
	if err != nil || stored.Producer != cd.ProducerServerWorkerV1 || stored.EvidenceVersion != cd.ResolutionEvidenceV1 ||
		stored.StreamPolicy != cd.EntropyPolicyVersion {
		t.Fatalf("legacy resolution %+v err=%v", stored, err)
	}
}
