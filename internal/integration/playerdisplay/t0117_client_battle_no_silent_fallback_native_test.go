//go:build postgres

package playerdisplay_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	pg "gxb.local/backend/v2/internal/adapters/postgres"
	"gxb.local/backend/v2/internal/adapters/postgres/combatstore"
	appcombat "gxb.local/backend/v2/internal/application/combat"
	d "gxb.local/backend/v2/internal/domain/combat"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/clock"
	"gxb.local/backend/v2/internal/foundation/ids"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/tx"
)

// t0117Route writes the CLIENT default with the fallback under test. A document
// entry is accepted only for a CLIENT_CAPABLE mode, so the default is the seam
// every case varies.
func t0117Route(t *testing.T, p *pg.Pool, fallback d.RouteFallback) {
	t.Helper()
	t0069Route(t, p, func(tuning *d.RouteTuning) {
		tuning.Default = d.RouteClient
		tuning.Fallback = fallback
		tuning.Modes = map[d.ModeKey]d.Route{}
	})
}

func t0117Issue(t *testing.T, driver appcombat.Service, attempt d.Attempt, carriage context.Context, actor identity.ActorContext) d.ClientJob {
	t.Helper()
	deferred := t0069Deferral(t, func() error {
		_, err := driver.ResolveForClientBattle(carriage, op(), attempt.ID, appcombat.RequestClientBattle(carriage, actor, d.ModeTopFloor))
		return err
	}())
	return deferred.Jobs[0]
}

func t0117Expire(t *testing.T, p *pg.Pool, attempt ids.UUID) {
	t.Helper()
	exec(t, p, "UPDATE combat_client_jobs SET issued_at=clock_timestamp()-interval '2 minutes',deadline=clock_timestamp()-interval '1 second' WHERE attempt_id=$1", attempt.String())
}

// t0117Status reads the shared route status catalogue: the stored fallback
// setting, the NONE/SERVER split and the last reasons come from this read.
func t0117Status(t *testing.T, f *t0069TopFloor) appcombat.RouteStatus {
	t.Helper()
	status, err := (appcombat.RouteStatusService{Runner: tx.Runner{DB: f.pool}, Operations: operation.Factory{Clock: clock.System{}},
		Store: combatstore.Store{}, Samples: appcombat.NewRouteSamples(time.Now().UTC()), Jobs: combatstore.Store{}, Devices: f.driver.Devices}).Status(ctx)
	if err != nil {
		t.Fatal(err)
	}
	return status
}

func t0117Attempt(t *testing.T, f *t0069TopFloor) d.Attempt {
	t.Helper()
	return t0069InsertAttempt(t, f.pool, f.actor, f.attempt.SnapshotHash, f.attempt.RulesCorpusID, d.ServerIssuedClientOrServer.ID, time.Now().UTC().Add(time.Hour))
}

func t0117HasReason(reasons []appcombat.RouteJobReason, fallback, reason string) bool {
	for _, entry := range reasons {
		if entry.Fallback == fallback && entry.Reason == reason {
			return true
		}
	}
	return false
}

// TestT0117NoSilentFallbackNative proves CLIENT_BATTLE_DEFAULT_NO_SILENT_FALLBACK_V1
// rulings 2-7 on the real store and clock: a stored document without fallback
// reads NONE, a NONE expiry or gate refusal is a visible permanent failure that
// never runs the worker, a SERVER expiry keeps today's worker path, and a
// refused 9901 declines its issued job at once.
func TestT0117NoSilentFallbackNative(t *testing.T) {
	f := newT0069TopFloor(t)
	store := combatstore.Store{}
	worker := &t0066CountingWorker{corpus: f.attempt.RulesCorpusID, report: []byte("{}")}
	f.driver.Worker = worker

	t.Run("a stored version-1 document without fallback reads NONE", func(t *testing.T) {
		var raw string
		if err := f.pool.Raw().QueryRow(ctx, `SELECT payload::text FROM combat_route_tuning WHERE revision=1`).Scan(&raw); err != nil {
			t.Fatal(err)
		}
		if strings.Contains(raw, `"fallback"`) {
			t.Fatalf("revision 1 already carries fallback: %s", raw)
		}
		revision, found, err := store.RouteTuningRevisionTx(ctx, f.pool, 1)
		if err != nil || !found || revision.Tuning.Fallback != d.RouteFallbackNone {
			t.Fatalf("stored revision 1 fallback=%q found=%v err=%v", revision.Tuning.Fallback, found, err)
		}
	})

	t.Run("NONE and expiry records the permanent failure and never runs the worker", func(t *testing.T) {
		t0117Route(t, f.pool, d.RouteFallbackNone)
		attempt := t0117Attempt(t, f)
		t0117Issue(t, f.driver, attempt, f.header(), f.actor)
		t0117Expire(t, f.pool, attempt.ID)
		before := worker.calls
		_, err := f.driver.ResolveForClientBattle(f.header(), op(), attempt.ID, f.decision())
		if !errors.Is(err, d.ErrResolverPermanent) || !strings.Contains(err.Error(), "CLIENT_BATTLE_FAILED:deadline") {
			t.Fatalf("expiry err=%v", err)
		}
		if worker.calls != before {
			t.Fatalf("a NONE expiry ran the worker %d times", worker.calls-before)
		}
		saved := t0066Job(t, f.pool, attempt.ID)
		if saved.State != d.ClientJobExpired || saved.Fallback != d.ClientBattleFallbackNone || saved.ExpiryReason != "deadline" {
			t.Fatalf("expired job %+v", saved)
		}
		after := t0066ReadAttempt(t, f.pool, attempt.ID)
		if after.ResolverStatus != d.ResolverPermanentFailed || after.ResolverFailure != "CLIENT_BATTLE_FAILED:deadline" {
			t.Fatalf("attempt after the NONE expiry %+v", after)
		}
		status := t0117Status(t, f)
		if status.Document.Fallback != d.RouteFallbackNone || status.Jobs.ClientFailuresNone < 1 {
			t.Fatalf("status fallback=%q none=%d", status.Document.Fallback, status.Jobs.ClientFailuresNone)
		}
		if !t0117HasReason(status.Jobs.LastReasons, d.ClientBattleFallbackNone, "deadline") {
			t.Fatalf("the NONE expiry is missing from the last reasons %+v", status.Jobs.LastReasons)
		}
	})

	t.Run("SERVER and expiry still runs the worker", func(t *testing.T) {
		t0117Route(t, f.pool, d.RouteFallbackServer)
		attempt := t0117Attempt(t, f)
		t0117Issue(t, f.driver, attempt, f.header(), f.actor)
		t0117Expire(t, f.pool, attempt.ID)
		before := worker.calls
		resolved, err := f.driver.ResolveForClientBattle(f.header(), op(), attempt.ID, f.decision())
		if err != nil || worker.calls != before+1 || resolved.Attempt.State != d.ResolutionReady {
			t.Fatalf("SERVER expiry err=%v calls=%d state=%s", err, worker.calls-before, resolved.Attempt.State)
		}
		if saved := t0066Job(t, f.pool, attempt.ID); saved.State != d.ClientJobExpired || saved.Fallback != d.ClientBattleFallbackServer || saved.ExpiryReason != "deadline" {
			t.Fatalf("expired job %+v", saved)
		}
		status := t0117Status(t, f)
		if status.Document.Fallback != d.RouteFallbackServer || status.Jobs.ServerFallbacks < 1 {
			t.Fatalf("status fallback=%q server=%d", status.Document.Fallback, status.Jobs.ServerFallbacks)
		}
		if !t0117HasReason(status.Jobs.LastReasons, d.ClientBattleFallbackServer, "deadline") {
			t.Fatalf("the SERVER expiry is missing from the last reasons %+v", status.Jobs.LastReasons)
		}
	})

	t.Run("NONE and an engine_abi refusal records CLIENT_BATTLE_UNAVAILABLE", func(t *testing.T) {
		t0117Route(t, f.pool, d.RouteFallbackNone)
		attempt := t0117Attempt(t, f)
		header := t0069WithHeader("GXB_CLIENT_ENGINE_V99;" + f.attempt.RulesCorpusID)
		before := worker.calls
		_, err := f.driver.ResolveForClientBattle(header, op(), attempt.ID, appcombat.RequestClientBattle(header, f.actor, d.ModeTopFloor))
		if !errors.Is(err, d.ErrResolverPermanent) || !strings.Contains(err.Error(), "CLIENT_BATTLE_UNAVAILABLE:engine_abi") {
			t.Fatalf("engine_abi refusal err=%v", err)
		}
		if worker.calls != before || t0069JobCount(t, f.pool, attempt.ID) != 0 {
			t.Fatalf("a NONE gate refusal workers=%d jobs=%d", worker.calls-before, t0069JobCount(t, f.pool, attempt.ID))
		}
		after := t0066ReadAttempt(t, f.pool, attempt.ID)
		if after.ResolverStatus != d.ResolverPermanentFailed || after.ResolverFailure != "CLIENT_BATTLE_UNAVAILABLE:engine_abi" {
			t.Fatalf("attempt after the gate refusal %+v", after)
		}
	})

	t.Run("a batch gate refusal behaves the same", func(t *testing.T) {
		t0117Route(t, f.pool, d.RouteFallbackNone)
		attempt := t0117Attempt(t, f)
		header := t0069WithHeader("GXB_CLIENT_ENGINE_V99;" + f.attempt.RulesCorpusID)
		before := worker.calls
		_, err := f.driver.ResolveBatchForClientBattle(header, op(), []ids.UUID{attempt.ID}, appcombat.RequestClientBattle(header, f.actor, d.ModeTopFloor))
		var failure *appcombat.AttemptResolveError
		if !errors.Is(err, d.ErrResolverPermanent) || !errors.As(err, &failure) || failure.AttemptID != attempt.ID {
			t.Fatalf("batch gate refusal err=%v", err)
		}
		if worker.calls != before || t0069JobCount(t, f.pool, attempt.ID) != 0 {
			t.Fatalf("a batch NONE gate refusal workers=%d jobs=%d", worker.calls-before, t0069JobCount(t, f.pool, attempt.ID))
		}
	})

	t.Run("a refused 9901 declines its issued job at once", func(t *testing.T) {
		t0117Route(t, f.pool, d.RouteFallbackNone)
		attempt := t0117Attempt(t, f)
		job := t0117Issue(t, f.driver, attempt, f.header(), f.actor)
		if err := f.driver.DeclineRefusedUpload(ctx, f.actor, job.AttemptID); err != nil {
			t.Fatal(err)
		}
		saved := t0066Job(t, f.pool, attempt.ID)
		if saved.State != d.ClientJobDeclined || saved.Fallback != d.ClientBattleFallbackNone || saved.DeclineReason != d.DeclineRuntimeError {
			t.Fatalf("promptly declined job %+v", saved)
		}
		before := worker.calls
		_, err := f.driver.ResolveForClientBattle(f.header(), op(), attempt.ID, f.decision())
		if !errors.Is(err, d.ErrResolverPermanent) || !strings.Contains(err.Error(), "CLIENT_BATTLE_FAILED:RUNTIME_ERROR") || worker.calls != before {
			t.Fatalf("prompt decline resolve err=%v calls=%d", err, worker.calls-before)
		}
	})

	t.Run("a ClientUpload.Validate refusal declines the issued job at once", func(t *testing.T) {
		t0117Route(t, f.pool, d.RouteFallbackNone)
		attempt := t0117Attempt(t, f)
		job := t0117Issue(t, f.driver, attempt, f.header(), f.actor)
		invalid := t0069UploadFromResolver(t, f.pool, job, false)
		invalid.Outcome.Star = 9
		if _, err := f.driver.UploadClientResult(f.header(), f.actor, f.actor.ContextID.UUID(), invalid); !errors.Is(err, appcombat.ErrClientBattleInvalid) {
			t.Fatalf("validate refusal err=%v", err)
		}
		saved := t0066Job(t, f.pool, attempt.ID)
		if saved.State != d.ClientJobDeclined || saved.Fallback != d.ClientBattleFallbackNone || saved.DeclineReason != d.DeclineRuntimeError {
			t.Fatalf("validate-refused job %+v", saved)
		}
	})

	t.Run("a foreign refused 9901 changes nothing", func(t *testing.T) {
		t0117Route(t, f.pool, d.RouteFallbackNone)
		attempt := t0117Attempt(t, f)
		job := t0117Issue(t, f.driver, attempt, f.header(), f.actor)
		other := f.actor
		other.PlayerID++
		if err := f.driver.DeclineRefusedUpload(ctx, other, job.AttemptID); err != nil {
			t.Fatal(err)
		}
		if saved := t0066Job(t, f.pool, attempt.ID); saved.State != d.ClientJobIssued || saved.Fallback != "" {
			t.Fatalf("a foreign refusal changed the job %+v", saved)
		}
	})

	t.Run("the widened constraint stores NONE", func(t *testing.T) {
		t0117Route(t, f.pool, d.RouteFallbackNone)
		attempt := t0117Attempt(t, f)
		job := t0117Issue(t, f.driver, attempt, f.header(), f.actor)
		engineMS := int64(90)
		transaction := clientBattleTransaction(t, f.pool)
		if err := store.TransitionClientJobTx(ctx, transaction, job.AttemptID, d.ClientJobTransition{
			From: d.ClientJobIssued, To: d.ClientJobDeclined, Fallback: d.ClientBattleFallbackNone, DeclineReason: d.DeclineTimeout, EngineMS: &engineMS,
		}); err != nil {
			t.Fatal(err)
		}
		if err := transaction.Commit(ctx); err != nil {
			t.Fatal(err)
		}
		if saved := t0066Job(t, f.pool, attempt.ID); saved.State != d.ClientJobDeclined || saved.Fallback != d.ClientBattleFallbackNone {
			t.Fatalf("stored NONE decline %+v", saved)
		}
	})
}
