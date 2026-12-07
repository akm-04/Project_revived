//go:build postgres

package playerdisplay_test

// T0080: a required PERMANENT_FAILED round retires an incomplete LVBU run
// without a second ticket and with its frozen pairing, the anti-exploit prefix
// check keeps an already-decided loss, and the closed-run reconciler retires a
// permanently failed closed occurrence instead of looping forever.

import (
	"testing"

	"gxb.local/backend/v2/internal/adapters/postgres/combatstore"
	"gxb.local/backend/v2/internal/adapters/postgres/eventstore"
	"gxb.local/backend/v2/internal/adapters/postgres/i4store"
	"gxb.local/backend/v2/internal/adapters/postgres/i5store"
	appcombat "gxb.local/backend/v2/internal/application/combat"
	appevents "gxb.local/backend/v2/internal/application/events"
	appi5 "gxb.local/backend/v2/internal/application/i5"
	cd "gxb.local/backend/v2/internal/domain/combat"
	dlvbu "gxb.local/backend/v2/internal/domain/events/lvbu"
	"gxb.local/backend/v2/internal/foundation/clock"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/tx"
)

// t0080PermanentRoute sets CLIENT with fallback NONE and the largest job
// window, the failing harness route that records a permanent failure instead
// of silently running the server worker.
func t0080PermanentRoute(t *testing.T, f *t0100Lvbu) {
	t.Helper()
	current, found, err := (combatstore.Store{}).RouteTuningCurrentTx(ctx, f.pool, false)
	if err != nil || !found {
		t.Fatalf("route tuning found=%v err=%v", found, err)
	}
	t.Cleanup(func() { t0069Route(t, f.pool, func(tuning *cd.RouteTuning) { *tuning = current.Tuning }) })
	t0069Route(t, f.pool, func(tuning *cd.RouteTuning) {
		tuning.Default = cd.RouteClient
		tuning.Fallback = cd.RouteFallbackNone
		tuning.Modes = map[cd.ModeKey]cd.Route{}
		tuning.JobDeadlineSeconds = cd.MaxJobDeadlineSeconds
	})
}

func t0080Driver(t *testing.T, f *t0100Lvbu) appcombat.Service {
	t.Helper()
	driver, ok := f.service.Combat.(appcombat.Service)
	if !ok {
		t.Fatalf("lvbu combat service is %T", f.service.Combat)
	}
	return driver
}

func t0080FailRequiredRound(t *testing.T, f *t0100Lvbu, first *cd.ClientBattleRequiredError) {
	t.Helper()
	driver := t0080Driver(t, f)
	header := t0075HeaderContext(t)
	t0089CannedUploadJobs(t, driver, f.actor, first.Jobs[:7], []int64{2, 2, 2, 2, 2, 2, 0})
	t0097ExpireDeadline(t, f.pool, first.Jobs[7].AttemptID)
	// The next tap issues the ninth round because round eight is only expired.
	_, err := f.service.Battle(header, f.actor, op())
	ninth := t0069Deferral(t, err)
	if len(ninth.Jobs) != 1 {
		t.Fatalf("the re-send issued %d jobs", len(ninth.Jobs))
	}
	t0097ExpireDeadline(t, f.pool, ninth.Jobs[0].AttemptID)
	if _, err = f.service.Battle(header, f.actor, op()); err == nil || appcombat.IsClientBattleRequired(err) {
		t.Fatalf("the failed run still resolves: %v", err)
	}
}

// TestT0080LvbuRequiredFailureRetiresFrozenRunNative proves a required round's
// permanent failure retires the run on the next tap, closes every old round,
// charges no second ticket, keeps the exact frozen pairing and formation, and
// settles cleanly afterwards.
func TestT0080LvbuRequiredFailureRetiresFrozenRunNative(t *testing.T) {
	f := newT0100Lvbu(t)
	t0080PermanentRoute(t, f)
	header := t0075HeaderContext(t)
	driver := t0080Driver(t, f)

	_, err := f.service.Battle(header, f.actor, op())
	first := t0069Deferral(t, err)
	if len(first.Jobs) != cd.ClientBatchMax {
		t.Fatalf("the first wave carries %d jobs", len(first.Jobs))
	}
	pending, found, err := (eventstore.Store{}).ReadPendingLvbuRecordTx(ctx, f.pool, f.actor.PlayerID, f.occurrence)
	if err != nil || !found || len(pending.Rounds) != dlvbu.TournamentRounds {
		t.Fatalf("pending run found=%v rounds=%d err=%v", found, len(pending.Rounds), err)
	}
	stale := t0126Attempts(t, f.pool, f.actor.PlayerID)
	t0080FailRequiredRound(t, f, first)

	_, err = f.service.Battle(header, f.actor, op())
	fresh := t0069Deferral(t, err)
	if len(fresh.Jobs) != cd.ClientBatchMax {
		t.Fatalf("the replacement wave carries %d jobs", len(fresh.Jobs))
	}
	for _, attemptID := range stale {
		attempt := t0066ReadAttempt(t, f.pool, attemptID)
		if attempt.State != cd.Terminal || attempt.TerminalKind != "LVBU_TOURNAMENT_EXPIRED" {
			t.Fatalf("stale attempt %s closed as %s/%s", attemptID, attempt.State, attempt.TerminalKind)
		}
	}
	if got := lvbuItemCount(t, f.pool, f.actor, t0100Ticket); got != 0 {
		t.Fatalf("the replacement debited a second ticket: %d", got)
	}
	replacement, found, err := (eventstore.Store{}).ReadPendingLvbuRecordTx(ctx, f.pool, f.actor.PlayerID, f.occurrence)
	if err != nil || !found || replacement.ID == pending.ID {
		t.Fatalf("replacement pending ID=%s old=%s found=%v err=%v", replacement.ID, pending.ID, found, err)
	}
	if replacement.Rounds[0].SelfTeam != pending.Rounds[0].SelfTeam {
		t.Fatalf("frozen formation %q, want %q", replacement.Rounds[0].SelfTeam, pending.Rounds[0].SelfTeam)
	}
	for index := range pending.Rounds {
		before, after := pending.Rounds[index], replacement.Rounds[index]
		if before.EnemyTeam != after.EnemyTeam || before.PlayerID != after.PlayerID || before.PlayerName != after.PlayerName ||
			before.AvatarID != after.AvatarID || before.AvatarFrameID != after.AvatarFrameID || before.Lev != after.Lev ||
			before.ConquerLev != after.ConquerLev || before.ConquerLoopID != after.ConquerLoopID {
			t.Fatalf("round %d opponent changed: %+v -> %+v", index+1, before, after)
		}
	}
	for _, job := range fresh.Jobs {
		for _, staleID := range stale {
			if job.AttemptID == staleID {
				t.Fatalf("the replacement reissued the stale attempt %s", staleID)
			}
		}
	}

	t0089CannedUploadJobs(t, driver, f.actor, fresh.Jobs, []int64{0, 0, 2, 2, 2, 2, 2, 2})
	body, err := f.service.Battle(header, f.actor, op())
	if err != nil {
		t.Fatalf("the replacement did not settle: %v", err)
	}
	if wins, _ := body["wins"].(int64); wins != 0 {
		t.Fatalf("replacement wins=%v body=%#v", body["wins"], body)
	}
}

// TestT0080LvbuLostRunIsNotRetiredNative proves the anti-exploit prefix check:
// two early losses decide the run, so a later permanent failure neither
// replaces it nor escapes the loss; the run settles immediately.
func TestT0080LvbuLostRunIsNotRetiredNative(t *testing.T) {
	f := newT0100Lvbu(t)
	t0080PermanentRoute(t, f)
	header := t0075HeaderContext(t)
	driver := t0080Driver(t, f)

	_, err := f.service.Battle(header, f.actor, op())
	first := t0069Deferral(t, err)
	pending, found, err := (eventstore.Store{}).ReadPendingLvbuRecordTx(ctx, f.pool, f.actor.PlayerID, f.occurrence)
	if err != nil || !found {
		t.Fatalf("pending run found=%v err=%v", found, err)
	}
	t0089CannedUploadJobs(t, driver, f.actor, first.Jobs[:2], []int64{0, 0})
	t0097ExpireDeadline(t, f.pool, first.Jobs[7].AttemptID)

	body, err := f.service.Battle(header, f.actor, op())
	if err != nil {
		t.Fatalf("the lost run did not settle: %v", err)
	}
	if wins, _ := body["wins"].(int64); wins != 0 {
		t.Fatalf("wins=%v body=%#v", body["wins"], body)
	}
	settled, found, err := (eventstore.Store{}).ReadLvbuRecordTx(ctx, f.pool, f.actor.PlayerID, pending.ID)
	if err != nil || !found || settled.Losses != 2 || settled.Wins != 0 {
		t.Fatalf("lost run settled as found=%v wins=%d losses=%d err=%v", found, settled.Wins, settled.Losses, err)
	}
	if _, found, err := (eventstore.Store{}).ReadPendingLvbuRecordTx(ctx, f.pool, f.actor.PlayerID, f.occurrence); err != nil || found {
		t.Fatalf("the lost run stayed pending: found=%v err=%v", found, err)
	}
}

// TestT0080LvbuClosedRequiredFailureRetiresNative proves the closed-run
// reconciler retires a permanently failed closed occurrence in one pass and
// unblocks the purge instead of error-looping on the dead round.
func TestT0080LvbuClosedRequiredFailureRetiresNative(t *testing.T) {
	f := newT0100Lvbu(t)
	t0080PermanentRoute(t, f)
	header := t0075HeaderContext(t)

	_, err := f.service.Battle(header, f.actor, op())
	first := t0069Deferral(t, err)
	for _, job := range first.Jobs {
		t0097ExpireDeadline(t, f.pool, job.AttemptID)
	}
	_, err = f.service.Battle(header, f.actor, op())
	ninth := t0069Deferral(t, err)
	if len(ninth.Jobs) != 1 {
		t.Fatalf("the re-send issued %d jobs", len(ninth.Jobs))
	}
	t0097ExpireDeadline(t, f.pool, ninth.Jobs[0].AttemptID)
	if _, err = f.service.Battle(header, f.actor, op()); err == nil || appcombat.IsClientBattleRequired(err) {
		t.Fatalf("the failed run still resolves: %v", err)
	}
	pending, found, err := (eventstore.Store{}).ReadPendingLvbuRecordTx(ctx, f.pool, f.actor.PlayerID, f.occurrence)
	if err != nil || !found {
		t.Fatalf("pending run found=%v err=%v", found, err)
	}
	stale := t0126Attempts(t, f.pool, f.actor.PlayerID)

	exec(t, f.pool, "UPDATE event_occurrences SET ends_at=clock_timestamp()-interval '1 minute', claim_until=clock_timestamp()-interval '1 minute' WHERE id=$1", f.occurrence)
	reconciler := appevents.ClosedBattleRunReconciler{Modules: f.modules}
	out, err := reconciler.Reconcile(ctx, t0100Timed(t), 50)
	if err != nil {
		t.Fatalf("reconcile: %v", err)
	}
	if out.Scanned != 1 || out.Settled != 1 {
		t.Fatalf("reconcile scanned=%d settled=%d", out.Scanned, out.Settled)
	}
	if _, found, err := (eventstore.Store{}).ReadLvbuRecordTx(ctx, f.pool, f.actor.PlayerID, pending.ID); err != nil || found {
		t.Fatalf("the failed closed record survived: found=%v err=%v", found, err)
	}
	for _, attemptID := range stale {
		attempt := t0066ReadAttempt(t, f.pool, attemptID)
		if attempt.State != cd.Terminal || attempt.TerminalKind != "LVBU_TOURNAMENT_EXPIRED" {
			t.Fatalf("stale attempt %s closed as %s/%s", attemptID, attempt.State, attempt.TerminalKind)
		}
	}
	exec(t, f.pool, "UPDATE event_occurrences SET starts_at=clock_timestamp()-interval '18 days', ends_at=clock_timestamp()-interval '17 days', claim_until=clock_timestamp()-interval '16 days', settled_at=clock_timestamp()-interval '16 days' WHERE id=$1", f.occurrence)
	jobs := appevents.Jobs{Runner: tx.Runner{DB: f.pool}, Store: eventstore.Store{}, Clock: clock.System{}, Players: i4store.EventPlayerSource{}, Mail: appi5.SettlementMail{Store: i5store.Store{Queryer: f.pool}}, Modules: f.modules, Operations: operation.Factory{Clock: clock.System{}}}
	if err := jobs.SettleDue(ctx); err != nil {
		t.Fatalf("purge after retirement: %v", err)
	}
	if got := f.recordCount(t); got != 0 {
		t.Fatalf("records after the purge %d", got)
	}
	second, err := reconciler.Reconcile(ctx, t0100Timed(t), 50)
	if err != nil || second.Scanned != 0 || second.Settled != 0 {
		t.Fatalf("second reconcile scanned=%d settled=%d err=%v", second.Scanned, second.Settled, err)
	}
}
