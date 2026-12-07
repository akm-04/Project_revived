// Package wavee14a holds the pure rules of event 1199, Eternal Night (Polar
// Night), MIDs 2880-2894 and 2896. It reads no clock, SQL, transaction or wire
// type; the stock tables it mirrors are the client's own data files.
package wavee14a

// ActivityID is event 1199 (activity.lua row 1199, 14 days, per-server).
const ActivityID int64 = 1199

const (
	// PolicyID is the in-force contract identity the receipts record.
	PolicyID = "I11A_EVENTS_V1"

	// MapStatePeriod is the one mutable per-player map row.
	MapStatePeriod = "state"
	// GachaStatePeriod is the per-player pool, drop and pity row.
	GachaStatePeriod = "gacha"
	// BossStatePeriod is the per-player open-attempt and mission-award row.
	BossStatePeriod = "boss"
	// BossHurtPeriod holds one row per credited boss hit with tier = the
	// player's cumulative damage, so the board is an indexed aggregate.
	BossHurtPeriod = "boss_hurt"

	// PoolCoinItemID is misc activity_polar_night_pool_coin.
	PoolCoinItemID int64 = 50001896
	// GachaCoinItemID is misc activity_polar_night_gacha_coin.
	GachaCoinItemID int64 = 50001897
	// BossTicketItemID is misc activity_polar_night_boss_ticket.
	BossTicketItemID int64 = 50001898
	// SweepItemID is misc activity_polar_night_campaign_sweep_item and
	// activity_anni4_campaign_sweep_item, both 50001013.
	SweepItemID int64 = 50001013

	// PoolCostPerDraw is misc activity_polar_night_pool_cost_nums: a single
	// draw spends ten pool coins, a ten-draw one hundred.
	PoolCostPerDraw int64 = 10
	// GachaCostPerCoin is misc activity_polar_night_gacha_cost, the crystal
	// price the dark gacha alert window prints.
	GachaCostPerCoin int64 = 150
	// GachaPity is misc activity_polar_night_gacha_times, the award_times
	// threshold that opens the extra gift.
	GachaPity int64 = 30
	// PoolLast is misc activity_polar_night_pool_last_pool: pool 11 repeats.
	PoolLast int64 = 11

	// StarTiers is activity_polar_night_star_award.lua's row count.
	StarTiers = 3
	// MissionCount is activity_polar_night_damage.lua's row count.
	MissionCount = 19
	// DamageCap bounds one reported boss hit; the largest mission target is
	// 13,000,000,000.
	DamageCap int64 = 1000000000000
	// RankLimit bounds every board read.
	RankLimit = 200
	// MaxStar is the three-star result the client reports.
	MaxStar int64 = 3
	// LightDrawOne and LightDrawTen are the two accepted draw sizes.
	LightDrawOne int64 = 1
	LightDrawTen int64 = 10
)

// PoolRow is one activity_polar_night_pool_award.lua row. ID is the key the
// client's drop_info object stores as a string; ItemID is the award's item.
type PoolRow struct {
	ID       int64
	Pool     int64
	ItemID   int64
	Num      int64
	RareType int64
}

// DarkRow is one activity_polar_night_gacha.lua or gacha2.lua row. Rate is a
// basis-10000 weight; each table sums to 10000.
type DarkRow struct {
	ID       int64
	ItemID   int64
	Num      int64
	RareType int64
	Rate     int64
}

// Campaign is one activity_polar_night_campaign.lua row. Type is 1 for the
// story chain and 2 for the hard chain; WinCost and LoseCost are energy.
type Campaign struct {
	ID         int64
	Type       int64
	Mana       int64
	PartnerExp int64
	FirstItem  int64
	FirstNum   int64
	WinCost    int64
	LoseCost   int64
	Dropbox    int64
	LastID     int64
	NextIDs    []int64
}

// StarAward is one activity_polar_night_star_award.lua row. Index is the
// 1-based award_id the client sends and also the base_info.star_award slot.
type StarAward struct {
	Index    int64
	Stars    int64
	ItemIDs  []int64
	ItemNums []int64
}

// Mission is one activity_polar_night_damage.lua row. Index is the 1-based
// mission id and the boss_info.person_awarded slot.
type Mission struct {
	Index    int64
	Damage   int64
	GiftID   int64
	ItemIDs  []int64
	ItemNums []int64
}

// BossDay is one activity_polar_night_boss.lua row, the boss of event day n.
type BossDay struct {
	Day      int64
	BattleID int64
}

// DropRow is one campaign_dropbox.lua extra drop of a hard campaign. Rate is a
// basis-10000 chance; later stages carry rates above 10000.
type DropRow struct {
	Box    int64
	ItemID int64
	Rate   int64
}

// Reward is one resolved stock gift's item lines.
type Reward struct {
	ItemIDs  []int64
	ItemNums []int64
}

// CampaignByID returns the campaign row of one id.
func CampaignByID(id int64) (Campaign, bool) {
	for _, campaign := range Campaigns {
		if campaign.ID == id {
			return campaign, true
		}
	}
	return Campaign{}, false
}

// StarAwardByIndex returns the star award tier of one 1-based index.
func StarAwardByIndex(index int64) (StarAward, bool) {
	if index < 1 || index > int64(len(StarAwards)) {
		return StarAward{}, false
	}
	return StarAwards[index-1], true
}

// MissionByIndex returns the damage mission of one 1-based index.
func MissionByIndex(index int64) (Mission, bool) {
	if index < 1 || index > int64(len(Missions)) {
		return Mission{}, false
	}
	return Missions[index-1], true
}

// BossBattleForDay returns the boss battle id the client's dayCount indexes.
// Activity1199's boss window reads ceil((now - start) / OneDaySec) into
// activity_polar_night_boss and clamps the first and last day to the table.
func BossBattleForDay(day int64) (int64, bool) {
	if day < 1 || day > int64(len(BossDays)) {
		return 0, false
	}
	return BossDays[day-1].BattleID, true
}

// DropRowsFor returns the extra-drop rows of one hard campaign dropbox.
func DropRowsFor(box int64) []DropRow {
	out := make([]DropRow, 0, 2)
	for _, row := range DropRows {
		if row.Box == box {
			out = append(out, row)
		}
	}
	return out
}

// EffectivePool is the client's math.min(pool_id, activity_polar_night_pool_last_pool):
// from pool 11 onward the eleventh configuration repeats.
func EffectivePool(poolID int64) int64 {
	if poolID < 1 {
		return 1
	}
	if poolID > PoolLast {
		return PoolLast
	}
	return poolID
}

// PoolRowsFor returns the award rows of one pool id (dropbox 1000+pool).
func PoolRowsFor(poolID int64) []PoolRow {
	box := 1000 + EffectivePool(poolID)
	out := make([]PoolRow, 0, 20)
	for _, row := range PoolRows {
		if row.Pool == box {
			out = append(out, row)
		}
	}
	return out
}

// PoolComplete reports whether every award row of the effective pool is in the
// player's drop_info, the client's condition for the next-pool button.
func PoolComplete(dropInfo map[string]int64, poolID int64) bool {
	for _, row := range PoolRowsFor(poolID) {
		if dropInfo[poolKey(row.ID)] == 0 {
			return false
		}
	}
	return true
}
