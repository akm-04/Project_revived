package lvbu

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"testing"
	"time"

	"gxb.local/backend/v2/internal/application/combat"
	appevents "gxb.local/backend/v2/internal/application/events"
	cd "gxb.local/backend/v2/internal/domain/combat"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/ids"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/tx"
)

func testRequestBattle() appevents.RequestBattle {
	return appevents.NewRequestBattle(context.Background(), identity.ActorContext{}, cd.ModeLvbuTournament)
}

func deferredTournamentJob() cd.ClientJob {
	return cd.ClientJob{
		AttemptID:         ids.UUID{1},
		Mode:              string(cd.ModeLvbuTournament),
		EngineABI:         "GXB_CLIENT_ENGINE_V1",
		CorpusID:          "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef",
		TransformID:       "resolver-input/v1",
		SnapshotHash:      "1123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef",
		PreparedInputHash: "2123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef",
		StreamPolicy:      cd.ClientEntropyPolicyVersion,
		Seed:              [6]uint32{1, 2, 3, 4, 5, 6},
		Deadline:          time.Unix(1_800_000_000, 0).UTC(),
	}
}

// tournamentBatchCombat answers the player-request batch the way the production
// service does: a wave with an unresolved attempt answers its not-yet-stored
// jobs, a wave of stored results answers their stars. AttemptTx reports which
// rounds already hold a result so the wave is computed from the run's score.
type tournamentBatchCombat struct {
	CombatPort
	stars map[ids.UUID]int64
	waves [][]ids.UUID
}

func (c *tournamentBatchCombat) AttemptTx(_ context.Context, _ tx.Queryer, attempt ids.UUID) (cd.Attempt, bool, error) {
	if _, stored := c.stars[attempt]; stored {
		return cd.Attempt{ID: attempt, State: cd.ResolutionReady}, true, nil
	}
	return cd.Attempt{ID: attempt, State: cd.Staged}, true, nil
}

func (c *tournamentBatchCombat) ResolveBatchForClientBattle(_ context.Context, _ operation.Context, attempts []ids.UUID, _ combat.ClientBattleDecision) ([]combat.Resolved, error) {
	c.waves = append(c.waves, append([]ids.UUID(nil), attempts...))
	jobs := make([]cd.ClientJob, 0, cd.ClientBatchMax)
	inputs := make([]json.RawMessage, 0, cd.ClientBatchMax)
	for _, attempt := range attempts {
		if _, stored := c.stars[attempt]; stored {
			continue
		}
		if len(jobs) >= cd.ClientBatchMax {
			break
		}
		job := deferredTournamentJob()
		job.AttemptID = attempt
		jobs = append(jobs, job)
		inputs = append(inputs, json.RawMessage(fmt.Sprintf(`{"attempt":"%s"}`, attempt)))
	}
	if len(jobs) > 0 {
		return nil, &cd.ClientBattleRequiredError{Jobs: jobs, PreparedInputs: inputs}
	}
	resolved := make([]combat.Resolved, len(attempts))
	for index, attempt := range attempts {
		resolved[index] = combat.Resolved{Attempt: cd.Attempt{ID: attempt}, Resolution: cd.Resolution{Outcome: cd.Outcome{Star: c.stars[attempt]}}}
	}
	return resolved, nil
}

func tournamentStaged(count int) []tournamentRound {
	staged := make([]tournamentRound, count)
	for index := range staged {
		staged[index] = tournamentRound{attempt: ids.UUID{byte(index + 1)}}
	}
	return staged
}

func TestResolveTournamentPreservesClientBattleDeferral(t *testing.T) {
	fake := &tournamentBatchCombat{stars: map[ids.UUID]int64{}}
	service := Service{Combat: fake}
	_, err := service.resolveTournament(context.Background(), operation.Context{}, tournamentStaged(1), testRequestBattle())
	if !errors.Is(err, cd.ErrClientBattleRequired) {
		t.Fatalf("deferral lost: %v", err)
	}
	var carried *cd.ClientBattleRequiredError
	if !errors.As(err, &carried) || len(carried.Jobs) != 1 || len(carried.PreparedInputs) != 1 {
		t.Fatalf("deferral jobs lost: %+v", carried)
	}
}

// TestResolveTournamentIssuesThePotentialWave: at 0-0 the stop rule can still
// reach every round, so the first batch is the whole run. The API caps its own
// batch; the mode does not pre-truncate the wave.
func TestResolveTournamentIssuesThePotentialWave(t *testing.T) {
	fake := &tournamentBatchCombat{stars: map[ids.UUID]int64{}}
	service := Service{Combat: fake}
	_, err := service.resolveTournament(context.Background(), operation.Context{}, tournamentStaged(9), testRequestBattle())
	carried := tournamentRequired(t, err, cd.ClientBatchMax)
	if len(fake.waves) != 1 || len(fake.waves[0]) != 9 {
		t.Fatalf("waves %v", fake.waves)
	}
	for index, job := range carried.Jobs {
		if job.AttemptID != fake.waves[0][index] {
			t.Fatalf("job %d is attempt %v, want %v", index, job.AttemptID, fake.waves[0][index])
		}
	}
}

func tournamentRequired(t *testing.T, err error, count int) *cd.ClientBattleRequiredError {
	t.Helper()
	if !errors.Is(err, cd.ErrClientBattleRequired) {
		t.Fatalf("deferral lost: %v", err)
	}
	var carried *cd.ClientBattleRequiredError
	if !errors.As(err, &carried) {
		t.Fatalf("typed payload lost: %v", err)
	}
	if len(carried.Jobs) != count || len(carried.PreparedInputs) != count {
		t.Fatalf("delivered jobs=%d inputs=%d, want %d", len(carried.Jobs), len(carried.PreparedInputs), count)
	}
	return carried
}

// TestResolveTournamentStopsAtTheStopRuleWithoutIssuingLaterRounds: after two
// stored losses the run is over; the ninth round is neither resolved nor
// issued.
func TestResolveTournamentStopsAtTheStopRuleWithoutIssuingLaterRounds(t *testing.T) {
	staged := tournamentStaged(9)
	fake := &tournamentBatchCombat{stars: map[ids.UUID]int64{staged[0].attempt: 0, staged[1].attempt: 0}}
	service := Service{Combat: fake}
	played, err := service.resolveTournament(context.Background(), operation.Context{}, staged, testRequestBattle())
	if err != nil {
		t.Fatal(err)
	}
	if len(played) != 2 {
		t.Fatalf("played %d rounds after two losses", len(played))
	}
	if len(fake.waves) != 1 || len(fake.waves[0]) != 2 {
		t.Fatalf("waves %v", fake.waves)
	}
}

// TestResolveTournamentIssuesTheNinthRoundAfterTheFirstBatch is the wave-2a
// partial-job resume: eight results are stored and the run is still alive, so
// only the ninth round is issued.
func TestResolveTournamentIssuesTheNinthRoundAfterTheFirstBatch(t *testing.T) {
	staged := tournamentStaged(9)
	fake := &tournamentBatchCombat{stars: map[ids.UUID]int64{}}
	for index := 0; index < 8; index++ {
		if index == 0 {
			fake.stars[staged[index].attempt] = 0
			continue
		}
		fake.stars[staged[index].attempt] = 2
	}
	service := Service{Combat: fake}
	_, err := service.resolveTournament(context.Background(), operation.Context{}, staged, testRequestBattle())
	carried := tournamentRequired(t, err, 1)
	if carried.Jobs[0].AttemptID != staged[8].attempt {
		t.Fatalf("issued %v, want the ninth round", carried.Jobs[0].AttemptID)
	}
	if len(fake.waves) != 2 || len(fake.waves[0]) != 8 || len(fake.waves[1]) != 1 {
		t.Fatalf("waves %v", fake.waves)
	}
}

// TestResolveTournamentContinuesAfterPartialStoredResults: three results are
// stored, so the next batch is the rounds the run can still reach, not the
// whole remaining list.
func TestResolveTournamentContinuesAfterPartialStoredResults(t *testing.T) {
	staged := tournamentStaged(9)
	fake := &tournamentBatchCombat{stars: map[ids.UUID]int64{staged[0].attempt: 2, staged[1].attempt: 2, staged[2].attempt: 0}}
	service := Service{Combat: fake}
	_, err := service.resolveTournament(context.Background(), operation.Context{}, staged, testRequestBattle())
	// 2 wins, 1 loss: 6 wins and 1 loss still allowed, so 6 rounds can matter:
	// rounds 4..9. The API issues its bounded set of them.
	tournamentRequired(t, err, 6)
	if len(fake.waves) != 2 || len(fake.waves[0]) != 3 || len(fake.waves[1]) != 6 {
		t.Fatalf("waves %v", fake.waves)
	}
}
