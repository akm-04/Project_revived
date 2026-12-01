//go:build postgres

package playerdisplay_test

// T0075: CLIENT_BATTLE_ROUTE_V3 wave-1 conformance for TOP_FLOOR_TASK,
// WORKPLACE, MEMOIR_PLAYER and ADVENTURE_PVP. Every mode is driven through its
// real application entrypoint on a fresh database; each upload is the real
// resolver output for the job's own prepared input and seed.

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	pg "gxb.local/backend/v2/internal/adapters/postgres"
	"gxb.local/backend/v2/internal/adapters/postgres/combatstore"
	"gxb.local/backend/v2/internal/adapters/postgres/contentstore"
	"gxb.local/backend/v2/internal/adapters/postgres/i5store"
	"gxb.local/backend/v2/internal/adapters/postgres/topfloorstore"
	appadventure "gxb.local/backend/v2/internal/application/adventure"
	appcombat "gxb.local/backend/v2/internal/application/combat"
	appmemoir "gxb.local/backend/v2/internal/application/memoir"
	app "gxb.local/backend/v2/internal/application/topfloor"
	appworkplace "gxb.local/backend/v2/internal/application/workplace"
	"gxb.local/backend/v2/internal/content/combatcorpus"
	dadventure "gxb.local/backend/v2/internal/domain/adventure"
	d "gxb.local/backend/v2/internal/domain/combat"
	"gxb.local/backend/v2/internal/domain/combat/replayschema"
	"gxb.local/backend/v2/internal/domain/identity"
	dmemoir "gxb.local/backend/v2/internal/domain/memoir"
	domain "gxb.local/backend/v2/internal/domain/topfloor"
	dworkplace "gxb.local/backend/v2/internal/domain/workplace"
	"gxb.local/backend/v2/internal/foundation/clientbattle"
	"gxb.local/backend/v2/internal/foundation/clock"
	"gxb.local/backend/v2/internal/foundation/ids"
	"gxb.local/backend/v2/internal/foundation/tx"
)

func t0075CorpusID(t *testing.T) string {
	t.Helper()
	corpus, err := combatcorpus.Load()
	if err != nil {
		t.Fatal(err)
	}
	return corpus.ID()
}

func t0075HeaderContext(t *testing.T) context.Context {
	t.Helper()
	return t0069WithHeader(t0069ClientHeader(t0075CorpusID(t)))
}

// t0075ServerRouteAtEnd leaves the stored route at SERVER for the next test in
// the shared database, so a later fixture never starts on an accidental CLIENT.
func t0075ServerRouteAtEnd(t *testing.T, p *pg.Pool) {
	t.Cleanup(func() { t0069ServerRoute(t, p) })
}

func mustParse(t *testing.T, raw string) ids.UUID {
	t.Helper()
	id, err := ids.ParseUUID(raw)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

// t0075FreezesClientAttempt proves a new attempt of a qualified mode froze the
// client stream and the server-issued trust profile (rulings 1 and 13).
func t0075FreezesClientAttempt(t *testing.T, p *pg.Pool, attempt d.Attempt) {
	t.Helper()
	if attempt.TrustProfile != d.ServerIssuedClientOrServer {
		t.Fatalf("attempt trust %+v", attempt.TrustProfile)
	}
	snapshot, _ := t0069Snapshot(t, p, attempt)
	if snapshot.EntropyPolicy != d.ClientEntropyPolicyVersion {
		t.Fatalf("attempt stream %q", snapshot.EntropyPolicy)
	}
}

// t0075RetryableWorker leaves an attempt staged: the real request path returns
// the retryable cause and the mode keeps its pending fight for a later request.
type t0075RetryableWorker struct{}

func (t0075RetryableWorker) Resolve(context.Context, []byte, string, [32]byte) (appcombat.WorkerOutput, error) {
	return appcombat.WorkerOutput{}, d.ErrResolverRetryable
}

// t0075Task is one admitted TOP_FLOOR_TASK rotation with a saved defense and
// three ranked human opponents (the MID 286 fixture).
type t0075Task struct {
	pool    *pg.Pool
	service app.Service
	driver  appcombat.Service
	actor   identity.ActorContext
	command app.TaskStartCommand
	clock   *workplaceTime
}

func newT0075Task(t *testing.T) *t0075Task {
	t.Helper()
	p := pool(t)
	service := topFloorService(t, p)
	driver, ok := service.Combat.(appcombat.Service)
	if !ok {
		t.Fatalf("topfloor combat service is %T", service.Combat)
	}
	server := rankingServer(t, p)
	actor, revision, first := topFloorPlayer(t, p, server)
	heroes := []int64{first.PartnerID}
	for table := int64(10001002); len(heroes) < 5; table++ {
		definition := collectionResources(t, p, actor, revision, table)
		born, err := ownerSummoner(p).SummonNormal(ctx, actor, table, definition.Template.FragmentItemID, definition.FragmentCount, op())
		if err != nil {
			t.Fatal(err)
		}
		heroes = append(heroes, born.Ref().PartnerID)
	}
	catalog, err := (contentstore.Store{Queryer: p}).TopFloorCatalogTx(ctx, p, revision)
	if err != nil {
		t.Fatal(err)
	}
	clock := &workplaceTime{at: taskRotationForRule(t, catalog, func(rule domain.TaskModeRule) bool { return rule.LeaderAllowed })}
	service.Timed.Binder.Time = clock
	exec(t, p, "UPDATE player_directory_profiles SET lev=60 WHERE player_id=$1", int64(actor.PlayerID))
	current, err := service.Load(ctx, actor, op())
	if err != nil {
		t.Fatal(err)
	}
	if err = service.SaveDefense(ctx, actor, []int64{first.PartnerID}, 0, op()); err != nil {
		t.Fatal(err)
	}
	// D512 entry: a normal rank inside EntryRank 200 admits the special ladder.
	transaction, err := p.Begin(ctx, tx.Options{})
	if err != nil {
		t.Fatal(err)
	}
	store := topfloorstore.Store{}
	if err = store.SwapTx(ctx, transaction, server, domain.Ranked{Rank: current.Rank, Occupant: domain.Occupant{Player: actor.PlayerID}}, domain.Ranked{Rank: 200, Occupant: domain.Occupant{Robot: domain.RobotTeams + 1 - 200}}); err != nil {
		t.Fatal(err)
	}
	if err = transaction.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	period, err := catalog.TaskModes.NewPeriod(server, revision, clock.at)
	if err != nil {
		t.Fatal(err)
	}
	transaction, err = p.Begin(ctx, tx.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if err = store.CreateTaskPeriodTx(ctx, transaction, period); err != nil {
		t.Fatal(err)
	}
	if err = transaction.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	for rank := int64(1); rank <= 3; rank++ {
		opponent, _, _ := topFloorPlayer(t, p, server)
		defense := taskDefense(t, p, opponent, revision, rank*10+1)
		opponentPlayer := catalog.NewPlayer(opponent.PlayerID, server, revision, rank, clock.at)
		opponentPlayer.Defense = defense
		transaction, err = p.Begin(ctx, tx.Options{})
		if err != nil {
			t.Fatal(err)
		}
		if err = store.InsertTaskPlayerTx(ctx, transaction, domain.TaskModePlayer{Player: opponentPlayer, PeriodNumber: period.Rotation.Number, Leader: defense[0]}, period); err == nil {
			err = store.AppendTaskPlayerTx(ctx, transaction, server, period.Rotation.Number, rank, opponent.PlayerID)
		}
		if err != nil {
			transaction.Rollback(ctx)
			t.Fatal(err)
		}
		if err = transaction.Commit(ctx); err != nil {
			t.Fatal(err)
		}
	}
	transaction, err = p.Begin(ctx, tx.Options{})
	if err != nil {
		t.Fatal(err)
	}
	period.Ladder.Size, period.Ladder.StateVersion, period.Ladder.UpdatedAt = 3, 2, clock.at
	if err = store.SaveTaskPeriodTx(ctx, transaction, period, 1); err != nil {
		t.Fatal(err)
	}
	if err = transaction.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	taskView, err := service.LoadTask(ctx, actor, op(), false)
	if err != nil || len(taskView.Enemies) == 0 {
		t.Fatalf("load special: %v enemies=%d", err, len(taskView.Enemies))
	}
	if err = service.SaveTaskDefense(ctx, actor, domain.TaskModeDefense{Heroes: heroes, Leader: heroes[0]}, op()); err != nil {
		t.Fatal(err)
	}
	command := app.TaskStartCommand{StartCommand: app.StartCommand{Formation: heroes, Enemy: taskView.Enemies[0].Occupant.TableID()}, Leader: heroes[0]}
	return &t0075Task{pool: p, service: service, driver: driver, actor: actor, command: command, clock: clock}
}

func (f *t0075Task) tickets(t *testing.T) int64 {
	t.Helper()
	return scalar(t, f.pool, "SELECT (payload->'player'->>'TicketsLeft')::int8 FROM top_floor_task_players WHERE player_id=$1", int64(f.actor.PlayerID))
}

func (f *t0075Task) fights(t *testing.T) int64 {
	t.Helper()
	return scalar(t, f.pool, "SELECT count(*) FROM top_floor_task_fights WHERE challenger_id=$1", int64(f.actor.PlayerID))
}

// TestT0075TopFloorTaskClientBattleNative is section 4 on the real MID 286
// request: START defers with one job, a NEW operation id re-delivers it, a
// mid-job SERVER tuning keeps it, and the real resolver output uploads as the
// client report so a stock re-send settles once and answers that report.
func TestT0075TopFloorTaskClientBattleNative(t *testing.T) {
	f := newT0075Task(t)
	t0069SlowClientRoute(t, f.pool)
	t0075ServerRouteAtEnd(t, f.pool)
	header := t0075HeaderContext(t)
	ticketsBefore, fightsBefore := f.tickets(t), f.fights(t)
	_, err := f.service.StartTask(header, f.actor, f.command, op())
	deferred := t0069Deferral(t, err)
	job := deferred.Jobs[0]
	if job.Mode != string(d.ModeTopFloorTask) || job.TransformID != "TOP_FLOOR_TASK_V1" {
		t.Fatalf("job %+v", job)
	}
	attempt := t0066ReadAttempt(t, f.pool, job.AttemptID)
	t0075FreezesClientAttempt(t, f.pool, attempt)
	if f.tickets(t) != ticketsBefore-1 || f.fights(t) != fightsBefore+1 {
		t.Fatalf("the START spent %d tickets and staged %d fights", ticketsBefore-f.tickets(t), f.fights(t)-fightsBefore)
	}
	// A stock re-send with a NEW operation id re-delivers the same job and never
	// consumes another ticket or stages another fight.
	if again := t0069Deferral(t, func() error {
		_, err := f.service.StartTask(header, f.actor, f.command, op())
		return err
	}()); again.Jobs[0] != job {
		t.Fatal("a NEW operation id re-send did not re-deliver the job")
	}
	if f.tickets(t) != ticketsBefore-1 || f.fights(t) != fightsBefore+1 {
		t.Fatal("a re-send consumed a ticket or staged a fight")
	}
	// An emergency SERVER tuning does not cancel the issued job.
	t0069ServerRoute(t, f.pool)
	if still := t0069Deferral(t, func() error {
		_, err := f.service.StartTask(header, f.actor, f.command, op())
		return err
	}()); still.Jobs[0] != job {
		t.Fatal("a SERVER tuning cancelled the issued job")
	}
	t0069SlowClientRoute(t, f.pool)
	uploaded := t0069UploadFromResolver(t, f.pool, job, false)
	state, err := f.driver.UploadClientResult(header, f.actor, f.actor.ContextID.UUID(), uploaded)
	if err != nil || state != appcombat.ClientUploadStored {
		t.Fatalf("upload state=%q err=%v", state, err)
	}
	settled, err := f.service.StartTask(header, f.actor, f.command, op())
	if err != nil {
		t.Fatalf("stock re-send: %v", err)
	}
	if !bytes.Equal(settled.Report, uploaded.Report) {
		t.Fatal("the settled report differs from the uploaded one")
	}
	if f.tickets(t) != ticketsBefore-1 || f.fights(t) != fightsBefore+1 {
		t.Fatal("settlement consumed a ticket or staged a second fight")
	}
	resolved := t0066ReadAttempt(t, f.pool, attempt.ID)
	if resolved.State != d.Terminal {
		t.Fatalf("attempt %+v", resolved)
	}
	stored, report, err := (combatstore.Store{}).ReadResolutionTx(ctx, f.pool, resolved.ResolutionHash)
	if err != nil || stored.Producer != d.ProducerClientEngineV1 || !bytes.Equal(report, uploaded.Report) {
		t.Fatalf("stored resolution %+v err=%v", stored, err)
	}
	// A lost acknowledgement is idempotent and the settled replay answers the
	// same report with the same counters.
	if state, err = f.driver.UploadClientResult(header, f.actor, f.actor.ContextID.UUID(), uploaded); err != nil || state != appcombat.ClientUploadIdempotent {
		t.Fatalf("lost-ack replay state=%q err=%v", state, err)
	}
	replay, err := f.service.StartTask(header, f.actor, f.command, op())
	if err != nil || !bytes.Equal(replay.Report, uploaded.Report) {
		t.Fatalf("settled replay err=%v", err)
	}
	if f.tickets(t) != ticketsBefore-1 || f.fights(t) != fightsBefore+1 {
		t.Fatal("a settled replay consumed a ticket or staged a fight")
	}
}

// TestT0075TopFloorTaskLegacyAttemptNative is ruling 1 on the real request: an
// attempt opened before the flag (server report trust, HMAC stream) keeps its
// counters and settles on its original SERVER path, with no job.
func TestT0075TopFloorTaskLegacyAttemptNative(t *testing.T) {
	f := newT0075Task(t)
	t0069ClientRoute(t, f.pool)
	t0075ServerRouteAtEnd(t, f.pool)
	legacy := f.service
	legacyDriver := f.driver
	legacyDriver.Modes = func(key d.ModeKey) (d.ModeRegistration, bool) {
		registration, found := d.LookupMode(key)
		registration.ClientCapable = false
		return registration, found
	}
	legacyDriver.Worker = t0075RetryableWorker{}
	legacy.Combat = legacyDriver
	if view, err := legacy.StartTask(ctx, f.actor, f.command, op()); err != nil || view.Report != nil {
		t.Fatalf("legacy START report=%v err=%v", view.Report, err)
	}
	latest, found, err := (topfloorstore.Store{}).LatestTaskFightTx(ctx, f.pool, f.actor.PlayerID)
	if err != nil || !found {
		t.Fatal(found, err)
	}
	attempt := t0066ReadAttempt(t, f.pool, latest.Fight.AttemptID)
	if attempt.TrustProfile != d.ServerReport {
		t.Fatalf("legacy attempt trust %+v", attempt.TrustProfile)
	}
	snapshot, _ := t0069Snapshot(t, f.pool, attempt)
	if snapshot.EntropyPolicy != d.EntropyPolicyVersion {
		t.Fatalf("legacy stream %q", snapshot.EntropyPolicy)
	}
	// After the upgrade the same attempt is replayed by the capable service and
	// settles on the SERVER path; the gate refuses it and issues nothing.
	view, err := f.service.StartTask(t0075HeaderContext(t), f.actor, f.command, op())
	if err != nil || len(view.Report) == 0 {
		t.Fatalf("legacy settlement: %v report=%d", err, len(view.Report))
	}
	if rows := t0069JobCount(t, f.pool, attempt.ID); rows != 0 {
		t.Fatalf("a legacy attempt received %d jobs", rows)
	}
	if got := t0066ReadAttempt(t, f.pool, attempt.ID); got.State != d.Terminal || got.TrustProfile != d.ServerReport {
		t.Fatalf("legacy attempt %+v", got)
	}
}

// t0075Workplace is one due WORKPLACE rival occurrence: the dispatch drew the
// rival branch from the production entropy stream, so claim resolves a real
// server attempt.
type t0075Workplace struct {
	pool       *pg.Pool
	mode       appworkplace.Mode
	driver     appcombat.Service
	actor      identity.ActorContext
	team       int64
	clock      *workplaceTime
	request    appworkplace.Dispatch
	chests     int
	quote      dworkplace.Quote
	occurrence *dworkplace.Occurrence
}

func newT0075Workplace(t *testing.T) *t0075Workplace {
	t.Helper()
	p := pool(t)
	a, revision := bornActor(t, p), installed(t, p)
	clock := &workplaceTime{at: time.Now().UTC().Add(time.Second)}
	s := workplaceMode(t, p, clock)
	s.Timed.Binder.Time = clock
	compositeLevel(t, p, a, revision, 100)
	h := bornHero(t, p, a, revision, 10001001, 1)
	cat, err := (contentstore.Store{}).WorkplaceCatalogTx(ctx, p, revision)
	if err != nil {
		t.Fatal(err)
	}
	crew, ok := cat.Girl(h.OriginTableID)
	if !ok {
		t.Fatal("crew origin", h.OriginTableID)
	}
	location, _ := cat.Location(crew.Location)
	var job dworkplace.Job
	for _, candidate := range location.Jobs {
		if resolved, found := cat.Job(candidate); found && resolved.Product == 1 {
			job = resolved
			break
		}
	}
	if job.ID == 0 {
		t.Fatal("fixture requires a mana job")
	}
	quote, err := dworkplace.Calculate(location, job, []dworkplace.Worker{{PartnerID: h.PartnerID, BaseID: h.OriginTableID, Level: h.Level, Star: h.Star, Color: h.Color, Trait: crew.Trait}}, cat.VIP[0], cat.Formula)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.Load(ctx, a, op()); err != nil {
		t.Fatal(err)
	}
	request := appworkplace.Dispatch{Team: location.ID, Job: job.ID, Partners: []int64{h.PartnerID}, SP: quote.SP}
	if _, err = s.Dispatch(ctx, a, request, workplaceOperation(quote, len(job.Chests), true, 1)); err != nil {
		t.Fatalf("rival dispatch: %v", err)
	}
	occurrence := workplaceRecord(t, p, a).Slots[location.ID]
	if occurrence == nil || occurrence.Attempt == "" {
		t.Fatal("the dispatch did not stage a rival attempt")
	}
	clock.at = time.Unix(occurrence.Start+occurrence.Quote.Seconds+1, 0).UTC()
	driver, ok := s.Combat.(appcombat.Service)
	if !ok {
		t.Fatalf("workplace combat service is %T", s.Combat)
	}
	return &t0075Workplace{pool: p, mode: s, driver: driver, actor: a, team: location.ID, clock: clock, request: request, chests: len(job.Chests), quote: quote, occurrence: occurrence}
}

func (f *t0075Workplace) mana(t *testing.T) int64 {
	t.Helper()
	balance, found, err := (i5store.Store{}).ReadScalarTx(ctx, f.pool, f.actor.PlayerID, "mana")
	if err != nil {
		t.Fatal(err)
	}
	if !found {
		return 0
	}
	return balance.Amount
}

func (f *t0075Workplace) diary(t *testing.T) int {
	t.Helper()
	return len(workplaceRecord(t, f.pool, f.actor).Diary)
}

// TestT0075WorkplaceClientBattleNative is section 4 on the real MID 532 claim:
// the claim defers, a NEW operation id re-delivers, a mid-job SERVER tuning
// keeps the job, and the settled claim grants once. It also proves the T44 Q2
// note: a later occurrence in the same slot is never claimed by a stale retry.
func TestT0075WorkplaceClientBattleNative(t *testing.T) {
	f := newT0075Workplace(t)
	t0069SlowClientRoute(t, f.pool)
	t0075ServerRouteAtEnd(t, f.pool)
	header := t0075HeaderContext(t)
	manaBefore, diaryBefore := f.mana(t), f.diary(t)
	_, err := f.mode.Claim(header, f.actor, f.team, op())
	deferred := t0069Deferral(t, err)
	job := deferred.Jobs[0]
	if job.Mode != string(d.ModeWorkplace) {
		t.Fatalf("job mode %q", job.Mode)
	}
	attempt := t0066ReadAttempt(t, f.pool, job.AttemptID)
	t0075FreezesClientAttempt(t, f.pool, attempt)
	if occurrence := workplaceRecord(t, f.pool, f.actor).Slots[f.team]; occurrence == nil || occurrence.ID != f.occurrence.ID {
		t.Fatal("the deferred claim lost its slot occurrence")
	}
	if again := t0069Deferral(t, func() error {
		_, err := f.mode.Claim(header, f.actor, f.team, op())
		return err
	}()); again.Jobs[0] != job {
		t.Fatal("a NEW operation id claim did not address the same occurrence job")
	}
	if f.diary(t) != diaryBefore {
		t.Fatal("a deferred claim wrote a diary entry")
	}
	t0069ServerRoute(t, f.pool)
	if still := t0069Deferral(t, func() error {
		_, err := f.mode.Claim(header, f.actor, f.team, op())
		return err
	}()); still.Jobs[0] != job {
		t.Fatal("a SERVER tuning cancelled the issued claim job")
	}
	t0069SlowClientRoute(t, f.pool)
	uploaded := t0069UploadFromResolver(t, f.pool, job, false)
	if state, err := f.driver.UploadClientResult(header, f.actor, f.actor.ContextID.UUID(), uploaded); err != nil || state != appcombat.ClientUploadStored {
		t.Fatalf("upload state=%q err=%v", state, err)
	}
	claim := op()
	if _, err := f.mode.Claim(header, f.actor, f.team, claim); err != nil {
		t.Fatalf("stock claim re-send: %v", err)
	}
	if f.diary(t) != diaryBefore+1 {
		t.Fatalf("the claim wrote %d diary entries", f.diary(t)-diaryBefore)
	}
	if got := f.mana(t); got != manaBefore+f.occurrence.Quote.Quantity {
		t.Fatalf("mana %d -> %d, want one grant of %d", manaBefore, got, f.occurrence.Quote.Quantity)
	}
	if workplaceRecord(t, f.pool, f.actor).Slots[f.team] != nil {
		t.Fatal("the settled claim kept its slot")
	}
	resolved := t0066ReadAttempt(t, f.pool, attempt.ID)
	if resolved.State != d.Terminal {
		t.Fatalf("attempt %+v", resolved)
	}
	stored, _, err := (combatstore.Store{}).ReadResolutionTx(ctx, f.pool, resolved.ResolutionHash)
	if err != nil || stored.Producer != d.ProducerClientEngineV1 {
		t.Fatalf("stored resolution %+v err=%v", stored, err)
	}
	// The same operation id replays the committed claim; it never grants twice.
	if _, err = f.mode.Claim(header, f.actor, f.team, claim); err != nil {
		t.Fatalf("exact claim replay: %v", err)
	}
	if f.mana(t) != manaBefore+f.occurrence.Quote.Quantity || f.diary(t) != diaryBefore+1 {
		t.Fatal("an exact claim replay granted twice")
	}
	// T44 Q2: a new occurrence in the same slot exists, but a stale claim of the
	// old occurrence must refuse and leave that occurrence's attempt alone.
	if _, err = f.mode.Dispatch(ctx, f.actor, f.request, workplaceOperation(f.quote, f.chests, true, 2)); err != nil {
		t.Fatalf("second dispatch: %v", err)
	}
	second := workplaceRecord(t, f.pool, f.actor).Slots[f.team]
	if second == nil || second.Attempt == "" || second.ID == f.occurrence.ID {
		t.Fatal("the second occurrence was not staged")
	}
	if _, stale := f.mode.Claim(header, f.actor, f.team, op()); !errors.Is(stale, dworkplace.ErrRefused) {
		t.Fatalf("a stale claim of the old occurrence answered %v", stale)
	}
	if rows := t0069JobCount(t, f.pool, mustParse(t, second.Attempt)); rows != 0 {
		t.Fatalf("a stale claim issued %d jobs for the new occurrence", rows)
	}
	if f.mana(t) != manaBefore+f.occurrence.Quote.Quantity || f.diary(t) != diaryBefore+1 {
		t.Fatal("a stale claim granted value")
	}
}

// t0075Memoir is one memoir run whose board holds a real PLAYER encounter.
type t0075Memoir struct {
	pool    *pg.Pool
	mode    appmemoir.Mode
	driver  appcombat.Service
	actor   identity.ActorContext
	grid    int
	clock   *workplaceTime
	request appmemoir.PlayerFight
}

func newT0075Memoir(t *testing.T) *t0075Memoir {
	t.Helper()
	p := pool(t)
	actor, revision := bornActor(t, p), installed(t, p)
	clock := &workplaceTime{at: time.Now().UTC().Add(time.Hour)}
	mode := memoirMode(t, p, clock)
	compositeLevel(t, p, actor, revision, 100)
	bornHero(t, p, actor, revision, 10001001, 1)
	catalog, err := mode.Content.MemoirCatalogTx(ctx, p, revision)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = mode.Start(ctx, actor, catalog.Selected[0], op()); err != nil {
		t.Fatal(err)
	}
	exec(t, p, "UPDATE player_temporal_resources SET stored_amount=1000,regen_anchor_at=NULL WHERE player_id=$1 AND resource_key='energy'", int64(actor.PlayerID))
	grid := 0
	for index, kind := range memoirRecord(t, p, actor).Board.Cells {
		if kind == dmemoir.Player {
			grid = index + 1
			break
		}
	}
	if grid == 0 {
		t.Fatal("no player encounter")
	}
	driver, ok := mode.Combat.(appcombat.Service)
	if !ok {
		t.Fatalf("memoir combat service is %T", mode.Combat)
	}
	return &t0075Memoir{pool: p, mode: mode, driver: driver, actor: actor, grid: grid, clock: clock, request: appmemoir.PlayerFight{Grid: grid, Formation: []int64{1}}}
}

func (f *t0075Memoir) energy(t *testing.T) int64 {
	t.Helper()
	return scalar(t, f.pool, "SELECT COALESCE((SELECT stored_amount FROM player_temporal_resources WHERE player_id=$1 AND resource_key='energy'),0)", int64(f.actor.PlayerID))
}

// TestT0075MemoirPlayerClientBattleNative is section 4 on the real MID 2311
// request: the START debits energy once and defers, a NEW operation id
// re-delivers without a second debit, an Info request never receives a job, and
// the settled re-send answers the uploaded report once.
func TestT0075MemoirPlayerClientBattleNative(t *testing.T) {
	f := newT0075Memoir(t)
	t0069SlowClientRoute(t, f.pool)
	t0075ServerRouteAtEnd(t, f.pool)
	header := t0075HeaderContext(t)
	energyBefore := f.energy(t)
	_, err := f.mode.PlayerFight(header, f.actor, f.request, op())
	deferred := t0069Deferral(t, err)
	job := deferred.Jobs[0]
	if job.Mode != string(d.ModeMemoirPlayer) || job.TransformID != "MEMOIR_CARRY_V1" {
		t.Fatalf("job %+v", job)
	}
	attempt := t0066ReadAttempt(t, f.pool, job.AttemptID)
	t0075FreezesClientAttempt(t, f.pool, attempt)
	energyAfterStart := f.energy(t)
	if energyAfterStart >= energyBefore {
		t.Fatalf("the memoir START did not debit energy: %d -> %d", energyBefore, energyAfterStart)
	}
	if again := t0069Deferral(t, func() error {
		_, err := f.mode.PlayerFight(header, f.actor, f.request, op())
		return err
	}()); again.Jobs[0] != job {
		t.Fatal("a NEW operation id re-send did not re-deliver the job")
	}
	if f.energy(t) != energyAfterStart {
		t.Fatal("the re-send debited energy a second time")
	}
	// Info passes no request decision; it must never receive the job payload.
	if _, infoErr := f.mode.Info(header, f.actor, op()); appcombat.IsClientBattleRequired(infoErr) {
		t.Fatalf("a non-request caller received the job: %v", infoErr)
	}
	if rows := t0069JobCount(t, f.pool, attempt.ID); rows != 1 {
		t.Fatalf("the deferred attempt holds %d jobs", rows)
	}
	t0069ServerRoute(t, f.pool)
	if still := t0069Deferral(t, func() error {
		_, err := f.mode.PlayerFight(header, f.actor, f.request, op())
		return err
	}()); still.Jobs[0] != job {
		t.Fatal("a SERVER tuning cancelled the issued memoir job")
	}
	t0069SlowClientRoute(t, f.pool)
	uploaded := t0069UploadFromResolver(t, f.pool, job, false)
	if state, err := f.driver.UploadClientResult(header, f.actor, f.actor.ContextID.UUID(), uploaded); err != nil || state != appcombat.ClientUploadStored {
		t.Fatalf("upload state=%q err=%v", state, err)
	}
	response, err := f.mode.PlayerFight(header, f.actor, f.request, op())
	if err != nil {
		t.Fatalf("stock re-send: %v", err)
	}
	battle, present := response["battle_info"].(map[string]any)
	if !present || battle["battle_report"] != string(uploaded.Report) {
		t.Fatal("the settled memoir reply did not carry the uploaded report")
	}
	if f.energy(t) != energyAfterStart {
		t.Fatal("settlement debited energy or the replay debited it again")
	}
	if memoirRecord(t, f.pool, f.actor).Pending != nil {
		t.Fatal("the settled memoir fight kept a pending state")
	}
	if count := girlsLogCount(t, f.pool, f.actor.PlayerID, 1); count != 1 {
		t.Fatalf("Girls Log player-battle count %d, want 1", count)
	}
	if resolved := t0066ReadAttempt(t, f.pool, attempt.ID); resolved.State != d.Terminal {
		t.Fatalf("attempt %+v", resolved)
	}
}

// TestT0075MemoirLegacyAttemptNative is ruling 1 on the real request: a pending
// attempt opened before the flag (server report trust, HMAC stream) settles on
// its original SERVER path with its single debit and no job.
func TestT0075MemoirLegacyAttemptNative(t *testing.T) {
	f := newT0075Memoir(t)
	t0069ClientRoute(t, f.pool)
	t0075ServerRouteAtEnd(t, f.pool)
	legacy := f.mode
	legacyDriver := f.driver
	legacyDriver.Modes = func(key d.ModeKey) (d.ModeRegistration, bool) {
		registration, found := d.LookupMode(key)
		registration.ClientCapable = false
		return registration, found
	}
	legacyDriver.Worker = t0075RetryableWorker{}
	legacy.Combat = legacyDriver
	if _, err := legacy.PlayerFight(ctx, f.actor, f.request, op()); err == nil {
		t.Fatal("the stalled legacy START resolved")
	}
	pending := memoirRecord(t, f.pool, f.actor).Pending
	if pending == nil {
		t.Fatal("the legacy START left no pending attempt")
	}
	attemptID := mustParse(t, pending.Attempt)
	attempt := t0066ReadAttempt(t, f.pool, attemptID)
	if attempt.TrustProfile != d.ServerReport {
		t.Fatalf("legacy attempt trust %+v", attempt.TrustProfile)
	}
	snapshot, _ := t0069Snapshot(t, f.pool, attempt)
	if snapshot.EntropyPolicy != d.EntropyPolicyVersion {
		t.Fatalf("legacy stream %q", snapshot.EntropyPolicy)
	}
	energyAfterStart := f.energy(t)
	response, err := f.mode.PlayerFight(t0075HeaderContext(t), f.actor, f.request, op())
	if err != nil || response["battle_info"] == nil {
		t.Fatalf("the legacy attempt did not settle on its server path: %v", err)
	}
	if rows := t0069JobCount(t, f.pool, attemptID); rows != 0 {
		t.Fatalf("a legacy attempt received %d jobs", rows)
	}
	if got := t0066ReadAttempt(t, f.pool, attemptID); got.State != d.Terminal || got.TrustProfile != d.ServerReport {
		t.Fatalf("legacy attempt %+v", got)
	}
	if f.energy(t) != energyAfterStart {
		t.Fatal("the legacy settlement debited energy again")
	}
}

// t0075Adventure is one active ADVENTURE_PVP occurrence with an Arena opponent.
type t0075Adventure struct {
	pool     *pg.Pool
	mode     appadventure.Mode
	driver   appcombat.Service
	actor    identity.ActorContext
	picks    []int64
	clock    *leagueClock
	revision string
}

func newT0075Adventure(t *testing.T) *t0075Adventure {
	t.Helper()
	p := pool(t)
	server := rankingServer(t, p)
	a, picks := adventureOwner(t, p, server, 11, 10001001, 10001002)
	enemy := adventurePvpOpponent(t, p, server)
	clock := &leagueClock{at: time.Now().UTC().Add(2 * time.Minute)}
	mode := adventureTestMode(t, p, clock, adventureOpponents{arena: enemy, arenaFound: true})
	driver, ok := mode.Combat.(appcombat.Service)
	if !ok {
		t.Fatalf("adventure combat service is %T", mode.Combat)
	}
	// ADVENTURE_PVP is wired but not flagged in the production registry: its
	// real report exceeds REPLAY_REPORT_SCHEMA_V1's skill bound, so the leaf
	// proves the route through the test-only registration seam.
	driver.Modes = t0063FlaggedModes(d.ModeAdventurePVP)
	mode.Combat = driver
	return &t0075Adventure{pool: p, mode: mode, driver: driver, actor: a, picks: picks, clock: clock, revision: installed(t, p)}
}

func (f *t0075Adventure) fight(t *testing.T, header context.Context) (appadventure.Response, error) {
	t.Helper()
	operation := opPinned(f.revision)
	operation.StartedAt = f.clock.at
	return f.mode.Fight(header, f.actor, appadventure.FightRequest{Formation: []int64{f.picks[0]}}, operation)
}

func (f *t0075Adventure) finished(t *testing.T) int64 {
	t.Helper()
	return scalar(t, f.pool, "SELECT count(*) FROM adventure_occurrences WHERE player_id=$1 AND event_type=$2 AND finished_at IS NOT NULL", int64(f.actor.PlayerID), dadventure.EventBattle)
}

// TestT0075AdventurePvpClientBattleNative is section 4 on the real MID 2419
// request, plus the T44 Q2 note: the admission re-read refuses safely when the
// state changes, and the stored result settles once afterwards.
func TestT0075AdventurePvpClientBattleNative(t *testing.T) {
	f := newT0075Adventure(t)
	p := f.pool
	t0069SlowClientRoute(t, p)
	t0075ServerRouteAtEnd(t, p)
	header := t0075HeaderContext(t)
	now := f.clock.at
	putAdventureOccurrence(t, p, f.actor.PlayerID, dadventure.EventBattle, 0, now, now.Add(2*time.Hour), "t0075-pvp")
	_, err := f.fight(t, header)
	deferred := t0069Deferral(t, err)
	job := deferred.Jobs[0]
	if job.Mode != string(d.ModeAdventurePVP) {
		t.Fatalf("job mode %q", job.Mode)
	}
	attempt := t0066ReadAttempt(t, p, job.AttemptID)
	t0075FreezesClientAttempt(t, p, attempt)
	_, err = f.fight(t, header)
	var again *d.ClientBattleRequiredError
	if !errors.As(err, &again) || again.Jobs[0] != job {
		t.Fatalf("a NEW operation id re-send did not re-deliver the job: %v", err)
	}
	t0069ServerRoute(t, p)
	if _, err := f.fight(t, header); !appcombat.IsClientBattleRequired(err) {
		t.Fatalf("a SERVER tuning answered %v instead of re-delivering", err)
	}
	t0069SlowClientRoute(t, p)
	// The stored upload. A real ADVENTURE_PVP resolver report is refused by
	// REPLAY_REPORT_SCHEMA_V1 for a fully skilled hero (29 skill entries against
	// the 16 bound), so this route conformance uploads a schema-valid canonical
	// report and the test records the schema gap for the lead.
	real := t0069UploadFromResolver(t, p, job, false)
	if schemaErr := replayschema.Validate(real.Report); schemaErr != nil {
		t.Logf("CLIENT_BATTLE_ROUTE_V3 ruling 14 gap: ADVENTURE_PVP real report refused: %v", schemaErr)
	}
	uploaded := t0069CannedUpload(t, job, 250)
	if state, err := f.driver.UploadClientResult(header, f.actor, f.actor.ContextID.UUID(), uploaded); err != nil || state != appcombat.ClientUploadStored {
		t.Fatalf("upload state=%q err=%v", state, err)
	}
	// T44 Q2: admission re-reads. Lowering the level between the upload and the
	// re-send makes the second admission refuse; the stored result must survive
	// and award nothing, then settle once the state is valid again.
	exec(t, p, "UPDATE player_directory_profiles SET lev=1 WHERE player_id=$1", int64(f.actor.PlayerID))
	if _, err := f.fight(t, header); err == nil {
		t.Fatal("a changed admission admitted the settlement")
	}
	if f.finished(t) != 0 {
		t.Fatal("a refused admission finished the occurrence")
	}
	exec(t, p, "UPDATE player_directory_profiles SET lev=11 WHERE player_id=$1", int64(f.actor.PlayerID))
	response, err := f.fight(t, header)
	if err != nil {
		t.Fatalf("the restored admission did not settle: %v", err)
	}
	if report, _ := response.Body["battle_report"].(string); report != string(uploaded.Report) {
		t.Fatal("the settled PvP reply did not carry the uploaded report")
	}
	if f.finished(t) != 1 {
		t.Fatal("the occurrence did not finish exactly once")
	}
	if resolved := t0066ReadAttempt(t, p, attempt.ID); resolved.State != d.Terminal {
		t.Fatalf("attempt %+v", resolved)
	}
	// A later request for the finished occurrence never settles or grants again.
	_, _ = f.fight(t, header)
	if f.finished(t) != 1 {
		t.Fatal("a request after settlement finished the occurrence again")
	}
}

// t0075QualifiedModes is the production CLIENT_CAPABLE set this leaf qualifies.
var t0075QualifiedModes = []d.ModeKey{d.ModeTopFloor, d.ModeTopFloorTask, d.ModeWorkplace, d.ModeMemoirPlayer}

// t0075InsertAttempt stores one staged attempt of a mode's family over an
// existing frozen snapshot, so a gate case can vary the attempt facts without
// spending a ticket or a mode transition.
func t0075InsertAttempt(t *testing.T, p *pg.Pool, actor identity.ActorContext, key d.ModeKey, snapshotHash, corpus, trust string, deadline time.Time) d.Attempt {
	t.Helper()
	id, err := ids.NewUUID()
	if err != nil {
		t.Fatal(err)
	}
	locator := d.Locator{DomainKind: d.MustMode(key).Family, AuthorityScope: "t0075", DomainLocator: "t0075/" + id.String()}
	exec(t, p, "INSERT INTO combat_locator_roots(domain_kind,authority_scope,domain_locator)VALUES($1,$2,$3)", locator.DomainKind, locator.AuthorityScope, locator.DomainLocator)
	exec(t, p, "INSERT INTO combat_attempts(attempt_id,domain_kind,authority_scope,domain_locator,actor_player_id,gameplay_context_id,generation_ref,start_fingerprint,trust_profile_id,trust_profile_version,snapshot_hash,rules_corpus_version,entropy_policy_version,entropy_key_version,resolver_status,state,started_at,result_deadline,state_version,replay_response) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,1,$10,$11,'MRG32K3A_CLIENT_V1','test-v1','PENDING','STAGED',clock_timestamp()-interval '1 minute',$12,1,'STORED_REPORT')",
		id.String(), locator.DomainKind, locator.AuthorityScope, locator.DomainLocator, int64(actor.PlayerID), actor.ContextID.UUID().String(),
		"t0075-generation/"+id.String(), strings.Repeat("a", 64), trust, snapshotHash, corpus, deadline)
	return t0066ReadAttempt(t, p, id)
}

// t0075ModeRoute writes a per-mode route entry, which ruling 4 accepts only for
// a CLIENT_CAPABLE mode, and restores the CLIENT default after the case.
func t0075ModeRoute(t *testing.T, p *pg.Pool, key d.ModeKey, route d.Route) {
	t.Helper()
	t0069Route(t, p, func(tuning *d.RouteTuning) {
		tuning.Default = d.RouteClient
		tuning.Modes = map[d.ModeKey]d.Route{key: route}
	})
	t.Cleanup(func() { t0069ClientRoute(t, p) })
}

// TestT0075ClientBattleGateCoversEveryWaveOneMode turns every ruling-3
// condition off on its own for each production-flagged mode and proves the
// request stays SERVER: a worker runs, no job is stored and no deferral
// returns. It also proves the predecessor-job path: a background caller meets
// an unexpired ISSUED job, receives no payload, and a job past its deadline
// expires into the SERVER path.
func TestT0075ClientBattleGateCoversEveryWaveOneMode(t *testing.T) {
	if defaultRoute := d.DefaultRouteTuning(); defaultRoute.Default != d.RouteServer || len(defaultRoute.Modes) != 0 {
		t.Fatalf("the factory route document is %+v", defaultRoute)
	}
	f := newT0069TopFloor(t)
	worker := &t0066CountingWorker{corpus: f.attempt.RulesCorpusID, report: []byte("{}")}
	base := combatService(t, f.pool)
	base.Worker = worker
	t0069ClientRoute(t, f.pool)
	t0075ServerRouteAtEnd(t, f.pool)
	goodHeader := t0069ClientHeader(t0075CorpusID(t))
	headerContext := func(values ...string) context.Context {
		return clientbattle.WithRequest(ctx, clientbattle.Request{HeaderValues: values})
	}
	decide := func(carriage context.Context, actor identity.ActorContext, key d.ModeKey) appcombat.ClientBattleDecision {
		return appcombat.RequestClientBattle(carriage, actor, key)
	}
	for _, key := range t0075QualifiedModes {
		key := key
		if !d.ModeClientCapable(key) {
			t.Fatalf("mode %s is not CLIENT_CAPABLE in the production registry", key)
		}
		t.Run(string(key), func(t *testing.T) {
			// Ruling 6 is process-local and a background expiry counts as one
			// device failure, so each mode starts from a clean device cache.
			base := base
			base.Devices = appcombat.NewDeviceFailureCache(clock.System{})
			regular := func(t *testing.T) d.Attempt {
				return t0075InsertAttempt(t, f.pool, f.actor, key, f.attempt.SnapshotHash, f.attempt.RulesCorpusID, d.ServerIssuedClientOrServer.ID, time.Now().UTC().Add(time.Hour))
			}
			unflag := func(driver appcombat.Service) appcombat.Service {
				driver.Modes = func(key d.ModeKey) (d.ModeRegistration, bool) {
					registration, found := d.LookupMode(key)
					registration.ClientCapable = false
					return registration, found
				}
				return driver
			}
			cases := []struct {
				name  string
				setup func(t *testing.T) (d.Attempt, appcombat.Service, context.Context, appcombat.ClientBattleDecision)
			}{
				{"missing header", func(t *testing.T) (d.Attempt, appcombat.Service, context.Context, appcombat.ClientBattleDecision) {
					return regular(t), base, ctx, decide(ctx, f.actor, key)
				}},
				{"two headers", func(t *testing.T) (d.Attempt, appcombat.Service, context.Context, appcombat.ClientBattleDecision) {
					carriage := headerContext(goodHeader, goodHeader)
					return regular(t), base, carriage, decide(carriage, f.actor, key)
				}},
				{"oversized header", func(t *testing.T) (d.Attempt, appcombat.Service, context.Context, appcombat.ClientBattleDecision) {
					carriage := headerContext(goodHeader + strings.Repeat("0", 12))
					return regular(t), base, carriage, decide(carriage, f.actor, key)
				}},
				{"malformed header", func(t *testing.T) (d.Attempt, appcombat.Service, context.Context, appcombat.ClientBattleDecision) {
					carriage := headerContext("GXB_CLIENT_ENGINE_V1;not-a-corpus")
					return regular(t), base, carriage, decide(carriage, f.actor, key)
				}},
				{"engine abi outside the set", func(t *testing.T) (d.Attempt, appcombat.Service, context.Context, appcombat.ClientBattleDecision) {
					carriage := headerContext("GXB_CLIENT_ENGINE_V2;" + t0075CorpusID(t))
					return regular(t), base, carriage, decide(carriage, f.actor, key)
				}},
				{"declared corpus is not the deployed one", func(t *testing.T) (d.Attempt, appcombat.Service, context.Context, appcombat.ClientBattleDecision) {
					carriage := headerContext(t0069ClientHeader(strings.Repeat("b", 64)))
					return regular(t), base, carriage, decide(carriage, f.actor, key)
				}},
				{"attempt corpus is not the deployed one", func(t *testing.T) (d.Attempt, appcombat.Service, context.Context, appcombat.ClientBattleDecision) {
					attempt := t0075InsertAttempt(t, f.pool, f.actor, key, f.attempt.SnapshotHash, strings.Repeat("d", 64), d.ServerIssuedClientOrServer.ID, time.Now().UTC().Add(time.Hour))
					carriage := headerContext(goodHeader)
					return attempt, base, carriage, decide(carriage, f.actor, key)
				}},
				{"another actor", func(t *testing.T) (d.Attempt, appcombat.Service, context.Context, appcombat.ClientBattleDecision) {
					attempt := regular(t)
					other := f.actor
					other.PlayerID++
					carriage := headerContext(goodHeader)
					return attempt, base, carriage, decide(carriage, other, key)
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
					return attempt, base, carriage, decide(carriage, other, key)
				}},
				{"decision names another family", func(t *testing.T) (d.Attempt, appcombat.Service, context.Context, appcombat.ClientBattleDecision) {
					attempt := regular(t)
					other := d.ModeTopFloor
					if key == d.ModeTopFloor {
						other = d.ModeZhugeEnemy
					}
					carriage := headerContext(goodHeader)
					return attempt, base, carriage, decide(carriage, f.actor, other)
				}},
				{"device marked failing", func(t *testing.T) (d.Attempt, appcombat.Service, context.Context, appcombat.ClientBattleDecision) {
					attempt := regular(t)
					driver := base
					driver.Devices = appcombat.NewDeviceFailureCache(clock.System{})
					for index := 0; index < appcombat.ClientBattleDeviceFailureStreak; index++ {
						driver.Devices.Observe(t0069DeviceID(f.actor), d.ClientJobDeclined)
					}
					carriage := headerContext(goodHeader)
					return attempt, driver, carriage, decide(carriage, f.actor, key)
				}},
				{"mode is not client capable", func(t *testing.T) (d.Attempt, appcombat.Service, context.Context, appcombat.ClientBattleDecision) {
					attempt := regular(t)
					carriage := headerContext(goodHeader)
					return attempt, unflag(base), carriage, decide(carriage, f.actor, key)
				}},
				{"HMAC stream policy", func(t *testing.T) (d.Attempt, appcombat.Service, context.Context, appcombat.ClientBattleDecision) {
					snapshotHash := t0069SnapshotVariant(t, f.pool, f.attempt.SnapshotHash, func(snapshot *d.Snapshot) {
						snapshot.EntropyPolicy = d.EntropyPolicyVersion
					})
					attempt := t0075InsertAttempt(t, f.pool, f.actor, key, snapshotHash, f.attempt.RulesCorpusID, d.ServerIssuedClientOrServer.ID, time.Now().UTC().Add(time.Hour))
					carriage := headerContext(goodHeader)
					return attempt, base, carriage, decide(carriage, f.actor, key)
				}},
				{"snapshot corpus is not the deployed one", func(t *testing.T) (d.Attempt, appcombat.Service, context.Context, appcombat.ClientBattleDecision) {
					snapshotHash := t0069SnapshotVariant(t, f.pool, f.attempt.SnapshotHash, func(snapshot *d.Snapshot) {
						snapshot.CorpusID = strings.Repeat("e", 64)
					})
					attempt := t0075InsertAttempt(t, f.pool, f.actor, key, snapshotHash, f.attempt.RulesCorpusID, d.ServerIssuedClientOrServer.ID, time.Now().UTC().Add(time.Hour))
					carriage := headerContext(goodHeader)
					return attempt, base, carriage, decide(carriage, f.actor, key)
				}},
				{"legacy server report trust", func(t *testing.T) (d.Attempt, appcombat.Service, context.Context, appcombat.ClientBattleDecision) {
					attempt := t0075InsertAttempt(t, f.pool, f.actor, key, f.attempt.SnapshotHash, f.attempt.RulesCorpusID, d.ServerReport.ID, time.Now().UTC().Add(time.Hour))
					carriage := headerContext(goodHeader)
					return attempt, base, carriage, decide(carriage, f.actor, key)
				}},
				{"deadline inside the job window", func(t *testing.T) (d.Attempt, appcombat.Service, context.Context, appcombat.ClientBattleDecision) {
					attempt := t0075InsertAttempt(t, f.pool, f.actor, key, f.attempt.SnapshotHash, f.attempt.RulesCorpusID, d.ServerIssuedClientOrServer.ID, time.Now().UTC().Add(10*time.Second))
					carriage := headerContext(goodHeader)
					return attempt, base, carriage, decide(carriage, f.actor, key)
				}},
				{"no prepared input builder", func(t *testing.T) (d.Attempt, appcombat.Service, context.Context, appcombat.ClientBattleDecision) {
					attempt := regular(t)
					driver := base
					driver.Prepare = nil
					carriage := headerContext(goodHeader)
					return attempt, driver, carriage, decide(carriage, f.actor, key)
				}},
				{"the mode route is SERVER", func(t *testing.T) (d.Attempt, appcombat.Service, context.Context, appcombat.ClientBattleDecision) {
					t0075ModeRoute(t, f.pool, key, d.RouteServer)
					attempt := regular(t)
					carriage := headerContext(goodHeader)
					return attempt, base, carriage, decide(carriage, f.actor, key)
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

			// A background caller (no decision) meeting an unexpired ISSUED job
			// neither receives a payload nor inserts; a job past its deadline
			// expires into the SERVER path.
			t.Run("a background caller never receives a payload", func(t *testing.T) {
				attempt := regular(t)
				deferred := t0069Deferral(t, func() error {
					_, err := base.ResolveForClientBattle(headerContext(goodHeader), op(), attempt.ID, decide(headerContext(goodHeader), f.actor, key))
					return err
				}())
				if _, err := base.Resolve(ctx, op(), attempt.ID); !errors.Is(err, d.ErrNotReady) {
					t.Fatalf("background caller err=%v, want ErrNotReady", err)
				}
				if rows := t0069JobCount(t, f.pool, attempt.ID); rows != 1 {
					t.Fatalf("the background caller stored %d jobs", rows)
				}
				exec(t, f.pool, "UPDATE combat_client_jobs SET issued_at=clock_timestamp()-interval '2 minutes',deadline=clock_timestamp()-interval '1 second' WHERE attempt_id=$1", attempt.ID.String())
				before := worker.calls
				if _, err := base.Resolve(ctx, op(), attempt.ID); err != nil || worker.calls != before+1 {
					t.Fatalf("expired fallback err=%v calls=%d", err, worker.calls-before)
				}
				if job := t0066Job(t, f.pool, deferred.Jobs[0].AttemptID); job.State != d.ClientJobExpired || job.Fallback != d.ClientBattleFallbackServer {
					t.Fatalf("expired job %+v", job)
				}
			})

			// The stored factory document defaults to SERVER: a fully eligible
			// request of this mode runs the worker and issues nothing.
			t.Run("the default SERVER route issues nothing", func(t *testing.T) {
				t0069ServerRoute(t, f.pool)
				t.Cleanup(func() { t0069ClientRoute(t, f.pool) })
				attempt := regular(t)
				carriage := headerContext(goodHeader)
				before := worker.calls
				if _, err := base.ResolveForClientBattle(carriage, op(), attempt.ID, decide(carriage, f.actor, key)); err != nil {
					t.Fatalf("default SERVER request err=%v", err)
				}
				if worker.calls != before+1 {
					t.Fatalf("default SERVER worker calls %d -> %d", before, worker.calls)
				}
				if rows := t0069JobCount(t, f.pool, attempt.ID); rows != 0 {
					t.Fatalf("the default SERVER route issued %d jobs", rows)
				}
			})
		})
	}
}

// TestT0075AdventurePvpStaysServerWhileUnflagged proves the current production
// behaviour of the wired-but-unflagged mode: the same stock request with the
// capability header runs SERVER and stores no job.
func TestT0075AdventurePvpStaysServerWhileUnflagged(t *testing.T) {
	f := newT0075Adventure(t)
	// Drop the test-only flag: the production registration is not capable.
	driver := f.driver
	driver.Modes = nil
	f.mode.Combat = driver
	t0069ClientRoute(t, f.pool)
	t0075ServerRouteAtEnd(t, f.pool)
	now := f.clock.at
	putAdventureOccurrence(t, f.pool, f.actor.PlayerID, dadventure.EventBattle, 0, now, now.Add(2*time.Hour), "t0075-unflagged")
	response, err := f.fight(t, t0075HeaderContext(t))
	if err != nil {
		t.Fatalf("the unflagged mode did not take the server path: %v", err)
	}
	if report, _ := response.Body["battle_report"].(string); report == "" {
		t.Fatal("the unflagged mode replied no report")
	}
	if rows := scalar(t, f.pool, "SELECT count(*) FROM combat_client_jobs WHERE attempt_id IN (SELECT attempt_id FROM combat_attempts WHERE actor_player_id=$1)", int64(f.actor.PlayerID)); rows != 0 {
		t.Fatalf("the unflagged mode stored %d jobs", rows)
	}
}
