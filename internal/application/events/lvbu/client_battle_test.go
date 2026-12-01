package lvbu

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"gxb.local/backend/v2/internal/application/combat"
	cd "gxb.local/backend/v2/internal/domain/combat"
	"gxb.local/backend/v2/internal/foundation/ids"
	"gxb.local/backend/v2/internal/foundation/operation"
)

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

type deferredTournamentCombat struct {
	CombatPort
	err      error
	resolves int
}

func (c *deferredTournamentCombat) Resolve(context.Context, operation.Context, ids.UUID) (combat.Resolved, error) {
	c.resolves++
	return combat.Resolved{}, c.err
}

// TestResolveTournamentPreservesClientBattleDeferral proves the LVBU
// tournament wave returns the deferral unchanged and never runs the serial
// admission retry for it.
func TestResolveTournamentPreservesClientBattleDeferral(t *testing.T) {
	fake := &deferredTournamentCombat{err: fmt.Errorf("lvbu: %w", &cd.ClientBattleRequiredError{Jobs: []cd.ClientJob{deferredTournamentJob()}})}
	service := Service{Combat: fake}
	staged := []tournamentRound{{attempt: ids.UUID{1}}}
	_, err := service.resolveTournament(context.Background(), operation.Context{}, staged)
	if !errors.Is(err, cd.ErrClientBattleRequired) {
		t.Fatalf("deferral lost: %v", err)
	}
	var carried *cd.ClientBattleRequiredError
	if !errors.As(err, &carried) || len(carried.Jobs) != 1 || carried.Jobs[0] != deferredTournamentJob() {
		t.Fatalf("deferral jobs lost: %+v", carried)
	}
	if fake.resolves != 1 {
		t.Fatalf("serial retry ran: %d resolves", fake.resolves)
	}
}

// tournamentWaveCombat answers each attempt through resolve and counts the
// calls; resolveWave runs one wave in parallel.
type tournamentWaveCombat struct {
	CombatPort
	resolve func(ids.UUID) (combat.Resolved, error)
	mu      sync.Mutex
	calls   map[ids.UUID]int
}

func newTournamentWaveCombat(resolve func(ids.UUID) (combat.Resolved, error)) *tournamentWaveCombat {
	return &tournamentWaveCombat{resolve: resolve, calls: map[ids.UUID]int{}}
}

func (c *tournamentWaveCombat) Resolve(_ context.Context, _ operation.Context, attempt ids.UUID) (combat.Resolved, error) {
	c.mu.Lock()
	c.calls[attempt]++
	c.mu.Unlock()
	return c.resolve(attempt)
}

func (c *tournamentWaveCombat) count(attempt ids.UUID) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.calls[attempt]
}

func (c *tournamentWaveCombat) total() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	total := 0
	for _, count := range c.calls {
		total += count
	}
	return total
}

// tournamentDeferralFor is one issued job of attempt with its aligned prepared
// input.
func tournamentDeferralFor(attempt ids.UUID, prepared string) *cd.ClientBattleRequiredError {
	job := deferredTournamentJob()
	job.AttemptID = attempt
	return &cd.ClientBattleRequiredError{Jobs: []cd.ClientJob{job}, PreparedInputs: []json.RawMessage{json.RawMessage(prepared)}}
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

// TestResolveTournamentDeliversEveryWaveDeferral proves both issued jobs of one
// parallel wave reach the single 39901 batch, ordered by attempt id with each
// job's prepared input aligned.
func TestResolveTournamentDeliversEveryWaveDeferral(t *testing.T) {
	first, second := ids.UUID{1}, ids.UUID{2}
	fake := newTournamentWaveCombat(func(attempt ids.UUID) (combat.Resolved, error) {
		return combat.Resolved{}, tournamentDeferralFor(attempt, fmt.Sprintf(`{"attempt":"%s"}`, attempt))
	})
	service := Service{Combat: fake}
	_, err := service.resolveTournament(context.Background(), operation.Context{}, []tournamentRound{{attempt: second}, {attempt: first}})
	carried := tournamentRequired(t, err, 2)
	if carried.Jobs[0].AttemptID != first || carried.Jobs[1].AttemptID != second {
		t.Fatalf("jobs are not ordered by attempt id: %v %v", carried.Jobs[0].AttemptID, carried.Jobs[1].AttemptID)
	}
	if string(carried.PreparedInputs[0]) != fmt.Sprintf(`{"attempt":"%s"}`, first) || string(carried.PreparedInputs[1]) != fmt.Sprintf(`{"attempt":"%s"}`, second) {
		t.Fatalf("prepared inputs are not aligned: %s %s", carried.PreparedInputs[0], carried.PreparedInputs[1])
	}
	if fake.total() != 2 {
		t.Fatalf("wave resolved %d attempts", fake.total())
	}
}

// TestResolveTournamentDeferralWinsOverRetryableSibling proves a typed deferral
// beats a retryable sibling error in the same wave instead of being masked by
// it or retried as a server failure.
func TestResolveTournamentDeferralWinsOverRetryableSibling(t *testing.T) {
	retryable, deferred := ids.UUID{1}, ids.UUID{2}
	fake := newTournamentWaveCombat(func(attempt ids.UUID) (combat.Resolved, error) {
		if attempt == retryable {
			return combat.Resolved{}, cd.ErrResolverRetryable
		}
		return combat.Resolved{}, tournamentDeferralFor(attempt, `{"job":2}`)
	})
	service := Service{Combat: fake}
	_, err := service.resolveTournament(context.Background(), operation.Context{}, []tournamentRound{{attempt: retryable}, {attempt: deferred}})
	carried := tournamentRequired(t, err, 1)
	if carried.Jobs[0].AttemptID != deferred {
		t.Fatalf("delivered attempt %v, want the deferral %v", carried.Jobs[0].AttemptID, deferred)
	}
	if fake.count(retryable) != 1 {
		t.Fatalf("the retryable sibling was resolved %d times", fake.count(retryable))
	}
}

// TestResolveTournamentDoesNotEnterAnotherWaveForJobs proves a deferral ends the
// request at its own wave: the next staged round is neither resolved nor issued
// only to fill the batch.
func TestResolveTournamentDoesNotEnterAnotherWaveForJobs(t *testing.T) {
	staged := make([]tournamentRound, 0, tournamentResolveWave+1)
	for index := 1; index <= tournamentResolveWave+1; index++ {
		staged = append(staged, tournamentRound{attempt: ids.UUID{byte(index)}})
	}
	fake := newTournamentWaveCombat(func(attempt ids.UUID) (combat.Resolved, error) {
		return combat.Resolved{}, tournamentDeferralFor(attempt, fmt.Sprintf(`{"attempt":"%s"}`, attempt))
	})
	service := Service{Combat: fake}
	_, err := service.resolveTournament(context.Background(), operation.Context{}, staged)
	tournamentRequired(t, err, tournamentResolveWave)
	if fake.total() != tournamentResolveWave || fake.count(ids.UUID{byte(tournamentResolveWave + 1)}) != 0 {
		t.Fatalf("later wave ran: total=%d next=%d", fake.total(), fake.count(ids.UUID{byte(tournamentResolveWave + 1)}))
	}
}
