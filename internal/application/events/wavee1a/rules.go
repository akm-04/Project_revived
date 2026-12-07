// Package wavee1a applies the Wave E1 Leaf A activities: 1001 First Recharge,
// 1020 Seven-Day Goals, 1096 Monday Pack and 1099 Beginner Assist.
//
// The four activities share one shape: a MINIGAME module whose MID 229 details
// project a claim flag from an existing owner read, and whose MID 231 claim
// reserves one row of player_event_claims through the shared Entitlements
// service before granting an expanded gift box. None keeps a state table of its
// own, so adding them needs no migration.
//
// Every constant below is read from the stock client tables named beside it; the
// reward lines themselves come from the pinned content revision, never from a
// server literal.
package wavee1a

import (
	appevents "gxb.local/backend/v2/internal/application/events"
	"gxb.local/backend/v2/internal/domain/events"
)

const (
	// Client activity ids: app/common/enums.lua:1704 (FirstRecharge) and
	// activity.lua:25 (1001), :425 (1020), :1999 (1096), :2063 (1099).
	FirstRechargeActivityID  int64 = 1001
	SevenDayGoalActivityID   int64 = 1020
	MondayPackActivityID     int64 = 1096
	BeginnerAssistActivityID int64 = 1099

	// level_req of each activity row: activity.lua:40, :442, :2014, :2080.
	firstRechargeLevelRequirement  int64 = 1
	sevenDayGoalLevelRequirement   int64 = 5
	mondayPackLevelRequirement     int64 = 10
	beginnerAssistLevelRequirement int64 = 1

	// gift ids: activity.lua:29 (1001), misc.lua:3934-3935 (1096) and
	// activity_greenhand_gift.lua:11-25 (1099); 1020 comes from
	// activity_levelup.lua:11-31.
	firstRechargeGiftID int64 = 90001001
	mondayPackGiftID    int64 = 90001620

	// sevenDayGoalQualifyingLevel is the first activity_levelup.lua level.
	sevenDayGoalQualifyingLevel int64 = 37

	// beginnerAssistTierCount is the activity_greenhand_gift.lua row count.
	beginnerAssistTierCount = 3
)

// firstRechargeGiftIDs is activity_first_charge.lua:1-24 in row order: the
// three "top up any amount" choices FirstStoreConfirmAwardWindow sends as
// award_id 1..3. The activity row's own gift (90001001) stays the no-award
// claim, so a player who sends no award_id keeps the legacy behaviour.
var firstRechargeGiftIDs = [...]int64{90001736, 90001737, 90001738}

// FirstRechargeGift resolves one 1-based award_id to its activity_first_charge
// gift row.
func FirstRechargeGift(tier int64) (int64, bool) {
	if tier < 1 || tier > int64(len(firstRechargeGiftIDs)) {
		return 0, false
	}
	return firstRechargeGiftIDs[tier-1], true
}

// SevenDayGoalAward is one activity_levelup.lua row: the Academy level the
// client requires and the gift that level grants.
type SevenDayGoalAward struct {
	Level  int64
	GiftID int64
}

// sevenDayGoalAwards is activity_levelup.lua:11-31 in ascending level order.
var sevenDayGoalAwards = [...]SevenDayGoalAward{
	{Level: 37, GiftID: 90001019},
	{Level: 40, GiftID: 90001020},
	{Level: 43, GiftID: 90001021},
}

// beginnerAssistGears is misc.lua:3982-3983 greenhand_activity_gears.
var beginnerAssistGears = [...]int64{1200, 2400, 3600}

// beginnerAssistGifts is activity_greenhand_gift.lua:11-25 row order.
var beginnerAssistGifts = [...]int64{90001626, 90001627, 90001628}

// LevelRequirement returns the client activity row's level_req.
func LevelRequirement(activityID int64) (int64, bool) {
	switch activityID {
	case FirstRechargeActivityID:
		return firstRechargeLevelRequirement, true
	case SevenDayGoalActivityID:
		return sevenDayGoalLevelRequirement, true
	case MondayPackActivityID:
		return mondayPackLevelRequirement, true
	case BeginnerAssistActivityID:
		return beginnerAssistLevelRequirement, true
	default:
		return 0, false
	}
}

// GiftIDs lists the gift rows one activity's claim can grant. The module's
// catalogue gate expands every one of them from the pinned content revision.
func GiftIDs(activityID int64) []int64 {
	switch activityID {
	case FirstRechargeActivityID:
		return append([]int64{firstRechargeGiftID}, firstRechargeGiftIDs[:]...)
	case SevenDayGoalActivityID:
		ids := make([]int64, 0, len(sevenDayGoalAwards))
		for _, award := range sevenDayGoalAwards {
			ids = append(ids, award.GiftID)
		}
		return ids
	case MondayPackActivityID:
		return []int64{mondayPackGiftID}
	case BeginnerAssistActivityID:
		return append([]int64(nil), beginnerAssistGifts[:]...)
	default:
		return nil
	}
}

// SevenDayGoalGift selects the highest activity_levelup.lua row the player's
// Academy level reaches. The client renders one claim for the best row only.
func SevenDayGoalGift(level int64) (int64, bool) {
	giftID := int64(0)
	for _, award := range sevenDayGoalAwards {
		if level >= award.Level {
			giftID = award.GiftID
		}
	}
	return giftID, giftID != 0
}

// BeginnerAssistTier resolves one 1-based award_id to its charge threshold and
// gift row.
func BeginnerAssistTier(tier int64) (threshold, giftID int64, ok bool) {
	if tier < 1 || tier > beginnerAssistTierCount {
		return 0, 0, false
	}
	return beginnerAssistGears[tier-1], beginnerAssistGifts[tier-1], true
}

// FirstRechargeDetails is the 1001 MID 229/234 details object the windows
// Activity1001.lua:36,71,77 and FirstStoreUnlimitWindow.lua:216-218 read.
// charge is the lifetime qualifying charge the progress bar shows.
// Activity1001.lua checks can_award == 0 before is_awarded == 1, so can_award
// stays 1 once the player has charged even after claiming.
func FirstRechargeDetails(charge int64, claimed bool) map[string]any {
	return map[string]any{
		"award_id":   firstRechargeGiftID,
		"charge":     charge,
		"can_award":  flag(charge > 0),
		"is_awarded": flag(claimed),
	}
}

// SevenDayGoalDetails is the 1020 details object Activity1020.lua:50,53 and
// Activities.lua:551-553 read. A permanent occurrence reports end_time 0, which
// keeps the claim button enabled.
func SevenDayGoalDetails(endTime, level int64, levelKnown, claimed bool) map[string]any {
	return map[string]any{
		"end_time":   endTime,
		"can_award":  flag(levelKnown && level >= sevenDayGoalQualifyingLevel && !claimed),
		"is_awarded": flag(claimed),
	}
}

// MondayPackDetails is the 1096 details object Activity1096.lua:127-134 reads.
func MondayPackDetails(claimed bool) map[string]any {
	return map[string]any{"is_awarded": flag(claimed)}
}

// BeginnerAssistDetails is the 1099 details object Activity1099.lua:62-63,
// :90-104 and :127,159-165 read. is_awarded is always the three-row client
// vector: claimed tier ids packed from index 1 and zero-filled, so its Lua
// length (used as the gear index) is the tier count, not the claim count.
func BeginnerAssistDetails(charge int64, claimedTiers []int64) map[string]any {
	claimed := make(map[int64]struct{}, len(claimedTiers))
	for _, tier := range claimedTiers {
		claimed[tier] = struct{}{}
	}
	flags := make([]int64, beginnerAssistTierCount)
	position := 0
	for tier := int64(1); tier <= beginnerAssistTierCount; tier++ {
		if _, found := claimed[tier]; !found {
			continue
		}
		flags[position] = tier
		position++
	}
	return map[string]any{
		"charge_count": charge,
		"award_count":  int64(position),
		"is_awarded":   flags,
	}
}

// Module is one activity's EA-17 registration: the details builder, the
// lifecycle child, the pinned gift catalogue gate and the transactional MID 231
// arm are all the same child value.
func Module(child Child) appevents.Module {
	return appevents.Module{
		ActivityID:          child.ActivityID,
		Archetype:           events.ArchetypeMinigame,
		Details:             child,
		Minigame:            child,
		TransactionalClaims: child,
		Catalogue:           child,
	}
}

func flag(value bool) int64 {
	if value {
		return 1
	}
	return 0
}
