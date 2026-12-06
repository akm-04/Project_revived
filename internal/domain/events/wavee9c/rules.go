// Package wavee9c holds the pure rules of Wave E9C's two dedicated-MID
// exchange activities: 1076 Element Fusion Exchange (MID 1330) and 1168
// Consume Pool / College Consume (MID 2656). Every table below is transcribed
// from the stock client's own data files; no rule here reads a clock,
// transaction or wire type.
package wavee9c

import (
	"errors"
	"fmt"
	"strconv"
	"strings"

	itemsenergy "gxb.local/backend/v2/internal/domain/itemsenergy"
)

const (
	// ElementFusionActivityID is event 1076 (Activity1076.lua, xyd.Activities.FUSION).
	ElementFusionActivityID int64 = 1076
	// ConsumePoolActivityID is event 1168 (Activity1168.lua, xyd.Activities.CollegeConsume).
	ConsumePoolActivityID int64 = 1168
)

const (
	// PolicyID is the contract identity of the wave.
	PolicyID = "I11A_EVENTS_WAVE_E9C_V1"

	// FusionMaxStep is misc.lua activity_fusion_max (100): each extra reward
	// after the last level costs this many more magic elements
	// (Activity1076.lua:262-268).
	FusionMaxStep int64 = 100
	// FusionMaxLevel is the number of activity_fusion_reward.lua rows.
	FusionMaxLevel int64 = 6

	// PoolPointsPerDraw is misc.lua activity_consume_pool_pt (10): every draw
	// purchase earns ten exchange points (ACTIVITY_CONSUME_POOL_RULE text 2).
	PoolPointsPerDraw int64 = 10
	// PoolSinglePrice is misc.lua activity_consume_pool_price (200) diamonds.
	PoolSinglePrice int64 = 200
	// PoolElevenPrice is misc.lua activity_consume_pool_price_10 (2000)
	// diamonds for eleven draws (Activity1168.lua:12-13,132).
	PoolElevenPrice int64 = 2000
	// PoolElevenDraws is the draw count of award 2 (Activity1168.lua:132).
	PoolElevenDraws int64 = 11
	// PoolTicketID is misc.lua activity_consume_pool_ticket (50005162), the
	// one-purchase ticket award 3 spends (Activity1168.lua:21,146-151).
	PoolTicketID int64 = 50005162
	// PoolRareItemID is misc.lua activity_consume_pool_item (50001799), the
	// super-rare the rare exchange row grants.
	PoolRareItemID int64 = 50001799
)

// Claim period prefixes partition the shared ledger rows of two activities
// whose tier ids overlap. The free daily draw instead uses the shared
// appevents.GameDayPeriod value, passed in by the application.
const (
	FusionPeriodPrefix   = "fx:"
	RewardPeriodPrefix   = "aw:"
	DrawPeriodPrefix     = "draw:"
	ExchangePeriodPrefix = "ex:"
	// GameDayPeriodPrefix is the shared game-day period prefix produced by
	// appevents.GameDayPeriod ("day:<n>"); a daily free draw from any day of
	// one occurrence carries it.
	GameDayPeriodPrefix = "day:"
)

var (
	// ErrInvalid is a request, state or table the rules cannot express.
	ErrInvalid = errors.New("wave e9c invalid")
	// ErrRefused is one permanent rule refusal.
	ErrRefused = errors.New("wave e9c refused")
)

// Record is the claim-ledger view one stored row contributes.
type Record struct {
	Tier   int64
	Period string
	Choice int
}

func refused(format string, arguments ...any) error {
	return fmt.Errorf("%w: %s", ErrRefused, fmt.Sprintf(format, arguments...))
}

// --- 1076 Element Fusion Exchange -----------------------------------------

// FusionRow is one activity_fusion.lua recipe: the material stacks it consumes
// and the magic elements it adds. The table has no output item.
type FusionRow struct {
	ID           int64
	MaterialIDs  []int64
	MaterialNums []int64
	ElementNum   int64
}

var fusionRows = []FusionRow{
	{ID: 1, MaterialIDs: []int64{50001182, 50001183}, MaterialNums: []int64{3, 2}, ElementNum: 5},
	{ID: 2, MaterialIDs: []int64{50001182, 50001183, 50001184}, MaterialNums: []int64{1, 3, 2}, ElementNum: 6},
	{ID: 3, MaterialIDs: []int64{50001182, 50001184}, MaterialNums: []int64{4, 1}, ElementNum: 5},
	{ID: 4, MaterialIDs: []int64{50001183, 50001184}, MaterialNums: []int64{3, 3}, ElementNum: 6},
	{ID: 5, MaterialIDs: []int64{50001182, 50001183, 50001184}, MaterialNums: []int64{4, 3, 1}, ElementNum: 8},
	{ID: 6, MaterialIDs: []int64{50001182, 50001184}, MaterialNums: []int64{5, 2}, ElementNum: 7},
	{ID: 7, MaterialIDs: []int64{50001182, 50001183}, MaterialNums: []int64{6, 1}, ElementNum: 7},
	{ID: 8, MaterialIDs: []int64{50001183, 50001184}, MaterialNums: []int64{5, 3}, ElementNum: 8},
	{ID: 9, MaterialIDs: []int64{50001182, 50001183}, MaterialNums: []int64{5, 7}, ElementNum: 12},
	{ID: 10, MaterialIDs: []int64{50001182, 50001183, 50001184}, MaterialNums: []int64{6, 6, 1}, ElementNum: 13},
	{ID: 11, MaterialIDs: []int64{50001182, 50001184}, MaterialNums: []int64{7, 4}, ElementNum: 11},
	{ID: 12, MaterialIDs: []int64{50001183, 50001184}, MaterialNums: []int64{8, 2}, ElementNum: 10},
	{ID: 13, MaterialIDs: []int64{50001182, 50001184}, MaterialNums: []int64{10, 5}, ElementNum: 15},
	{ID: 14, MaterialIDs: []int64{50001182, 50001183}, MaterialNums: []int64{6, 9}, ElementNum: 15},
	{ID: 15, MaterialIDs: []int64{50001183, 50001184}, MaterialNums: []int64{5, 6}, ElementNum: 11},
	{ID: 16, MaterialIDs: []int64{50001182, 50001183, 50001184}, MaterialNums: []int64{12, 2, 1}, ElementNum: 15},
}

// FusionRows returns a deep copy of the 1076 recipe table.
func FusionRows() []FusionRow {
	out := make([]FusionRow, len(fusionRows))
	for index, row := range fusionRows {
		out[index] = FusionRow{ID: row.ID, ElementNum: row.ElementNum,
			MaterialIDs: append([]int64(nil), row.MaterialIDs...), MaterialNums: append([]int64(nil), row.MaterialNums...)}
	}
	return out
}

// FusionRowOf returns the recipe with the client fusion id.
func FusionRowOf(id int64) (FusionRow, bool) {
	if id < 1 || id > int64(len(fusionRows)) {
		return FusionRow{}, false
	}
	row := fusionRows[id-1]
	return FusionRow{ID: row.ID, ElementNum: row.ElementNum,
		MaterialIDs: append([]int64(nil), row.MaterialIDs...), MaterialNums: append([]int64(nil), row.MaterialNums...)}, true
}

// FusionIDsWire is the details.fusion_ids string the client splits into the
// recipe list (Activity1076.lua:536-537). Every table row is offered.
func FusionIDsWire() string {
	ids := make([]string, 0, len(fusionRows))
	for _, row := range fusionRows {
		ids = append(ids, strconv.FormatInt(row.ID, 10))
	}
	return strings.Join(ids, "|")
}

// RewardRow is one activity_fusion_reward.lua level row. Row 6's non-zero
// drops column replaces its gift column in the client's reward view
// (Activity1076.lua:388-398), so DropIDs is the level-6 award.
type RewardRow struct {
	ID         int64
	ElementReq int64
	GiftID     int64
	DropIDs    []int64
}

var rewardRows = []RewardRow{
	{ID: 1, ElementReq: 50, GiftID: 90001552},
	{ID: 2, ElementReq: 80, GiftID: 90001553},
	{ID: 3, ElementReq: 130, GiftID: 90001554},
	{ID: 4, ElementReq: 150, GiftID: 90001555},
	{ID: 5, ElementReq: 280, GiftID: 90001556},
	{ID: 6, ElementReq: 310, GiftID: 90001557,
		DropIDs: []int64{50005149, 50001885, 50001047, 50001181, 90001027}},
}

// RewardRows returns a copy of the 1076 reward table.
func RewardRows() []RewardRow {
	out := make([]RewardRow, len(rewardRows))
	for index, row := range rewardRows {
		out[index] = RewardRow{ID: row.ID, ElementReq: row.ElementReq, GiftID: row.GiftID,
			DropIDs: append([]int64(nil), row.DropIDs...)}
	}
	return out
}

// ElementLevel is the number of reward thresholds the collected elements have
// reached, capped at the table length (Activity1076.lua:262-268).
func ElementLevel(elementNum int64) int64 {
	level := int64(0)
	for _, row := range rewardRows {
		if elementNum < row.ElementReq {
			break
		}
		level++
	}
	return level
}

// FusionProgress is the state the shared claim ledger proves for one player.
type FusionProgress struct {
	Fusions    int64
	ElementNum int64
	AwardCount int64
}

// Level is the client's details.element_lev value.
func (progress FusionProgress) Level() int64 { return ElementLevel(progress.ElementNum) }

// FusionProgressOf derives the progress from fusion (fx:) and reward (aw:)
// rows only; a row of another family is ignored.
func FusionProgressOf(records []Record) FusionProgress {
	progress := FusionProgress{}
	for _, record := range records {
		switch {
		case strings.HasPrefix(record.Period, FusionPeriodPrefix):
			if row, found := FusionRowOf(record.Tier); found {
				progress.Fusions++
				progress.ElementNum += row.ElementNum
			}
		case strings.HasPrefix(record.Period, RewardPeriodPrefix):
			progress.AwardCount++
		}
	}
	return progress
}

// RewardGiftID maps an award id to its activity_fusion_reward gift column.
// Claims past the last level keep reading row 6 (Activity1076.lua:242-264).
func RewardGiftID(awardID int64) (int64, bool) {
	if awardID < 1 {
		return 0, false
	}
	row := awardID
	if row > int64(len(rewardRows)) {
		row = int64(len(rewardRows))
	}
	return rewardRows[row-1].GiftID, true
}

// RewardDropIDs returns the drop items a reward row grants instead of its gift
// column. Only row 6 names drops; every other row has none. Claims past the
// last level keep reading row 6 (Activity1076.lua:242-264).
func RewardDropIDs(awardID int64) []int64 {
	if awardID < 1 {
		return nil
	}
	row := awardID
	if row > int64(len(rewardRows)) {
		row = int64(len(rewardRows))
	}
	return append([]int64(nil), rewardRows[row-1].DropIDs...)
}

// CheckFusionAward enforces the client's claim gate (Activity1076.lua:261-274):
// the next award must be exactly one past the claimed count, and is claimable
// when the level has reached it or, after the last level, when the elements
// cover the extra step.
func CheckFusionAward(awardID int64, progress FusionProgress) error {
	if awardID != progress.AwardCount+1 {
		return refused("fusion award %d is not the next award after %d", awardID, progress.AwardCount)
	}
	level := progress.Level()
	if awardID <= level {
		return nil
	}
	if level == FusionMaxLevel {
		required := rewardRows[len(rewardRows)-1].ElementReq + (awardID-FusionMaxLevel)*FusionMaxStep
		if progress.ElementNum >= required {
			return nil
		}
		return refused("fusion award %d needs %d elements, have %d", awardID, required, progress.ElementNum)
	}
	return refused("fusion award %d is above level %d", awardID, level)
}

// FusionDetails is the MID 229/1330 details object. region_element is the
// cross-server progress the server-award window displays; this bridge does not
// aggregate it, so it reports zero.
// shortcut: region_element is always 0 until the server-target feature ships.
func FusionDetails(progress FusionProgress) map[string]any {
	return map[string]any{
		"award_count":    progress.AwardCount,
		"element_lev":    progress.Level(),
		"element_num":    progress.ElementNum,
		"fusion_ids":     FusionIDsWire(),
		"region_element": int64(0),
	}
}

// --- 1168 Consume Pool / College Consume ----------------------------------

// PoolRow is one activity_consume_pool.lua draw row.
type PoolRow struct {
	ID     int64
	Rarity int64
	GiftID int64
	Rate   int64
	Rarest bool
}

var poolRows = []PoolRow{
	{ID: 1, Rarity: 3, GiftID: 89001001, Rate: 10, Rarest: true},
	{ID: 2, Rarity: 2, GiftID: 89001101, Rate: 20, Rarest: false},
	{ID: 3, Rarity: 2, GiftID: 89001102, Rate: 20, Rarest: false},
	{ID: 4, Rarity: 2, GiftID: 89001091, Rate: 20, Rarest: false},
	{ID: 5, Rarity: 2, GiftID: 89001092, Rate: 20, Rarest: false},
	{ID: 6, Rarity: 2, GiftID: 89001093, Rate: 20, Rarest: false},
	{ID: 7, Rarity: 2, GiftID: 89001094, Rate: 20, Rarest: false},
	{ID: 8, Rarity: 2, GiftID: 89001095, Rate: 20, Rarest: false},
	{ID: 9, Rarity: 2, GiftID: 89001096, Rate: 20, Rarest: false},
	{ID: 10, Rarity: 2, GiftID: 89001097, Rate: 20, Rarest: false},
	{ID: 11, Rarity: 2, GiftID: 89001098, Rate: 20, Rarest: false},
	{ID: 12, Rarity: 2, GiftID: 89001099, Rate: 20, Rarest: false},
	{ID: 13, Rarity: 2, GiftID: 89001100, Rate: 20, Rarest: false},
	{ID: 14, Rarity: 2, GiftID: 89001076, Rate: 20, Rarest: false},
	{ID: 15, Rarity: 2, GiftID: 89001077, Rate: 20, Rarest: false},
	{ID: 16, Rarity: 2, GiftID: 89001078, Rate: 20, Rarest: false},
	{ID: 17, Rarity: 2, GiftID: 89001079, Rate: 20, Rarest: false},
	{ID: 18, Rarity: 2, GiftID: 89001080, Rate: 20, Rarest: false},
	{ID: 19, Rarity: 2, GiftID: 89001081, Rate: 20, Rarest: false},
	{ID: 20, Rarity: 2, GiftID: 89001082, Rate: 20, Rarest: false},
	{ID: 21, Rarity: 2, GiftID: 89001083, Rate: 20, Rarest: false},
	{ID: 22, Rarity: 2, GiftID: 89001084, Rate: 20, Rarest: false},
	{ID: 23, Rarity: 2, GiftID: 89001085, Rate: 20, Rarest: false},
	{ID: 24, Rarity: 2, GiftID: 89001086, Rate: 20, Rarest: false},
	{ID: 25, Rarity: 2, GiftID: 89001087, Rate: 20, Rarest: false},
	{ID: 26, Rarity: 2, GiftID: 89001088, Rate: 20, Rarest: false},
	{ID: 27, Rarity: 2, GiftID: 89001002, Rate: 40, Rarest: false},
	{ID: 28, Rarity: 2, GiftID: 89001003, Rate: 40, Rarest: false},
	{ID: 29, Rarity: 2, GiftID: 89001004, Rate: 40, Rarest: false},
	{ID: 30, Rarity: 2, GiftID: 89001005, Rate: 60, Rarest: false},
	{ID: 31, Rarity: 2, GiftID: 89001006, Rate: 60, Rarest: false},
	{ID: 32, Rarity: 2, GiftID: 89001007, Rate: 60, Rarest: false},
	{ID: 33, Rarity: 2, GiftID: 89001008, Rate: 60, Rarest: false},
	{ID: 34, Rarity: 2, GiftID: 89001009, Rate: 60, Rarest: false},
	{ID: 35, Rarity: 2, GiftID: 89001010, Rate: 60, Rarest: false},
	{ID: 36, Rarity: 2, GiftID: 89001011, Rate: 60, Rarest: false},
	{ID: 37, Rarity: 2, GiftID: 89001012, Rate: 60, Rarest: false},
	{ID: 38, Rarity: 2, GiftID: 89001013, Rate: 60, Rarest: false},
	{ID: 39, Rarity: 2, GiftID: 89001014, Rate: 100, Rarest: false},
	{ID: 40, Rarity: 2, GiftID: 89001015, Rate: 100, Rarest: false},
	{ID: 41, Rarity: 2, GiftID: 89001016, Rate: 110, Rarest: false},
	{ID: 42, Rarity: 2, GiftID: 89001017, Rate: 112, Rarest: false},
	{ID: 43, Rarity: 2, GiftID: 89001018, Rate: 112, Rarest: false},
	{ID: 44, Rarity: 2, GiftID: 89001019, Rate: 112, Rarest: false},
	{ID: 45, Rarity: 2, GiftID: 89001020, Rate: 112, Rarest: false},
	{ID: 46, Rarity: 2, GiftID: 89001021, Rate: 112, Rarest: false},
	{ID: 47, Rarity: 2, GiftID: 89001022, Rate: 150, Rarest: false},
	{ID: 48, Rarity: 2, GiftID: 89001023, Rate: 150, Rarest: false},
	{ID: 49, Rarity: 2, GiftID: 89001024, Rate: 150, Rarest: false},
	{ID: 50, Rarity: 2, GiftID: 89001025, Rate: 150, Rarest: false},
	{ID: 51, Rarity: 1, GiftID: 89001089, Rate: 110, Rarest: false},
	{ID: 52, Rarity: 1, GiftID: 89001026, Rate: 110, Rarest: false},
	{ID: 53, Rarity: 1, GiftID: 89001027, Rate: 110, Rarest: false},
	{ID: 54, Rarity: 1, GiftID: 89001028, Rate: 110, Rarest: false},
	{ID: 55, Rarity: 1, GiftID: 89001029, Rate: 110, Rarest: false},
	{ID: 56, Rarity: 1, GiftID: 89001030, Rate: 110, Rarest: false},
	{ID: 57, Rarity: 1, GiftID: 89001031, Rate: 110, Rarest: false},
	{ID: 58, Rarity: 1, GiftID: 89001032, Rate: 110, Rarest: false},
	{ID: 59, Rarity: 1, GiftID: 89001033, Rate: 110, Rarest: false},
	{ID: 60, Rarity: 1, GiftID: 89001034, Rate: 110, Rarest: false},
	{ID: 61, Rarity: 1, GiftID: 89001035, Rate: 110, Rarest: false},
	{ID: 62, Rarity: 1, GiftID: 89001036, Rate: 180, Rarest: false},
	{ID: 63, Rarity: 1, GiftID: 89001037, Rate: 180, Rarest: false},
	{ID: 64, Rarity: 1, GiftID: 89001038, Rate: 180, Rarest: false},
	{ID: 65, Rarity: 1, GiftID: 89001039, Rate: 180, Rarest: false},
	{ID: 66, Rarity: 1, GiftID: 89001040, Rate: 180, Rarest: false},
	{ID: 67, Rarity: 1, GiftID: 89001041, Rate: 180, Rarest: false},
	{ID: 68, Rarity: 1, GiftID: 89001042, Rate: 180, Rarest: false},
	{ID: 69, Rarity: 1, GiftID: 89001043, Rate: 180, Rarest: false},
	{ID: 70, Rarity: 1, GiftID: 89001044, Rate: 180, Rarest: false},
	{ID: 71, Rarity: 1, GiftID: 89001045, Rate: 180, Rarest: false},
	{ID: 72, Rarity: 1, GiftID: 89001046, Rate: 180, Rarest: false},
	{ID: 73, Rarity: 1, GiftID: 89001047, Rate: 180, Rarest: false},
	{ID: 74, Rarity: 1, GiftID: 89001048, Rate: 100, Rarest: false},
	{ID: 75, Rarity: 1, GiftID: 89001049, Rate: 200, Rarest: false},
	{ID: 76, Rarity: 1, GiftID: 89001050, Rate: 200, Rarest: false},
	{ID: 77, Rarity: 1, GiftID: 89001051, Rate: 185, Rarest: false},
	{ID: 78, Rarity: 1, GiftID: 89001052, Rate: 185, Rarest: false},
	{ID: 79, Rarity: 1, GiftID: 89001053, Rate: 200, Rarest: false},
	{ID: 80, Rarity: 1, GiftID: 89001054, Rate: 195, Rarest: false},
	{ID: 81, Rarity: 1, GiftID: 89001055, Rate: 195, Rarest: false},
	{ID: 82, Rarity: 1, GiftID: 89001056, Rate: 200, Rarest: false},
	{ID: 83, Rarity: 1, GiftID: 89001057, Rate: 200, Rarest: false},
	{ID: 84, Rarity: 1, GiftID: 89001058, Rate: 200, Rarest: false},
	{ID: 85, Rarity: 1, GiftID: 89001059, Rate: 200, Rarest: false},
	{ID: 86, Rarity: 1, GiftID: 89001060, Rate: 200, Rarest: false},
	{ID: 87, Rarity: 1, GiftID: 89001061, Rate: 210, Rarest: false},
	{ID: 88, Rarity: 1, GiftID: 89001062, Rate: 210, Rarest: false},
	{ID: 89, Rarity: 1, GiftID: 89001063, Rate: 210, Rarest: false},
	{ID: 90, Rarity: 1, GiftID: 89001064, Rate: 300, Rarest: false},
	{ID: 91, Rarity: 1, GiftID: 89001065, Rate: 300, Rarest: false},
	{ID: 92, Rarity: 1, GiftID: 89001066, Rate: 300, Rarest: false},
}

// PoolRows returns a copy of the 1168 draw row table.
func PoolRows() []PoolRow { return append([]PoolRow(nil), poolRows...) }

// PoolTotalRate is the sum of every draw weight.
func PoolTotalRate() int64 {
	total := int64(0)
	for _, row := range poolRows {
		total += row.Rate
	}
	return total
}

// DrawRow selects one weighted draw row. The client's own table only names the
// rate column; the original server's roll order is UNKNOWN, so the rows are
// walked in table order with the operation-derived stream.
func DrawRow(stream itemsenergy.UniformSource) (PoolRow, bool) {
	total := PoolTotalRate()
	if stream == nil || total <= 0 {
		return PoolRow{}, false
	}
	pick := int64(stream.Uniform(uint64(total)))
	for _, row := range poolRows {
		if pick < row.Rate {
			return row, true
		}
		pick -= row.Rate
	}
	return PoolRow{}, false
}

// DrawCount is the number of draws one MID 231 award id buys
// (Activity1168.lua:100-133).
func DrawCount(awardID int64) (int64, bool) {
	switch awardID {
	case 1, 3:
		return 1, true
	case 2:
		return PoolElevenDraws, true
	default:
		return 0, false
	}
}

// DrawPoints is the exchange points a purchase's draws earn.
func DrawPoints(draws int64) int64 { return draws * PoolPointsPerDraw }

// ExchangeRow is one activity_consume_pool_exchange.lua row.
type ExchangeRow struct {
	ID       int64
	GiftID   int64
	Points   int64
	BuyLimit int64
	Rare     bool
}

var exchangeRows = []ExchangeRow{
	{ID: 1, GiftID: 89001001, Points: 549, BuyLimit: 1, Rare: true},
	{ID: 2, GiftID: 89001103, Points: 549, BuyLimit: 1, Rare: false},
	{ID: 3, GiftID: 89001067, Points: 357, BuyLimit: 1, Rare: false},
	{ID: 4, GiftID: 89001068, Points: 3, BuyLimit: 80, Rare: false},
	{ID: 5, GiftID: 89001069, Points: 280, BuyLimit: 2, Rare: false},
	{ID: 6, GiftID: 89001070, Points: 580, BuyLimit: 3, Rare: false},
	{ID: 7, GiftID: 89001071, Points: 530, BuyLimit: 3, Rare: false},
	{ID: 8, GiftID: 89001072, Points: 480, BuyLimit: 3, Rare: false},
	{ID: 9, GiftID: 89001073, Points: 430, BuyLimit: 5, Rare: false},
	{ID: 10, GiftID: 89001074, Points: 330, BuyLimit: 5, Rare: false},
	{ID: 11, GiftID: 89001075, Points: 100, BuyLimit: 10, Rare: false},
}

// ExchangeRows returns a copy of the 1168 exchange row table.
func ExchangeRows() []ExchangeRow { return append([]ExchangeRow(nil), exchangeRows...) }

// ExchangeRowOf returns the exchange row with the client's id.
func ExchangeRowOf(id int64) (ExchangeRow, bool) {
	if id < 1 || id > int64(len(exchangeRows)) {
		return ExchangeRow{}, false
	}
	return exchangeRows[id-1], true
}

// ExchangeRowCount is the length of the client's buy_limit vector.
func ExchangeRowCount() int { return len(exchangeRows) }

// IsDrawClaim reports whether a claim row is a free daily draw or a paid draw.
// Free draws from earlier days of the same occurrence stay draw claims: only
// FreeAvailable compares against today's period.
func IsDrawClaim(period string) bool {
	return strings.HasPrefix(period, DrawPeriodPrefix) || strings.HasPrefix(period, GameDayPeriodPrefix)
}

// PoolLedger is the derived pool state of one player.
type PoolLedger struct {
	FreeDraws   int64
	PaidDraws   int64
	TicketDraws int64
	ElevenDraws int64
	Bought      []int64
}

// PoolLedgerOf derives the pool state from draw and exchange rows only. Every
// free draw of the occurrence counts, whatever game day it was claimed on.
func PoolLedgerOf(records []Record) PoolLedger {
	ledger := PoolLedger{Bought: make([]int64, len(exchangeRows))}
	for _, record := range records {
		switch {
		case strings.HasPrefix(record.Period, GameDayPeriodPrefix):
			ledger.FreeDraws++
		case strings.HasPrefix(record.Period, DrawPeriodPrefix):
			switch record.Tier {
			case 1:
				ledger.PaidDraws++
			case 2:
				ledger.ElevenDraws++
			case 3:
				ledger.TicketDraws++
			}
		case strings.HasPrefix(record.Period, ExchangePeriodPrefix):
			if row, found := ExchangeRowOf(record.Tier); found {
				ledger.Bought[row.ID-1]++
			}
		}
	}
	return ledger
}

// FreeAvailable reports whether the game day's one free purchase is unspent.
func FreeAvailable(records []Record, freePeriod string) bool {
	for _, record := range records {
		if record.Period == freePeriod {
			return false
		}
	}
	return true
}

// EarnedPoints is the points every draw purchase has earned.
func (ledger PoolLedger) EarnedPoints() int64 {
	return DrawPoints(ledger.FreeDraws+ledger.PaidDraws+ledger.TicketDraws) + DrawPoints(ledger.ElevenDraws*PoolElevenDraws)
}

// SpentPoints is the points the exchange rows have consumed.
func (ledger PoolLedger) SpentPoints() int64 {
	spent := int64(0)
	for index, count := range ledger.Bought {
		spent += exchangeRows[index].Points * count
	}
	return spent
}

// Balance is the spendable exchange-point balance, never negative.
func (ledger PoolLedger) Balance() int64 {
	balance := ledger.EarnedPoints() - ledger.SpentPoints()
	if balance < 0 {
		return 0
	}
	return balance
}

// CheckExchange enforces the client's exchange gate
// (ActivityConsumeExchangeWindow.lua:143-160): a limited row stops at its
// limit, the rare row stops after the super-rare was won, and the balance must
// cover the row's points.
func CheckExchange(row ExchangeRow, bought, balance, rareWins int64) error {
	if row.BuyLimit > 0 && bought >= row.BuyLimit {
		return refused("exchange row %d is at its limit", row.ID)
	}
	if row.Rare && rareWins > 0 {
		return refused("the super-rare exchange is closed after the prize was won")
	}
	if balance < row.Points {
		return refused("the exchange balance is %d, row %d costs %d", balance, row.ID, row.Points)
	}
	return nil
}

// BaseInfo is the MID 229/2656 details.base_info object. buy_limit is the
// 1-based per-row purchase count the window indexes.
func BaseInfo(freeTimes, points int64, buyLimit []int64, specialTimes int64) map[string]any {
	limits := make([]int64, len(exchangeRows))
	copy(limits, buyLimit)
	return map[string]any{
		"free_times":    freeTimes,
		"point":         points,
		"buy_limit":     limits,
		"special_times": specialTimes,
	}
}

// PoolDetails is the MID 229/2656 details object.
func PoolDetails(baseInfo map[string]any) map[string]any {
	return map[string]any{"base_info": baseInfo}
}

// Periods of the claim-ledger families.
func FusionPeriod(ordinal int64) string { return FusionPeriodPrefix + strconv.FormatInt(ordinal, 10) }
func RewardPeriod(awardID int64) string { return RewardPeriodPrefix + strconv.FormatInt(awardID, 10) }
func DrawPeriod(ordinal int64) string   { return DrawPeriodPrefix + strconv.FormatInt(ordinal, 10) }
func ExchangePeriod(ordinal int64) string {
	return ExchangePeriodPrefix + strconv.FormatInt(ordinal, 10)
}

// GiftIDs names every gift row one activity can grant. 1076 lists the six
// activity_fusion_reward rows; 1168 lists the distinct draw and exchange rows.
func GiftIDs(activityID int64) []int64 {
	var ids []int64
	switch activityID {
	case ElementFusionActivityID:
		for _, row := range rewardRows {
			ids = append(ids, row.GiftID)
		}
	case ConsumePoolActivityID:
		seen := make(map[int64]struct{}, len(poolRows)+len(exchangeRows))
		for _, row := range poolRows {
			if _, duplicate := seen[row.GiftID]; duplicate {
				continue
			}
			seen[row.GiftID] = struct{}{}
			ids = append(ids, row.GiftID)
		}
		for _, row := range exchangeRows {
			if _, duplicate := seen[row.GiftID]; duplicate {
				continue
			}
			seen[row.GiftID] = struct{}{}
			ids = append(ids, row.GiftID)
		}
	}
	return ids
}
