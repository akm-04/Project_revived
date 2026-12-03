package stockruntime

import (
	"context"
	"net/http"
	"testing"
	"time"

	appevents "gxb.local/backend/v2/internal/application/events"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/protocol/replyconformance"
)

type foundationRewardPort struct {
	claimResult  appevents.ClaimResult
	dailyResult  appevents.ClaimResult
	err          error
	daily        bool
	claimCalls   int
	dailyCalls   int
	lastActivity int64
	lastTier     int64
	lastChoice   int
}

func (port *foundationRewardPort) Claim(_ context.Context, _ identity.ActorContext, _ operation.Context, activityID, tierID int64, choice int) (appevents.ClaimResult, error) {
	port.claimCalls++
	port.lastActivity, port.lastTier, port.lastChoice = activityID, tierID, choice
	return port.claimResult, port.err
}

func (port *foundationRewardPort) ClaimDaily(_ context.Context, _ identity.ActorContext, _ operation.Context, activityID int64) (appevents.ClaimResult, error) {
	port.dailyCalls++
	port.lastActivity = activityID
	return port.dailyResult, port.err
}

func (port *foundationRewardPort) DailyClaimAvailable(int64) bool {
	return port.daily
}

func foundationRewardDispatcher(t *testing.T, port *foundationRewardPort) ActivityRewardDispatcher {
	t.Helper()
	return ActivityRewardDispatcher{Authority: httpAuthority{actorForHTTP(t)}, Service: port}
}

func foundationAward() []map[string]any {
	return []map[string]any{{"table_id": int64(50001003), "item_num": int64(1), "is_partner": false, "to_stone": false}}
}

func TestActivityRewardMID231MapsOptionalCounters(t *testing.T) {
	zero, positive, lucky := int64(0), int64(3), int64(2)
	tests := []struct {
		name       string
		activityID int64
		result     appevents.ClaimResult
		wantSign   any
		wantLucky  any
		check      bool
	}{
		{name: "absent counters are omitted", activityID: 1071, result: appevents.ClaimResult{Awards: foundationAward()}},
		{name: "zero counters are present", activityID: 1003, result: appevents.ClaimResult{Awards: foundationAward(), SignTimes: &zero}, wantSign: int64(0), check: true},
		{name: "positive counters are present", activityID: 1003, result: appevents.ClaimResult{Awards: foundationAward(), SignTimes: &positive, LuckyStar: &lucky}, wantSign: positive, wantLucky: lucky, check: true},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			port := &foundationRewardPort{claimResult: test.result}
			response := foundationRewardDispatcher(t, port).Dispatch(context.Background(), activityReq(231, map[string]any{
				"activity_id": test.activityID, "award_id": int64(1), "sub_award_id": int64(1),
			}, time.Unix(500, 0).UTC()))
			if response.HTTPStatus != http.StatusOK {
				t.Fatalf("status = %d body = %#v", response.HTTPStatus, response.Body)
			}
			gotSign, hasSign := response.Body["sign_times"]
			gotLucky, hasLucky := response.Body["lucky_star"]
			if test.wantSign == nil {
				if hasSign {
					t.Fatalf("sign_times must be absent: %#v", response.Body)
				}
			} else if !hasSign || gotSign != test.wantSign {
				t.Fatalf("sign_times = %#v, want %#v", gotSign, test.wantSign)
			}
			if test.wantLucky == nil {
				if hasLucky {
					t.Fatalf("lucky_star must be absent: %#v", response.Body)
				}
			} else if !hasLucky || gotLucky != test.wantLucky {
				t.Fatalf("lucky_star = %#v, want %#v", gotLucky, test.wantLucky)
			}
			if response.Body["activity_id"] != test.activityID || port.lastActivity != test.activityID || port.lastTier != 1 || port.lastChoice != 1 {
				t.Fatalf("mapping changed the activity/tier: body %#v port %+v", response.Body, port)
			}
			if test.check {
				replyconformance.Check(t, 231, response.Body)
			}
		})
	}
}

func TestActivityRewardMID231DailyBranchUsesTheOwnerCapability(t *testing.T) {
	zero := int64(0)
	t.Run("daily capable activity answers", func(t *testing.T) {
		port := &foundationRewardPort{daily: true, dailyResult: appevents.ClaimResult{Awards: foundationAward(), SignTimes: &zero}}
		response := foundationRewardDispatcher(t, port).Dispatch(context.Background(), activityReq(231, map[string]any{"activity_id": int64(1109)}, time.Unix(500, 0).UTC()))
		if response.HTTPStatus != http.StatusOK || response.Body["sign_times"] != int64(0) {
			t.Fatalf("status = %d body = %#v", response.HTTPStatus, response.Body)
		}
		if port.dailyCalls != 1 || port.claimCalls != 0 || port.lastActivity != 1109 {
			t.Fatalf("daily dispatch = %+v", port)
		}
		replyconformance.Check(t, 231, response.Body)
	})
	t.Run("ordinary activity without award_id is malformed", func(t *testing.T) {
		port := &foundationRewardPort{daily: false}
		response := foundationRewardDispatcher(t, port).Dispatch(context.Background(), activityReq(231, map[string]any{"activity_id": int64(1071)}, time.Unix(500, 0).UTC()))
		if response.HTTPStatus != http.StatusBadRequest || response.Body["error_code"] != unprovenRefusalCode {
			t.Fatalf("status = %d body = %#v", response.HTTPStatus, response.Body)
		}
		if port.dailyCalls != 0 || port.claimCalls != 0 {
			t.Fatalf("a malformed request reached the owner: %+v", port)
		}
	})
	t.Run("a removed module keeps its refusal", func(t *testing.T) {
		port := &foundationRewardPort{daily: true, err: appevents.ErrClaimRejected}
		response := foundationRewardDispatcher(t, port).Dispatch(context.Background(), activityReq(231, map[string]any{"activity_id": int64(1109)}, time.Unix(500, 0).UTC()))
		if response.HTTPStatus != http.StatusConflict || response.Body["error_code"] != unprovenRefusalCode {
			t.Fatalf("status = %d body = %#v", response.HTTPStatus, response.Body)
		}
		if port.dailyCalls != 1 {
			t.Fatalf("daily calls = %d", port.dailyCalls)
		}
	})
}

func TestActivityRewardMID231KeepsBaseInfo(t *testing.T) {
	port := &foundationRewardPort{claimResult: appevents.ClaimResult{
		Awards:   foundationAward(),
		BaseInfo: map[string]any{"daily_awarded": true, "whole_awarded": false},
	}}
	response := foundationRewardDispatcher(t, port).Dispatch(context.Background(), activityReq(231, map[string]any{
		"activity_id": int64(1103), "award_id": int64(1), "sub_award_id": int64(1),
	}, time.Unix(500, 0).UTC()))
	if response.HTTPStatus != http.StatusOK {
		t.Fatalf("status = %d body = %#v", response.HTTPStatus, response.Body)
	}
	baseInfo, ok := response.Body["base_info"].(map[string]any)
	if !ok || baseInfo["daily_awarded"] != true || baseInfo["whole_awarded"] != false {
		t.Fatalf("base_info = %#v", response.Body["base_info"])
	}
	replyconformance.Check(t, 231, response.Body)
}
