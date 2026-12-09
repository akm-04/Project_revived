//go:build postgres

package playerdisplay_test

// T0100: the three LVBU_TOURNAMENT client-route conditions before the operator
// may switch the mode to CLIENT (CLIENT_BATTLE_ROUTE_V3 wave 2a; lead review
// T0089; Sol A-263/A-266).

import (
	"errors"
	"strconv"
	"testing"
	"time"

	pg "gxb.local/backend/v2/internal/adapters/postgres"
	"gxb.local/backend/v2/internal/adapters/postgres/combatstore"
	"gxb.local/backend/v2/internal/adapters/postgres/eventstore"
	"gxb.local/backend/v2/internal/adapters/postgres/i4store"
	"gxb.local/backend/v2/internal/adapters/postgres/i5store"
	appcombat "gxb.local/backend/v2/internal/application/combat"
	appevents "gxb.local/backend/v2/internal/application/events"
	applvbu "gxb.local/backend/v2/internal/application/events/lvbu"
	appgen "gxb.local/backend/v2/internal/application/generation"
	appi5 "gxb.local/backend/v2/internal/application/i5"
	cd "gxb.local/backend/v2/internal/domain/combat"
	dlvbu "gxb.local/backend/v2/internal/domain/events/lvbu"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/clock"
	"gxb.local/backend/v2/internal/foundation/ids"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/tx"
)

const t0100Ticket int64 = 50001317

// t0100CloneInsert copies one terminal LVBU attempt onto another actor and
// authority scope, the shape a foreign server's run would have.
const t0100CloneInsert = "INSERT INTO combat_attempts(attempt_id,domain_kind,authority_scope,domain_locator,actor_player_id,gameplay_context_id,generation_ref,start_fingerprint,snapshot_hash,rules_corpus_version,entropy_policy_version,entropy_key_version,resolver_status,state,started_at,result_deadline,state_version,resolution_hash,terminal_kind,terminal_at,semantic_receipt_id,trust_profile_id,trust_profile_version) SELECT $1,'LVBU_TOURNAMENT',$2,$3,$4,gameplay_context_id,generation_ref,start_fingerprint,snapshot_hash,rules_corpus_version,entropy_policy_version,entropy_key_version,'READY','TERMINAL',started_at,result_deadline,state_version+1,resolution_hash,'LVBU_TOURNAMENT_SETTLED',clock_timestamp(),$5,trust_profile_id,trust_profile_version FROM combat_attempts WHERE attempt_id=$6"

type t0100Lvbu struct {
	pool       *pg.Pool
	service    applvbu.Service
	modules    appevents.Modules
	actor      identity.ActorContext
	occurrence int64
}

func newT0100Lvbu(t *testing.T) *t0100Lvbu {
	t.Helper()
	p := pool(t)
	installed(t, p)
	deployEventsDefinition(t, p, 1083)
	server := rankingServer(t, p)
	view := scheduleLvbuOn(t, p, int64(server), time.Now().UTC().Add(-time.Hour), "2h")
	services := lvbuL3Services(t, p)
	actor := bornActorOn(t, p, server)
	grantLvbuItem(t, p, actor, t0100Ticket, 1)
	return &t0100Lvbu{pool: p, service: services.service, modules: services.modules, actor: actor, occurrence: view.ID}
}

func t0100Timed(t *testing.T) appgen.TimedOperation {
	t.Helper()
	timed, err := appgen.NewTimedOperation(op(), time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	return timed
}

func (f *t0100Lvbu) jobCount(t *testing.T) int64 {
	t.Helper()
	return scalar(t, f.pool, "SELECT count(*) FROM combat_client_jobs job JOIN combat_attempts attempt ON attempt.attempt_id=job.attempt_id WHERE attempt.domain_kind='LVBU_TOURNAMENT' AND attempt.actor_player_id=$1", int64(f.actor.PlayerID))
}

func (f *t0100Lvbu) recordCount(t *testing.T) int64 {
	t.Helper()
	return scalar(t, f.pool, "SELECT count(*) FROM player_event_lvbu_record WHERE player_id=$1 AND occurrence_id=$2", int64(f.actor.PlayerID), f.occurrence)
}

func t0100Point(t *testing.T, wins int64) int64 {
	t.Helper()
	reward, err := dlvbu.MatchRewardFor(lvbuCatalog(t), wins)
	if err != nil {
		t.Fatal(err)
	}
	return reward.Point
}

// TestT0100LvbuClosedRunCompletesOnceNative closes event 1083 while a paid
// client-route run is still pending: the reconciler plays the remaining rounds
// on the server against the frozen opponents, settles the run once, leaves the
// counters alone, issues no job after the close, and a second tick changes
// nothing.
func TestT0100LvbuClosedRunCompletesOnceNative(t *testing.T) {
	f := newT0100Lvbu(t)
	p := f.pool
	// The slow route is shared tuning: restore the exact document so a later
	// test in the same database does not inherit the widened job window.
	current, found, err := (combatstore.Store{}).RouteTuningCurrentTx(ctx, p, false)
	if err != nil || !found {
		t.Fatalf("route tuning found=%v err=%v", found, err)
	}
	t.Cleanup(func() { t0069Route(t, p, func(tuning *cd.RouteTuning) { *tuning = current.Tuning }) })
	t0069SlowClientRoute(t, p)
	header := t0075HeaderContext(t)

	_, err = f.service.Battle(header, f.actor, op())
	deferred := t0069Deferral(t, err)
	if len(deferred.Jobs) != cd.ClientBatchMax {
		t.Fatalf("first reply carries %d jobs", len(deferred.Jobs))
	}
	jobsBefore := f.jobCount(t)
	if jobsBefore != int64(cd.ClientBatchMax) {
		t.Fatalf("job rows before close %d", jobsBefore)
	}
	pending, found, err := (eventstore.Store{}).ReadPendingLvbuRecordTx(ctx, p, f.actor.PlayerID, f.occurrence)
	if err != nil || !found {
		t.Fatalf("pending run found=%v err=%v", found, err)
	}
	if len(pending.Rounds) != dlvbu.TournamentRounds {
		t.Fatalf("pending run froze %d rounds", len(pending.Rounds))
	}

	// The event ends and the client is gone: the issued jobs run out.
	exec(t, p, "UPDATE event_occurrences SET ends_at=clock_timestamp()-interval '1 minute', claim_until=clock_timestamp()-interval '1 minute' WHERE id=$1", f.occurrence)
	for _, job := range deferred.Jobs {
		t0097ExpireDeadline(t, p, job.AttemptID)
	}

	reconciler := appevents.ClosedBattleRunReconciler{Modules: f.modules}
	first, err := reconciler.Reconcile(ctx, t0100Timed(t), 50)
	if err != nil {
		t.Fatalf("first reconcile: %v", err)
	}
	if first.Scanned != 1 || first.Settled != 1 {
		t.Fatalf("first reconcile scanned=%d settled=%d", first.Scanned, first.Settled)
	}
	settled, found, err := (eventstore.Store{}).ReadLvbuRecordTx(ctx, p, f.actor.PlayerID, pending.ID)
	if err != nil || !found {
		t.Fatalf("settled run found=%v err=%v", found, err)
	}
	if settled.Wins+settled.Losses < 1 || int64(len(settled.Rounds)) != settled.Wins+settled.Losses {
		t.Fatalf("settled run wins=%d losses=%d rounds=%d", settled.Wins, settled.Losses, len(settled.Rounds))
	}
	if got := f.jobCount(t); got != jobsBefore {
		t.Fatalf("the closed-run completion issued a job: %d -> %d", jobsBefore, got)
	}
	if got := f.recordCount(t); got != 1 {
		t.Fatalf("records after the close %d", got)
	}
	if got := lvbuItemCount(t, p, f.actor, t0100Ticket); got != 0 {
		t.Fatalf("ticket after the closed run %d", got)
	}
	if got := currencyAmount(t, p, f.actor, "lvbu_coin"); got != settled.Dollars {
		t.Fatalf("lvbu_coin %d want %d", got, settled.Dollars)
	}
	if score := scalar(t, p, "SELECT score FROM player_event_lvbu_state WHERE player_id=$1 AND occurrence_id=$2", int64(f.actor.PlayerID), f.occurrence); score != t0100Point(t, settled.Wins) {
		t.Fatalf("ladder score %d want %d", score, t0100Point(t, settled.Wins))
	}

	second, err := reconciler.Reconcile(ctx, t0100Timed(t), 50)
	if err != nil {
		t.Fatalf("second reconcile: %v", err)
	}
	if second.Scanned != 0 || second.Settled != 0 {
		t.Fatalf("second reconcile scanned=%d settled=%d", second.Scanned, second.Settled)
	}
	again, found, err := (eventstore.Store{}).ReadLvbuRecordTx(ctx, p, f.actor.PlayerID, pending.ID)
	if err != nil || !found {
		t.Fatalf("settled run after the second tick found=%v err=%v", found, err)
	}
	if again.Wins != settled.Wins || again.Losses != settled.Losses || again.Dollars != settled.Dollars || len(again.Rounds) != len(settled.Rounds) {
		t.Fatalf("second tick changed the run: %+v want %+v", again, settled)
	}
	if got := currencyAmount(t, p, f.actor, "lvbu_coin"); got != settled.Dollars {
		t.Fatalf("second tick granted again: %d", got)
	}
	if got := scalar(t, p, "SELECT score FROM player_event_lvbu_state WHERE player_id=$1 AND occurrence_id=$2", int64(f.actor.PlayerID), f.occurrence); got != t0100Point(t, settled.Wins) {
		t.Fatalf("second tick scored again: %d", got)
	}

	// A player request after the close never buys a run or receives a job.
	_, err = f.service.Battle(header, f.actor, op())
	if err == nil || appcombat.IsClientBattleRequired(err) {
		t.Fatalf("a request after the close: %v", err)
	}
	if !errors.Is(err, dlvbu.ErrRefused) {
		t.Fatalf("a request after the close refused with %v", err)
	}
	if got := f.jobCount(t); got != jobsBefore {
		t.Fatalf("a request after the close issued a job: %d -> %d", jobsBefore, got)
	}
	if got := f.recordCount(t); got != 1 {
		t.Fatalf("a request after the close bought a second run: %d", got)
	}
}

// TestT0100LvbuPendingRunHoldsPurgeNative proves EVENT_BATTLE_BRIDGE_V1 H5: a
// closed occurrence past the CLEAR window keeps its progress rows while one run
// is still pending, then the shared reconciler settles the run and the next
// purge removes the rows.
func TestT0100LvbuPendingRunHoldsPurgeNative(t *testing.T) {
	f := newT0100Lvbu(t)
	p := f.pool
	current, found, err := (combatstore.Store{}).RouteTuningCurrentTx(ctx, p, false)
	if err != nil || !found {
		t.Fatalf("route tuning found=%v err=%v", found, err)
	}
	t.Cleanup(func() { t0069Route(t, p, func(tuning *cd.RouteTuning) { *tuning = current.Tuning }) })
	t0069SlowClientRoute(t, p)

	_, err = f.service.Battle(t0075HeaderContext(t), f.actor, op())
	deferred := t0069Deferral(t, err)
	for _, job := range deferred.Jobs {
		t0097ExpireDeadline(t, p, job.AttemptID)
	}
	exec(t, p, "UPDATE event_occurrences SET starts_at=clock_timestamp()-interval '18 days', ends_at=clock_timestamp()-interval '17 days', claim_until=clock_timestamp()-interval '16 days', settled_at=clock_timestamp()-interval '16 days' WHERE id=$1", f.occurrence)
	if got := f.recordCount(t); got != 1 {
		t.Fatalf("pending records before the purge %d", got)
	}
	jobs := appevents.Jobs{Runner: tx.Runner{DB: p}, Operations: operation.Factory{Clock: clock.System{}}, Store: eventstore.Store{}, Clock: clock.System{}, Players: i4store.EventPlayerSource{}, Mail: appi5.SettlementMail{Store: i5store.Store{Queryer: p}}, Modules: f.modules}
	if err := jobs.SettleDue(ctx); err != nil {
		t.Fatalf("purge with a pending run: %v", err)
	}
	if got := f.recordCount(t); got != 1 {
		t.Fatalf("the pending run's record was purged: %d", got)
	}

	reconciler := appevents.ClosedBattleRunReconciler{Modules: f.modules}
	out, err := reconciler.Reconcile(ctx, t0100Timed(t), 50)
	if err != nil {
		t.Fatalf("reconcile after the purge hold: %v", err)
	}
	if out.Scanned != 1 || out.Settled != 1 {
		t.Fatalf("reconcile scanned=%d settled=%d", out.Scanned, out.Settled)
	}
	if err := jobs.SettleDue(ctx); err != nil {
		t.Fatalf("purge after settlement: %v", err)
	}
	if got := f.recordCount(t); got != 0 {
		t.Fatalf("settled records after the purge %d", got)
	}
}

// TestT0100LvbuBenchOwnershipNative proves the phone bench admits an LVBU
// sample only through the logical server that owns the run's player: two
// servers, one global event, and a foreign scope never enters the other
// server's samples (Sol A-263).
func TestT0100LvbuBenchOwnershipNative(t *testing.T) {
	p := pool(t)
	installed(t, p)
	deployEventsDefinition(t, p, 1083)
	serverA := rankingServer(t, p)
	serverB := rankingServer(t, p)
	viewA := scheduleLvbuOn(t, p, int64(serverA), time.Now().UTC().Add(-time.Hour), "2h")
	viewB := scheduleLvbuOn(t, p, int64(serverB), time.Now().UTC().Add(-time.Hour), "2h")
	services := lvbuL3Services(t, p)
	t0069ServerRoute(t, p)

	actorA := bornActorOn(t, p, serverA)
	grantLvbuItem(t, p, actorA, t0100Ticket, 1)
	if _, err := services.service.Battle(t0075HeaderContext(t), actorA, op()); err != nil {
		t.Fatalf("server-resolved run on server %d: %v", serverA, err)
	}
	var source string
	if err := p.Raw().QueryRow(ctx, "SELECT attempt_id::text FROM combat_attempts WHERE domain_kind='LVBU_TOURNAMENT' AND actor_player_id=$1 AND state='TERMINAL' ORDER BY started_at LIMIT 1", int64(actorA.PlayerID)).Scan(&source); err != nil {
		t.Fatalf("settled server attempt: %v", err)
	}
	sourceID, err := ids.ParseUUID(source)
	if err != nil {
		t.Fatal(err)
	}
	actorB := bornActorOn(t, p, serverB)
	// Both clones belong to server B's player, so server A must not sample
	// either one; server B samples the numeric-scope row and not server A's run.
	foreignUnderA := t0100CloneLvbuAttempt(t, p, sourceID, int64(actorB.PlayerID), strconv.FormatInt(viewA.ID, 10))
	ownUnderB := t0100CloneLvbuAttempt(t, p, sourceID, int64(actorB.PlayerID), strconv.FormatInt(viewB.ID, 10))

	// LVBU_TOURNAMENT is owner-scoped (H6): the harness reads by the logical
	// server that owns the run's player, never by the frozen occurrence scope.
	registration := cd.MustMode(cd.ModeLvbuTournament)
	if !registration.Bench.OwnerScoped {
		t.Fatal("LVBU_TOURNAMENT is not owner-scoped")
	}
	samplesA, err := (combatstore.Store{}).BenchSettledAttemptsByOwnerTx(ctx, p, registration.Family, int64(serverA), cd.BenchMaxPerMode)
	if err != nil {
		t.Fatalf("server A samples: %v", err)
	}
	if len(samplesA) == 0 {
		t.Fatalf("server %d has no LVBU sample", serverA)
	}
	for _, sample := range samplesA {
		if sample.AttemptID == foreignUnderA || sample.AttemptID == ownUnderB {
			t.Fatalf("server %d sampled a foreign player's run %s", serverA, sample.AttemptID)
		}
	}
	samplesB, err := (combatstore.Store{}).BenchSettledAttemptsByOwnerTx(ctx, p, registration.Family, int64(serverB), cd.BenchMaxPerMode)
	if err != nil {
		t.Fatalf("server B samples: %v", err)
	}
	foundOwn, foundSource := false, false
	for _, sample := range samplesB {
		if sample.AttemptID == ownUnderB {
			foundOwn = true
		}
		if sample.AttemptID == sourceID {
			foundSource = true
		}
	}
	if !foundOwn || foundSource {
		t.Fatalf("server %d samples own=%v foreign=%v", serverB, foundOwn, foundSource)
	}
}

func t0100CloneLvbuAttempt(t *testing.T, p *pg.Pool, source ids.UUID, actorPlayer int64, scope string) ids.UUID {
	t.Helper()
	clone, err := ids.NewUUID()
	if err != nil {
		t.Fatal(err)
	}
	receipt := "t0100-" + clone.String()
	locator := "t0100/" + clone.String()
	exec(t, p, "INSERT INTO combat_locator_roots(domain_kind,authority_scope,domain_locator)VALUES($1,$2,$3)", "LVBU_TOURNAMENT", scope, locator)
	exec(t, p, t0100CloneInsert, clone.String(), scope, locator, actorPlayer, receipt, source.String())
	return clone
}
