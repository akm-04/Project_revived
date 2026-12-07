// Package wavee13a holds the pure rules of Wave E13A activities 1038 (Nian
// Boss) and 1065 (Thief Boss), MIDs 629-635. It reads no clock, SQL,
// transaction or wire type.
package wavee13a

const (
	// ActivityNianBossID is event 1038 (activity.lua row 1038,
	// Activity1038.lua, all_server=0).
	ActivityNianBossID int64 = 1038
	// ActivityThiefBossID is event 1065 (activity.lua row 1065,
	// Activity1065.lua, all_server=0).
	ActivityThiefBossID int64 = 1065

	// PolicyID is the in-force contract identity the receipts record.
	PolicyID = "I11A_EVENTS_V1"

	// StatePeriod is the one mutable per-player state row.
	StatePeriod = "state"
	// HurtPeriod holds one row per credited hit with tier = the player's
	// cumulative hurt, so the whole board and its server total are indexed
	// aggregates of the claim ledger.
	HurtPeriod = "hurt"
	// FirePeriod holds one row per fired cracker.
	FirePeriod = "fire"

	// FireworkItemID is the stock firecracker
	// (Activity1038.lua:137 getItemNumByID(50001049)).
	FireworkItemID int64 = 50001049
	// BuyAttempts is the number of challenges one purchase adds. The stock
	// alert prints xyd.tables.misc.newYearChallengeNum = 5
	// (Activity1038.lua:31,76).
	BuyAttempts int64 = 5
	// DamageCap bounds one reported attempt, the same 10M cap the world boss
	// owner uses (I9_WORLD_BOSS_V1).
	DamageCap int64 = 10000000
	// RankLimit bounds every board read.
	RankLimit = 1000
)

// Campaign is one newyear_campaign.lua row, the boss an activity fights.
type Campaign struct {
	ActivityID   int64
	BossID       int64
	CampaignType int64
	Name         string
	FightID      int64
	ModelID      int64
	MonsterID    int64
	ChallengeNum int64
	NeedBrave    int64
	FireNode     int64
	BaseBrave    int64
	BaseFire     int64
	FireEnabled  bool
	RewardTable  string
}

// Campaigns are the two rows of data/tables/newyear_campaign.lua: row 10001
// "Monkey King" (1038, 5 daily challenges, fire phase, newyear_boss_reward)
// and row 10002 "Tricky Witch " (1065, 3 daily challenges,
// anniversary_boss_reward).
var Campaigns = []Campaign{
	{ActivityID: ActivityNianBossID, BossID: 10001, CampaignType: 8, Name: "Monkey King", FightID: 116001, ModelID: 50001001, MonsterID: 93000216,
		ChallengeNum: 5, NeedBrave: 1000000, FireNode: 10000, BaseBrave: 250000, BaseFire: 3334, FireEnabled: true, RewardTable: "newyear_boss_reward"},
	{ActivityID: ActivityThiefBossID, BossID: 10002, CampaignType: 8, Name: "Tricky Witch ", FightID: 116002, ModelID: 12901026, MonsterID: 93000217,
		ChallengeNum: 3, NeedBrave: 1000000, FireEnabled: false, RewardTable: "anniversary_boss_reward"},
}

// CampaignFor returns the activity's boss row.
func CampaignFor(activityID int64) (Campaign, bool) {
	for _, campaign := range Campaigns {
		if campaign.ActivityID == activityID {
			return campaign, true
		}
	}
	return Campaign{}, false
}

// CampaignByID returns the boss row of one campaign id.
func CampaignByID(bossID int64) (Campaign, bool) {
	for _, campaign := range Campaigns {
		if campaign.BossID == bossID {
			return campaign, true
		}
	}
	return Campaign{}, false
}

// ActivityOf reports the activity that owns a stock campaign id.
func ActivityOf(bossID int64) (int64, bool) {
	campaign, found := CampaignByID(bossID)
	return campaign.ActivityID, found
}

// Reward is one rank bucket of newyear_boss_reward.lua or
// anniversary_boss_reward.lua: the defeat reward the stock window prints for a
// rank (NianBossBattlePreWindow.lua:73-77).
type Reward struct {
	Range    int64
	Diamond  int64
	Mana     int64
	ItemIDs  []int64
	ItemNums []int64
}

// NianRewards are data/tables/newyear_boss_reward.lua rows.
var NianRewards = []Reward{
	{Range: 1, Diamond: 480, Mana: 40000, ItemIDs: []int64{50001004, 50001006}, ItemNums: []int64{12, 4}},
	{Range: 2, Diamond: 460, Mana: 38000, ItemIDs: []int64{50001004, 50001006}, ItemNums: []int64{10, 3}},
	{Range: 3, Diamond: 440, Mana: 36000, ItemIDs: []int64{50001004, 50001006}, ItemNums: []int64{9, 2}},
	{Range: 4, Diamond: 420, Mana: 34000, ItemIDs: []int64{50001004, 50001006}, ItemNums: []int64{8, 2}},
	{Range: 5, Diamond: 400, Mana: 32000, ItemIDs: []int64{50001004, 50001006}, ItemNums: []int64{7, 1}},
	{Range: 6, Diamond: 380, Mana: 30000, ItemIDs: []int64{50001004, 50001006}, ItemNums: []int64{6, 1}},
	{Range: 7, Diamond: 360, Mana: 28000, ItemIDs: []int64{50001004, 50001003}, ItemNums: []int64{5, 4}},
	{Range: 8, Diamond: 340, Mana: 26000, ItemIDs: []int64{50001004, 50001003}, ItemNums: []int64{4, 4}},
	{Range: 9, Diamond: 320, Mana: 24000, ItemIDs: []int64{50001004, 50001003}, ItemNums: []int64{3, 3}},
	{Range: 10, Diamond: 300, Mana: 22000, ItemIDs: []int64{50001004, 50001003}, ItemNums: []int64{2, 3}},
	{Range: 20, Diamond: 280, Mana: 20000, ItemIDs: []int64{50001002, 50001003}, ItemNums: []int64{8, 3}},
	{Range: 21, Diamond: 260, Mana: 18000, ItemIDs: []int64{50001002, 50001003}, ItemNums: []int64{7, 3}},
	{Range: 40, Diamond: 240, Mana: 16000, ItemIDs: []int64{50001002, 50001003}, ItemNums: []int64{6, 2}},
	{Range: 50, Diamond: 220, Mana: 14000, ItemIDs: []int64{50001002, 50001003}, ItemNums: []int64{5, 2}},
	{Range: 70, Diamond: 200, Mana: 12000, ItemIDs: []int64{50001002, 50001003}, ItemNums: []int64{4, 1}},
	{Range: 100, Diamond: 180, Mana: 11000, ItemIDs: []int64{50001002, 50001003}, ItemNums: []int64{3, 1}},
	{Range: 200, Diamond: 160, Mana: 10000, ItemIDs: []int64{50001002, 50001003}, ItemNums: []int64{2, 1}},
	{Range: 300, Diamond: 140, Mana: 9000, ItemIDs: []int64{50001001, 50001003}, ItemNums: []int64{8, 1}},
	{Range: 400, Diamond: 120, Mana: 8000, ItemIDs: []int64{50001001}, ItemNums: []int64{7}},
	{Range: 500, Diamond: 100, Mana: 7200, ItemIDs: []int64{50001001}, ItemNums: []int64{6}},
	{Range: 700, Diamond: 80, Mana: 6400, ItemIDs: []int64{50001001}, ItemNums: []int64{5}},
	{Range: 1000, Diamond: 60, Mana: 5600, ItemIDs: []int64{50001001}, ItemNums: []int64{4}},
	{Range: 2000, Diamond: 40, Mana: 4800, ItemIDs: []int64{50001001}, ItemNums: []int64{3}},
	{Range: 3000, Diamond: 20, Mana: 4000, ItemIDs: []int64{50001001}, ItemNums: []int64{3}},
	{Range: 100000, Diamond: 10, Mana: 3600, ItemIDs: []int64{50001001}, ItemNums: []int64{2}},
}

// ThiefRewards are data/tables/anniversary_boss_reward.lua rows. Ranks above
// 50 earn nothing, the value the stock window prints as
// THIEF_KEEP_RANK_NONREWARD (ThiefBossBattlePreWindow.lua:56-60).
var ThiefRewards = []Reward{
	{Range: 1, Diamond: 500, ItemIDs: []int64{50001004, 50001006}, ItemNums: []int64{12, 4}},
	{Range: 2, Diamond: 450, ItemIDs: []int64{50001004, 50001006}, ItemNums: []int64{10, 3}},
	{Range: 3, Diamond: 400, ItemIDs: []int64{50001004, 50001006}, ItemNums: []int64{9, 2}},
	{Range: 4, Diamond: 350, ItemIDs: []int64{50001004, 50001006}, ItemNums: []int64{8, 2}},
	{Range: 5, Diamond: 300, ItemIDs: []int64{50001004, 50001006}, ItemNums: []int64{7, 1}},
	{Range: 6, Diamond: 250, ItemIDs: []int64{50001004, 50001006}, ItemNums: []int64{6, 1}},
	{Range: 7, Diamond: 200, ItemIDs: []int64{50001004, 50001003}, ItemNums: []int64{5, 4}},
	{Range: 8, Diamond: 150, ItemIDs: []int64{50001004, 50001003}, ItemNums: []int64{4, 4}},
	{Range: 9, Diamond: 100, ItemIDs: []int64{50001004, 50001003}, ItemNums: []int64{3, 3}},
	{Range: 10, Diamond: 80, ItemIDs: []int64{50001004, 50001003}, ItemNums: []int64{2, 3}},
	{Range: 20, Diamond: 60, ItemIDs: []int64{50001002, 50001003}, ItemNums: []int64{8, 3}},
	{Range: 21, Diamond: 40, ItemIDs: []int64{50001002, 50001003}, ItemNums: []int64{7, 3}},
	{Range: 40, Diamond: 20, ItemIDs: []int64{50001002, 50001003}, ItemNums: []int64{6, 2}},
	{Range: 50, Diamond: 10, ItemIDs: []int64{50001002, 50001003}, ItemNums: []int64{5, 1}},
}

// RewardFor returns the first bucket covering rank; rank 0 and ranks above the
// last bucket earn nothing, exactly the stock getDiamond/getItems loop.
func RewardFor(activityID, rank int64) Reward {
	table := NianRewards
	if activityID == ActivityThiefBossID {
		table = ThiefRewards
	}
	if rank <= 0 {
		return Reward{}
	}
	for _, reward := range table {
		if rank <= reward.Range {
			return reward
		}
	}
	return Reward{}
}

// BossBuyCosts are the refresh_cost.lua buy_boss_cost column in row order as
// the client indexes them (RefreshCostTable.lua:66,208). Entry n is the crystal
// cost of the n-th purchase; 0 refuses.
var BossBuyCosts = []int64{10, 10, 50, 50, 50, 100, 100, 100, 100, 200, 200, 200, 200, 200, 500, 500}

// BossBuyCaps are vip.lua num_boss for VIP 0..15 in percent of a purchase
// (RefreshCostTable buys while buy_times < num_boss, Activity1038.lua:29). The
// table stores .5 steps, so 150 allows two purchases and 200 allows two
// (0 and 1 are below 2).
var BossBuyCaps = []int64{100, 100, 100, 100, 150, 150, 150, 200, 200, 200, 200, 200, 200, 200, 200, 200}

// BuyCost returns the crystal cost of the next purchase, refusing past the
// ladder and on a zero row.
func BuyCost(buyTimes int64) (int64, bool) {
	if buyTimes < 0 || buyTimes >= int64(len(BossBuyCosts)) {
		return 0, false
	}
	cost := BossBuyCosts[buyTimes]
	return cost, cost > 0
}

// BuyCapPercent is vip.num_boss in percent; a level outside the table may not
// buy.
func BuyCapPercent(vipLevel int64) int64 {
	if vipLevel < 0 || vipLevel >= int64(len(BossBuyCaps)) {
		return 0
	}
	return BossBuyCaps[vipLevel]
}

// BuyAllowed reports buy_times < num_boss in exact integer arithmetic.
func BuyAllowed(buyTimes, vipLevel int64) bool {
	return buyTimes >= 0 && 100*buyTimes < BuyCapPercent(vipLevel)
}

// State is the mutable per-(occurrence, player) boss state stored in one claim
// row (tier 1, period state).
type State struct {
	Day            int64 `json:"day"`
	TotalHurt      int64 `json:"total_hurt"`
	BestDamage     int64 `json:"best_damage"`
	ChallengeTimes int64 `json:"challenge_times"`
	BuyTimes       int64 `json:"buy_times"`
	CanSweep       bool  `json:"can_sweep"`
	Fighting       bool  `json:"fighting"`
}

// NewState is an untouched activity state on the given game day.
func NewState(campaign Campaign, day int64) State {
	return State{Day: day, ChallengeTimes: campaign.ChallengeNum}
}

// Normalize repairs a stored counter.
func (s State) Normalize(campaign Campaign) State {
	if s.TotalHurt < 0 {
		s.TotalHurt = 0
	}
	if s.BestDamage < 0 {
		s.BestDamage = 0
	}
	if s.ChallengeTimes < 0 {
		s.ChallengeTimes = 0
	}
	if s.ChallengeTimes > campaign.ChallengeNum+BuyAttempts*int64(len(BossBuyCosts)) {
		s.ChallengeTimes = campaign.ChallengeNum + BuyAttempts*int64(len(BossBuyCosts))
	}
	if s.BuyTimes < 0 {
		s.BuyTimes = 0
	}
	return s
}

// Reset lazily applies the 05:00 GMT+8 game-day reset of the challenge counter
// and the purchase counter. It reports whether the day changed.
func (s *State) Reset(campaign Campaign, day int64) bool {
	if s.Day == day {
		return false
	}
	s.Day = day
	s.ChallengeTimes = campaign.ChallengeNum
	s.BuyTimes = 0
	s.CanSweep = false
	s.Fighting = false
	return true
}

// FireThreshold is the number of fired crackers that opens the fight phase. The
// stock window draws the period-0 bar as fire_num over misc.fireTotalNum and
// hides every branch once the bar is full (Activity1038.lua:198-211), so the
// phase completes exactly at the campaign's fire node (10000). need_brave is
// the bar of the fight phase, not of this gate, but a campaign whose brave node
// is lower still opens there per the owner ruling. Both are source values,
// never a tunable.
func FireThreshold(campaign Campaign) int64 {
	threshold := campaign.NeedBrave
	if campaign.FireNode > 0 && campaign.FireNode < threshold {
		threshold = campaign.FireNode
	}
	return threshold
}

// FireProgress projects the occurrence's fire phase from the number of
// firecrackers already fired: one cracker is +1 boss_brave and +1 fire_num
// while the phase is open (owner ruling). Period 1 then shows the fight phase's
// damage, which starts empty.
func FireProgress(campaign Campaign, fires int64) (bossBrave, fireNum, period int64) {
	if !campaign.FireEnabled {
		return 0, 0, 1
	}
	if fires < 0 {
		fires = 0
	}
	fireNum = min(fires, campaign.FireNode)
	if fires >= FireThreshold(campaign) {
		return 0, fireNum, 1
	}
	return fires, fireNum, 0
}

// BossBrave is the value reply 629/634 reports: the fire count during period 0
// and the server's accepted damage during the fight phase.
func BossBrave(campaign Campaign, fires, hurtTotal int64) (bossBrave, fireNum, period int64) {
	bossBrave, fireNum, period = FireProgress(campaign, fires)
	if period == 1 {
		bossBrave = min(max(hurtTotal, 0), campaign.NeedBrave)
	}
	return bossBrave, fireNum, period
}

// ClampDamage bounds one reported attempt to the damage cap and to the boss HP
// still standing.
func ClampDamage(reported, hurtTotal, needBrave int64) int64 {
	if reported <= 0 {
		return 0
	}
	remaining := needBrave - max(hurtTotal, 0)
	if remaining <= 0 {
		return 0
	}
	return min(reported, remaining, DamageCap)
}

// ValidateFormation checks the stock battle formation shape: one to five
// distinct positive hero ids.
func ValidateFormation(formation []int64) error {
	if len(formation) < 1 || len(formation) > 5 {
		return ErrInvalid
	}
	seen := make(map[int64]struct{}, len(formation))
	for _, id := range formation {
		if id <= 0 {
			return ErrInvalid
		}
		if _, repeated := seen[id]; repeated {
			return ErrInvalid
		}
		seen[id] = struct{}{}
	}
	return nil
}
