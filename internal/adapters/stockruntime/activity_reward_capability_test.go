package stockruntime

import (
	"context"
	"net/http"
	"testing"
	"time"

	appevents "gxb.local/backend/v2/internal/application/events"
	domainevents "gxb.local/backend/v2/internal/domain/events"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/tx"
	"gxb.local/backend/v2/internal/protocol/replyconformance"
)

// stockDailyChild is a built non-1109 MINIGAME child with the no-award arm.
type stockDailyChild struct {
	calls  int
	lastID int64
	result appevents.ClaimResult
	err    error
}

func (child *stockDailyChild) SettleMinigameTx(context.Context, tx.Tx, domainevents.Occurrence, time.Time) error {
	return nil
}

func (child *stockDailyChild) PurgeMinigameTx(context.Context, tx.Tx, time.Time, int) (int64, error) {
	return 0, nil
}

func (child *stockDailyChild) ClaimMilestone(context.Context, identity.ActorContext, int64, int64, int, operation.Context) (appevents.ClaimResult, error) {
	return appevents.ClaimResult{}, appevents.ErrClaimRejected
}

func (child *stockDailyChild) ClaimDaily(_ context.Context, _ identity.ActorContext, activityID int64, _ operation.Context) (appevents.ClaimResult, error) {
	child.calls++
	child.lastID = activityID
	return child.result, child.err
}

func stockDailyService(t *testing.T, dailyID int64, child appevents.MinigameChild, built bool) appevents.ClaimService {
	t.Helper()
	modules := appevents.CoreModules()
	if built {
		modules = append(modules, appevents.Module{ActivityID: dailyID, Archetype: domainevents.ArchetypeMinigame, Minigame: child})
	}
	registry, err := appevents.NewModules(modules...)
	if err != nil {
		t.Fatal(err)
	}
	return appevents.ClaimService{Minigames: map[int64]appevents.MinigameClaim{dailyID: child.(appevents.MinigameClaim)}, Modules: registry}
}

func TestActivityRewardMID231RoutesANon1109DailyChildEndToEnd(t *testing.T) {
	zero := int64(0)
	child := &stockDailyChild{result: appevents.ClaimResult{Awards: foundationAward(), SignTimes: &zero}}
	service := stockDailyService(t, 1003, child, true)
	dispatcher := ActivityRewardDispatcher{Authority: httpAuthority{actorForHTTP(t)}, Service: service}

	response := dispatcher.Dispatch(context.Background(), activityReq(231, map[string]any{"activity_id": int64(1003)}, time.Unix(500, 0).UTC()))
	if response.HTTPStatus != http.StatusOK {
		t.Fatalf("status = %d body = %#v", response.HTTPStatus, response.Body)
	}
	if child.calls != 1 || child.lastID != 1003 {
		t.Fatalf("the daily child was not reached: %+v", child)
	}
	if response.Body["activity_id"] != int64(1003) || response.Body["sign_times"] != int64(0) {
		t.Fatalf("body = %#v", response.Body)
	}
	replyconformance.Check(t, 231, response.Body)
}

func TestActivityRewardMID231KeepsTheNoAwardRefusals(t *testing.T) {
	t.Run("ordinary activity without award_id is malformed", func(t *testing.T) {
		child := &stockDailyChild{}
		service := stockDailyService(t, 1003, child, true)
		dispatcher := ActivityRewardDispatcher{Authority: httpAuthority{actorForHTTP(t)}, Service: service}
		response := dispatcher.Dispatch(context.Background(), activityReq(231, map[string]any{"activity_id": int64(1071)}, time.Unix(500, 0).UTC()))
		if response.HTTPStatus != http.StatusBadRequest || response.Body["error_code"] != unprovenRefusalCode {
			t.Fatalf("status = %d body = %#v", response.HTTPStatus, response.Body)
		}
		if child.calls != 0 {
			t.Fatalf("a malformed request reached the child: %+v", child)
		}
	})

	t.Run("a removed 1109 module keeps its refusal", func(t *testing.T) {
		child := &stockDailyChild{}
		service := stockDailyService(t, 1109, child, false)
		dispatcher := ActivityRewardDispatcher{Authority: httpAuthority{actorForHTTP(t)}, Service: service}
		response := dispatcher.Dispatch(context.Background(), activityReq(231, map[string]any{"activity_id": int64(1109)}, time.Unix(500, 0).UTC()))
		if response.HTTPStatus != http.StatusConflict || response.Body["error_code"] != unprovenRefusalCode {
			t.Fatalf("status = %d body = %#v", response.HTTPStatus, response.Body)
		}
		if child.calls != 0 {
			t.Fatalf("the removed module reached the child: %+v", child)
		}
	})

	t.Run("an unavailable daily child is a transient fault", func(t *testing.T) {
		child := &stockDailyChild{err: appevents.ErrUnavailable}
		service := stockDailyService(t, 1003, child, true)
		dispatcher := ActivityRewardDispatcher{Authority: httpAuthority{actorForHTTP(t)}, Service: service}
		response := dispatcher.Dispatch(context.Background(), activityReq(231, map[string]any{"activity_id": int64(1003)}, time.Unix(500, 0).UTC()))
		if response.HTTPStatus != http.StatusServiceUnavailable {
			t.Fatalf("status = %d body = %#v", response.HTTPStatus, response.Body)
		}
		if child.calls != 1 {
			t.Fatalf("the unavailable child was not reached: %+v", child)
		}
	})
}
