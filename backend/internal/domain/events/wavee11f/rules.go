package wavee11f

import (
	"errors"
	"fmt"
)

var (
	// ErrInvalid is a request or table the rules cannot express.
	ErrInvalid = errors.New("wave e11f: invalid request")
	// ErrRefused is one permanent rule refusal.
	ErrRefused = errors.New("wave e11f: refused")
)

// PushRecord is one recorded push of a giftpush2.lua offer.
type PushRecord struct {
	ChargeID int64
	PushTime int64
}

// GiftPushConditionInfo is the MID 2995 object the client reads as
// reply.condition_info: only condition_16 is server-counted (GiftPush.lua:74,
// 92-107). A zero count is still sent explicitly.
func GiftPushConditionInfo(conditionCount int64) map[string]any {
	return map[string]any{"condition_info": map[string]any{
		fmt.Sprintf("condition_%d", GiftPushBackendCondition): clamp(conditionCount, 0, 1<<31-1),
	}}
}

// GiftPushDetails is the activity-details object app/model/GiftPush.lua reads
// as details.condition_info and details.gift_infos (GiftPush.lua:64-135).
// Every list is []any so the details clone never sees a typed slice.
func GiftPushDetails(conditionCount int64, pushes []PushRecord) map[string]any {
	details := GiftPushConditionInfo(conditionCount)
	giftInfos := make([]any, 0, len(pushes))
	for _, push := range pushes {
		giftInfos = append(giftInfos, map[string]any{
			"gift_id":   push.ChargeID,
			"push_time": push.PushTime,
		})
	}
	details["gift_infos"] = giftInfos
	return details
}

// GiftPushConditionAllowed gates one GIFT_PUSH_CONDITION_COUNT increment: only
// the backend-counted condition, and a bounded delta.
func GiftPushConditionAllowed(condition, count int64) error {
	if condition != GiftPushBackendCondition {
		return fmt.Errorf("%w: condition %d", ErrInvalid, condition)
	}
	if count < 1 || count > GiftPushMaxConditionDelta {
		return fmt.Errorf("%w: count %d", ErrInvalid, count)
	}
	return nil
}

// TutorCampaignState is one campaign's stored progress: attempts used, the best
// star, today's resets and the borrowed-hero use counts.
type TutorCampaignState struct {
	Campaign       TutorCampaign
	ChallengeTimes int64
	Star           int64
	ResetHeroTimes int64
	RentHeroUses   map[string]int64
}

// TutorCampaignInfo is the per-campaign object Tutor.lua and the tutor windows
// read (TutorExamWindow.lua:104-160, TutorExamDetailWindow.lua:151-316,
// TutorInstructorWindow.lua:143-177): campaign_id, challenge_times, star,
// reset_hero_times and rent_heroes (hero id -> use count). rent_heroes is never
// nil because the client indexes it directly.
func TutorCampaignInfo(state TutorCampaignState) map[string]any {
	rentHeroes := make(map[string]any, len(state.RentHeroUses))
	for heroID, used := range state.RentHeroUses {
		rentHeroes[heroID] = used
	}
	return map[string]any{
		"campaign_id":      state.Campaign.ID,
		"challenge_times":  clamp(state.ChallengeTimes, 0, state.Campaign.ChallengeTimes),
		"star":             clamp(state.Star, 0, TutorMaxStar),
		"reset_hero_times": clamp(state.ResetHeroTimes, 0, 1<<31-1),
		"rent_heroes":      rentHeroes,
	}
}

// TutorDetails is the activity-details and MID 2755 object Tutor.lua stores as
// campaignInfos: keyed by campaign id string, one TutorCampaignInfo each.
func TutorDetails(states []TutorCampaignState) map[string]any {
	infos := make(map[string]any, len(states))
	for _, state := range states {
		infos[fmt.Sprintf("%d", state.Campaign.ID)] = TutorCampaignInfo(state)
	}
	return map[string]any{"campaign_infos": infos}
}

// TutorEndAllowed gates one campaign clear on the mode, the reported star and
// the table's challenge_times attempts (activity_tutor_campaign.lua).
func TutorEndAllowed(campaign TutorCampaign, mode, star, used int64) error {
	switch mode {
	case TutorModeNormal, TutorModeHard:
	default:
		return fmt.Errorf("%w: tutor mode %d", ErrInvalid, mode)
	}
	if star < 0 || star > TutorMaxStar {
		return fmt.Errorf("%w: star %d", ErrInvalid, star)
	}
	if used < 0 {
		return fmt.Errorf("%w: attempts used %d", ErrInvalid, used)
	}
	if used >= campaign.ChallengeTimes {
		return fmt.Errorf("%w: campaign %d used all %d attempts", ErrRefused, campaign.ID, campaign.ChallengeTimes)
	}
	return nil
}

// TutorResetAllowed gates one borrowed-hero reset on misc.lua
// activity_tutor_campaign_reset_limit, which the client reads as a daily limit
// (TutorExamDetailWindow.lua:151).
func TutorResetAllowed(resetTimes int64) error {
	if resetTimes < 0 {
		return fmt.Errorf("%w: resets %d", ErrInvalid, resetTimes)
	}
	if resetTimes >= TutorResetLimit {
		return fmt.Errorf("%w: the daily reset limit of %d is spent", ErrRefused, TutorResetLimit)
	}
	return nil
}

// TutorBestStar keeps the highest star the player earned on a campaign.
func TutorBestStar(current, reported int64) int64 {
	if reported > current {
		return reported
	}
	return current
}

func clamp(value, low, high int64) int64 {
	if value < low {
		return low
	}
	if value > high {
		return high
	}
	return value
}
