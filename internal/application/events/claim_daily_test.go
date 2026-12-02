package events

import (
	"context"
	"errors"
	"testing"
	"time"

	domainevents "gxb.local/backend/v2/internal/domain/events"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/tx"
)

// dailyCapableChild is a built non-1109 MINIGAME child that takes the no-award
// arm, so the routing under test is the service capability and not an id.
type dailyCapableChild struct {
	calls     int
	lastActor identity.ActorContext
	lastID    int64
	result    ClaimResult
	err       error
}

func (child *dailyCapableChild) SettleMinigameTx(context.Context, tx.Tx, domainevents.Occurrence, time.Time) error {
	return nil
}

func (child *dailyCapableChild) PurgeMinigameTx(context.Context, tx.Tx, time.Time, int) (int64, error) {
	return 0, nil
}

func (child *dailyCapableChild) ClaimMilestone(context.Context, identity.ActorContext, int64, int64, int, operation.Context) (ClaimResult, error) {
	return ClaimResult{}, ErrClaimRejected
}

func (child *dailyCapableChild) ClaimDaily(_ context.Context, actor identity.ActorContext, activityID int64, _ operation.Context) (ClaimResult, error) {
	child.calls++
	child.lastActor = actor
	child.lastID = activityID
	return child.result, child.err
}

// milestoneOnlyChild is a built MINIGAME child with no no-award arm.
type milestoneOnlyChild struct{}

func (milestoneOnlyChild) SettleMinigameTx(context.Context, tx.Tx, domainevents.Occurrence, time.Time) error {
	return nil
}

func (milestoneOnlyChild) PurgeMinigameTx(context.Context, tx.Tx, time.Time, int) (int64, error) {
	return 0, nil
}

func (milestoneOnlyChild) ClaimMilestone(context.Context, identity.ActorContext, int64, int64, int, operation.Context) (ClaimResult, error) {
	return ClaimResult{}, ErrClaimRejected
}

func TestClaimDailyRoutesByOwnerCapability(t *testing.T) {
	zero := int64(0)
	actor := identity.ActorContext{PlayerID: 7, LogicalServerID: 1}
	op := operation.Context{}

	t.Run("a built non-1109 daily child answers", func(t *testing.T) {
		child := &dailyCapableChild{result: ClaimResult{
			Awards:    []map[string]any{{"table_id": int64(50001003), "item_num": int64(1)}},
			SignTimes: &zero,
		}}
		service := ClaimService{
			Minigames: map[int64]MinigameClaim{1003: child},
			Modules:   foundationModules(t, 1003, child),
		}
		result, err := service.ClaimDaily(context.Background(), actor, op, 1003)
		if err != nil {
			t.Fatalf("err = %v, want the child answer", err)
		}
		if child.calls != 1 || child.lastID != 1003 || child.lastActor.PlayerID != actor.PlayerID {
			t.Fatalf("child was not reached with the request: %+v", child)
		}
		if len(result.Awards) != 1 || result.SignTimes == nil || *result.SignTimes != 0 {
			t.Fatalf("result = %+v, want one award and a zero sign_times", result)
		}
	})

	t.Run("an unbuilt module is rejected", func(t *testing.T) {
		child := &dailyCapableChild{}
		service := ClaimService{
			Minigames: map[int64]MinigameClaim{1003: child},
			Modules:   coreModules(t),
		}
		if _, err := service.ClaimDaily(context.Background(), actor, op, 1003); !errors.Is(err, ErrClaimRejected) {
			t.Fatalf("err = %v, want ErrClaimRejected", err)
		}
		if child.calls != 0 {
			t.Fatalf("the removed module still reached the child: %+v", child)
		}
	})

	t.Run("a child without the no-award arm is rejected", func(t *testing.T) {
		child := milestoneOnlyChild{}
		service := ClaimService{
			Minigames: map[int64]MinigameClaim{1003: child},
			Modules:   foundationModules(t, 1003, child),
		}
		if _, err := service.ClaimDaily(context.Background(), actor, op, 1003); !errors.Is(err, ErrClaimRejected) {
			t.Fatalf("err = %v, want ErrClaimRejected", err)
		}
	})

	t.Run("an unregistered activity is rejected", func(t *testing.T) {
		service := ClaimService{Modules: coreModules(t)}
		if _, err := service.ClaimDaily(context.Background(), actor, op, 1003); !errors.Is(err, ErrClaimRejected) {
			t.Fatalf("err = %v, want ErrClaimRejected", err)
		}
	})

	t.Run("an invalid activity id stays malformed", func(t *testing.T) {
		service := ClaimService{Modules: coreModules(t)}
		for _, activityID := range []int64{0, -1} {
			if _, err := service.ClaimDaily(context.Background(), actor, op, activityID); !errors.Is(err, ErrClaimMalformed) {
				t.Fatalf("activity %d err = %v, want ErrClaimMalformed", activityID, err)
			}
		}
	})

	t.Run("a child unavailable error passes through", func(t *testing.T) {
		child := &dailyCapableChild{err: ErrUnavailable}
		service := ClaimService{
			Minigames: map[int64]MinigameClaim{1003: child},
			Modules:   foundationModules(t, 1003, child),
		}
		if _, err := service.ClaimDaily(context.Background(), actor, op, 1003); !errors.Is(err, ErrUnavailable) {
			t.Fatalf("err = %v, want ErrUnavailable", err)
		}
	})
}
