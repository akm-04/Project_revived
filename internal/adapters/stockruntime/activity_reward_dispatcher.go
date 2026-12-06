package stockruntime

import (
	"context"
	"fmt"
	"net/http"

	appevents "gxb.local/backend/v2/internal/application/events"
	rt "gxb.local/backend/v2/internal/application/realtimeauth"
	"gxb.local/backend/v2/internal/domain/economy"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/protocol/httpedge"
)

// ActivityRewardMIDs is the generic activity award surface: MID 231 for the
// tiered claim path and MID 3106 for event 1149's skin purchase.
var ActivityRewardMIDs = []uint16{231, 3106}

// ActivityRewardPort is the events owner's MID 231 claim.
type ActivityRewardPort interface {
	Claim(context.Context, identity.ActorContext, operation.Context, appevents.RewardRequest) (appevents.ClaimResult, error)
	ClaimDaily(context.Context, identity.ActorContext, operation.Context, int64) (appevents.ClaimResult, error)
	// ClaimDraw is the no-award branch for a client that sends sub_award_id
	// instead of award_id: event 1187's 1x/10x capsule pull.
	ClaimDraw(context.Context, identity.ActorContext, operation.Context, int64, int64) (appevents.ClaimResult, error)
	// DailyClaimAvailable is the owner's capability answer for a request with
	// no award_id; the dispatcher keeps no activity-id list of its own.
	DailyClaimAvailable(int64) bool
}

// ActivityRewardDispatcher serves MID 231. The client request carries
// activity_id, award_id (tier) and sub_award_id (choice) and reads only
// `awards` (Activities.lua:141-147, Activity1071.lua:190-205).
type ActivityRewardDispatcher struct {
	Authority rt.GameplayAuthorityPort
	Service   ActivityRewardPort
}

func (d ActivityRewardDispatcher) Dispatch(c context.Context, req httpedge.DispatchRequest) httpedge.Response {
	actor, fail := (HeroDispatcher{Authority: d.Authority}).actor(c, req)
	if fail != nil {
		return *fail
	}
	if d.Service == nil {
		return failureReply(defect(nil))
	}
	activityID, firstErr := requiredInt64(req.Envelope.Params, "activity_id")
	if firstErr != nil || activityID <= 0 {
		return failureReply(malformed("invalid_activity_reward_parameter"))
	}
	awardID := int64(0)
	_, awardPresent := req.Envelope.Params["award_id"]
	if awardPresent {
		parsed, awardErr := requiredInt64(req.Envelope.Params, "award_id")
		if awardErr != nil || parsed < 0 {
			return failureReply(malformed("invalid_activity_reward_parameter"))
		}
		awardID = parsed
	}
	if awardID == 0 {
		// The owner decides which MINIGAME child serves a no-award request;
		// every other activity still needs a positive award_id (ZR R18). The
		// Snow Fight background swing is award_id 0 with sub_award_id = type
		// (SnowBallWindow.lua:412).
		if !d.Service.DailyClaimAvailable(activityID) {
			return failureReply(malformed("invalid_activity_reward_parameter"))
		}
		// Event 1187 sends sub_award_id (1 or 2) with no award_id
		// (Activity1187.lua:77,112). The draw arm keeps both fields apart.
		if _, present := req.Envelope.Params["sub_award_id"]; present {
			subAwardID, subErr := requiredInt64(req.Envelope.Params, "sub_award_id")
			if subErr != nil || subAwardID < 0 || (!awardPresent && subAwardID == 0) {
				return failureReply(malformed("invalid_activity_reward_parameter"))
			}
			if subAwardID > 0 {
				result, err := d.Service.ClaimDraw(c, actor, req.Envelope.Operation, activityID, subAwardID)
				if err != nil {
					return failureFromRows(activityRewardFailureRows, err)
				}
				return httpedge.Response{HTTPStatus: http.StatusOK, Body: activityRewardReply(result, activityID)}
			}
		}
		result, err := d.Service.ClaimDaily(c, actor, req.Envelope.Operation, activityID)
		if err != nil {
			return failureFromRows(activityRewardFailureRows, err)
		}
		return httpedge.Response{HTTPStatus: http.StatusOK, Body: activityRewardReply(result, activityID)}
	}
	tierID := awardID
	choice := int64(0)
	if _, present := req.Envelope.Params["sub_award_id"]; present {
		parsed, choiceErr := requiredInt64(req.Envelope.Params, "sub_award_id")
		if choiceErr != nil {
			return failureReply(malformed("invalid_activity_reward_parameter"))
		}
		choice = parsed
	}
	choiceIDs, _, listErr := optionalInt64List(req.Envelope.Params, "choice_ids")
	if listErr != nil {
		return failureReply(malformed("invalid_activity_reward_parameter"))
	}
	result, err := d.Service.Claim(c, actor, req.Envelope.Operation, appevents.RewardRequest{
		ActivityID: activityID, AwardID: tierID, Choice: int(choice), HasAward: true, ChoiceIDs: choiceIDs,
	})
	if err != nil {
		return failureFromRows(activityRewardFailureRows, err)
	}
	return httpedge.Response{HTTPStatus: http.StatusOK, Body: activityRewardReply(result, activityID)}
}

// optionalInt64List parses the stock MID 231 choice_ids: absent, one scalar
// number, or an array of numbers. A malformed element refuses the whole request.
func optionalInt64List(m map[string]any, key string) ([]int64, bool, error) {
	value, present := m[key]
	if !present {
		return nil, false, nil
	}
	if list, ok := value.([]any); ok {
		out := make([]int64, 0, len(list))
		for _, element := range list {
			if _, isString := element.(string); isString {
				return nil, false, fmt.Errorf("invalid %s", key)
			}
			number, err := scalarInt64(element, key)
			if err != nil {
				return nil, false, err
			}
			out = append(out, number)
		}
		return out, true, nil
	}
	if _, isString := value.(string); isString {
		return nil, false, fmt.Errorf("invalid %s", key)
	}
	number, err := scalarInt64(value, key)
	if err != nil {
		return nil, false, err
	}
	return []int64{number}, true, nil
}

// activityRewardReply is the one MID 231 success mapping, shared by the tier
// and daily branches. Optional transport counters map when non-nil, including
// zero, and are never emitted when absent.
func activityRewardReply(result appevents.ClaimResult, activityID int64) map[string]any {
	awards := result.Awards
	if awards == nil {
		awards = []map[string]any{}
	}
	body := map[string]any{"awards": awards, "activity_id": activityID}
	// A child whose client assigns the refreshed details after a claim (1103)
	// answers base_info; the consumer list marks it REQUIRED for that branch.
	if result.BaseInfo != nil {
		body["base_info"] = result.BaseInfo
	}
	if result.SignTimes != nil {
		body["sign_times"] = *result.SignTimes
	}
	if result.LuckyStar != nil {
		body["lucky_star"] = *result.LuckyStar
	}
	// Event 1029's client assigns gift_times/award_time and reads server_time
	// from the same reply (Activity1029.lua:168-169,187).
	if result.GiftTimes != nil {
		body["gift_times"] = *result.GiftTimes
	}
	if result.AwardTime != nil {
		body["award_time"] = *result.AwardTime
	}
	if result.ServerTime != nil {
		body["server_time"] = *result.ServerTime
	}
	// Event 1187's pull reads record_info from the same reply
	// (Activity1187.lua:131).
	if result.RecordInfo != nil {
		body["record_info"] = map[string]any{"cur_num": result.RecordInfo.CurNum, "record": result.RecordInfo.Record}
	}
	// Event 1066 assigns the refreshed act_info.award_flag after a claim
	// (Activity1066.lua:186).
	if result.AwardFlags != nil {
		body["act_info"] = map[string]any{"award_flag": result.AwardFlags}
	}
	// Event 1085's claim answers the claimed wish and its author's profile
	// (Activity1085.lua:105-110).
	if result.PrayMsg != nil {
		body["pray_msg"] = *result.PrayMsg
	}
	if result.PrayPlayer != nil {
		prayer := result.PrayPlayer
		body["pray_player"] = map[string]any{
			"player_id":       prayer.PlayerID,
			"player_name":     prayer.PlayerName,
			"lev":             prayer.Level,
			"region":          prayer.Region,
			"avatar_id":       prayer.AvatarID,
			"avatar_frame_id": prayer.AvatarFrameID,
		}
	}
	// The application validated every counter name against the module's
	// declaration before returning it; the adapter only merges the values.
	for name, value := range result.Counters {
		body[name] = value
	}
	if result.ActivityInfo != nil {
		body["activity_info"] = result.ActivityInfo
	}
	// Event 1144 assigns the refreshed per-row purchase counter after an
	// exchange (Sakura2018.lua:92-94).
	if result.BuyTimes != nil {
		body["buy_times"] = result.BuyTimes
	}
	// Event 1171 assigns the refreshed num_map/is_awarded and event 1055 the
	// refreshed scratch_status/card_pos after a claim (Activity1171.lua:95-118,
	// Activity1055.lua:432-434).
	if result.NumMap != nil {
		body["num_map"] = result.NumMap
	}
	if result.IsAwarded != nil {
		body["is_awarded"] = result.IsAwarded
	}
	if result.ScratchStatus != nil {
		body["scratch_status"] = result.ScratchStatus
	}
	if result.CardPos != nil {
		body["card_pos"] = result.CardPos
	}
	// Event 1070's dig reply carries the refreshed board, its special flags and
	// the exit cell (StarTreasureMainWindow.lua:430-452). They stay off the wire
	// when absent.
	if result.ShadowMap != nil {
		body["shadow_map"] = result.ShadowMap
	}
	if result.AwardStatus != nil {
		body["award_status"] = result.AwardStatus
	}
	if result.HoleLocation != nil {
		body["hole_location"] = *result.HoleLocation
	}
	if result.WrapAwardBlock {
		body["award"] = map[string]any{"awards": awards}
	}
	return body
}

// EA-7: every MID 231 refusal is 409 with the D5 unproven code; only an absent
// owner is a transient fault.
var activityRewardFailureRows = []failureRow{
	{match: appevents.ErrClaimMalformed, class: failureMalformed, detail: "invalid_activity_reward_parameter"},
	{match: appevents.ErrClaimRejected, class: failureRefusal, code: unprovenRefusalCode},
	{match: economy.ErrInsufficientBalance, class: failureRefusal, balance: true},
	{match: appevents.ErrUnavailable, class: failureUnavailable},
}
