package anniversarygacha

import (
	"errors"
	"fmt"

	"gxb.local/backend/v2/internal/domain/events"
)

var (
	// ErrInvalid is a request or table the rules cannot express.
	ErrInvalid = errors.New("anniversarygacha: invalid request")
	// ErrRefused is a permanent rule refusal (no coin, or no guarantee due).
	ErrRefused = errors.New("anniversarygacha: refused")
)

// State is one player's progress in one occurrence of event 1187.
type State struct {
	Draws   int64
	Claimed int64
}

// NewState is the empty progress of a player who has not played.
func NewState() State { return State{} }

// RecordInfo is the client's guarantee progress: cur_num wraps every 60 pulls
// and record counts the guarantee gifts not yet claimed.
func RecordInfo(draws, claimed int64) (curNum int64, record int64) {
	if draws < 0 {
		draws = 0
	}
	if claimed < 0 {
		claimed = 0
	}
	curNum = draws % PityThreshold
	record = draws/PityThreshold - claimed
	if record < 0 {
		record = 0
	}
	return curNum, record
}

// Coins is the draw coin balance: one per distinct login day, one per distinct
// game day reaching 150 daily-quest medal points, and one per 300 charged
// diamonds, less the pulls already taken. Each term is clamped so a stale read
// can never go negative.
func Coins(loginDays, medalDays, chargeCoins, draws int64) int64 {
	if loginDays < 0 {
		loginDays = 0
	}
	if medalDays < 0 {
		medalDays = 0
	}
	if chargeCoins < 0 {
		chargeCoins = 0
	}
	if draws < 0 {
		draws = 0
	}
	coins := loginDays*LoginCoinsPerDay + medalDays + chargeCoins - draws
	if coins < 0 {
		return 0
	}
	return coins
}

// Details is the MID 229/234 details object (Activity1187.lua:14-17, :252,
// :291). server_time is the decision instant in Unix seconds.
type Details struct {
	ServerTime int64
	Times      int64
	CurNum     int64
	Record     int64
}

// Object renders the details map the activity directory serves.
func (d Details) Object() map[string]any {
	return map[string]any{
		"server_time": d.ServerTime,
		"times":       d.Times,
		"record_info": map[string]any{"cur_num": d.CurNum, "record": d.Record},
	}
}

// DrawCount is the client's 1x/10x selector: index 1 is a single pull, index 2
// pulls ten but the client's "draw all" button shows and expects min(10,
// remaining coins) (Activity1187.lua:120-127).
func DrawCount(index, coins int64) (int64, error) {
	switch index {
	case 1:
		if coins < 1 {
			return 0, fmt.Errorf("%w: no draw coin", ErrRefused)
		}
		return 1, nil
	case 2:
		count := int64(10)
		if coins < count {
			count = coins
		}
		if count < 1 {
			return 0, fmt.Errorf("%w: no draw coin", ErrRefused)
		}
		return count, nil
	default:
		return 0, fmt.Errorf("%w: draw index %d", ErrInvalid, index)
	}
}

// Draw supplies retry-stable operation entropy for one pull.
type Draw func(label string, ordinal uint64) uint64

// DrawResult is one MID 231 draw's terminal effects.
type DrawResult struct {
	State  State
	Awards []events.RewardLine
}

// Pull applies count pulls of the normal pool.
func Pull(state State, count int64, draw Draw) (DrawResult, error) {
	if count < 1 || count > 10 || draw == nil {
		return DrawResult{}, fmt.Errorf("%w: pull count %d", ErrInvalid, count)
	}
	lines := make([]events.RewardLine, 0, count)
	for offset := int64(0); offset < count; offset++ {
		drop, err := pick(NormalPool, draw("gacha2", uint64(offset)))
		if err != nil {
			return DrawResult{}, err
		}
		lines = append(lines, drop.line())
	}
	state.Draws += count
	return DrawResult{State: state, Awards: lines}, nil
}

// ClaimResult is one guarantee-gift claim's terminal effects.
type ClaimResult struct {
	State  State
	Awards []events.RewardLine
}

// Claim grants one due guarantee gift: one roll of the guarantee pool.
func Claim(state State, draw Draw) (ClaimResult, error) {
	_, record := RecordInfo(state.Draws, state.Claimed)
	if record <= 0 {
		return ClaimResult{}, fmt.Errorf("%w: no guarantee gift is due", ErrRefused)
	}
	if draw == nil {
		return ClaimResult{}, fmt.Errorf("%w: no draw source", ErrInvalid)
	}
	drop, err := pick(GuaranteePool, draw("gacha2-guarantee", 0))
	if err != nil {
		return ClaimResult{}, err
	}
	state.Claimed++
	return ClaimResult{State: state, Awards: []events.RewardLine{drop.line()}}, nil
}

func pick(pool []Drop, value uint64) (Drop, error) {
	total := int64(0)
	for _, drop := range pool {
		if drop.ItemID <= 0 || drop.Amount <= 0 || drop.Rate <= 0 {
			return Drop{}, fmt.Errorf("%w: drop row %d", ErrInvalid, drop.ItemID)
		}
		total += drop.Rate
	}
	if total <= 0 {
		return Drop{}, fmt.Errorf("%w: empty pool", ErrInvalid)
	}
	roll := int64(value % uint64(total))
	for _, drop := range pool {
		if roll < drop.Rate {
			return drop, nil
		}
		roll -= drop.Rate
	}
	return pool[len(pool)-1], nil
}

func (drop Drop) line() events.RewardLine {
	if drop.Hero {
		return events.RewardLine{Kind: events.RewardKindHero, ItemID: drop.ItemID, Amount: drop.Amount}
	}
	return events.RewardLine{Kind: events.RewardKindItem, ItemID: drop.ItemID, Amount: drop.Amount}
}

// ValidatePools proves the compiled tables keep the client census.
func ValidatePools() error {
	if len(NormalPool) != CollectionRows-len(GuaranteePool) {
		return fmt.Errorf("%w: normal pool census %d", ErrInvalid, len(NormalPool))
	}
	if len(GuaranteePool) != 3 {
		return fmt.Errorf("%w: guarantee pool census %d", ErrInvalid, len(GuaranteePool))
	}
	for _, pool := range [][]Drop{NormalPool, GuaranteePool} {
		for _, drop := range pool {
			if drop.ItemID <= 0 || drop.Amount <= 0 || drop.Rate <= 0 {
				return fmt.Errorf("%w: pool row %d", ErrInvalid, drop.ItemID)
			}
		}
	}
	return nil
}
