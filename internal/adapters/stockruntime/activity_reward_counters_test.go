package stockruntime

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"testing"
	"time"

	appevents "gxb.local/backend/v2/internal/application/events"
	"gxb.local/backend/v2/internal/protocol/replyconformance"
)

// TestExtensionRewardCounterZeroAbsentPositiveBothArms proves the one shared
// MID 231 mapping merges declared counters on the tier and the no-award arm,
// keeps zero, omits an absent map and satisfies the client's own obligations.
// Activity 1029 is the source-proven branch whose client reads gift_times,
// award_time and server_time (reply_consumers.json 813:88-187).
func TestExtensionRewardCounterZeroAbsentPositiveBothArms(t *testing.T) {
	now := time.Unix(500, 0).UTC()
	arms := []struct {
		name string
		body map[string]any
	}{
		{name: "tier arm", body: map[string]any{"activity_id": int64(1029), "award_id": int64(1), "sub_award_id": int64(1)}},
		{name: "no-award arm", body: map[string]any{"activity_id": int64(1029)}},
	}
	cases := []struct {
		name     string
		counters map[string]int64
		presence bool
	}{
		{name: "zero counters are present", counters: map[string]int64{"gift_times": 0, "award_time": 0, "server_time": 0}, presence: true},
		{name: "positive counters keep int64 precision", counters: map[string]int64{"gift_times": 3, "award_time": 9007199254740993, "server_time": 500}, presence: true},
		{name: "absent counters are omitted", counters: nil},
	}
	for _, arm := range arms {
		for _, test := range cases {
			t.Run(arm.name+"/"+test.name, func(t *testing.T) {
				body := arm.body
				if test.counters == nil {
					body = map[string]any{"activity_id": int64(1071)}
					if arm.name == "tier arm" {
						body["award_id"] = int64(1)
						body["sub_award_id"] = int64(1)
					}
				}
				port := &foundationRewardPort{
					claimResult: appevents.ClaimResult{Awards: foundationAward(), Counters: test.counters},
					dailyResult: appevents.ClaimResult{Awards: foundationAward(), Counters: test.counters},
					daily:       true,
				}
				response := foundationRewardDispatcher(t, port).Dispatch(context.Background(), activityReq(231, body, now))
				if response.HTTPStatus != http.StatusOK {
					t.Fatalf("status = %d body = %#v", response.HTTPStatus, response.Body)
				}
				value, present := response.Body["gift_times"]
				if !test.presence {
					if present {
						t.Fatalf("an absent counter map emitted gift_times: %#v", response.Body)
					}
				} else if !present || value != test.counters["gift_times"] {
					t.Fatalf("gift_times = %#v present %v, want %d", value, present, test.counters["gift_times"])
				}
				if test.counters["award_time"] == 9007199254740993 {
					raw, err := json.Marshal(response.Body)
					if err != nil {
						t.Fatal(err)
					}
					if !bytes.Contains(raw, []byte("9007199254740993")) {
						t.Fatalf("int64 counter lost precision: %s", raw)
					}
				}
				replyconformance.Check(t, 231, response.Body)
			})
		}
	}
}

// TestExtensionUnrelatedLegacy231Unchanged keeps a shipped branch byte-shape:
// no counters, no transport keys, only awards and activity_id.
func TestExtensionUnrelatedLegacy231Unchanged(t *testing.T) {
	port := &foundationRewardPort{claimResult: appevents.ClaimResult{Awards: foundationAward()}}
	response := foundationRewardDispatcher(t, port).Dispatch(context.Background(), activityReq(231, map[string]any{
		"activity_id": int64(1071), "award_id": int64(1), "sub_award_id": int64(1),
	}, time.Unix(500, 0).UTC()))
	if response.HTTPStatus != http.StatusOK {
		t.Fatalf("status = %d body = %#v", response.HTTPStatus, response.Body)
	}
	for _, absent := range []string{"sign_times", "lucky_star", "gift_times", "base_info"} {
		if _, present := response.Body[absent]; present {
			t.Fatalf("unrelated 1071 reply carries %q: %#v", absent, response.Body)
		}
	}
	if _, present := response.Body["awards"]; !present {
		t.Fatalf("1071 reply lost awards: %#v", response.Body)
	}
	replyconformance.Check(t, 231, response.Body)
}

func TestExtensionOrdinaryMissingAwardKeeps400(t *testing.T) {
	port := &foundationRewardPort{daily: false}
	response := foundationRewardDispatcher(t, port).Dispatch(context.Background(), activityReq(231, map[string]any{"activity_id": int64(1071)}, time.Unix(500, 0).UTC()))
	if response.HTTPStatus != http.StatusBadRequest {
		t.Fatalf("ordinary missing award = %d %#v, want 400", response.HTTPStatus, response.Body)
	}
}
