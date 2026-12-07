package wavee13c

import (
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"time"

	"gxb.local/backend/v2/internal/domain/events"
)

var (
	// ErrInvalid is a request or table the rules cannot express.
	ErrInvalid = errors.New("wave e13c: invalid request")
	// ErrRefused is one permanent rule refusal.
	ErrRefused = errors.New("wave e13c: refused")
)

// Day is the 1-based round day of an occurrence at instant at; 0 before the
// occurrence starts. The occurrence start is aligned to the 05:00 GMT+8 day
// boundary by events.schedule (D3_CALENDAR_OUTCOME).
func Day(start, at time.Time) int64 {
	if start.IsZero() || at.IsZero() || at.Before(start) {
		return 0
	}
	return int64(at.Sub(start)/time.Duration(RoundSeconds*int64(time.Second))) + 1
}

// AwardTime is the instant the round draw begins; the client counts down to
// award_time + IntervalSeconds (Activity1116.lua:467, Activity1148.lua:646),
// which lands exactly on the next round's start boundary.
func AwardTime(start time.Time, day int64) int64 {
	return start.Add(time.Duration(day*RoundSeconds-IntervalSeconds) * time.Second).Unix()
}

// WinningNumbers draws the round's winning numbers deterministically from the
// occurrence and day, so MID 2210/2226 (read-only) and settlement agree with
// no stored draw state. The first number is the major number; the rest are the
// lucky numbers (distinct integers in [1, ticketNumber]), matching the wire
// shape consumed by Activity1116.lua and Activity1148.lua.
func WinningNumbers(activityID, occurrenceID, day, ticketNumber, luckyNumber int64) []int64 {
	if ticketNumber < 1 || luckyNumber < 1 {
		return nil
	}
	if luckyNumber > ticketNumber {
		luckyNumber = ticketNumber
	}
	seed := drawSeed(activityID, occurrenceID, day)
	pool := make([]int64, ticketNumber)
	for index := range pool {
		pool[index] = int64(index) + 1
	}
	out := make([]int64, 0, luckyNumber)
	for ordinal := int64(0); ordinal < luckyNumber; ordinal++ {
		var counter [8]byte
		binary.BigEndian.PutUint64(counter[:], uint64(ordinal))
		hasher := sha256.New()
		hasher.Write(seed[:])
		hasher.Write(counter[:])
		sum := hasher.Sum(nil)
		index := int64(binary.BigEndian.Uint64(sum[:8]) % uint64(len(pool)))
		out = append(out, pool[index])
		pool[index] = pool[len(pool)-1]
		pool = pool[:len(pool)-1]
	}
	return out
}

// AutoNumbers chooses count distinct numbers outside taken, deterministically
// from the occurrence, player and day, so the same auto-select request cannot
// be re-rolled by reopening the window.
func AutoNumbers(activityID, occurrenceID, playerID, day, ticketNumber, count int64, taken []int64) []int64 {
	if ticketNumber < 1 || count < 1 {
		return nil
	}
	used := make(map[int64]struct{}, len(taken))
	for _, number := range taken {
		used[number] = struct{}{}
	}
	pool := make([]int64, 0, ticketNumber)
	for number := int64(1); number <= ticketNumber; number++ {
		if _, ok := used[number]; ok {
			continue
		}
		pool = append(pool, number)
	}
	if int64(len(pool)) < count {
		count = int64(len(pool))
	}
	seed := drawSeed(activityID, occurrenceID, day)
	out := make([]int64, 0, count)
	for ordinal := int64(0); int64(len(out)) < count; ordinal++ {
		hasher := sha256.New()
		hasher.Write(seed[:])
		var raw [16]byte
		binary.BigEndian.PutUint64(raw[:8], uint64(playerID))
		binary.BigEndian.PutUint64(raw[8:], uint64(ordinal))
		hasher.Write(raw[:])
		sum := hasher.Sum(nil)
		index := binary.BigEndian.Uint64(sum[:8]) % uint64(len(pool))
		out = append(out, pool[index])
		pool = append(pool[:index], pool[index+1:]...)
	}
	return out
}

func drawSeed(activityID, occurrenceID, day int64) [32]byte {
	hasher := sha256.New()
	hasher.Write([]byte("gxb.events.wavee13c.lucky/v1"))
	for _, value := range []int64{activityID, occurrenceID, day} {
		var raw [8]byte
		binary.BigEndian.PutUint64(raw[:], uint64(value))
		hasher.Write(raw[:])
	}
	var out [32]byte
	copy(out[:], hasher.Sum(nil))
	return out
}

// MajorNumber is the first drawn number.
func MajorNumber(numbers []int64) int64 {
	if len(numbers) == 0 {
		return 0
	}
	return numbers[0]
}

// LuckyNumbers are the drawn numbers after the major number.
func LuckyNumbers(numbers []int64) []int64 {
	if len(numbers) < 2 {
		return nil
	}
	return append([]int64(nil), numbers[1:]...)
}

// ContainsNumber reports whether numbers holds wanted.
func ContainsNumber(numbers []int64, wanted int64) bool {
	for _, number := range numbers {
		if number == wanted {
			return true
		}
	}
	return false
}

// RewardLines is the deterministic reward of one gift id, read from
// data/tables/gift.lua. The compiled event gift catalogue does not carry these
// rows, so the lottery maps them here; every item id resolves in the pinned
// catalogue at Deploy time.
func RewardLines(giftID int64) ([]events.RewardLine, bool) {
	switch giftID {
	case 90001696:
		return []events.RewardLine{{Kind: events.RewardKindCurrency, ResourceKey: "crystal", Amount: 50}}, true
	case 90001697:
		return []events.RewardLine{{Kind: events.RewardKindItem, ItemID: 50001691, Amount: 1}}, true
	case 90001698:
		return []events.RewardLine{{Kind: events.RewardKindItem, ItemID: 50005020, Amount: 1}}, true
	case 90001699:
		return []events.RewardLine{{Kind: events.RewardKindItem, ItemID: 50001403, Amount: 1}}, true
	case 90001700:
		return []events.RewardLine{{Kind: events.RewardKindItem, ItemID: 50001446, Amount: 1}}, true
	case 90001701:
		return []events.RewardLine{{Kind: events.RewardKindItem, ItemID: 50001662, Amount: 1}}, true
	case 90001702:
		return []events.RewardLine{{Kind: events.RewardKindItem, ItemID: 50001897, Amount: 5}}, true
	case 90001703:
		return []events.RewardLine{{Kind: events.RewardKindItem, ItemID: 50001896, Amount: 200}}, true
	case 99991000:
		return []events.RewardLine{{Kind: events.RewardKindCurrency, ResourceKey: "crystal", Amount: 8888}}, true
	case 99991002:
		return []events.RewardLine{{Kind: events.RewardKindItem, ItemID: 50009120, Amount: 1}}, true
	case 99991003:
		return []events.RewardLine{{Kind: events.RewardKindItem, ItemID: 50009157, Amount: 1}}, true
	case 99991004:
		return []events.RewardLine{{Kind: events.RewardKindItem, ItemID: 50009048, Amount: 1}}, true
	case 99991005:
		return []events.RewardLine{{Kind: events.RewardKindItem, ItemID: 50009059, Amount: 1}}, true
	default:
		return nil, false
	}
}

// CatalogueGiftIDs lists every gift the activity's rules can pay, for the
// pinned-catalogue check.
func CatalogueGiftIDs(activityID int64) []int64 {
	out := []int64{LuckyGift(activityID)}
	for _, round := range roundsOf(activityID) {
		out = append(out, round.GiftID)
	}
	return out
}

// State is the one mutable per-player row: the current round day, banked
// extras, the round's consumed charge credit, the consume-lottery points and
// per-shop purchase counts, and the 2228 purchase ordinal.
type State struct {
	Day         int64   `json:"day"`
	ExtraTimes  int64   `json:"extra_times"`
	ChargedUsed int64   `json:"charged_used"`
	Point       int64   `json:"point"`
	BuyTimes    []int64 `json:"buy_times"`
}

// NewState is an untouched activity state.
func NewState() State {
	return State{BuyTimes: make([]int64, len(ConsumeShop))}
}

// Normalize repairs counters a bad or older row could carry.
func (state State) Normalize() State {
	if state.ExtraTimes < 0 {
		state.ExtraTimes = 0
	}
	if state.ChargedUsed < 0 {
		state.ChargedUsed = 0
	}
	if state.Point < 0 {
		state.Point = 0
	}
	buyTimes := make([]int64, len(ConsumeShop))
	for index := range buyTimes {
		if index < len(state.BuyTimes) && state.BuyTimes[index] > 0 {
			buyTimes[index] = state.BuyTimes[index]
		}
	}
	state.BuyTimes = buyTimes
	return state
}

// OnDay resets the per-round buckets when the round day advanced, keeping the
// occurrence-wide points and shop counters.
func (state State) OnDay(day int64) State {
	state = state.Normalize()
	if state.Day == day {
		return state
	}
	state.Day = day
	state.ExtraTimes = 0
	state.ChargedUsed = 0
	return state
}

// Credit is the remaining selection allowance of one round: banked extras, the
// unconsumed charge credit and the player's ticket stacks.
type Credit struct {
	Extra  int64
	Charge int64
	Items  int64
}

// Total is the remaining selection count.
func (credit Credit) Total() int64 {
	return credit.Extra + credit.Charge + credit.Items
}

// ValidateNumber refuses a number outside the round's 1..ticket_num range.
func ValidateNumber(number, ticketNumber int64) error {
	if number < 1 || number > ticketNumber {
		return fmt.Errorf("%w: number %d outside 1..%d", ErrInvalid, number, ticketNumber)
	}
	return nil
}

// ValidateShopCount refuses a 2228 count outside the client's EditBox.
func ValidateShopCount(count int64) error {
	if count < 1 || count > MaxShopCount {
		return fmt.Errorf("%w: count %d outside 1..%d", ErrInvalid, count, MaxShopCount)
	}
	return nil
}

// CheckBuyLimit enforces one shop row's buy_limit (-1 is unlimited).
func CheckBuyLimit(row ShopRow, bought int64) error {
	if row.BuyLimit < 0 {
		return nil
	}
	if bought >= row.BuyLimit {
		return fmt.Errorf("%w: the shop row is sold out", ErrRefused)
	}
	return nil
}

// CheckPoints enforces the consume-lottery point price.
func CheckPoints(points, price int64) error {
	if price < 0 || points < price {
		return fmt.Errorf("%w: not enough lottery points", ErrRefused)
	}
	return nil
}

// Details builds the MID 229/234 details object Activity1116.lua and
// Activity1148.lua index: base_info and total_info with the previous round's
// major winner.
func Details(day int64, selected, total []int64, canSelect, extra, points int64, buyTimes []int64, awardTime int64, oldAward map[string]any) map[string]any {
	if selected == nil {
		selected = []int64{}
	}
	if total == nil {
		total = []int64{}
	}
	if buyTimes == nil {
		buyTimes = []int64{}
	}
	oldAwardInfo := map[string]any{}
	if oldAward != nil {
		oldAwardInfo = oldAward
	}
	// The client guards the block only on day_count, then reads
	// major_award_info unconditionally (Activity1116.lua:92-95), and MID 234
	// requires player_id/player_name whenever the branch is in force.
	if major, ok := oldAwardInfo["major_award_info"].(map[string]any); !ok || major == nil {
		oldAwardInfo["major_award_info"] = emptyAwardProfile()
	}
	return map[string]any{
		"base_info": map[string]any{
			"day_count":        day,
			"selected_nums":    selected,
			"can_select_times": canSelect,
			"extra_times":      extra,
			"award_time":       awardTime,
			"point":            points,
			"buy_times":        buyTimes,
		},
		"total_info": map[string]any{
			"total_selected_nums": total,
			"old_award_info":      oldAwardInfo,
		},
	}
}

// emptyAwardProfile is the no-winner placeholder; the client renders an empty
// name for it instead of crashing on a nil player.
func emptyAwardProfile() map[string]any {
	return map[string]any{
		"player_id":       int64(0),
		"player_name":     "",
		"lev":             int64(0),
		"avatar_id":       int64(0),
		"avatar_frame_id": int64(0),
		"conquer_lev":     int64(0),
		"conquer_loop_id": int64(0),
	}
}

// AwardInfo is one completed round's history entry the previous-round window
// renders (LotteryPrevWindow.lua:80-135).
func AwardInfo(major int64, lucky []int64, majorAward map[string]any) map[string]any {
	if lucky == nil {
		lucky = []int64{}
	}
	entry := map[string]any{"major_num": major, "lucky_nums": lucky}
	if majorAward != nil {
		entry["major_award_info"] = majorAward
	}
	return entry
}
