package wavee11f

import (
	"errors"
	"testing"
	"unicode/utf8"
)

func TestPushOfferTable(t *testing.T) {
	if len(PushOfferChargeIDs) != 54 {
		t.Fatalf("charge ids = %d, want 54", len(PushOfferChargeIDs))
	}
	for _, chargeID := range []int64{90003000, 90003009, 90003013, 90003016, 90003056} {
		if !PushOfferKnown(chargeID) {
			t.Errorf("charge id %d is not known", chargeID)
		}
	}
	for _, chargeID := range []int64{0, 90003010, 90003011, 90003012, 90003057} {
		if PushOfferKnown(chargeID) {
			t.Errorf("charge id %d is known", chargeID)
		}
	}
}

func TestGiftPushConditionAllowed(t *testing.T) {
	if err := GiftPushConditionAllowed(GiftPushBackendCondition, 1); err != nil {
		t.Fatal(err)
	}
	if err := GiftPushConditionAllowed(GiftPushBackendCondition, GiftPushMaxConditionDelta); err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct{ condition, count int64 }{
		{17, 1}, {0, 1}, {16, 0}, {16, -1}, {16, GiftPushMaxConditionDelta + 1},
	} {
		if err := GiftPushConditionAllowed(test.condition, test.count); !errors.Is(err, ErrInvalid) {
			t.Errorf("condition %d count %d: %v", test.condition, test.count, err)
		}
	}
}

func TestGiftPushDetailsShape(t *testing.T) {
	details := GiftPushDetails(2, []PushRecord{{ChargeID: 90003016, PushTime: 1700000000}})
	conditionInfo, ok := details["condition_info"].(map[string]any)
	if !ok || conditionInfo["condition_16"] != int64(2) {
		t.Fatalf("condition_info = %#v", details["condition_info"])
	}
	giftInfos, ok := details["gift_infos"].([]any)
	if !ok || len(giftInfos) != 1 {
		t.Fatalf("gift_infos = %#v", details["gift_infos"])
	}
	if giftInfos[0].(map[string]any)["gift_id"] != int64(90003016) {
		t.Fatalf("gift info = %#v", giftInfos[0])
	}
}

func TestTutorCampaignTable(t *testing.T) {
	if len(TutorCampaigns) != 7 {
		t.Fatalf("campaigns = %d, want 7", len(TutorCampaigns))
	}
	for index, campaign := range TutorCampaigns {
		if campaign.ID != int64(1001+index) || campaign.ChallengeTimes != 3 {
			t.Errorf("campaign %d = %+v", index, campaign)
		}
		if campaign.GiftID != int64(90040117+index) || campaign.HardGiftID != int64(90040146+index) {
			t.Errorf("campaign %d gifts = %+v", index, campaign)
		}
		if campaign.NormalCoin != 200 || campaign.HardCoin != 240 {
			t.Errorf("campaign %d coins = %+v", index, campaign)
		}
	}
	if _, found := TutorCampaignOf(1007); !found {
		t.Fatal("campaign 1007 is not found")
	}
	if _, found := TutorCampaignOf(1008); found {
		t.Fatal("campaign 1008 is found")
	}
}

func TestTutorCoinAward(t *testing.T) {
	campaign, _ := TutorCampaignOf(1004)
	if coin, err := TutorCoinAward(campaign, TutorModeNormal); err != nil || coin != 200 {
		t.Fatalf("normal coin = %d %v", coin, err)
	}
	if coin, err := TutorCoinAward(campaign, TutorModeHard); err != nil || coin != 240 {
		t.Fatalf("hard coin = %d %v", coin, err)
	}
	if _, err := TutorCoinAward(campaign, 0); !errors.Is(err, ErrInvalid) {
		t.Fatalf("mode 0: %v", err)
	}
}

func TestTutorEndAllowed(t *testing.T) {
	campaign, _ := TutorCampaignOf(1001)
	for _, test := range []struct {
		mode, star, used int64
		want             error
	}{
		{TutorModeNormal, 3, 0, nil},
		{TutorModeHard, 0, 2, nil},
		{0, 1, 0, ErrInvalid},
		{TutorModeNormal, -1, 0, ErrInvalid},
		{TutorModeNormal, 4, 0, ErrInvalid},
		{TutorModeNormal, 2, 3, ErrRefused},
	} {
		if err := TutorEndAllowed(campaign, test.mode, test.star, test.used); !errors.Is(err, test.want) {
			t.Errorf("mode %d star %d used %d: %v", test.mode, test.star, test.used, err)
		}
	}
}

func TestTutorResetAllowed(t *testing.T) {
	if err := TutorResetAllowed(0); err != nil {
		t.Fatal(err)
	}
	if err := TutorResetAllowed(TutorResetLimit); !errors.Is(err, ErrRefused) {
		t.Fatalf("limit: %v", err)
	}
	if err := TutorResetAllowed(-1); !errors.Is(err, ErrInvalid) {
		t.Fatalf("negative: %v", err)
	}
}

func TestTutorBestStar(t *testing.T) {
	if got := TutorBestStar(0, 2); got != 2 {
		t.Fatalf("best = %d", got)
	}
	if got := TutorBestStar(2, 1); got != 2 {
		t.Fatalf("best = %d", got)
	}
}

func TestTutorCampaignInfoShapeAndPeriods(t *testing.T) {
	campaign, _ := TutorCampaignOf(1007)
	info := TutorCampaignInfo(TutorCampaignState{Campaign: campaign, ChallengeTimes: 2, Star: 3, ResetHeroTimes: 1})
	if info["campaign_id"] != int64(1007) || info["challenge_times"] != int64(2) ||
		info["star"] != int64(3) || info["reset_hero_times"] != int64(1) {
		t.Fatalf("info = %#v", info)
	}
	if rentHeroes, ok := info["rent_heroes"].(map[string]any); !ok || len(rentHeroes) != 0 {
		t.Fatalf("rent_heroes = %#v", info["rent_heroes"])
	}
	for _, period := range []string{
		GiftPushPushPeriod, GiftPushClickPeriod, GiftPushConditionPeriod,
		TutorChallengePeriod(1007), TutorResetPeriod(1007, 20480),
	} {
		if period == "" || utf8.RuneCountInString(period) > 32 {
			t.Errorf("period %q is not storable", period)
		}
	}
}
