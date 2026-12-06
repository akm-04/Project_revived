package wavee13a

import "testing"

func TestCampaignTables(t *testing.T) {
	nian, found := CampaignFor(ActivityNianBossID)
	if !found || nian.BossID != 10001 || nian.ChallengeNum != 5 || nian.NeedBrave != 1000000 || nian.FireNode != 10000 || !nian.FireEnabled {
		t.Fatalf("1038 campaign = %+v", nian)
	}
	thief, found := CampaignFor(ActivityThiefBossID)
	if !found || thief.BossID != 10002 || thief.ChallengeNum != 3 || thief.NeedBrave != 1000000 || thief.FireEnabled {
		t.Fatalf("1065 campaign = %+v", thief)
	}
	if activity, ok := ActivityOf(10002); !ok || activity != ActivityThiefBossID {
		t.Fatalf("ActivityOf(10002) = %d %v", activity, ok)
	}
	if _, ok := ActivityOf(10003); ok {
		t.Fatal("unknown campaign resolved")
	}
}

func TestDailyChallengeLimits(t *testing.T) {
	nian, _ := CampaignFor(ActivityNianBossID)
	thief, _ := CampaignFor(ActivityThiefBossID)
	if NewState(nian, 10).ChallengeTimes != 5 || NewState(thief, 10).ChallengeTimes != 3 {
		t.Fatalf("fresh limits = %d/%d, want 5/3", NewState(nian, 10).ChallengeTimes, NewState(thief, 10).ChallengeTimes)
	}
	state := State{Day: 10, ChallengeTimes: 0, BuyTimes: 1, CanSweep: true, Fighting: true}
	if !state.Reset(nian, 11) {
		t.Fatal("a new game day must reset")
	}
	if state.ChallengeTimes != 5 || state.BuyTimes != 0 || state.CanSweep || state.Fighting {
		t.Fatalf("reset state = %+v", state)
	}
	if state.Reset(nian, 11) {
		t.Fatal("the same day must not reset twice")
	}
}

func TestFireAccumulationAndPeriodTransition(t *testing.T) {
	nian, _ := CampaignFor(ActivityNianBossID)
	bossBrave, fireNum, period := FireProgress(nian, 0)
	if bossBrave != 0 || fireNum != 0 || period != 0 {
		t.Fatalf("fresh fire = %d/%d/%d", bossBrave, fireNum, period)
	}
	bossBrave, fireNum, period = FireProgress(nian, 1)
	if bossBrave != 1 || fireNum != 1 || period != 0 {
		t.Fatalf("one fire = %d/%d/%d, want +1/+1/0", bossBrave, fireNum, period)
	}
	bossBrave, fireNum, period = FireProgress(nian, FireThreshold(nian)-1)
	if period != 0 || bossBrave != fireNum || bossBrave != FireThreshold(nian)-1 {
		t.Fatalf("fire before the node = %d/%d/%d", bossBrave, fireNum, period)
	}
	bossBrave, fireNum, period = FireProgress(nian, FireThreshold(nian))
	if period != 1 || bossBrave != 0 || fireNum != 10000 {
		t.Fatalf("fire at the node = %d/%d/%d, want 0/10000/1", bossBrave, fireNum, period)
	}
	// The owner ruling's own threshold: a campaign whose brave node is below
	// its fire node advances on boss_brave >= need_brave.
	brave := Campaign{ActivityID: 1, BossID: 1, NeedBrave: 50, FireNode: 10000, FireEnabled: true}
	if _, _, period = FireProgress(brave, 49); period != 0 {
		t.Fatalf("49 of 50 brave advanced period")
	}
	if bossBrave, _, period = FireProgress(brave, 50); period != 1 || bossBrave != 0 {
		t.Fatalf("50 of 50 brave = %d/%d, want 0/1", bossBrave, period)
	}
	thief, _ := CampaignFor(ActivityThiefBossID)
	if bossBrave, fireNum, period = BossBrave(thief, 0, 400000); bossBrave != 400000 || fireNum != 0 || period != 1 {
		t.Fatalf("thief brave = %d/%d/%d, want the damage total", bossBrave, fireNum, period)
	}
}

func TestSweepClampAndBuyRules(t *testing.T) {
	nian, _ := CampaignFor(ActivityNianBossID)
	if got := ClampDamage(2000, 999000, nian.NeedBrave); got != 1000 {
		t.Fatalf("clamp to the remaining HP = %d, want 1000", got)
	}
	if got := ClampDamage(2000, 1000000, nian.NeedBrave); got != 0 {
		t.Fatalf("clamp over a dead boss = %d, want 0", got)
	}
	if got := ClampDamage(DamageCap+1, 0, 2*DamageCap); got != DamageCap {
		t.Fatalf("clamp to the cap = %d", got)
	}
	if cost, ok := BuyCost(0); !ok || cost != 10 {
		t.Fatalf("first buy cost = %d %v", cost, ok)
	}
	if cost, ok := BuyCost(2); !ok || cost != 50 {
		t.Fatalf("third buy cost = %d %v", cost, ok)
	}
	if _, ok := BuyCost(int64(len(BossBuyCosts))); ok {
		t.Fatal("the ladder must end")
	}
	if !BuyAllowed(0, 0) || BuyAllowed(1, 0) {
		t.Fatalf("VIP0 cap = %d%%", BuyCapPercent(0))
	}
	if !BuyAllowed(1, 4) || BuyAllowed(2, 4) {
		t.Fatalf("VIP4 cap = %d%%", BuyCapPercent(4))
	}
	if BuyAllowed(0, 99) {
		t.Fatal("an unknown VIP level must not buy")
	}
}

func TestRewardBuckets(t *testing.T) {
	if got := RewardFor(ActivityNianBossID, 0); got.Diamond != 0 {
		t.Fatalf("rank 0 reward = %+v", got)
	}
	if got := RewardFor(ActivityNianBossID, 1); got.Diamond != 480 || len(got.ItemIDs) != 2 || got.ItemIDs[0] != 50001004 {
		t.Fatalf("1038 rank 1 = %+v", got)
	}
	if got := RewardFor(ActivityNianBossID, 11); got.Range != 20 {
		t.Fatalf("1038 rank 11 bucket = %+v", got)
	}
	if got := RewardFor(ActivityThiefBossID, 50); got.Diamond != 10 {
		t.Fatalf("1065 rank 50 = %+v", got)
	}
	if got := RewardFor(ActivityThiefBossID, 51); got.Diamond != 0 {
		t.Fatalf("1065 above 50 = %+v, want nothing", got)
	}
}

func TestFormationValidation(t *testing.T) {
	if err := ValidateFormation([]int64{1}); err != nil {
		t.Fatalf("one hero: %v", err)
	}
	if err := ValidateFormation([]int64{}); err == nil {
		t.Fatal("empty formation accepted")
	}
	if err := ValidateFormation([]int64{1, 1}); err == nil {
		t.Fatal("duplicate hero accepted")
	}
	if err := ValidateFormation([]int64{1, 2, 3, 4, 5, 6}); err == nil {
		t.Fatal("six heroes accepted")
	}
}
