package wavee14a

import (
	"errors"
	"fmt"
	"strconv"
)

var (
	// ErrInvalid is a malformed request or table row.
	ErrInvalid = errors.New("wave e14a: invalid request")
	// ErrRefused is one permanent rule refusal.
	ErrRefused = errors.New("wave e14a: refused")
	// ErrPoolIncomplete is the next-pool call before every award of the
	// current pool has dropped.
	ErrPoolIncomplete = errors.New("wave e14a: the pool is incomplete")
)

func poolKey(id int64) string { return strconv.FormatInt(id, 10) }

// FirstEnterFlag is base_info.first_enter: the story popup opens while the
// stored marker is 0.
func FirstEnterFlag(marker int64) int64 {
	if marker == 0 {
		return 1
	}
	return 0
}

// MapState is the per-(occurrence, player) campaign chain state: each
// campaign's best star, the first-enter marker and the three star awards. It
// is stored as one JSON claim row.
type MapState struct {
	Stars            map[string]int64 `json:"stars"`
	FirstEnter       int64            `json:"first_enter"`
	StarAwards       []int64          `json:"star_awards"`
	FightingCampaign int64            `json:"fighting_campaign"`
}

// NewMapState is an untouched chain on day one.
func NewMapState() MapState {
	return MapState{Stars: map[string]int64{}, StarAwards: make([]int64, StarTiers)}
}

// Normalize copies the state and repairs absent maps, slots and flags.
func (s MapState) Normalize() MapState {
	next := s
	next.Stars = make(map[string]int64, len(s.Stars))
	for key, star := range s.Stars {
		if star < 0 {
			star = 0
		}
		if star > MaxStar {
			star = MaxStar
		}
		next.Stars[key] = star
	}
	next.StarAwards = fitFlags(s.StarAwards, StarTiers)
	next.FirstEnter = flag(s.FirstEnter == 1)
	if next.FightingCampaign < 0 {
		next.FightingCampaign = 0
	}
	return next
}

// StarOf returns the stored best star of one campaign id.
func (s MapState) StarOf(campaignID int64) int64 {
	if s.Stars == nil {
		return 0
	}
	return s.Stars[poolKey(campaignID)]
}

// TotalStars sums every campaign's best star, the base_info.total_star the
// star-award progress bar reads.
func (s MapState) TotalStars() int64 {
	total := int64(0)
	for _, star := range s.Stars {
		total += star
	}
	return total
}

// StarAwardFlags is base_info.star_award: one 0/1 slot per tier.
func (s MapState) StarAwardFlags() []int64 {
	return fitFlags(s.StarAwards, StarTiers)
}

// Unlocked reports whether the campaign's predecessor is cleared. Both chains
// start at a last_campaign_id of 0.
func (s MapState) Unlocked(campaign Campaign) bool {
	return campaign.LastID == 0 || s.StarOf(campaign.LastID) > 0
}

// Improve records one battle result and reports whether it was the campaign's
// first clear. A lower star never lowers a stored best.
func (s MapState) Improve(campaign Campaign, star int64) (MapState, bool) {
	next := s.Normalize()
	if star <= 0 {
		return next, false
	}
	if star > MaxStar {
		star = MaxStar
	}
	previous := next.StarOf(campaign.ID)
	if star <= previous {
		return next, false
	}
	next.Stars[poolKey(campaign.ID)] = star
	return next, previous == 0
}

// ClaimStarAward marks one eligible, unclaimed tier and returns its lines.
func (s MapState) ClaimStarAward(index int64) (MapState, StarAward, error) {
	tier, found := StarAwardByIndex(index)
	if !found {
		return s, StarAward{}, ErrInvalid
	}
	next := s.Normalize()
	if next.StarAwards[index-1] != 0 {
		return next, StarAward{}, fmt.Errorf("%w: the star award is already claimed", ErrRefused)
	}
	if next.TotalStars() < tier.Stars {
		return next, StarAward{}, fmt.Errorf("%w: %d stars are not reached", ErrRefused, tier.Stars)
	}
	next.StarAwards[index-1] = 1
	return next, tier, nil
}

// GachaState is the per-player light-pool and dark-pity state.
type GachaState struct {
	PoolID     int64            `json:"pool_id"`
	DropInfo   map[string]int64 `json:"drop_info"`
	AwardTimes int64            `json:"award_times"`
}

// NewGachaState is pool one with nothing drawn.
func NewGachaState() GachaState {
	return GachaState{PoolID: 1, DropInfo: map[string]int64{}}
}

// Normalize copies the state and repairs the pool and pity counter.
func (s GachaState) Normalize() GachaState {
	next := s
	if next.PoolID < 1 {
		next.PoolID = 1
	}
	next.DropInfo = make(map[string]int64, len(s.DropInfo))
	for key, value := range s.DropInfo {
		if value != 0 {
			next.DropInfo[key] = 1
		}
	}
	if next.AwardTimes < 0 {
		next.AwardTimes = 0
	}
	return next
}

// DropInfoCopy is the drop_info object the client indexes by row id.
func (s GachaState) DropInfoCopy() map[string]int64 {
	next := s.Normalize()
	out := make(map[string]int64, len(next.DropInfo))
	for key := range next.DropInfo {
		out[key] = 1
	}
	return out
}

// DrawLight draws count pool awards. Every not-yet-obtained row of the
// effective pool drops before any row repeats; a completed pool repeats
// uniformly and leaves drop_info untouched. The stock tables carry equal
// drop_rate 100 for every row and extract_times 1, so "not yet obtained" is
// the only weighted rule the source states.
func (s GachaState) DrawLight(count int64, roll func(ordinal int64) uint64) ([]PoolRow, GachaState) {
	if count <= 0 {
		return nil, s.Normalize()
	}
	next := s.Normalize()
	rows := PoolRowsFor(next.PoolID)
	remaining := make([]PoolRow, 0, len(rows))
	for _, row := range rows {
		if next.DropInfo[poolKey(row.ID)] == 0 {
			remaining = append(remaining, row)
		}
	}
	awards := make([]PoolRow, 0, count)
	for ordinal := int64(0); ordinal < count; ordinal++ {
		if len(remaining) == 0 {
			if len(rows) == 0 {
				break
			}
			awards = append(awards, rows[roll(ordinal)%uint64(len(rows))])
			continue
		}
		index := roll(ordinal) % uint64(len(remaining))
		row := remaining[index]
		remaining = append(remaining[:index], remaining[index+1:]...)
		next.DropInfo[poolKey(row.ID)] = 1
		awards = append(awards, row)
	}
	return awards, next
}

// NextPool advances after a completed pool. Pool 11's configuration repeats
// for every later pool id (owner ruling 2026-12-07); drop_info restarts.
func (s GachaState) NextPool() (GachaState, error) {
	next := s.Normalize()
	if !PoolComplete(next.DropInfo, next.PoolID) {
		return next, ErrPoolIncomplete
	}
	next.PoolID++
	next.DropInfo = map[string]int64{}
	return next, nil
}

// DrawDark draws count dark-gacha awards from sub pool 1 or 2 and adds count
// to the pity counter.
func (s GachaState) DrawDark(subID, count int64, roll func(ordinal int64) uint64) ([]DarkRow, GachaState, error) {
	rows, found := darkRows(subID)
	if !found || count <= 0 {
		return nil, s, ErrInvalid
	}
	total := int64(0)
	for _, row := range rows {
		total += row.Rate
	}
	if total <= 0 {
		return nil, s, ErrInvalid
	}
	next := s.Normalize()
	awards := make([]DarkRow, 0, count)
	for ordinal := int64(0); ordinal < count; ordinal++ {
		pick := int64(roll(ordinal) % uint64(total))
		for _, row := range rows {
			pick -= row.Rate
			if pick < 0 {
				awards = append(awards, row)
				break
			}
		}
	}
	next.AwardTimes += count
	return awards, next, nil
}

func darkRows(subID int64) ([]DarkRow, bool) {
	switch subID {
	case 1:
		return DarkPoolOne, true
	case 2:
		return DarkPoolTwo, true
	default:
		return nil, false
	}
}

// BossState is the per-player boss attempt marker and mission-award flags.
type BossState struct {
	Fighting int64   `json:"fighting"`
	Awarded  []int64 `json:"awarded"`
}

// NewBossState is an untouched mission board.
func NewBossState() BossState {
	return BossState{Awarded: make([]int64, MissionCount)}
}

// Normalize copies the state and repairs the flags.
func (s BossState) Normalize() BossState {
	next := s
	next.Fighting = flag(s.Fighting == 1)
	next.Awarded = fitFlags(s.Awarded, MissionCount)
	return next
}

// AwardFlags is boss_info.person_awarded.
func (s BossState) AwardFlags() []int64 {
	return fitFlags(s.Awarded, MissionCount)
}

// ClaimAward marks one eligible, unclaimed mission and returns its reward.
func (s BossState) ClaimAward(index, selfDamage int64) (BossState, Mission, error) {
	mission, found := MissionByIndex(index)
	if !found {
		return s, Mission{}, ErrInvalid
	}
	next := s.Normalize()
	if next.Awarded[index-1] != 0 {
		return next, Mission{}, fmt.Errorf("%w: the mission award is already claimed", ErrRefused)
	}
	if selfDamage < mission.Damage {
		return next, Mission{}, fmt.Errorf("%w: %d damage is not reached", ErrRefused, mission.Damage)
	}
	next.Awarded[index-1] = 1
	return next, mission, nil
}

// ClampBossDamage bounds one reported hit.
func ClampBossDamage(reported int64) int64 {
	if reported <= 0 {
		return 0
	}
	if reported > DamageCap {
		return DamageCap
	}
	return reported
}

func fitFlags(values []int64, length int) []int64 {
	out := make([]int64, length)
	for index := 0; index < length && index < len(values); index++ {
		out[index] = flag(values[index] != 0)
	}
	return out
}

func flag(value bool) int64 {
	if value {
		return 1
	}
	return 0
}
