package lvbu

import (
	"context"
	"fmt"
	"testing"
	"time"

	"gxb.local/backend/v2/internal/application/combat"
	gen "gxb.local/backend/v2/internal/application/generation"
	cd "gxb.local/backend/v2/internal/domain/combat"
	d "gxb.local/backend/v2/internal/domain/events/lvbu"
	"gxb.local/backend/v2/internal/foundation/ids"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/tx"
)

type retireTx struct{ tx.Tx }

type retireCombat struct {
	CombatPort
	attempts      map[cd.Locator]combat.CurrentAttempt
	stars         map[ids.UUID]int64
	closeCalls    int
	closeRequests []combat.TerminalRequest
}

func (c *retireCombat) CurrentAttemptTx(_ context.Context, _ tx.Queryer, locator cd.Locator) (combat.CurrentAttempt, bool, error) {
	current, found := c.attempts[locator]
	return current, found, nil
}

func (c *retireCombat) ResolutionTx(_ context.Context, _ tx.Queryer, id ids.UUID) (combat.Resolved, bool, error) {
	star, found := c.stars[id]
	if !found {
		return combat.Resolved{}, false, nil
	}
	return combat.Resolved{Attempt: cd.Attempt{ID: id}, Resolution: cd.Resolution{Outcome: cd.Outcome{Star: star}}}, true, nil
}

func (c *retireCombat) CloseFailedRunTx(_ context.Context, _ tx.Tx, requests []combat.TerminalRequest) ([]combat.Closed, error) {
	c.closeCalls++
	c.closeRequests = append([]combat.TerminalRequest(nil), requests...)
	closed := make([]combat.Closed, 0, len(requests))
	for _, request := range requests {
		closed = append(closed, combat.Closed{Attempt: cd.Attempt{ID: ids.UUID{1}, Locator: request.Locator, State: cd.Terminal, TerminalKind: request.TerminalKind}})
	}
	return closed, nil
}

type retireStore struct {
	Store
	deleted []d.Record
}

func (s *retireStore) DeletePendingLvbuRecordTx(_ context.Context, _ tx.Tx, record d.Record) error {
	s.deleted = append(s.deleted, record)
	return nil
}

func retireScope(t *testing.T, at time.Time) gen.TimedScope {
	t.Helper()
	timed, err := gen.NewTimedOperation(operation.Context{ID: ids.UUID{9}, StartedAt: at}, at)
	if err != nil {
		t.Fatal(err)
	}
	return gen.TimedScope{Tx: retireTx{}, Operation: timed}
}

type retireRun struct {
	record   d.Record
	combat   *retireCombat
	locators []cd.Locator
}

// newRetireRun stages one pending run of nine rounds. Every round starts Staged;
// the caller marks ready and failed rounds afterwards.
func newRetireRun(t *testing.T, at time.Time) retireRun {
	t.Helper()
	run := retireRun{record: d.Record{ID: ids.UUID{7}, OccurrenceID: 1083, PlayerID: 100007, CreatedAt: at},
		combat: &retireCombat{attempts: map[cd.Locator]combat.CurrentAttempt{}, stars: map[ids.UUID]int64{}}}
	self := d.FormatPipeIDs([]int64{101, 102, 103, 104, 105})
	for index := 0; index < d.TournamentRounds; index++ {
		locator := cd.Locator{DomainKind: d.TournamentFamily, AuthorityScope: "1083", DomainLocator: fmt.Sprintf("%s:%d", run.record.ID, index+1)}
		attempt := cd.Attempt{ID: ids.UUID{byte(index + 1)}, Locator: locator, GenerationRef: tournamentGeneration(1083),
			State: cd.Staged, ResolverStatus: cd.ResolverPending, ResultDeadline: at.Add(10 * time.Minute)}
		run.record.Rounds = append(run.record.Rounds, d.Round{Locator: locator, SelfTeam: self,
			EnemyTeam: d.FormatPipeIDs([]int64{201, 202, 203, 204, 205}), PlayerID: int64(200 + index)})
		run.locators = append(run.locators, locator)
		run.combat.attempts[locator] = combat.CurrentAttempt{Attempt: attempt}
	}
	return run
}

func (r retireRun) resolve(t *testing.T, index int, star int64) {
	t.Helper()
	current := r.combat.attempts[r.locators[index]]
	current.Attempt.State, current.Attempt.ResolverStatus = cd.ResolutionReady, cd.ResolverReady
	current.Attempt.ResolutionHash = fmt.Sprintf("%064x", index+1)
	r.combat.attempts[r.locators[index]] = current
	r.combat.stars[current.Attempt.ID] = star
}

func (r retireRun) fail(index int) {
	current := r.combat.attempts[r.locators[index]]
	current.Attempt.State, current.Attempt.ResolverStatus = cd.Staged, cd.ResolverPermanentFailed
	r.combat.attempts[r.locators[index]] = current
}

// TestRetireStaleTournamentRunClosesFailedRunAfterSixWinsOneLoss proves the
// 7 ready rounds plus a required permanent failure retire the whole run in one
// call, closing every unresolved round.
func TestRetireStaleTournamentRunClosesFailedRunAfterSixWinsOneLoss(t *testing.T) {
	at := time.Unix(1800000000, 0).UTC()
	run := newRetireRun(t, at)
	for index := 0; index < 7; index++ {
		star := int64(2)
		if index == 6 {
			star = 0
		}
		run.resolve(t, index, star)
	}
	run.fail(7)
	store := &retireStore{}
	service := Service{Combat: run.combat, Store: store}
	replaced, err := service.retireStaleTournamentRun(context.Background(), retireScope(t, at), run.record)
	if err != nil {
		t.Fatal(err)
	}
	if !replaced || run.combat.closeCalls != 1 || len(run.combat.closeRequests) != d.TournamentRounds {
		t.Fatalf("replaced=%v closeCalls=%d requests=%d", replaced, run.combat.closeCalls, len(run.combat.closeRequests))
	}
	if len(store.deleted) != 1 {
		t.Fatalf("deleted %d records", len(store.deleted))
	}
}

// TestRetireStaleTournamentRunDoesNotEscapeALostRun proves the anti-exploit
// prefix check: two early losses decide the run, so a later permanent failure
// neither retires the run nor closes anything.
func TestRetireStaleTournamentRunDoesNotEscapeALostRun(t *testing.T) {
	at := time.Unix(1800000000, 0).UTC()
	run := newRetireRun(t, at)
	run.resolve(t, 0, 0)
	run.resolve(t, 1, 0)
	run.fail(7)
	store := &retireStore{}
	service := Service{Combat: run.combat, Store: store}
	replaced, err := service.retireStaleTournamentRun(context.Background(), retireScope(t, at), run.record)
	if err != nil {
		t.Fatal(err)
	}
	if replaced || run.combat.closeCalls != 0 || len(store.deleted) != 0 {
		t.Fatalf("lost run escaped: replaced=%v closes=%d deleted=%d", replaced, run.combat.closeCalls, len(store.deleted))
	}
}

// TestRetireStaleTournamentRunRetiresWhenEarlyRoundFailedBeforeLaterLosses
// proves the ready-prefix guard stops at the first non-ready round: a failed
// round 1 followed by two resolved losses in rounds 2-3 must still retire so
// the run is never stranded behind the failed round 1.
func TestRetireStaleTournamentRunRetiresWhenEarlyRoundFailedBeforeLaterLosses(t *testing.T) {
	at := time.Unix(1800000000, 0).UTC()
	run := newRetireRun(t, at)
	run.fail(0)
	run.resolve(t, 1, 0)
	run.resolve(t, 2, 0)
	store := &retireStore{}
	service := Service{Combat: run.combat, Store: store}
	replaced, err := service.retireStaleTournamentRun(context.Background(), retireScope(t, at), run.record)
	if err != nil {
		t.Fatal(err)
	}
	if !replaced || run.combat.closeCalls != 1 || len(run.combat.closeRequests) != d.TournamentRounds {
		t.Fatalf("stranded run: replaced=%v closeCalls=%d requests=%d", replaced, run.combat.closeCalls, len(run.combat.closeRequests))
	}
	if len(store.deleted) != 1 {
		t.Fatalf("deleted %d records", len(store.deleted))
	}
}

// TestRetireStaleTournamentRunKeepsALiveRunResumable proves a live round with
// no permanent failure still resumes instead of being replaced.
func TestRetireStaleTournamentRunKeepsALiveRunResumable(t *testing.T) {
	at := time.Unix(1800000000, 0).UTC()
	run := newRetireRun(t, at)
	run.resolve(t, 0, 2)
	service := Service{Combat: run.combat, Store: &retireStore{}}
	replaced, err := service.retireStaleTournamentRun(context.Background(), retireScope(t, at), run.record)
	if err != nil {
		t.Fatal(err)
	}
	if replaced || run.combat.closeCalls != 0 {
		t.Fatalf("live run replaced: %v closes=%d", replaced, run.combat.closeCalls)
	}
}

// TestFrozenTournamentRunKeepsOpponentsAndFormation proves a replacement
// rebuilds the exact frozen opponents and the player's frozen team from the
// pending record rather than re-drawing either.
func TestFrozenTournamentRunKeepsOpponentsAndFormation(t *testing.T) {
	at := time.Unix(1800000000, 0).UTC()
	run := newRetireRun(t, at)
	opponents, self, err := frozenTournamentRun(run.record)
	if err != nil {
		t.Fatal(err)
	}
	if len(opponents) != d.TournamentRounds || len(self) != d.TeamSize {
		t.Fatalf("opponents %d self %v", len(opponents), self)
	}
	for index, opponent := range opponents {
		if opponent.PlayerID != int64(200+index) || fmt.Sprint(opponent.PartnerIDs) != fmt.Sprint([]int64{201, 202, 203, 204, 205}) {
			t.Fatalf("opponent %d %+v", index, opponent)
		}
	}
	if fmt.Sprint(self) != fmt.Sprint([]int64{101, 102, 103, 104, 105}) {
		t.Fatalf("frozen self %v", self)
	}
}
