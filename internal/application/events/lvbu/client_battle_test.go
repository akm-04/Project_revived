package lvbu

import (
	"context"
	"errors"
	"fmt"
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
