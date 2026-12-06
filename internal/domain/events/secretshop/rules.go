// Package secretshop owns event 1180's pure Secret Shop rules: deterministic
// normal and locked slot generation, the discount table, the refresh cost curve
// and the six buy-count missions. It reads no clock, transaction or content;
// the compiled event_wave_e5_catalog.json tables are copied in tables.go and
// the content test keeps them byte-identical to the artifact.
package secretshop

import (
	"encoding/binary"
	"errors"
	"fmt"
	"hash/fnv"
	"time"

	"gxb.local/backend/v2/internal/domain/modes"
	"gxb.local/backend/v2/internal/foundation/eventwavee5"
)

const (
	// ActivityID is the client activity id (activity.lua row 1180).
	ActivityID int64 = 1180
	// PolicyID is the contract identity the claim receipt records.
	PolicyID = "EVENT_SECRETSHOP_I11A"
	// Slots is the ten item_info cells: five normal then five locked.
	Slots = 10
	// NormalSlots is the five yellow cards; buy one to reveal its locked pair.
	NormalSlots = 5
	// TicketItemID is activity_sp_shop_item_id, the free-ticket item use_item
	// debits instead of crystal.
	TicketItemID int64 = 50005221
)

// dailyStockSalt separates a game-day draw from every manual refresh index.
const dailyStockSalt int64 = 1180

var (
	// ErrInvalid is a request the compiled tables cannot express.
	ErrInvalid = errors.New("secretshop: invalid request")
	// ErrRefused is a permanent rule refusal (already bought, limit).
	ErrRefused = errors.New("secretshop: refused")
	// ErrUnavailable is missing or malformed content.
	ErrUnavailable = errors.New("secretshop: unavailable")
)

// ItemInfo is one client item_info cell.
type ItemInfo struct {
	ItemID   int64 `json:"item_id"`
	Discount int64 `json:"discount"`
	IsBuy    int64 `json:"is_buy"`
}

// State is one player's event 1180 progress in one occurrence. Bucket is the
// game day (05:00 GMT+8) of the stored stock, so a read can tell whether the
// shop is due for its daily restock.
type State struct {
	RefreshTimes int64
	BuyCount     int64
	Bucket       int64
	ItemInfo     []ItemInfo
}

// Normalized pads the slot vector to ten cells. An absent vector stays empty so
// the caller can generate the initial shop.
func (state State) Normalized() State {
	out := state
	if len(state.ItemInfo) == 0 {
		out.ItemInfo = nil
		return out
	}
	out.ItemInfo = make([]ItemInfo, Slots)
	copy(out.ItemInfo, state.ItemInfo)
	return out
}

// InitialState is the deterministic shop a player sees before the first write,
// restocked for the game day of at. It is a pure projection of the occurrence,
// player identity and day, so a read path never inserts a row to show the same
// slots twice.
func InitialState(occurrenceID, playerID int64, at time.Time) (State, error) {
	if at.IsZero() {
		return State{}, ErrInvalid
	}
	bucket := modes.Day(at)
	items, err := DailyStock(occurrenceID, playerID, bucket)
	if err != nil {
		return State{}, err
	}
	return State{Bucket: bucket, ItemInfo: items}, nil
}

// DailyStock builds the ten slots of one daily auto-restock bucket. The seed
// carries a salt so a game day never reproduces a manual refresh draw.
//
// The client schedules the restock at math.ceil(now/86400)*86400 - 28800 +
// activity_sp_shop_refresh_time (Activity1180.lua:569,590), and misc.lua:7702
// holds 18000, i.e. the 05:00 GMT+8 game day boundary of modes.Day.
func DailyStock(occurrenceID, playerID, bucket int64) ([]ItemInfo, error) {
	if bucket < 0 {
		return nil, ErrInvalid
	}
	return generateSlots(newGenerator(occurrenceID, playerID, bucket, dailyStockSalt), bucket)
}

// Rollover applies the daily auto-restock: when day is newer than the stored
// stock's game day it re-rolls the ten slots and clears their purchase flags.
// The buy count (mission progress) and the manual refresh counter stay
// cumulative for the occurrence. A read path calls it to project the restock;
// a mutation calls it before Buy or Refresh so it persists the restocked state.
func Rollover(state State, occurrenceID, playerID, day int64) (State, error) {
	if day <= state.Bucket {
		return state, nil
	}
	items, err := DailyStock(occurrenceID, playerID, day)
	if err != nil {
		return State{}, err
	}
	next := state.Normalized()
	next.Bucket = day
	next.ItemInfo = items
	return next, nil
}

// Generate builds the ten slots of one refresh index. The first five come from
// the normal pool and the next five from the locked pool; the discount row for
// the refresh is picked by the index and each slot rolls one discount level.
//
// shortcut: the stock server's exact random draw is not recoverable from the
// client, which only consumes the resulting level; this deterministic draw is
// stable per (occurrence, player, refresh) and uses the compiled discount
// weights. Revisit if a source artifact settles the original roll.
func Generate(occurrenceID, playerID, refreshTimes int64) ([]ItemInfo, error) {
	if refreshTimes < 0 {
		return nil, ErrUnavailable
	}
	return generateSlots(newGenerator(occurrenceID, playerID, refreshTimes), refreshTimes)
}

func generateSlots(draw *generator, rowIndex int64) ([]ItemInfo, error) {
	if len(normalPool) < NormalSlots || len(lockedPool) < Slots-NormalSlots || len(discountRows) == 0 {
		return nil, ErrUnavailable
	}
	normal := pick(draw, normalPool, NormalSlots)
	locked := pick(draw, lockedPool, Slots-NormalSlots)
	row := discountRows[int(rowIndex%int64(len(discountRows)))]
	items := make([]ItemInfo, 0, Slots)
	for _, item := range normal {
		items = append(items, ItemInfo{ItemID: item.ItemID, Discount: weightedLevel(draw, row.Rates)})
	}
	for _, item := range locked {
		items = append(items, ItemInfo{ItemID: item.ItemID, Discount: weightedLevel(draw, row.Rates)})
	}
	return items, nil
}

// Cost is ceil(price * discount / 10) in integer arithmetic, exactly the
// client's math.ceil(price * discount / 10) (Activity1180.lua:259,435).
func Cost(price, discount int64) int64 {
	if price <= 0 || discount <= 0 {
		return 0
	}
	return (price*discount + 9) / 10
}

// RefreshCost is the crystal price of the next manual refresh. The client reads
// RefreshCostTable.spShopCost(refreshTimes + 1) (Activity1180.lua:149), so the
// zero-based index is the number of refreshes already taken.
func RefreshCost(refreshTimes int64) (int64, error) {
	if refreshTimes < 0 {
		return 0, ErrInvalid
	}
	if len(refreshCosts) == 0 {
		return 0, ErrUnavailable
	}
	index := refreshTimes
	if index >= int64(len(refreshCosts)) {
		return 0, nil
	}
	return refreshCosts[index], nil
}

// Missions returns the six buy-count missions in table order.
func Missions() []eventwavee5.Mission {
	return append([]eventwavee5.Mission(nil), missionRows...)
}

// Mission returns one buy-count mission row.
func Mission(missionID int64) (eventwavee5.Mission, bool) {
	for _, mission := range missionRows {
		if mission.ID == missionID {
			return mission, true
		}
	}
	return eventwavee5.Mission{}, false
}

// Purchase is one accepted buy's terminal effects.
type Purchase struct {
	State       State
	AwardItemID int64
	AwardNum    int64
	CrystalCost int64
	TicketCost  int64
}

// Buy applies one MID 2752 request. The client echoes the slot, the item and
// the price it rendered, so a mismatch is a malformed request, not a discount.
// A locked slot (6..10) only opens once its normal pair (slot-5) is bought.
func Buy(state State, slotID, itemID, cost, useItem int64) (Purchase, error) {
	if useItem != 0 && useItem != 1 {
		return Purchase{}, fmt.Errorf("%w: use_item", ErrInvalid)
	}
	slot, err := slotOf(state, slotID)
	if err != nil {
		return Purchase{}, err
	}
	if slotID > NormalSlots && state.ItemInfo[slotID-NormalSlots-1].IsBuy == 0 {
		return Purchase{}, fmt.Errorf("%w: slot %d is locked", ErrRefused, slotID)
	}
	if slot.ItemID != itemID {
		return Purchase{}, fmt.Errorf("%w: item_id", ErrInvalid)
	}
	item, found := poolItem(slotID, itemID)
	if !found {
		return Purchase{}, ErrUnavailable
	}
	if slot.IsBuy != 0 {
		return Purchase{}, fmt.Errorf("%w: slot %d is sold", ErrRefused, slotID)
	}
	if expected := Cost(item.Price, slot.Discount); cost != expected {
		return Purchase{}, fmt.Errorf("%w: cost %d, want %d", ErrInvalid, cost, expected)
	}
	next := state.Normalized()
	next.ItemInfo[slotID-1].IsBuy = 1
	next.BuyCount++
	purchase := Purchase{State: next, AwardItemID: item.ItemID, AwardNum: item.Num}
	if useItem == 1 {
		purchase.TicketCost = 1
	} else {
		purchase.CrystalCost = cost
	}
	return purchase, nil
}

// Refresh applies one MID 2753 request: pay the curve price, advance the
// counter and generate the next deterministic slot set. Buy flags reset with
// the new inventory; the buy count does not.
func Refresh(state State, occurrenceID, playerID int64) (State, int64, error) {
	cost, err := RefreshCost(state.RefreshTimes)
	if err != nil {
		return State{}, 0, err
	}
	nextRefresh := state.RefreshTimes + 1
	items, err := Generate(occurrenceID, playerID, nextRefresh)
	if err != nil {
		return State{}, 0, err
	}
	next := state.Normalized()
	next.RefreshTimes = nextRefresh
	next.ItemInfo = items
	return next, cost, nil
}

func slotOf(state State, slotID int64) (ItemInfo, error) {
	if slotID < 1 || slotID > int64(len(state.ItemInfo)) {
		return ItemInfo{}, fmt.Errorf("%w: slot %d", ErrInvalid, slotID)
	}
	return state.ItemInfo[slotID-1], nil
}

// poolItem finds a slot's row in the pool that slot draws from, so item_id is
// never looked up across pools and a locked slot can never buy a normal price.
func poolItem(slotID, itemID int64) (eventwavee5.PoolItem, bool) {
	pool := lockedPool
	if slotID <= NormalSlots {
		pool = normalPool
	}
	for _, item := range pool {
		if item.ItemID == itemID {
			return item, true
		}
	}
	return eventwavee5.PoolItem{}, false
}

// pick returns count distinct pool rows in deterministic order.
func pick(draw *generator, pool []eventwavee5.PoolItem, count int) []eventwavee5.PoolItem {
	if count <= 0 || len(pool) == 0 {
		return nil
	}
	shuffled := append([]eventwavee5.PoolItem(nil), pool...)
	for index := len(shuffled) - 1; index > 0; index-- {
		swap := int(draw.next() % uint64(index+1))
		shuffled[index], shuffled[swap] = shuffled[swap], shuffled[index]
	}
	if count > len(shuffled) {
		count = len(shuffled)
	}
	return shuffled[:count]
}

// weightedLevel rolls one discount level (0..10) from the row's weights.
func weightedLevel(draw *generator, weights []int64) int64 {
	total := int64(0)
	for _, weight := range weights {
		if weight > 0 {
			total += weight
		}
	}
	if total <= 0 {
		return 0
	}
	roll := int64(draw.next() % uint64(total))
	for index, weight := range weights {
		if weight <= 0 {
			continue
		}
		if roll < weight {
			return int64(index)
		}
		roll -= weight
	}
	return int64(len(weights) - 1)
}

type generator struct{ state uint64 }

func newGenerator(parts ...int64) *generator {
	hash := fnv.New64a()
	var buffer [8]byte
	for _, part := range parts {
		binary.LittleEndian.PutUint64(buffer[:], uint64(part))
		_, _ = hash.Write(buffer[:])
	}
	seed := hash.Sum64()
	if seed == 0 {
		seed = 0x9e3779b97f4a7c15
	}
	return &generator{state: seed}
}

func (g *generator) next() uint64 {
	g.state += 0x9e3779b97f4a7c15
	value := g.state
	value = (value ^ (value >> 30)) * 0xbf58476d1ce4e5b9
	value = (value ^ (value >> 27)) * 0x94d049bb133111eb
	return value ^ (value >> 31)
}
