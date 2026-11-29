package stockruntime

import (
	"context"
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
	Claim(context.Context, identity.ActorContext, operation.Context, int64, int64, int) (appevents.ClaimResult, error)
	ClaimDaily(context.Context, identity.ActorContext, operation.Context, int64) (appevents.ClaimResult, error)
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
	if _, present := req.Envelope.Params["award_id"]; !present {
		// 1109's notebook claim is the one client request with no award_id
		// (Activities.lua:132-143; ZR R18). Every other activity still needs it.
		if activityID != 1109 {
			return failureReply(malformed("invalid_activity_reward_parameter"))
		}
		result, err := d.Service.ClaimDaily(c, actor, req.Envelope.Operation, activityID)
		if err != nil {
			return failureFromRows(activityRewardFailureRows, err)
		}
		awards := result.Awards
		if awards == nil {
			awards = []map[string]any{}
		}
		return httpedge.Response{HTTPStatus: http.StatusOK, Body: map[string]any{"awards": awards, "activity_id": activityID}}
	}
	tierID, secondErr := requiredInt64(req.Envelope.Params, "award_id")
	if secondErr != nil || tierID <= 0 {
		return failureReply(malformed("invalid_activity_reward_parameter"))
	}
	choice := int64(0)
	if _, present := req.Envelope.Params["sub_award_id"]; present {
		parsed, choiceErr := requiredInt64(req.Envelope.Params, "sub_award_id")
		if choiceErr != nil {
			return failureReply(malformed("invalid_activity_reward_parameter"))
		}
		choice = parsed
	}
	result, err := d.Service.Claim(c, actor, req.Envelope.Operation, activityID, tierID, int(choice))
	if err != nil {
		return failureFromRows(activityRewardFailureRows, err)
	}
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
	return httpedge.Response{HTTPStatus: http.StatusOK, Body: body}
}

// EA-7: every MID 231 refusal is 409 with the D5 unproven code; only an absent
// owner is a transient fault.
var activityRewardFailureRows = []failureRow{
	{match: appevents.ErrClaimMalformed, class: failureMalformed, detail: "invalid_activity_reward_parameter"},
	{match: appevents.ErrClaimRejected, class: failureRefusal, code: unprovenRefusalCode},
	{match: economy.ErrInsufficientBalance, class: failureRefusal, balance: true},
	{match: appevents.ErrUnavailable, class: failureUnavailable},
}
