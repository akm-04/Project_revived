// Package wavee14d holds the pure rules of event 1232, the 5th Anniversary
// Party (Activity1232.lua and the ten fifth_anni_* tables). It reads no clock,
// SQL, transaction or wire type.
package wavee14d

import "gxb.local/backend/v2/internal/domain/events"

const (
	// ActivityID is event 1232 (activity.lua row 1232, all_server=1).
	ActivityID int64 = 1232
	// PolicyID is the registered contract identity receipts and grants record.
	PolicyID = "I11A_EVENTS_V1"

	// MonopolyTiles is misc.fifth_anni_monopoly_block_num.
	MonopolyTiles int64 = 18
	// MonopolyDailyDice is misc.fifth_anni_monopoly_daily_times.
	MonopolyDailyDice int64 = 5
	// MonopolyExtraLaps is misc.fifth_anni_monopoly_extra_award_circle.
	MonopolyExtraLaps int64 = 5
	// MonopolyExtraGiftID is misc.fifth_anni_monopoly_extra_award_gift.
	MonopolyExtraGiftID int64 = 91232022
	// MonopolyMoveLimit bounds one move chain (dice plus extra steps).
	MonopolyMoveLimit = 64

	// GachaDrawCoinItemID is misc.fifth_anni_gacha_item.
	GachaDrawCoinItemID int64 = 50002134
	// GachaResetCoinItemID is misc.fifth_anni_gacha_reset_item.
	GachaResetCoinItemID int64 = 50002139
	// GachaCoinPrice is misc.fifth_anni_gacha_item_price in crystal.
	GachaCoinPrice int64 = 500
	// GachaOrdinaryPoolID is the only non-optional pool.
	GachaOrdinaryPoolID int64 = 4

	// BossTotalHP is misc.fifth_anni_boss_total_hp.
	BossTotalHP int64 = 20000000000
	// BossStages is misc.fifth_anni_boss_stage_count.
	BossStages int64 = 4
	// BossDifficulties is misc.fifth_anni_boss_diffculty_count.
	BossDifficulties int64 = 4
	// BossDailyChallenges is misc.fifth_anni_boss_daily_challenge_time.
	BossDailyChallenges int64 = 5
	// BossBuyPricesBeyond is the repeated last ladder price past row five.
	BossBuyPricesBeyond int64 = 500

	// PartyExtraPointRoom is misc.fifth_anni_party_receive_point_extra_num.
	PartyExtraPointRoom int64 = 500
	// PartyExtraRatePercent is misc.fifth_anni_party_receive_point_extra_rate
	// (0.2) expressed in whole percent.
	PartyExtraRatePercent int64 = 20
	// PartyCollectionGiftID is misc.fifth_anni_party_collection_reward.
	PartyCollectionGiftID int64 = 91232021

	// StatePeriod is the monopoly state row.
	StatePeriod = "mono_state"
	// GachaPeriod is the gacha lock state row.
	GachaPeriod = "gacha_state"
	// PartyPeriod is the sender's mutable party counters.
	PartyPeriod = "party_state"
	// BossPeriod is the player's boss progression row.
	BossPeriod = "boss_state"
	// BossHurtPeriod holds one row per credited boss hit; the row tier is the
	// player's cumulative accepted server damage.
	BossHurtPeriod = "boss_hurt"
	// BossRankPeriod holds one row per scoring hit; the tier is the player's
	// cumulative rank score.
	BossRankPeriod = "boss_rank"
	// BossAwardPeriod holds one claim row per collected person award.
	BossAwardPeriod = "boss_award"
	// PartySendPeriod holds one row per gift send; the tier is the sender's
	// cumulative send points.
	PartySendPeriod = "party_send"
	// PartyAwardPeriod holds one claim row per party award.
	PartyAwardPeriod = "party_award"
	// PartyLogPeriod holds one received-gift log row per send.
	PartyLogPeriod = "party_log"

	// RankDisplayLimit bounds every rank reply.
	RankDisplayLimit = 100
	// RandomPlayerLimit bounds the random-player list.
	RandomPlayerLimit = 120
	// RandomPlayerPage bounds the player directory scan.
	RandomPlayerPage = 200
)

// MonopolyState is the per-(occurrence, player) journey row.
type MonopolyState struct {
	Position  int64 `json:"position"`
	Round     int64 `json:"round"`
	MoveTimes int64 `json:"move_times"`
	Day       int64 `json:"day"`
}

// NewMonopolyState is an untouched journey on tile one.
func NewMonopolyState() MonopolyState {
	return MonopolyState{Position: 1, Round: 1}
}

// DailyGrant applies the five login dice once per game day. It is a pure
// projection so MID 3040 can display the grant without writing state.
func (s MonopolyState) DailyGrant(day int64) MonopolyState {
	if s.Day == day {
		return s
	}
	s.MoveTimes += MonopolyDailyDice
	s.Day = day
	return s
}

// Normalize repairs a stored position and counters.
func (s MonopolyState) Normalize() MonopolyState {
	if s.Position < 1 || s.Position > MonopolyTiles {
		s.Position = 1
	}
	if s.Round < 1 {
		s.Round = 1
	}
	if s.MoveTimes < 0 {
		s.MoveTimes = 0
	}
	return s
}

// GachaState is the locked capsule composition. Pools holds the selected ids
// of optional pools one to three; an empty slice means the pool is unlocked.
type GachaState struct {
	Locked bool      `json:"locked"`
	Pools  [][]int64 `json:"pools"`
	Drawn  []int64   `json:"drawn"`
}

// NewGachaState is the unlocked capsule.
func NewGachaState() GachaState {
	return GachaState{Pools: make([][]int64, 3)}
}

// Normalize copies the three pool rows and the drawn list.
func (s GachaState) Normalize() GachaState {
	out := GachaState{Locked: s.Locked, Pools: make([][]int64, 3)}
	for index := 0; index < 3; index++ {
		if index < len(s.Pools) {
			out.Pools[index] = append([]int64(nil), s.Pools[index]...)
		}
	}
	out.Drawn = append([]int64(nil), s.Drawn...)
	return out
}

// GachaRemaining is the locked capsule minus everything already drawn.
func GachaRemaining(state GachaState) ([]GachaItem, error) {
	rows, err := GachaPoolRows(state)
	if err != nil {
		return nil, err
	}
	drawn := make(map[int64]int, len(state.Drawn))
	for _, id := range state.Drawn {
		drawn[id]++
	}
	out := make([]GachaItem, 0, len(rows))
	for _, row := range rows {
		if drawn[row.ID] > 0 {
			drawn[row.ID]--
			continue
		}
		out = append(out, row)
	}
	return out, nil
}

// BossState is the per-(occurrence, player) boss progression row.
type BossState struct {
	Day           int64 `json:"day"`
	Difficulty    int64 `json:"difficulty"`
	BossKill      int64 `json:"boss_kill"`
	ChallengeTime int64 `json:"challenge_time"`
	BuyTime       int64 `json:"buy_time"`
	Point         int64 `json:"point"`
	RankPoint     int64 `json:"rank_point"`
	Hurt          int64 `json:"hurt"`
	TotalHurt     int64 `json:"total_hurt"`
	Fighting      bool  `json:"fighting"`
}

// NewBossState is an untouched difficulty-one player on the given game day.
func NewBossState(day int64) BossState {
	return BossState{Day: day, Difficulty: 1, ChallengeTime: BossDailyChallenges}
}

// Normalize repairs stored counters.
func (s BossState) Normalize() BossState {
	if s.Difficulty < 1 || s.Difficulty > BossDifficulties {
		s.Difficulty = 1
	}
	if s.BossKill < 0 || s.BossKill > BossDifficulties {
		s.BossKill = 0
	}
	if s.BossKill > 0 && s.Difficulty < s.BossKill+1 && s.BossKill < BossDifficulties {
		s.Difficulty = s.BossKill + 1
	}
	if s.ChallengeTime < 0 {
		s.ChallengeTime = 0
	}
	if s.BuyTime < 0 {
		s.BuyTime = 0
	}
	if s.Point < 0 {
		s.Point = 0
	}
	if s.RankPoint < 0 {
		s.RankPoint = 0
	}
	if s.Hurt < 0 {
		s.Hurt = 0
	}
	if s.TotalHurt < 0 {
		s.TotalHurt = 0
	}
	return s
}

// DailyReset applies the 05:00 refresh of challenge and purchase counters.
func (s *BossState) DailyReset(day int64) {
	if s.Day == day {
		return
	}
	s.Day = day
	s.ChallengeTime = BossDailyChallenges
	s.BuyTime = 0
	s.Fighting = false
}

// PartyState is the sender's mutable party row. Received points are derived
// from the receive ledger, never from this row.
type PartyState struct {
	SendPoint         int64 `json:"send_point"`
	CollectionAwarded bool  `json:"collection_awarded"`
}

// NewPartyState is an untouched sender.
func NewPartyState() PartyState { return PartyState{} }

// Normalize repairs a stored counter.
func (s PartyState) Normalize() PartyState {
	if s.SendPoint < 0 {
		s.SendPoint = 0
	}
	return s
}

// PartyGift is one fifth_anni_party_gift.lua row.
type PartyGift struct {
	ID     int64
	ItemID int64
	Point  int64
}

// PartyGifts is fifth_anni_party_gift.lua.
var PartyGifts = []PartyGift{
	{ID: 1, ItemID: 50002126, Point: 500},
	{ID: 2, ItemID: 50002127, Point: 500},
	{ID: 3, ItemID: 50002128, Point: 200},
	{ID: 4, ItemID: 50002129, Point: 200},
	{ID: 5, ItemID: 50002130, Point: 50},
	{ID: 6, ItemID: 50002131, Point: 50},
	{ID: 7, ItemID: 50002132, Point: 20},
	{ID: 8, ItemID: 50002133, Point: 20},
}

// PartyGiftOf returns one gift row.
func PartyGiftOf(id int64) (PartyGift, bool) {
	for _, gift := range PartyGifts {
		if gift.ID == id {
			return gift, true
		}
	}
	return PartyGift{}, false
}

// PartyGiftItems is every collectible party gift item in row order.
func PartyGiftItems() []int64 {
	out := make([]int64, len(PartyGifts))
	for index, gift := range PartyGifts {
		out[index] = gift.ItemID
	}
	return out
}

// PartyGiftCost is one debited gift stack.
type PartyGiftCost struct {
	ItemID int64
	Amount int64
}

// ValidatePartyGifts proves ids and nums form a positive, distinct selection.
func ValidatePartyGifts(ids, nums []int64) error {
	if len(ids) == 0 || len(ids) != len(nums) || len(ids) > len(PartyGifts) {
		return ErrInvalid
	}
	seen := make(map[int64]struct{}, len(ids))
	for index, id := range ids {
		if nums[index] <= 0 {
			return ErrInvalid
		}
		if _, repeated := seen[id]; repeated {
			return ErrInvalid
		}
		seen[id] = struct{}{}
		if _, found := PartyGiftOf(id); !found {
			return ErrInvalid
		}
	}
	return nil
}

// PartyGiftBase is the authoritative base point sum and the stack cost.
func PartyGiftBase(ids, nums []int64) (int64, []PartyGiftCost, error) {
	if err := ValidatePartyGifts(ids, nums); err != nil {
		return 0, nil, err
	}
	base := int64(0)
	costs := make([]PartyGiftCost, 0, len(ids))
	for index, id := range ids {
		gift, _ := PartyGiftOf(id)
		base += gift.Point * nums[index]
		costs = append(costs, PartyGiftCost{ItemID: gift.ItemID, Amount: nums[index]})
	}
	return base, costs, nil
}

// PartyExtraSenderPoints is ceil(0.2 * min(500 - recipientToday, base)).
func PartyExtraSenderPoints(recipientToday, base int64) int64 {
	room := PartyExtraPointRoom - recipientToday
	if room <= 0 || base <= 0 {
		return 0
	}
	eligible := base
	if room < eligible {
		eligible = room
	}
	return (eligible*PartyExtraRatePercent + 99) / 100
}

// PartyAward is one fifth_anni_party_award.lua row.
type PartyAward struct {
	ID           int64
	SendPoint    int64
	ReceivePoint int64
	GiftID       int64
}

// PartyAwards is fifth_anni_party_award.lua.
var PartyAwards = []PartyAward{
	{ID: 1, SendPoint: 100, ReceivePoint: 0, GiftID: 91232501},
	{ID: 2, SendPoint: 300, ReceivePoint: 0, GiftID: 91232502},
	{ID: 3, SendPoint: 600, ReceivePoint: 100, GiftID: 91232503},
	{ID: 4, SendPoint: 1000, ReceivePoint: 300, GiftID: 91232504},
	{ID: 5, SendPoint: 2000, ReceivePoint: 600, GiftID: 91232505},
	{ID: 6, SendPoint: 3000, ReceivePoint: 1000, GiftID: 91232506},
	{ID: 7, SendPoint: 5000, ReceivePoint: 2000, GiftID: 91232507},
	{ID: 8, SendPoint: 10000, ReceivePoint: 4000, GiftID: 91232508},
}

// PartyAwardOf returns one party award row.
func PartyAwardOf(id int64) (PartyAward, bool) {
	for _, award := range PartyAwards {
		if award.ID == id {
			return award, true
		}
	}
	return PartyAward{}, false
}

// PartyAwardUnlocked reports both thresholds.
func PartyAwardUnlocked(award PartyAward, send, receive int64) bool {
	return send >= award.SendPoint && receive >= award.ReceivePoint
}

// BossDifficultyHP is misc.fifth_anni_boss_diffculty_hps.
var BossDifficultyHP = []int64{4000000, 6000000, 8000000, 10000000}

// BossBuyPrices is misc.fifth_anni_boss_buy_challenge_prices.
var BossBuyPrices = []int64{200, 200, 300, 300, 500}

// BossPointVaryings is misc.fifth_anni_boss_point_varyings1.
var BossPointVaryings = []int64{2, 3, 4, 5}

// BossStage is the global health band one to four.
func BossStage(serverDamage int64) int64 {
	if serverDamage <= 0 {
		return 1
	}
	band := BossTotalHP / BossStages
	stage := 1 + serverDamage/band
	if stage > BossStages {
		stage = BossStages
	}
	return stage
}

// BossRemaining is the server HP left after serverDamage.
func BossRemaining(serverDamage int64) int64 {
	remaining := BossTotalHP - serverDamage
	if remaining < 0 {
		return 0
	}
	return remaining
}

// BossPointsForDamage converts one accepted local hit to challenge points.
// The client never reads point_varyings1/2, so the stock conversion is
// UNKNOWN; using damage * varying1 / 1000 makes a full difficulty clear score
// 8000..50000 and a harder difficulty score more, as the rule text promises.
func BossPointsForDamage(damage, difficulty int64) int64 {
	if damage <= 0 || difficulty < 1 || difficulty > int64(len(BossPointVaryings)) {
		return 0
	}
	return damage * BossPointVaryings[difficulty-1] / 1000
}

// BossBuyPrice returns the price of the next purchase and whether the ladder
// is finite for it. The client repeats the last row past the fifth purchase.
func BossBuyPrice(buyTime int64) int64 {
	if buyTime < 0 {
		buyTime = 0
	}
	if buyTime >= int64(len(BossBuyPrices)) {
		return BossBuyPricesBeyond
	}
	return BossBuyPrices[buyTime]
}

// ThresholdAward is one point or health threshold row.
type ThresholdAward struct {
	ID          int64
	Requirement int64
	GiftID      int64
}

// BossPersonAwards is fifth_anni_boss_person_award.lua.
var BossPersonAwards = []ThresholdAward{
	{ID: 1, Requirement: 300, GiftID: 91232301},
	{ID: 2, Requirement: 500, GiftID: 91232302},
	{ID: 3, Requirement: 1000, GiftID: 91232303},
	{ID: 4, Requirement: 2000, GiftID: 91232304},
	{ID: 5, Requirement: 3000, GiftID: 91232305},
	{ID: 6, Requirement: 5000, GiftID: 91232306},
	{ID: 7, Requirement: 10000, GiftID: 91232307},
	{ID: 8, Requirement: 20000, GiftID: 91232308},
}

// BossServerAwards is fifth_anni_boss_server_award.lua; Requirement is the
// remaining health percent at or below which the award is mailed.
var BossServerAwards = []ThresholdAward{
	{ID: 1, Requirement: 75, GiftID: 91232201},
	{ID: 2, Requirement: 50, GiftID: 91232202},
	{ID: 3, Requirement: 25, GiftID: 91232203},
	{ID: 4, Requirement: 0, GiftID: 91232204},
}

// BossPersonAwardOf returns one person award row.
func BossPersonAwardOf(id int64) (ThresholdAward, bool) {
	for _, award := range BossPersonAwards {
		if award.ID == id {
			return award, true
		}
	}
	return ThresholdAward{}, false
}

// BossServerAwardsReached lists every health award the final server health
// crossed, in table order.
func BossServerAwardsReached(serverDamage int64) []ThresholdAward {
	out := make([]ThresholdAward, 0, len(BossServerAwards))
	remaining := BossRemaining(serverDamage)
	for _, award := range BossServerAwards {
		if remaining*100 <= award.Requirement*BossTotalHP {
			out = append(out, award)
		}
	}
	return out
}

// RankAward is one rank bucket of the boss or party table.
type RankAward struct {
	Range  int64
	GiftID int64
}

// BossRankAwards is fifth_anni_boss_rank.lua.
var BossRankAwards = []RankAward{
	{Range: 1, GiftID: 91232401},
	{Range: 2, GiftID: 91232402},
	{Range: 3, GiftID: 91232403},
	{Range: 10, GiftID: 91232404},
	{Range: 20, GiftID: 91232405},
	{Range: 50, GiftID: 91232406},
	{Range: 80, GiftID: 91232407},
	{Range: 100, GiftID: 91232408},
}

// PartyRankAwards is fifth_anni_party_rank.lua.
var PartyRankAwards = []RankAward{
	{Range: 1, GiftID: 91232601},
	{Range: 2, GiftID: 91232602},
	{Range: 3, GiftID: 91232603},
	{Range: 10, GiftID: 91232604},
	{Range: 20, GiftID: 91232605},
	{Range: 50, GiftID: 91232606},
	{Range: 80, GiftID: 91232607},
	{Range: 100, GiftID: 91232608},
}

// RankAwardFor returns the first bucket covering rank; zero or past the last
// bucket earns nothing.
func RankAwardFor(table []RankAward, rank int64) (RankAward, bool) {
	if rank <= 0 {
		return RankAward{}, false
	}
	for _, award := range table {
		if rank <= award.Range {
			return award, true
		}
	}
	return RankAward{}, false
}

// BossFirstClearGifts is fifth_anni_boss.lua's per-difficulty first-pass gift.
var BossFirstClearGifts = []int64{91232101, 91232102, 91232103, 91232104}

// MonopolyTileTypes is fifth_anni_monopoly_map.lua type_id in tile order.
var MonopolyTileTypes = []int64{1, 3, 2, 5, 2, 4, 3, 5, 2, 4, 2, 3, 5, 2, 4, 2, 3, 5}

// MonopolyAwardRow is one fifth_anni_monopoly_award.lua row.
type MonopolyAwardRow struct {
	TypeID  int64
	Weights []int64
	Params  []int64
	Gifts   []int64
}

// MonopolyAwards is fifth_anni_monopoly_award.lua.
var MonopolyAwards = []MonopolyAwardRow{
	{TypeID: 1, Weights: []int64{10000}, Params: []int64{100}},
	{TypeID: 2, Weights: []int64{6000, 3000, 1000}, Params: []int64{200000, 500000, 1000000}},
	{TypeID: 3, Weights: []int64{6000, 3000, 1000}, Params: []int64{50, 100, 200}},
	{TypeID: 4, Weights: []int64{100, 100, 400, 400, 1000, 2000, 3000, 3000},
		Gifts: []int64{91232701, 91232702, 91232703, 91232704, 91232705, 91232706, 91232707, 91232708}},
	{TypeID: 5, Weights: []int64{6000, 3000, 1000}, Params: []int64{2, 3, 4}},
}

// MonopolyAwardOf returns the award row of one tile type.
func MonopolyAwardOf(tileType int64) (MonopolyAwardRow, bool) {
	for _, row := range MonopolyAwards {
		if row.TypeID == tileType {
			return row, true
		}
	}
	return MonopolyAwardRow{}, false
}

// MonopolyPick picks one zero-based award index from a tile type's weights.
func MonopolyPick(tileType int64, value uint64) (int, error) {
	row, found := MonopolyAwardOf(tileType)
	if !found {
		return 0, ErrInvalid
	}
	return WeightedIndex(row.Weights, value)
}

// MonopolyLines turns one picked award into grant lines. Type five grants no
// reward: its param is the extra step count.
func MonopolyLines(tileType int64, pick int) ([]events.RewardLine, int64, bool) {
	row, found := MonopolyAwardOf(tileType)
	if !found || pick < 0 || pick >= len(row.Weights) {
		return nil, 0, false
	}
	switch tileType {
	case 1, 2, 3:
		resource := "mana"
		if tileType == 1 || tileType == 3 {
			resource = "crystal"
		}
		return []events.RewardLine{{Kind: events.RewardKindCurrency, ResourceKey: resource, Amount: row.Params[pick]}}, 0, true
	case 4:
		lines, found := GiftLines(row.Gifts[pick])
		return lines, 0, found
	case 5:
		return nil, row.Params[pick], true
	}
	return nil, 0, false
}

// GachaItem is one fifth_anni_gacha.lua row.
type GachaItem struct {
	ID     int64
	GiftID int64
	Weight int64
	PoolID int64
}

// GachaItems is fifth_anni_gacha.lua.
var GachaItems = []GachaItem{
	{ID: 1, GiftID: 91232811, Weight: 200, PoolID: 1},
	{ID: 2, GiftID: 91232812, Weight: 200, PoolID: 1},
	{ID: 3, GiftID: 91232813, Weight: 200, PoolID: 1},
	{ID: 4, GiftID: 91232821, Weight: 300, PoolID: 2},
	{ID: 5, GiftID: 91232822, Weight: 300, PoolID: 2},
	{ID: 6, GiftID: 91232823, Weight: 300, PoolID: 2},
	{ID: 7, GiftID: 91232824, Weight: 300, PoolID: 2},
	{ID: 8, GiftID: 91232825, Weight: 300, PoolID: 2},
	{ID: 9, GiftID: 91232826, Weight: 300, PoolID: 2},
	{ID: 10, GiftID: 91232827, Weight: 300, PoolID: 2},
	{ID: 11, GiftID: 91232828, Weight: 300, PoolID: 2},
	{ID: 12, GiftID: 91232831, Weight: 400, PoolID: 3},
	{ID: 13, GiftID: 91232832, Weight: 400, PoolID: 3},
	{ID: 14, GiftID: 91232833, Weight: 400, PoolID: 3},
	{ID: 15, GiftID: 91232834, Weight: 400, PoolID: 3},
	{ID: 16, GiftID: 91232835, Weight: 400, PoolID: 3},
	{ID: 17, GiftID: 91232836, Weight: 400, PoolID: 3},
	{ID: 18, GiftID: 91232837, Weight: 400, PoolID: 3},
	{ID: 19, GiftID: 91232838, Weight: 400, PoolID: 3},
	{ID: 20, GiftID: 91232841, Weight: 650, PoolID: 4},
	{ID: 21, GiftID: 91232842, Weight: 650, PoolID: 4},
	{ID: 22, GiftID: 91232843, Weight: 650, PoolID: 4},
	{ID: 23, GiftID: 91232844, Weight: 650, PoolID: 4},
	{ID: 24, GiftID: 91232845, Weight: 650, PoolID: 4},
	{ID: 25, GiftID: 91232846, Weight: 650, PoolID: 4},
	{ID: 26, GiftID: 91232847, Weight: 650, PoolID: 4},
	{ID: 27, GiftID: 91232848, Weight: 650, PoolID: 4},
	{ID: 28, GiftID: 91232849, Weight: 700, PoolID: 4},
	{ID: 29, GiftID: 91232850, Weight: 700, PoolID: 4},
	{ID: 30, GiftID: 91232851, Weight: 700, PoolID: 4},
	{ID: 31, GiftID: 91232852, Weight: 700, PoolID: 4},
}

// GachaPickCounts is misc.fifth_anni_gacha_pool_pick_nums.
var GachaPickCounts = []int64{1, 2, 3}

// GachaItemOf returns one gacha row.
func GachaItemOf(id int64) (GachaItem, bool) {
	for _, item := range GachaItems {
		if item.ID == id {
			return item, true
		}
	}
	return GachaItem{}, false
}

// GachaPoolIDs returns one pool's ids in table order.
func GachaPoolIDs(pool int64) []int64 {
	out := make([]int64, 0, len(GachaItems))
	for _, item := range GachaItems {
		if item.PoolID == pool {
			out = append(out, item.ID)
		}
	}
	return out
}

// ValidateGachaPools proves the selected ids are distinct members of optional
// pools one to three with exactly the pick counts 1/2/3.
func ValidateGachaPools(pools [][]int64) error {
	if len(pools) != 3 {
		return ErrInvalid
	}
	for index := 0; index < 3; index++ {
		poolID := int64(index + 1)
		if int64(len(pools[index])) != GachaPickCounts[index] {
			return ErrInvalid
		}
		allowed := make(map[int64]struct{}, len(GachaPoolIDs(poolID)))
		for _, id := range GachaPoolIDs(poolID) {
			allowed[id] = struct{}{}
		}
		seen := make(map[int64]struct{}, len(pools[index]))
		for _, id := range pools[index] {
			if _, ok := allowed[id]; !ok {
				return ErrInvalid
			}
			if _, repeated := seen[id]; repeated {
				return ErrInvalid
			}
			seen[id] = struct{}{}
		}
	}
	return nil
}

// GachaPoolRows is the locked capsule: every selected optional row plus the
// ordinary pool.
func GachaPoolRows(state GachaState) ([]GachaItem, error) {
	if !state.Locked {
		return nil, ErrRefused
	}
	if err := ValidateGachaPools(state.Pools); err != nil {
		return nil, err
	}
	rows := make([]GachaItem, 0, 6+12)
	for _, ids := range state.Pools {
		for _, id := range ids {
			item, found := GachaItemOf(id)
			if !found {
				return nil, ErrInvalid
			}
			rows = append(rows, item)
		}
	}
	for _, item := range GachaItems {
		if item.PoolID == GachaOrdinaryPoolID {
			rows = append(rows, item)
		}
	}
	return rows, nil
}

// WeightedIndex picks one zero-based row from rates given a uniform value.
func WeightedIndex(rates []int64, value uint64) (int, error) {
	total := int64(0)
	for _, rate := range rates {
		if rate < 0 {
			return 0, ErrInvalid
		}
		total += rate
	}
	if total <= 0 {
		return 0, ErrInvalid
	}
	roll := int64(value % uint64(total))
	for index, rate := range rates {
		if rate == 0 {
			continue
		}
		if roll < rate {
			return index, nil
		}
		roll -= rate
	}
	return len(rates) - 1, nil
}

// Gift is one deterministic gift.lua row reduced to its item stacks.
type Gift struct {
	ID    int64
	Items []int64
	Nums  []int64
}

// Gifts are the deterministic gift.lua rows event 1232 grants. The client gift
// table has no random drop group on any of them.
var Gifts = []Gift{
	{ID: 91232021, Items: []int64{110004046}, Nums: []int64{1}},
	{ID: 91232022, Items: []int64{20001495}, Nums: []int64{1}},
	{ID: 91232101, Items: []int64{50001016}, Nums: []int64{5}},
	{ID: 91232102, Items: []int64{50001181}, Nums: []int64{5}},
	{ID: 91232103, Items: []int64{50005149, 50002134}, Nums: []int64{10, 2}},
	{ID: 91232104, Items: []int64{50002127, 50001039}, Nums: []int64{1, 2}},
	{ID: 91232201, Items: []int64{50001005}, Nums: []int64{15}},
	{ID: 91232202, Items: []int64{50002139}, Nums: []int64{2}},
	{ID: 91232203, Items: []int64{50002134}, Nums: []int64{5}},
	{ID: 91232204, Items: []int64{120001205}, Nums: []int64{1}},
	{ID: 91232301, Items: []int64{50001015}, Nums: []int64{5}},
	{ID: 91232302, Items: []int64{50001088}, Nums: []int64{10}},
	{ID: 91232303, Items: []int64{50005148}, Nums: []int64{15}},
	{ID: 91232304, Items: []int64{50001567}, Nums: []int64{3}},
	{ID: 91232305, Items: []int64{50001112}, Nums: []int64{1}},
	{ID: 91232306, Items: []int64{50002126}, Nums: []int64{1}},
	{ID: 91232307, Items: []int64{50002136}, Nums: []int64{1}},
	{ID: 91232308, Items: []int64{50005165}, Nums: []int64{1}},
	{ID: 91232401, Items: []int64{50005165, 50005149}, Nums: []int64{1, 100}},
	{ID: 91232402, Items: []int64{50005165, 50005149}, Nums: []int64{1, 80}},
	{ID: 91232403, Items: []int64{50005165, 50005149}, Nums: []int64{1, 50}},
	{ID: 91232404, Items: []int64{50005164, 50005149}, Nums: []int64{1, 50}},
	{ID: 91232405, Items: []int64{50005163, 50005149}, Nums: []int64{1, 30}},
	{ID: 91232406, Items: []int64{50005149, 50005167}, Nums: []int64{25, 100}},
	{ID: 91232407, Items: []int64{50005149, 50005167}, Nums: []int64{20, 80}},
	{ID: 91232408, Items: []int64{50005149, 50005167}, Nums: []int64{10, 50}},
	{ID: 91232501, Items: []int64{50001173}, Nums: []int64{3}},
	{ID: 91232502, Items: []int64{50001172}, Nums: []int64{5}},
	{ID: 91232503, Items: []int64{50005148}, Nums: []int64{25}},
	{ID: 91232504, Items: []int64{50001181}, Nums: []int64{20}},
	{ID: 91232505, Items: []int64{50001913, 50001886}, Nums: []int64{1, 25}},
	{ID: 91232506, Items: []int64{50005037, 50001408}, Nums: []int64{1, 3}},
	{ID: 91232507, Items: []int64{20001494, 50001885}, Nums: []int64{1, 5}},
	{ID: 91232508, Items: []int64{50005164, 50005167}, Nums: []int64{1, 100}},
	{ID: 91232601, Items: []int64{50001912, 50001886}, Nums: []int64{1, 80}},
	{ID: 91232602, Items: []int64{50001912, 50001886}, Nums: []int64{1, 60}},
	{ID: 91232603, Items: []int64{50001912, 50001886}, Nums: []int64{1, 50}},
	{ID: 91232604, Items: []int64{50001913, 50001886}, Nums: []int64{1, 30}},
	{ID: 91232605, Items: []int64{50001913, 50001886}, Nums: []int64{1, 25}},
	{ID: 91232606, Items: []int64{50001886, 50001683}, Nums: []int64{20, 2}},
	{ID: 91232607, Items: []int64{50001886, 50001683}, Nums: []int64{15, 1}},
	{ID: 91232608, Items: []int64{50001886, 50001683}, Nums: []int64{5, 1}},
	{ID: 91232701, Items: []int64{50002126}, Nums: []int64{1}},
	{ID: 91232702, Items: []int64{50002127}, Nums: []int64{1}},
	{ID: 91232703, Items: []int64{50002128}, Nums: []int64{1}},
	{ID: 91232704, Items: []int64{50002129}, Nums: []int64{1}},
	{ID: 91232705, Items: []int64{50002134}, Nums: []int64{2}},
	{ID: 91232706, Items: []int64{50001174}, Nums: []int64{2}},
	{ID: 91232707, Items: []int64{50001024}, Nums: []int64{2}},
	{ID: 91232708, Items: []int64{50001005}, Nums: []int64{10}},
	{ID: 91232811, Items: []int64{50002137}, Nums: []int64{1}},
	{ID: 91232812, Items: []int64{50002138}, Nums: []int64{1}},
	{ID: 91232813, Items: []int64{50002135}, Nums: []int64{1}},
	{ID: 91232821, Items: []int64{50005163}, Nums: []int64{1}},
	{ID: 91232822, Items: []int64{50001513}, Nums: []int64{1}},
	{ID: 91232823, Items: []int64{50001912}, Nums: []int64{1}},
	{ID: 91232824, Items: []int64{50001885}, Nums: []int64{8}},
	{ID: 91232825, Items: []int64{50001112}, Nums: []int64{2}},
	{ID: 91232826, Items: []int64{50001423}, Nums: []int64{2}},
	{ID: 91232827, Items: []int64{50001545}, Nums: []int64{1}},
	{ID: 91232828, Items: []int64{60005001}, Nums: []int64{120}},
	{ID: 91232831, Items: []int64{50001480}, Nums: []int64{1}},
	{ID: 91232832, Items: []int64{50001913}, Nums: []int64{1}},
	{ID: 91232833, Items: []int64{50001686}, Nums: []int64{3}},
	{ID: 91232834, Items: []int64{50005149}, Nums: []int64{15}},
	{ID: 91232835, Items: []int64{50001408}, Nums: []int64{4}},
	{ID: 91232836, Items: []int64{50001886}, Nums: []int64{24}},
	{ID: 91232837, Items: []int64{50002128}, Nums: []int64{1}},
	{ID: 91232838, Items: []int64{50002129}, Nums: []int64{1}},
	{ID: 91232841, Items: []int64{50001375}, Nums: []int64{3}},
	{ID: 91232842, Items: []int64{50001181}, Nums: []int64{3}},
	{ID: 91232843, Items: []int64{50001567}, Nums: []int64{1}},
	{ID: 91232844, Items: []int64{50001464}, Nums: []int64{10}},
	{ID: 91232845, Items: []int64{50005167}, Nums: []int64{10}},
	{ID: 91232846, Items: []int64{50001422}, Nums: []int64{1}},
	{ID: 91232847, Items: []int64{50001113}, Nums: []int64{2}},
	{ID: 91232848, Items: []int64{50005148}, Nums: []int64{5}},
	{ID: 91232849, Items: []int64{50001683}, Nums: []int64{1}},
	{ID: 91232850, Items: []int64{50001005}, Nums: []int64{5}},
	{ID: 91232851, Items: []int64{50001172}, Nums: []int64{2}},
	{ID: 91232852, Items: []int64{50001173}, Nums: []int64{3}},
}

// GiftLines returns the deterministic stack lines of one gift row.
func GiftLines(giftID int64) ([]events.RewardLine, bool) {
	for _, gift := range Gifts {
		if gift.ID != giftID {
			continue
		}
		lines := make([]events.RewardLine, 0, len(gift.Items))
		for index, itemID := range gift.Items {
			if index >= len(gift.Nums) {
				break
			}
			lines = append(lines, events.RewardLine{Kind: events.RewardKindItem, ItemID: itemID, Amount: gift.Nums[index]})
		}
		return lines, true
	}
	return nil, false
}

// ValidateTables proves the compiled census the unit tests rely on.
func ValidateTables() error {
	if len(MonopolyTileTypes) != int(MonopolyTiles) || len(MonopolyAwards) != 5 ||
		len(GachaItems) != 31 || len(GachaPickCounts) != 3 || len(PartyGifts) != 8 ||
		len(PartyAwards) != 8 || len(BossPersonAwards) != 8 || len(BossServerAwards) != 4 ||
		len(BossRankAwards) != 8 || len(PartyRankAwards) != 8 ||
		len(BossDifficultyHP) != 4 || len(BossBuyPrices) != 5 || len(BossPointVaryings) != 4 ||
		len(BossFirstClearGifts) != 4 {
		return ErrInvalid
	}
	for _, tileType := range MonopolyTileTypes {
		row, found := MonopolyAwardOf(tileType)
		if !found || len(row.Weights) == 0 {
			return ErrInvalid
		}
		if len(row.Params) != len(row.Weights) && len(row.Gifts) != len(row.Weights) {
			return ErrInvalid
		}
		if len(row.Params) > 0 && len(row.Params) != len(row.Weights) {
			return ErrInvalid
		}
		if len(row.Gifts) > 0 && len(row.Gifts) != len(row.Weights) {
			return ErrInvalid
		}
	}
	for _, id := range []int64{GachaOrdinaryPoolID - 1, GachaOrdinaryPoolID - 2, GachaOrdinaryPoolID - 3} {
		if len(GachaPoolIDs(id)) == 0 {
			return ErrInvalid
		}
	}
	if len(GachaPoolIDs(GachaOrdinaryPoolID)) != 12 {
		return ErrInvalid
	}
	for _, giftID := range append(append([]int64{}, BossFirstClearGifts...), PartyCollectionGiftID, MonopolyExtraGiftID) {
		if _, found := GiftLines(giftID); !found {
			return ErrInvalid
		}
	}
	for _, award := range append(append(append([]ThresholdAward{}, BossPersonAwards...), BossServerAwards...), ThresholdAward{}) {
		if award.GiftID == 0 {
			continue
		}
		if _, found := GiftLines(award.GiftID); !found {
			return ErrInvalid
		}
	}
	for _, award := range append(append([]RankAward{}, BossRankAwards...), PartyRankAwards...) {
		if _, found := GiftLines(award.GiftID); !found {
			return ErrInvalid
		}
	}
	for _, row := range MonopolyAwards {
		for _, giftID := range row.Gifts {
			if _, found := GiftLines(giftID); !found {
				return ErrInvalid
			}
		}
	}
	for _, item := range GachaItems {
		if _, found := GiftLines(item.GiftID); !found {
			return ErrInvalid
		}
	}
	for _, award := range PartyAwards {
		if _, found := GiftLines(award.GiftID); !found {
			return ErrInvalid
		}
	}
	return nil
}

// ValidateFormation proves the pipe formation is a positive, distinct team.
func ValidateFormation(formation []int64) error {
	if len(formation) == 0 || len(formation) > 12 {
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
