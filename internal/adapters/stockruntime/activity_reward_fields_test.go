package stockruntime

import (
	"context"
	"encoding/json"
	"net/http"
	"reflect"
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
	lastChoices  []int64
	choicesSeen  bool
}

func (port *foundationRewardPort) Claim(_ context.Context, _ identity.ActorContext, _ operation.Context, request appevents.RewardRequest) (appevents.ClaimResult, error) {
	port.claimCalls++
	port.lastActivity, port.lastTier, port.lastChoice = request.ActivityID, request.AwardID, request.Choice
	port.lastChoices, port.choicesSeen = request.ChoiceIDs, request.ChoiceIDs != nil
	return port.claimResult, port.err
}

func (port *foundationRewardPort) ClaimDaily(_ context.Context, _ identity.ActorContext, _ operation.Context, activityID int64) (appevents.ClaimResult, error) {
	port.dailyCalls++
	port.lastActivity = activityID
	return port.dailyResult, port.err
}

func (port *foundationRewardPort) ClaimDraw(_ context.Context, _ identity.ActorContext, _ operation.Context, activityID, subAwardID int64) (appevents.ClaimResult, error) {
	port.dailyCalls++
	port.lastActivity, port.lastTier = activityID, subAwardID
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

func TestActivityRewardMID231ParsesChoiceIDs(t *testing.T) {
	tests := []struct {
		name    string
		value   any
		present bool
		want    []int64
	}{
		{name: "absent"},
		{name: "array", value: []any{json.Number("101"), json.Number("102")}, present: true, want: []int64{101, 102}},
		{name: "scalar", value: json.Number("5"), present: true, want: []int64{5}},
		{name: "empty array", value: []any{}, present: true, want: []int64{}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			params := map[string]any{"activity_id": int64(1044), "award_id": int64(1)}
			if test.present {
				params["choice_ids"] = test.value
			}
			port := &foundationRewardPort{}
			response := foundationRewardDispatcher(t, port).Dispatch(context.Background(), activityReq(231, params, time.Unix(500, 0).UTC()))
			if response.HTTPStatus != http.StatusOK || port.claimCalls != 1 {
				t.Fatalf("status=%d calls=%d body=%#v", response.HTTPStatus, port.claimCalls, response.Body)
			}
			if !reflect.DeepEqual(port.lastChoices, test.want) || port.choicesSeen != (test.want != nil) {
				t.Fatalf("choice_ids=%v seen=%v want=%v", port.lastChoices, port.choicesSeen, test.want)
			}
		})
	}
}

func TestActivityRewardMID231RejectsMalformedChoiceIDs(t *testing.T) {
	tests := []struct {
		name  string
		value any
	}{
		{name: "bool", value: true},
		{name: "object", value: map[string]any{"id": int64(1)}},
		{name: "fractional", value: json.Number("1.5")},
		{name: "nested array", value: []any{[]any{int64(1)}}},
		{name: "numeric string", value: "5"},
		{name: "array numeric string", value: []any{"5"}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			port := &foundationRewardPort{}
			response := foundationRewardDispatcher(t, port).Dispatch(context.Background(), activityReq(231, map[string]any{
				"activity_id": int64(1044), "award_id": int64(1), "choice_ids": test.value,
			}, time.Unix(500, 0).UTC()))
			if response.HTTPStatus != http.StatusBadRequest || response.Body["error"] != "invalid_activity_reward_parameter" {
				t.Fatalf("status=%d body=%#v", response.HTTPStatus, response.Body)
			}
			if port.claimCalls != 0 {
				t.Fatalf("malformed choice_ids reached the owner: %d", port.claimCalls)
			}
		})
	}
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
func TestActivityRewardMID231TypedZongziFields(t *testing.T) {
	port := &foundationRewardPort{claimResult: appevents.ClaimResult{
		Awards:   foundationAward(),
		Counters: map[string]int64{"zongzi_id": 3},
		ActivityInfo: map[string]any{
			"day_count": int64(1), "gift_count": int64(2), "award_time": int64(500),
			"rewarded_pos": []int64{0, 0, 1, 0, 0},
		},
		WrapAwardBlock: true,
	}}
	response := foundationRewardDispatcher(t, port).Dispatch(context.Background(), activityReq(231, map[string]any{
		"activity_id": int64(1061), "award_id": int64(3),
	}, time.Unix(500, 0).UTC()))
	if response.HTTPStatus != http.StatusOK {
		t.Fatalf("status = %d body = %#v", response.HTTPStatus, response.Body)
	}
	award, ok := response.Body["award"].(map[string]any)
	if !ok || award["awards"] == nil {
		t.Fatalf("award = %#v", response.Body["award"])
	}
	info, ok := response.Body["activity_info"].(map[string]any)
	if !ok || info["gift_count"] != int64(2) || response.Body["zongzi_id"] != int64(3) {
		t.Fatalf("typed zongzi fields = %#v", response.Body)
	}
	replyconformance.Check(t, 231, response.Body)
}

func TestActivityRewardMID231RoutesSubAwardIDToTheDrawArm(t *testing.T) {
	port := &foundationRewardPort{daily: true, dailyResult: appevents.ClaimResult{
		Awards: foundationAward(), RecordInfo: &appevents.RecordInfo{CurNum: 1, Record: 0}}}
	response := foundationRewardDispatcher(t, port).Dispatch(context.Background(), activityReq(231, map[string]any{"activity_id": int64(1187), "sub_award_id": int64(1)}, time.Unix(500, 0).UTC()))
	if response.HTTPStatus != http.StatusOK {
		t.Fatalf("status = %d body = %#v", response.HTTPStatus, response.Body)
	}
	record, _ := response.Body["record_info"].(map[string]any)
	if record == nil || record["cur_num"] != int64(1) || record["record"] != int64(0) {
		t.Fatalf("record_info = %#v", response.Body["record_info"])
	}
	if port.dailyCalls != 1 || port.claimCalls != 0 || port.lastActivity != 1187 || port.lastTier != 1 {
		t.Fatalf("draw dispatch = %+v", port)
	}

	for _, bad := range []any{int64(0), "x"} {
		port = &foundationRewardPort{daily: true}
		response = foundationRewardDispatcher(t, port).Dispatch(context.Background(), activityReq(231, map[string]any{"activity_id": int64(1187), "sub_award_id": bad}, time.Unix(500, 0).UTC()))
		if response.HTTPStatus != http.StatusBadRequest || port.dailyCalls != 0 {
			t.Fatalf("sub_award_id %#v: status %d port %+v", bad, response.HTTPStatus, port)
		}
	}

	port = &foundationRewardPort{daily: true, dailyResult: appevents.ClaimResult{Awards: foundationAward()}}
	response = foundationRewardDispatcher(t, port).Dispatch(context.Background(), activityReq(231, map[string]any{"activity_id": int64(1109)}, time.Unix(500, 0).UTC()))
	if response.HTTPStatus != http.StatusOK || port.dailyCalls != 1 || port.lastTier != 0 {
		t.Fatalf("daily arm = %+v status %d", port, response.HTTPStatus)
	}
}
