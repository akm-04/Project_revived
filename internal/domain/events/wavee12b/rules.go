package wavee12b

import (
	"errors"
	"fmt"

	"gxb.local/backend/v2/internal/domain/events"
)

var (
	// ErrInvalid is a request or table the rules cannot express.
	ErrInvalid = errors.New("wave e12b: invalid request")
	// ErrRefused is one permanent rule refusal.
	ErrRefused = errors.New("wave e12b: refused")
)

// State is the mutable per-player board of one occurrence. DrawnRows is the
// server-only consumed-row census of the current box: DropItemIDs and
// DropItemNums are the 16 display slots the client reads, while a popped slot
// may hold any of the box's remaining rows.
type State struct {
	Round          int64   `json:"round"`
	PoolID         int64   `json:"pool_id"`
	GetSpecial     int64   `json:"get_special"`
	GetSkinPool    int64   `json:"get_skin_pool"`
	DailyRefresh   int64   `json:"daily_refresh"`
	RefreshDay     int64   `json:"refresh_day"`
	DropItemIDs    []int64 `json:"drop_item_ids"`
	DropItemNums   []int64 `json:"drop_item_nums"`
	DrawnRows      []int64 `json:"drawn_rows"`
	MissionID      int64   `json:"mission_id"`
	MissionClaimed int64   `json:"mission_claimed"`
	DropTime       int64   `json:"drop_time"`
}

// NewState is an untouched round-1 board. The first pool is derived from the
// per-(occurrence, player) seed so a read and the first mutation agree without
// writing state on the read path.
func NewState(seed uint64, day int64) State {
	state := State{
		Round: 1, MissionID: Missions[0].ID, RefreshDay: day,
		DropItemIDs:  make([]int64, BalloonCells),
		DropItemNums: make([]int64, BalloonCells),
		DrawnRows:    make([]int64, BalloonCells),
	}
	pool, _, err := rollPool(state.Round, state.GetSkinPool, 0, seed, seed>>32)
	if err != nil {
		state.PoolID = Pools[0].ID
		return state
	}
	state.PoolID = pool
	return state
}

// Normalize copies the state and repairs absent boards, stale flags and the
// daily refresh counter of a new game day.
func (s State) Normalize(day int64) State {
	next := s
	next.DropItemIDs = fit(s.DropItemIDs)
	next.DropItemNums = fit(s.DropItemNums)
	next.DrawnRows = fit(s.DrawnRows)
	if next.Round < 1 || next.Round > RoundLimit {
		next.Round = 1
	}
	if _, found := PoolOf(next.PoolID); !found {
		next.PoolID = Pools[0].ID
	}
	next.GetSpecial = flag(next.GetSpecial)
	next.GetSkinPool = flag(next.GetSkinPool)
	if next.RefreshDay != day {
		next.DailyRefresh = 0
		next.RefreshDay = day
	}
	if next.DailyRefresh < 0 || next.DailyRefresh > RefreshLimit {
		next.DailyRefresh = RefreshLimit
	}
	if next.MissionID != 0 {
		if mission, found := MissionOf(next.MissionID); found && next.MissionClaimed != 0 && mission.NextID != 0 {
			next.MissionClaimed = 0
		}
	}
	if next.MissionID == 0 {
		next.MissionID = Missions[0].ID
		next.MissionClaimed = 0
	}
	next.MissionClaimed = flag(next.MissionClaimed)
	if next.DropTime < 0 {
		next.DropTime = 0
	}
	for index := range next.DrawnRows {
		next.DrawnRows[index] = flag(next.DrawnRows[index])
	}
	return next
}

// DrawnCount is how many rows of the current box are already consumed.
func (s State) DrawnCount() int64 {
	count := int64(0)
	for _, row := range s.DrawnRows {
		if row != 0 {
			count++
		}
	}
	return count
}

// Details is the MID 229/234 object Activity1225.lua reads.
func Details(s State) map[string]any {
	return map[string]any{
		"base_info": map[string]any{
			"round":         s.Round,
			"pool_id":       s.PoolID,
			"get_special":   s.GetSpecial,
			"get_skin_pool": s.GetSkinPool,
			"daily_refresh": s.DailyRefresh,
		},
		"drop_info": map[string]any{
			"item_ids":  intList(s.DropItemIDs),
			"item_nums": intList(s.DropItemNums),
		},
		"mission_info": MissionInfo(s),
	}
}

// MissionInfo is the mission_info object Activity1225.lua reads. is_complete
// is the client's already-claimed flag (updateMission hides the claim button
// when it is 1), not the claimable condition.
func MissionInfo(s State) map[string]any {
	return map[string]any{
		"mission_id":  s.MissionID,
		"drop_time":   s.DropTime,
		"is_complete": IsComplete(s),
	}
}

// IsComplete reports whether the current mission's reward was already claimed.
func IsComplete(s State) int64 {
	return s.MissionClaimed
}

// MissionReady reports whether the current mission may be claimed now.
func MissionReady(s State) bool {
	if s.MissionClaimed != 0 {
		return false
	}
	mission, found := MissionOf(s.MissionID)
	if !found {
		return false
	}
	return mission.Type == 1 || s.DropTime >= mission.Num
}

// Draw pops display position pos and removes one weighted row from the rows
// the current box has not given yet. The tapped position is not the row: any
// remaining reward can land there.
func Draw(s State, pos int64, value uint64) (State, Drop, error) {
	next := s
	if pos < 1 || pos > BalloonCells {
		return next, Drop{}, fmt.Errorf("%w: position %d", ErrInvalid, pos)
	}
	if next.DropItemIDs[pos-1] != 0 {
		return next, Drop{}, fmt.Errorf("%w: position %d is already popped", ErrRefused, pos)
	}
	pool, found := PoolOf(next.PoolID)
	if !found {
		return next, Drop{}, fmt.Errorf("%w: pool %d", ErrInvalid, next.PoolID)
	}
	box, found := BoxOf(pool.BoxID)
	if !found {
		return next, Drop{}, fmt.Errorf("%w: box %d", ErrInvalid, pool.BoxID)
	}
	index, drop, err := drawRemaining(box, next.DrawnRows, value)
	if err != nil {
		return next, Drop{}, err
	}
	next.DrawnRows[index] = 1
	next.DropItemIDs[pos-1] = drop.ItemID
	next.DropItemNums[pos-1] = drop.Amount
	if special, found := SpecialDrop(pool); found && special.ItemID == drop.ItemID && special.Amount == drop.Amount {
		next.GetSpecial = 1
	}
	next.DropTime++
	return next, drop, nil
}

// Next advances to a fresh pool after the special prize was drawn. Round six
// guarantees the skin pool once; a skin pool rolled on rounds four or five
// also marks it received.
func Next(s State, value, pick uint64) (State, error) {
	next := s
	if next.GetSpecial != 1 {
		return next, fmt.Errorf("%w: the special prize is not drawn", ErrRefused)
	}
	if next.Round >= RoundLimit {
		return next, fmt.Errorf("%w: round %d is the last", ErrRefused, next.Round)
	}
	next.Round++
	next.GetSpecial = 0
	next.resetBoard()
	if next.Round == RoundSpecial && next.GetSkinPool == 0 {
		next.PoolID = SkinPoolID
		next.GetSkinPool = 1
		return next, nil
	}
	pool, skin, err := rollPool(next.Round, next.GetSkinPool, 0, value, pick)
	if err != nil {
		return next, err
	}
	next.PoolID = pool
	next.GetSkinPool = skin
	return next, nil
}

// Refresh rerolls the current round's pool for crystal. The first refresh of
// the day is free and the price rises by ten to ninety.
func Refresh(s State, value, pick uint64) (State, int64, error) {
	next := s
	if next.GetSpecial != 0 {
		return next, 0, fmt.Errorf("%w: the pool is complete", ErrRefused)
	}
	pool, found := PoolOf(next.PoolID)
	if !found {
		return next, 0, fmt.Errorf("%w: pool %d", ErrInvalid, next.PoolID)
	}
	if pool.Type == 1 {
		return next, 0, fmt.Errorf("%w: the skin pool cannot be refreshed", ErrRefused)
	}
	if next.DailyRefresh >= RefreshLimit {
		return next, 0, fmt.Errorf("%w: the daily refresh limit is reached", ErrRefused)
	}
	price, found := RefreshPrice(next.DailyRefresh + 1)
	if !found {
		return next, 0, fmt.Errorf("%w: refresh price %d", ErrInvalid, next.DailyRefresh+1)
	}
	newPool, skin, err := rollPool(next.Round, next.GetSkinPool, next.PoolID, value, pick)
	if err != nil {
		return next, 0, err
	}
	next.PoolID = newPool
	next.GetSkinPool = skin
	next.DailyRefresh++
	next.resetBoard()
	return next, price, nil
}

// ClaimMission grants the current mission and moves to the next one. The last
// row of the chain stays current with is_complete set, because the client reads
// every field through its mission table row and has no row for id zero.
func ClaimMission(s State) (State, Mission, error) {
	next := s
	mission, found := MissionOf(next.MissionID)
	if !found {
		return next, Mission{}, fmt.Errorf("%w: mission %d", ErrInvalid, next.MissionID)
	}
	if !MissionReady(next) {
		return next, Mission{}, fmt.Errorf("%w: mission %d is not claimable", ErrRefused, next.MissionID)
	}
	if mission.NextID == 0 {
		next.MissionClaimed = 1
		return next, mission, nil
	}
	next.MissionID = mission.NextID
	next.MissionClaimed = 0
	return next, mission, nil
}

// Line is the grant line of one dropbox row.
func (drop Drop) Line() events.RewardLine {
	return events.RewardLine{Kind: events.RewardKindItem, ItemID: drop.ItemID, Amount: drop.Amount}
}

// WeightedIndex picks one zero-based row from rates given a uniform value.
func WeightedIndex(rates []int64, value uint64) (int, error) {
	total := int64(0)
	for _, rate := range rates {
		if rate < 0 {
			return 0, fmt.Errorf("%w: negative weight", ErrInvalid)
		}
		total += rate
	}
	if total <= 0 {
		return 0, fmt.Errorf("%w: empty weight table", ErrInvalid)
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

func drawRemaining(box Box, drawn []int64, value uint64) (int, Drop, error) {
	rows := make([]int, 0, BalloonCells)
	rates := make([]int64, 0, BalloonCells)
	for index, drop := range box.Drops {
		if index < len(drawn) && drawn[index] != 0 {
			continue
		}
		rows = append(rows, index)
		rates = append(rates, drop.Rate)
	}
	if len(rows) == 0 {
		return 0, Drop{}, fmt.Errorf("%w: the box is empty", ErrRefused)
	}
	picked, err := WeightedIndex(rates, value)
	if err != nil {
		return 0, Drop{}, err
	}
	row := rows[picked]
	return row, box.Drops[row], nil
}

func rollPool(round, getSkinPool, current int64, value, pick uint64) (int64, int64, error) {
	rate, found := RateOf(round)
	if !found {
		return 0, getSkinPool, fmt.Errorf("%w: round %d", ErrInvalid, round)
	}
	skin := rate.Skin
	if getSkinPool != 0 {
		skin = 0
	}
	index, err := WeightedIndex([]int64{rate.Normal, rate.Rare, skin}, value)
	if err != nil {
		return 0, getSkinPool, err
	}
	poolType := []int64{3, 2, 1}[index]
	ids := PoolsOfType(poolType)
	if current != 0 && len(ids) > 1 {
		fresh := make([]int64, 0, len(ids))
		for _, id := range ids {
			if id != current {
				fresh = append(fresh, id)
			}
		}
		if len(fresh) > 0 {
			ids = fresh
		}
	}
	if len(ids) == 0 {
		return 0, getSkinPool, fmt.Errorf("%w: no pool of type %d", ErrInvalid, poolType)
	}
	nextSkin := getSkinPool
	if poolType == 1 {
		nextSkin = 1
	}
	return ids[pick%uint64(len(ids))], nextSkin, nil
}

func (s *State) resetBoard() {
	s.DropItemIDs = make([]int64, BalloonCells)
	s.DropItemNums = make([]int64, BalloonCells)
	s.DrawnRows = make([]int64, BalloonCells)
}

func fit(values []int64) []int64 {
	out := make([]int64, BalloonCells)
	copy(out, values)
	return out
}

func flag(value int64) int64 {
	if value == 0 {
		return 0
	}
	return 1
}

func intList(values []int64) []any {
	out := make([]any, len(values))
	for index, value := range values {
		out[index] = value
	}
	return out
}
