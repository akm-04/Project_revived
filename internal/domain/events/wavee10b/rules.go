// Package wavee10b holds the pure rules of Wave E10B's seven stock
// activities: 1050 Sakura Outing, 1069 Junior Date, 1110 Proposal Battle,
// 1182 New Server Seven-Day Login, 1201 New First Charge, 1214 Spring Festival
// Five Blessings and 1215 Heavenly Blessings. Every table below is
// transcribed from the stock client's own data files; no rule here reads a
// clock, transaction or wire type.
package wavee10b

import (
	"encoding/binary"
	"errors"
	"fmt"
	"strconv"
	"strings"
)

const (
	// SakuraOutingActivityID is event 1050 (enums.lua:1751 GoHikingStored).
	SakuraOutingActivityID int64 = 1050
	// JuniorDateActivityID is event 1069 (enums.lua:1762 DATE).
	JuniorDateActivityID int64 = 1069
	// ProposalBattleActivityID is event 1110 (enums.lua:1787 MagicShop).
	ProposalBattleActivityID int64 = 1110
	// NewServerLoginActivityID is event 1182 (enums.lua:1841 SevenDayLogin).
	NewServerLoginActivityID int64 = 1182
	// NewFirstChargeActivityID is event 1201 (enums.lua:1854 FirstRechargeNew).
	NewFirstChargeActivityID int64 = 1201
	// WufuActivityID is event 1214 (enums.lua:1861 Wufu).
	WufuActivityID int64 = 1214
	// HeavenlyBlessingActivityID is event 1215, whose client enum is absent but
	// whose window reads activity.lua row 1215.
	HeavenlyBlessingActivityID int64 = 1215

	// PolicyID is the contract identity of the wave.
	PolicyID = "I11A_EVENTS_WAVE_E10B_V1"
)

var (
	// ErrInvalid is a request, state or table the rules cannot express.
	ErrInvalid = errors.New("wave e10b invalid")
	// ErrRefused is one permanent rule refusal.
	ErrRefused = errors.New("wave e10b refused")
)

// ------------------------------------------------ 1050 Sakura Outing --------

// SakuraBoardSize is the activity_sakura_outing.lua row count
// (Activity1050.lua:58 gift_box1..gift_box26).
const SakuraBoardSize int64 = 26

// SakuraRollPeriodPrefix marks one board roll in the shared claim ledger. The
// remaining text is the 1-based roll ordinal.
const SakuraRollPeriodPrefix = "roll:"

// SakuraRollsPerLap is one full board circuit.
const SakuraRollsPerLap int64 = SakuraBoardSize

// SakuraChargePerRoll is SAKURA_OUTING_RULES rule 2: every 300 diamonds
// recharged grants one roll.
const SakuraChargePerRoll int64 = 300

// SakuraUnknownCellIndex is board cell 17. Its stock gift row 90007022 carries
// a corrupt summon_id ("`") in gift.lua, so the content compiler refuses it and
// the cell cannot grant its listed items; it is kept on the board and recorded
// as UNKNOWN rather than inventing a reward.
const SakuraUnknownCellIndex int64 = 17

// SakuraCell is one activity_sakura_outing.lua row.
type SakuraCell struct {
	Index     int64
	GiftID    int64
	Weight    int64
	ExtraTime bool
	IconPath  string
}

var sakuraCells = []SakuraCell{
	{Index: 1, Weight: 1200, ExtraTime: true, IconPath: "windows/activities/1050/start.png"},
	{Index: 2, GiftID: 90007015, Weight: 4000, IconPath: "images/icon/50001125_icon.png"},
	{Index: 3, GiftID: 90007014, Weight: 5000, IconPath: "images/icon/50001172_icon.png"},
	{Index: 4, GiftID: 90007017, Weight: 7000, IconPath: "images/icon/50001005_icon.png"},
	{Index: 5, GiftID: 90007012, Weight: 5000, IconPath: "images/icon/50001016_icon.png"},
	{Index: 6, GiftID: 90007018, Weight: 3000, IconPath: "images/icon/50001129_icon.png"},
	{Index: 7, GiftID: 90007015, Weight: 4000, IconPath: "images/icon/50001125_icon.png"},
	{Index: 8, GiftID: 90007019, Weight: 2500, IconPath: "images/icon/50001121_icon.png"},
	{Index: 9, Weight: 1000, ExtraTime: true, IconPath: "windows/activities/1050/zailaiyici.png"},
	{Index: 10, GiftID: 90007013, Weight: 700, IconPath: "images/avatars/10001067.png"},
	{Index: 11, GiftID: 90007001, Weight: 7000, IconPath: "images/icon/50005148_icon.png"},
	{Index: 12, GiftID: 90007020, Weight: 420, IconPath: "images/icon/50001047_icon.png"},
	{Index: 13, GiftID: 90007012, Weight: 2000, IconPath: "images/icon/50001016_icon.png"},
	{Index: 14, GiftID: 90007006, Weight: 1500, IconPath: "windows/activities/1050/money.png"},
	{Index: 15, GiftID: 90007015, Weight: 5000, IconPath: "images/icon/50001125_icon.png"},
	{Index: 16, GiftID: 90007021, Weight: 4500, IconPath: "images/icon/50001418_icon.png"},
	{Index: 17, GiftID: 90007022, Weight: 1000, IconPath: "images/icon/50001181_icon.png"},
	{Index: 18, GiftID: 90007014, Weight: 5000, IconPath: "images/icon/50001172_icon.png"},
	{Index: 19, Weight: 950, ExtraTime: true, IconPath: "windows/activities/1050/zailaiyici.png"},
	{Index: 20, GiftID: 90007012, Weight: 5000, IconPath: "images/icon/50001016_icon.png"},
	{Index: 21, GiftID: 90007018, Weight: 5000, IconPath: "images/icon/50001129_icon.png"},
	{Index: 22, GiftID: 90007015, Weight: 5000, IconPath: "images/icon/50001125_icon.png"},
	{Index: 23, GiftID: 90007019, Weight: 5000, IconPath: "images/icon/50001121_icon.png"},
	{Index: 24, GiftID: 90007024, Weight: 5000, IconPath: "images/icon/50001347_icon.png"},
	{Index: 25, GiftID: 90007025, Weight: 700, IconPath: "images/avatars/10001035.png"},
	{Index: 26, GiftID: 90007016, Weight: 1200, IconPath: "images/icon/50001418_icon.png"},
}

// SakuraLapGiftIDs is misc.lua activity_outing_circle_gift: the gift of lap 1
// through lap 7 (GoHikingRuleWindow.lua:122-150, gift.lua 99990001/99990002
// name laps 6 and 7).
var sakuraLapGiftIDs = []int64{90001351, 90001352, 90001353, 90001354, 90001355, 99990001, 99990002}

// SakuraCells returns a copy of the 26 board rows.
func SakuraCells() []SakuraCell { return append([]SakuraCell(nil), sakuraCells...) }

// SakuraLapGiftIDs returns a copy of the seven lap gifts.
func SakuraLapGiftIDs() []int64 { return append([]int64(nil), sakuraLapGiftIDs...) }

// SakuraGiftIDs is every gift the board or a lap can grant, ascending.
func SakuraGiftIDs() []int64 {
	seen := make(map[int64]struct{}, len(sakuraCells)+len(sakuraLapGiftIDs))
	out := make([]int64, 0, len(sakuraCells)+len(sakuraLapGiftIDs))
	for _, cell := range sakuraCells {
		giftID, servable := SakuraCellGift(cell.Index)
		if !servable {
			continue
		}
		if _, present := seen[giftID]; present {
			continue
		}
		seen[giftID] = struct{}{}
		out = append(out, giftID)
	}
	for _, giftID := range sakuraLapGiftIDs {
		if _, present := seen[giftID]; present {
			continue
		}
		seen[giftID] = struct{}{}
		out = append(out, giftID)
	}
	return out
}

// SakuraCellOf returns the board row at one 1-based index.
func SakuraCellOf(index int64) (SakuraCell, bool) {
	if index < 1 || index > SakuraBoardSize {
		return SakuraCell{}, false
	}
	return sakuraCells[index-1], true
}

// SakuraCellGift returns the gift one cell awards. The extra-time cells and
// the unservable cell 17 grant no gift.
func SakuraCellGift(index int64) (int64, bool) {
	if index == SakuraUnknownCellIndex {
		return 0, false
	}
	cell, found := SakuraCellOf(index)
	if !found || cell.GiftID <= 0 {
		return 0, false
	}
	return cell.GiftID, true
}

// SakuraLapGift returns the gift of one completed lap, false past lap 7.
func SakuraLapGift(lap int64) (int64, bool) {
	if lap < 1 || lap > int64(len(sakuraLapGiftIDs)) {
		return 0, false
	}
	return sakuraLapGiftIDs[lap-1], true
}

// SakuraRollPeriod is the claim-ledger period of one roll.
func SakuraRollPeriod(ordinal int64) string {
	return SakuraRollPeriodPrefix + strconv.FormatInt(ordinal, 10)
}

// parseSakuraOrdinal reads the ordinal of one roll period.
func parseSakuraOrdinal(period string) (int64, bool) {
	if !strings.HasPrefix(period, SakuraRollPeriodPrefix) {
		return 0, false
	}
	ordinal, err := strconv.ParseInt(strings.TrimPrefix(period, SakuraRollPeriodPrefix), 10, 64)
	if err != nil || ordinal <= 0 {
		return 0, false
	}
	return ordinal, true
}

// SakuraRoll is one completed roll: Tier is the landed cell and Period names
// its ordinal. The step count is not stored; the shared claim ledger holds
// Choice in 1..10 only, so the walk is rebuilt from consecutive landed cells,
// which is exactly the path the client animates.
type SakuraRoll struct {
	Tier   int64
	Period string
}

// SakuraProgress is the MID 229 details object Activity1050.lua reads.
type SakuraProgress struct {
	CurrentIndex int64
	Times        int64
	Rounds       int64
	TotalSteps   int64
}

// SakuraRollsOf keeps only the board rolls of one claim page, ordered by
// ordinal. A gap in the ordinals is a ledger the walk cannot rebuild, so it is
// refused rather than guessed.
func SakuraRollsOf(records []Record) ([]SakuraRoll, error) {
	rolls := make([]SakuraRoll, 0, len(records))
	seen := make(map[int64]struct{}, len(records))
	for _, record := range records {
		ordinal, isRoll := parseSakuraOrdinal(record.Period)
		if !isRoll {
			continue
		}
		if record.Tier < 1 || record.Tier > SakuraBoardSize {
			return nil, fmt.Errorf("%w: roll %d lands on %d", ErrInvalid, ordinal, record.Tier)
		}
		if _, duplicate := seen[ordinal]; duplicate {
			return nil, fmt.Errorf("%w: duplicate roll %d", ErrInvalid, ordinal)
		}
		seen[ordinal] = struct{}{}
		rolls = append(rolls, SakuraRoll{Tier: record.Tier, Period: record.Period})
	}
	for position := 1; position < len(rolls); position++ {
		left := ordinalOf(rolls[position-1].Period)
		right := ordinalOf(rolls[position].Period)
		if left > right {
			rolls[position-1], rolls[position] = rolls[position], rolls[position-1]
			position = 0
		}
	}
	for index, roll := range rolls {
		if ordinalOf(roll.Period) != int64(index+1) {
			return nil, fmt.Errorf("%w: rolls are not consecutive at %d", ErrInvalid, index+1)
		}
	}
	return rolls, nil
}

func ordinalOf(period string) int64 {
	ordinal, _ := parseSakuraOrdinal(period)
	return ordinal
}

// SakuraProgressOf projects the stored rolls and the roll grants onto the
// client's three counters. rollGrants is the daily sign-in count plus the
// per-charge roll count; every extra-time cell already landed adds one roll.
func SakuraProgressOf(rollGrants int64, rolls []SakuraRoll) (SakuraProgress, error) {
	if rollGrants < 0 {
		return SakuraProgress{}, fmt.Errorf("%w: negative roll grant %d", ErrInvalid, rollGrants)
	}
	if len(rolls) > 0 && ordinalOf(rolls[0].Period) != 1 {
		return SakuraProgress{}, fmt.Errorf("%w: the walk starts at roll %d", ErrInvalid, ordinalOf(rolls[0].Period))
	}
	progress := SakuraProgress{CurrentIndex: 1}
	extra := int64(0)
	for _, roll := range rolls {
		offset, err := SakuraOffset(progress.CurrentIndex, roll.Tier)
		if err != nil {
			return SakuraProgress{}, err
		}
		progress.TotalSteps += offset
		progress.CurrentIndex = roll.Tier
		cell, found := SakuraCellOf(roll.Tier)
		if !found {
			return SakuraProgress{}, fmt.Errorf("%w: landed cell %d", ErrInvalid, roll.Tier)
		}
		if cell.ExtraTime {
			extra++
		}
	}
	if progress.TotalSteps > 0 {
		progress.Rounds = progress.TotalSteps / SakuraBoardSize
	}
	progress.Times = rollGrants + extra - int64(len(rolls))
	if progress.Times < 0 {
		progress.Times = 0
	}
	return progress, nil
}

// SakuraOffset is the forward distance from one cell to the drawn cell. A draw
// of the current cell is one full circuit, never a zero-step move the client
// cannot animate.
func SakuraOffset(currentIndex, target int64) (int64, error) {
	if currentIndex < 1 || currentIndex > SakuraBoardSize || target < 1 || target > SakuraBoardSize {
		return 0, fmt.Errorf("%w: move %d -> %d", ErrInvalid, currentIndex, target)
	}
	offset := (target - currentIndex + SakuraBoardSize) % SakuraBoardSize
	if offset == 0 {
		offset = SakuraBoardSize
	}
	return offset, nil
}

// SakuraDraw picks one board cell by the row weights with operation entropy
// (activity_sakura_outing.lua weight column).
func SakuraDraw(seed [32]byte, cells []SakuraCell) (int64, error) {
	total := int64(0)
	for _, cell := range cells {
		if cell.Weight <= 0 {
			return 0, fmt.Errorf("%w: cell %d weight %d", ErrInvalid, cell.Index, cell.Weight)
		}
		total += cell.Weight
	}
	if total <= 0 {
		return 0, fmt.Errorf("%w: empty board", ErrInvalid)
	}
	draw := binary.BigEndian.Uint64(seed[:8]) % uint64(total)
	accumulated := uint64(0)
	for _, cell := range cells {
		accumulated += uint64(cell.Weight)
		if draw < accumulated {
			return cell.Index, nil
		}
	}
	return cells[len(cells)-1].Index, nil
}

// SakuraDetails is the MID 229/234 object Activity1050.lua reads.
func SakuraDetails(progress SakuraProgress) map[string]any {
	return map[string]any{
		"current_index": progress.CurrentIndex,
		"times":         progress.Times,
		"rounds":        progress.Rounds,
	}
}

// ------------------------------------------------ 1069 Junior Date ----------

// JuniorDateSteps is the activity_date.lua row count.
const JuniorDateSteps int64 = 6

// JuniorDateStep is one activity_date.lua row.
type JuniorDateStep struct {
	Step   int64
	Cost   int64
	GiftID int64
}

var juniorDateSteps = []JuniorDateStep{
	{Step: 1, Cost: 400, GiftID: 90001394},
	{Step: 2, Cost: 600, GiftID: 90001395},
	{Step: 3, Cost: 1000, GiftID: 90001396},
	{Step: 4, Cost: 1200, GiftID: 90001397},
	{Step: 5, Cost: 1300, GiftID: 90001398},
	{Step: 6, Cost: 1400, GiftID: 90001399},
}

// JuniorDateStepOf returns one step row.
func JuniorDateStepOf(step int64) (JuniorDateStep, bool) {
	if step < 1 || step > JuniorDateSteps {
		return JuniorDateStep{}, false
	}
	return juniorDateSteps[step-1], true
}

// JuniorDateGiftIDs is every gift a step grants.
func JuniorDateGiftIDs() []int64 {
	out := make([]int64, 0, len(juniorDateSteps))
	for _, step := range juniorDateSteps {
		out = append(out, step.GiftID)
	}
	return out
}

// JuniorDateNextStep is the first unclaimed step, 0 when all six are claimed.
func JuniorDateNextStep(claimed []int64) int64 {
	set := make(map[int64]struct{}, len(claimed))
	for _, step := range claimed {
		set[step] = struct{}{}
	}
	for step := int64(1); step <= JuniorDateSteps; step++ {
		if _, present := set[step]; !present {
			return step
		}
	}
	return 0
}

// JuniorDateDetails is the MID 229/234 object Activity1069.lua reads: the
// next purchasable step, 0 once all six are bought.
func JuniorDateDetails(claimed []int64) map[string]any {
	return map[string]any{"step": JuniorDateNextStep(claimed)}
}

// ------------------------------------------------ 1182 New Server Login -----

// NewServerLoginDays is the sign_7day.lua row count.
const NewServerLoginDays int64 = 7

var newServerLoginGiftIDs = []int64{90002071, 90002072, 90002073, 90002074, 90002075, 90002076, 90002077}

// NewServerLoginGiftIDs is the seven day gifts in day order.
func NewServerLoginGiftIDs() []int64 { return append([]int64(nil), newServerLoginGiftIDs...) }

// NewServerLoginGift returns one day's gift.
func NewServerLoginGift(day int64) (int64, bool) {
	if day < 1 || day > NewServerLoginDays {
		return 0, false
	}
	return newServerLoginGiftIDs[day-1], true
}

// NewServerLoginClaimed reports the highest claimed day, 0 before any claim.
func NewServerLoginClaimed(claimed []int64) (int64, error) {
	highest := int64(0)
	seen := make(map[int64]struct{}, len(claimed))
	for _, day := range claimed {
		if day < 1 || day > NewServerLoginDays {
			return 0, fmt.Errorf("%w: claimed day %d", ErrInvalid, day)
		}
		if _, duplicate := seen[day]; duplicate {
			return 0, fmt.Errorf("%w: duplicate claimed day %d", ErrInvalid, day)
		}
		seen[day] = struct{}{}
		if day > highest {
			highest = day
		}
	}
	return highest, nil
}

// NewServerLoginDetails is the MID 229/234 object SevenDayLoginWindow.lua
// reads: the counted login day and the highest claimed day.
func NewServerLoginDetails(loginDays int64, claimed []int64) (map[string]any, error) {
	if loginDays < 0 || loginDays > NewServerLoginDays {
		return nil, fmt.Errorf("%w: login days %d", ErrInvalid, loginDays)
	}
	highest, err := NewServerLoginClaimed(claimed)
	if err != nil {
		return nil, err
	}
	if highest > loginDays {
		return nil, fmt.Errorf("%w: claimed day %d beyond login day %d", ErrInvalid, highest, loginDays)
	}
	return map[string]any{"login_day": loginDays, "award_id": highest}, nil
}

// NewServerLoginNextDay checks the one day the window can claim: the next day
// after the highest claimed and no later than the counted login day.
func NewServerLoginNextDay(loginDays int64, claimed []int64, awardID int64) error {
	if loginDays < 0 || loginDays > NewServerLoginDays {
		return fmt.Errorf("%w: login days %d", ErrInvalid, loginDays)
	}
	highest, err := NewServerLoginClaimed(claimed)
	if err != nil {
		return err
	}
	if awardID < 1 || awardID > NewServerLoginDays {
		return fmt.Errorf("%w: award day %d", ErrInvalid, awardID)
	}
	if awardID > loginDays {
		return fmt.Errorf("%w: award day %d is not counted", ErrRefused, awardID)
	}
	if awardID != highest+1 {
		return fmt.Errorf("%w: award day %d is out of order", ErrRefused, awardID)
	}
	return nil
}

// NewServerLoginUnclaimedDay is the day an award-less claim takes: the first
// counted, unclaimed day. ok is false when every counted day is claimed.
func NewServerLoginUnclaimedDay(loginDays int64, claimed []int64) (int64, bool, error) {
	if loginDays < 0 || loginDays > NewServerLoginDays {
		return 0, false, fmt.Errorf("%w: login days %d", ErrInvalid, loginDays)
	}
	if _, err := NewServerLoginClaimed(claimed); err != nil {
		return 0, false, err
	}
	seen := make(map[int64]struct{}, len(claimed))
	for _, day := range claimed {
		seen[day] = struct{}{}
	}
	for day := int64(1); day <= loginDays; day++ {
		if _, found := seen[day]; !found {
			return day, true, nil
		}
	}
	return 0, false, nil
}

// ------------------------------------------------ 1201 New First Charge -----

// NewFirstChargeGiftID is activty_firstcharge_new.lua row 1's gift
// (FirstChargeNewWindow.lua:66).
const NewFirstChargeGiftID int64 = 91199138

// NewFirstChargeDetails is the MID 229/234 object FirstChargeNewWindow.lua
// reads: whether the gift was claimed and whether a charge now qualifies it.
func NewFirstChargeDetails(awarded, charged bool) map[string]any {
	return map[string]any{"is_awarded": flag(awarded), "can_award": flag(charged)}
}

// ------------------------------------------------ 1214 Five Blessings -------

// WufuMissions is the activity_newyear_blessing.lua row count.
const WufuMissions int64 = 5

// WufuFinalTier is the claim tier of the final reward (is_award[6]).
const WufuFinalTier int64 = 6

// WufuFinalGiftID is misc.lua activity_newyear_blessing_reward.
const WufuFinalGiftID int64 = 99002247

// WufuBagItemID is misc.lua activity_newyear_blessing_bag_id.
const WufuBagItemID int64 = 50001993

// WufuSpecialItemID is misc.lua activity_newyear_blessing_special_id, the
// universal blessing item the details.special_fu flag reflects.
const WufuSpecialItemID int64 = 50001994

// WufuMedalThreshold is mission row 2's daily activity-medal requirement
// (activity_newyear_blessing.lua desc "累計2天獲得|150活躍獎章").
const WufuMedalThreshold int64 = 150

// WufuMission is one activity_newyear_blessing.lua row.
type WufuMission struct {
	Index  int64
	Type   int64
	Num    int64
	GiftID int64
}

var wufuMissions = []WufuMission{
	{Index: 1, Type: 1, Num: 1, GiftID: 99002242},
	{Index: 2, Type: 2, Num: 2, GiftID: 99002243},
	{Index: 3, Type: 3, Num: 88, GiftID: 99002244},
	{Index: 4, Type: 4, Num: 2020, GiftID: 99002245},
	{Index: 5, Type: 5, Num: 5, GiftID: 99002246},
}

// WufuMissionRows returns a copy of the five mission rows.
func WufuMissionRows() []WufuMission { return append([]WufuMission(nil), wufuMissions...) }

// WufuMissionOf returns one mission row.
func WufuMissionOf(index int64) (WufuMission, bool) {
	if index < 1 || index > WufuMissions {
		return WufuMission{}, false
	}
	return wufuMissions[index-1], true
}

// WufuGiftIDs is every gift a mission or the final reward grants.
func WufuGiftIDs() []int64 {
	out := make([]int64, 0, len(wufuMissions)+1)
	for _, mission := range wufuMissions {
		out = append(out, mission.GiftID)
	}
	return append(out, WufuFinalGiftID)
}

// WufuCounts maps the four read facts onto the five mission counters by row
// type: login days (types 1 and 5), qualifying medal days (2), blessing-bag
// gains (3) and diamond spend (4).
func WufuCounts(loginDays, medalDays, bagGains, crystalSpend int64) []int64 {
	counts := make([]int64, 0, len(wufuMissions))
	for _, mission := range wufuMissions {
		switch mission.Type {
		case 1, 5:
			counts = append(counts, maxInt64(loginDays, 0))
		case 2:
			counts = append(counts, maxInt64(medalDays, 0))
		case 3:
			counts = append(counts, maxInt64(bagGains, 0))
		case 4:
			counts = append(counts, maxInt64(crystalSpend, 0))
		default:
			counts = append(counts, 0)
		}
	}
	return counts
}

// WufuCompleted is the count of missions whose counter reached its target.
func WufuCompleted(counts []int64) int64 {
	completed := int64(0)
	for index, mission := range wufuMissions {
		if index < len(counts) && counts[index] >= mission.Num {
			completed++
		}
	}
	return completed
}

// WufuDetails is the MID 229/234 object ActivityWufuMainWindow.lua reads.
func WufuDetails(counts []int64, claimed []int64, specialFu int64) (map[string]any, error) {
	if len(counts) != len(wufuMissions) {
		return nil, fmt.Errorf("%w: %d mission counters", ErrInvalid, len(counts))
	}
	if specialFu < 0 {
		return nil, fmt.Errorf("%w: special fu %d", ErrInvalid, specialFu)
	}
	flags, err := wufuFlags(claimed)
	if err != nil {
		return nil, err
	}
	return map[string]any{
		"is_award":      flags,
		"mission_count": append([]int64(nil), counts...),
		"special_fu":    specialFu,
		"state":         WufuCompleted(counts),
	}, nil
}

// WufuClaim checks one claim: missions need their counter met, the final tier
// needs all five missions complete, and no tier may be claimed twice.
func WufuClaim(counts []int64, claimed []int64, awardID int64) error {
	if len(counts) != len(wufuMissions) {
		return fmt.Errorf("%w: %d mission counters", ErrInvalid, len(counts))
	}
	flags, err := wufuFlags(claimed)
	if err != nil {
		return err
	}
	if awardID < 1 || awardID > WufuFinalTier {
		return fmt.Errorf("%w: award %d", ErrInvalid, awardID)
	}
	if flags[awardID-1] != 0 {
		return fmt.Errorf("%w: award %d already claimed", ErrRefused, awardID)
	}
	if awardID == WufuFinalTier {
		if WufuCompleted(counts) < int64(len(wufuMissions)) {
			return fmt.Errorf("%w: the five blessings are not complete", ErrRefused)
		}
		return nil
	}
	if counts[awardID-1] < wufuMissions[awardID-1].Num {
		return fmt.Errorf("%w: mission %d is not complete", ErrRefused, awardID)
	}
	return nil
}

// wufuFlags is is_award[1..6]: 1 for a claimed tier, 0 otherwise.
func wufuFlags(claimed []int64) ([]int64, error) {
	flags := make([]int64, WufuFinalTier)
	seen := make(map[int64]struct{}, len(claimed))
	for _, tier := range claimed {
		if tier < 1 || tier > WufuFinalTier {
			return nil, fmt.Errorf("%w: claimed tier %d", ErrInvalid, tier)
		}
		if _, duplicate := seen[tier]; duplicate {
			return nil, fmt.Errorf("%w: duplicate claimed tier %d", ErrInvalid, tier)
		}
		seen[tier] = struct{}{}
		flags[tier-1] = 1
	}
	return flags, nil
}

// ------------------------------------------------ display-only activities ---

// DisplayDetails is the safe MID 229 details object of a DISPLAY activity: an
// empty object, because Activity1110.lua and Activity1215.lua index no detail
// field.
func DisplayDetails() map[string]any { return map[string]any{} }

// ------------------------------------------------ shared helpers ------------

func flag(value bool) int64 {
	if value {
		return 1
	}
	return 0
}

func maxInt64(left, right int64) int64 {
	if left > right {
		return left
	}
	return right
}
