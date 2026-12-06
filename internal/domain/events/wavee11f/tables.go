// Package wavee11f holds the pure rules of the Wave E11F activities: 1222
// Gift Pack Push (giftpush2.lua, app/model/GiftPush.lua) and 1184 Tutoring
// (activity_tutor_campaign.lua, app/model/Tutor.lua). It reads no clock, SQL,
// transaction or wire type.
package wavee11f

import "strconv"

const (
	// ActivityGiftPushID is event 1222 (xyd.Activities.GiftPushNew).
	ActivityGiftPushID int64 = 1222
	// ActivityTutorID is event 1184 (xyd.Activities.Tutor).
	ActivityTutorID int64 = 1184

	// PolicyID is the in-force contract identity the receipts record.
	PolicyID = "I11A_EVENTS_V1"

	// GiftPushPushPeriod names the claim row one pushed offer leaves:
	// tier = giftpush2.lua charge id, one row per offer.
	GiftPushPushPeriod = "push"
	// GiftPushClickPeriod names the claim row GIFT_PUSH_NEW_CLICK leaves:
	// tier = charge id, one row per offer.
	GiftPushClickPeriod = "click"
	// GiftPushConditionPeriod names the rows of the one server-counted
	// condition, tier = increment sequence (GiftPush.lua:74 var_0_5 = {16}).
	GiftPushConditionPeriod = "condition16"

	// GiftPushBackendCondition is the only condition index the stock model
	// counts on the server; every other giftpush2.lua condition is scene state
	// the client evaluates itself.
	GiftPushBackendCondition int64 = 16
	// GiftPushMaxConditionDelta bounds one GIFT_PUSH_CONDITION_COUNT request; the
	// stock caller sends the default count 1 (GiftPush.lua:351-358).
	GiftPushMaxConditionDelta int64 = 64
	// GiftPushMaxConditionTotal caps cumulative condition-16 rows per player
	// per occurrence so append-only writes stay bounded.
	GiftPushMaxConditionTotal int64 = 100
	// GiftPushPushReadLimit bounds the push rows one details projection serves;
	// giftpush2.lua has fewer rows than this.
	GiftPushPushReadLimit = 100

	// TutorModeNormal and TutorModeHard are xyd.TutorMode.
	TutorModeNormal int64 = 1
	TutorModeHard   int64 = 2
	// TutorResetCost is misc.lua activity_tutor_campaign_reset_crystal.
	TutorResetCost int64 = 100
	// TutorResetLimit is misc.lua activity_tutor_campaign_reset_limit ("per day").
	TutorResetLimit int64 = 1
	// TutorMaxStar is the three-star row the tutor windows draw.
	TutorMaxStar int64 = 3
)

// TutorChallengePeriod names one campaign's attempt rows; the tier is the
// attempt sequence and the choice is star+1.
func TutorChallengePeriod(campaignID int64) string {
	return "challenge" + strconv.FormatInt(campaignID, 10)
}

// TutorResetPeriod names one campaign's reset rows of one game day, so the
// daily misc.lua limit resets without deleting history.
func TutorResetPeriod(campaignID, day int64) string {
	return "reset" + strconv.FormatInt(campaignID, 10) + ":" + strconv.FormatInt(day, 10)
}

// PushOfferChargeIDs is every giftpush2.lua charge id, compiled from the client
// table. GIFT_PUSH_NEW and GIFT_PUSH_NEW_CLICK name their parameter "gift_id"
// but carry this charge id (GiftPush.lua:294-325, GiftPushWindow.lua:129), which
// the client resolves with xyd.tables.giftPush.
var PushOfferChargeIDs = []int64{
	90003000, 90003001, 90003002, 90003003, 90003004, 90003005, 90003006,
	90003007, 90003008, 90003009, 90003013, 90003014, 90003015, 90003016,
	90003017, 90003018, 90003019, 90003020, 90003021, 90003022, 90003023,
	90003024, 90003025, 90003026, 90003027, 90003028, 90003029, 90003030,
	90003031, 90003032, 90003033, 90003034, 90003035, 90003036, 90003037,
	90003038, 90003039, 90003040, 90003041, 90003042, 90003043, 90003044,
	90003045, 90003046, 90003047, 90003048, 90003049, 90003050, 90003051,
	90003052, 90003053, 90003054, 90003055, 90003056,
}

var pushOfferSet = func() map[int64]struct{} {
	set := make(map[int64]struct{}, len(PushOfferChargeIDs))
	for _, chargeID := range PushOfferChargeIDs {
		set[chargeID] = struct{}{}
	}
	return set
}()

// PushOfferKnown reports that chargeID is one giftpush2.lua row.
func PushOfferKnown(chargeID int64) bool {
	_, found := pushOfferSet[chargeID]
	return found
}

// TutorCampaign is one activity_tutor_campaign.lua row with the tutor-coin
// amount of its normal and hard gift rows (gift.lua 90040117-90040123 and
// 90040146-90040152).
type TutorCampaign struct {
	ID             int64
	GiftID         int64
	HardGiftID     int64
	ChallengeTimes int64
	NormalCoin     int64
	HardCoin       int64
}

// TutorCampaigns is activity_tutor_campaign.lua in row order. Every row allows
// three attempts and grants 200 (normal) or 240 (hard) tutor coin.
var TutorCampaigns = []TutorCampaign{
	{ID: 1001, GiftID: 90040117, HardGiftID: 90040146, ChallengeTimes: 3, NormalCoin: 200, HardCoin: 240},
	{ID: 1002, GiftID: 90040118, HardGiftID: 90040147, ChallengeTimes: 3, NormalCoin: 200, HardCoin: 240},
	{ID: 1003, GiftID: 90040119, HardGiftID: 90040148, ChallengeTimes: 3, NormalCoin: 200, HardCoin: 240},
	{ID: 1004, GiftID: 90040120, HardGiftID: 90040149, ChallengeTimes: 3, NormalCoin: 200, HardCoin: 240},
	{ID: 1005, GiftID: 90040121, HardGiftID: 90040150, ChallengeTimes: 3, NormalCoin: 200, HardCoin: 240},
	{ID: 1006, GiftID: 90040122, HardGiftID: 90040151, ChallengeTimes: 3, NormalCoin: 200, HardCoin: 240},
	{ID: 1007, GiftID: 90040123, HardGiftID: 90040152, ChallengeTimes: 3, NormalCoin: 200, HardCoin: 240},
}

// TutorCampaignOf returns one activity_tutor_campaign.lua row.
func TutorCampaignOf(id int64) (TutorCampaign, bool) {
	for _, campaign := range TutorCampaigns {
		if campaign.ID == id {
			return campaign, true
		}
	}
	return TutorCampaign{}, false
}

// TutorCoinAward is the tutor coin of one campaign clear. The amount is the
// gift.lua row the client table names; the client reads it as
// awards[1].tutor_coin (BattleCreate.lua:4150).
func TutorCoinAward(campaign TutorCampaign, mode int64) (int64, error) {
	switch mode {
	case TutorModeNormal:
		return campaign.NormalCoin, nil
	case TutorModeHard:
		return campaign.HardCoin, nil
	default:
		return 0, ErrInvalid
	}
}
