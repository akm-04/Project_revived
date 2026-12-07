package wavee14c

import (
	"encoding/binary"
	"errors"
	"hash/fnv"
)

var (
	// ErrInvalid is a malformed request or table row.
	ErrInvalid = errors.New("wave e14c: invalid request")
	// ErrRefused is one permanent rule refusal.
	ErrRefused = errors.New("wave e14c: refused")
)

// State is the mutable per-(occurrence, player) activity state stored in one
// claim row (tier 1, period state). Every map or slice is normalised to the
// full table length so a reply never indexes a missing row.
type State struct {
	FirstEnter     bool             `json:"first_enter"`
	CampaignStars  map[string]int64 `json:"campaign_stars"`
	MissionCounts  map[string]int64 `json:"mission_counts"`
	MissionOffsets map[string]int64 `json:"mission_offsets,omitempty"`
	MissionLevels  map[string]int64 `json:"mission_levels"`
	MissionClaimed bool             `json:"mission_claimed"`
	ShopTimes      []int64          `json:"shop_times"`
	GachaShopTimes []int64          `json:"gacha_shop_times"`
	GachaSequence  int64            `json:"gacha_sequence"`
	BossAwarded    bool             `json:"boss_awarded"`
	Single         SingleState      `json:"single"`
}

// SingleState is the player's current single-boss encounter.
type SingleState struct {
	Started        bool     `json:"started"`
	Finished       bool     `json:"finished"`
	Passed         bool     `json:"passed"`
	Awarded        bool     `json:"awarded"`
	StartTime      int64    `json:"start_time"`
	Heroes         []int64  `json:"heroes"`
	DeadHeroes     []int64  `json:"dead_heroes"`
	Position       int64    `json:"position"`
	ActivePosition int64    `json:"active_position,omitempty"`
	Damage         int64    `json:"damage"`
	MonsterDamage  []int64  `json:"monster_damage"`
	MonsterDead    []bool   `json:"monster_dead"`
	HeroStatus     []string `json:"hero_status"`
}

// NewState is an untouched activity state.
func NewState() State {
	state := State{}
	return state.Normalize()
}

// Normalize repairs a stored state: maps default to zero, slices to the table
// length, and counters to their legal range.
func (state State) Normalize() State {
	if state.CampaignStars == nil {
		state.CampaignStars = make(map[string]int64, len(Campaigns))
	}
	for _, campaign := range Campaigns {
		key := campaignKey(campaign.CampaignID)
		if state.CampaignStars[key] < 0 {
			state.CampaignStars[key] = 0
		}
		if state.CampaignStars[key] > 3 {
			state.CampaignStars[key] = 3
		}
	}
	if state.MissionCounts == nil {
		state.MissionCounts = make(map[string]int64, len(Missions))
	}
	if state.MissionOffsets == nil {
		state.MissionOffsets = make(map[string]int64, len(Missions))
	}
	if state.MissionLevels == nil {
		state.MissionLevels = make(map[string]int64, len(Missions))
	}
	for _, mission := range Missions {
		key := missionKey(mission.ID)
		if state.MissionCounts[key] < 0 {
			state.MissionCounts[key] = 0
		}
		if state.MissionLevels[key] < 1 {
			state.MissionLevels[key] = 1
		}
		if state.MissionLevels[key] > int64(len(mission.Conditions)) {
			state.MissionLevels[key] = int64(len(mission.Conditions))
		}
	}
	state.ShopTimes = normalizeCounts(state.ShopTimes, len(ShopRows))
	state.GachaShopTimes = normalizeCounts(state.GachaShopTimes, len(GachaShopRows))
	if state.GachaSequence < 0 {
		state.GachaSequence = 0
	}
	state.Single.MonsterDamage = normalizeCounts(state.Single.MonsterDamage, SingleMonsterCount)
	state.Single.MonsterDead = normalizeFlags(state.Single.MonsterDead, SingleMonsterCount)
	if state.Single.Position < 0 || state.Single.Position > SingleMonsterCount {
		state.Single.Position = 0
	}
	if state.Single.Damage < 0 {
		state.Single.Damage = 0
	}
	return state
}

func normalizeCounts(values []int64, size int) []int64 {
	out := make([]int64, size)
	copy(out, values)
	for index := range out {
		if out[index] < 0 {
			out[index] = 0
		}
	}
	return out
}

func normalizeFlags(values []bool, size int) []bool {
	out := make([]bool, size)
	copy(out, values)
	return out
}

func campaignKey(campaignID int64) string {
	return itoa(campaignID)
}

func missionKey(missionID int64) string {
	return itoa(missionID)
}

func itoa(value int64) string {
	if value == 0 {
		return "0"
	}
	negative := value < 0
	if negative {
		value = -value
	}
	buffer := make([]byte, 0, 20)
	for value > 0 {
		buffer = append(buffer, byte('0'+value%10))
		value /= 10
	}
	if negative {
		buffer = append(buffer, '-')
	}
	for left, right := 0, len(buffer)-1; left < right; left, right = left+1, right-1 {
		buffer[left], buffer[right] = buffer[right], buffer[left]
	}
	return string(buffer)
}

// Room is one co-op room stored in the owner's claim row (tier = RoomID,
// period room). Members are player ids in slot order.
type Room struct {
	RoomID     int64             `json:"room_id"`
	Owner      int64             `json:"owner"`
	IsPublic   bool              `json:"is_public"`
	Members    []int64           `json:"members"`
	Started    bool              `json:"started"`
	StartTime  int64             `json:"start_time"`
	Positions  []int64           `json:"positions"`
	Formations map[string]string `json:"formations"`
	Damage     []int64           `json:"damage"`
	Finished   bool              `json:"finished"`
}

// NewRoom is an empty public-by-default room owned by owner.
func NewRoom(roomID, owner int64) Room {
	return Room{RoomID: roomID, Owner: owner, IsPublic: true, Members: []int64{owner}, Formations: map[string]string{}}.Normalize()
}

// Normalize repairs a stored room.
func (room Room) Normalize() Room {
	if room.Owner <= 0 {
		return Room{}
	}
	if room.RoomID <= 0 {
		return Room{}
	}
	if room.Formations == nil {
		room.Formations = map[string]string{}
	}
	if len(room.Members) > RoomMemberLimit {
		room.Members = room.Members[:RoomMemberLimit]
	}
	room.Positions = normalizeCounts(room.Positions, RoomMemberLimit)
	room.Damage = normalizeCounts(room.Damage, TeamMonsterCount)
	if room.StartTime < 0 {
		room.StartTime = 0
	}
	return room
}

// HasMember reports whether playerID occupies a slot.
func (room Room) HasMember(playerID int64) bool {
	for _, member := range room.Members {
		if member == playerID {
			return true
		}
	}
	return false
}

// MemberSlot returns the 1-based slot of playerID.
func (room Room) MemberSlot(playerID int64) (int64, bool) {
	for index, member := range room.Members {
		if member == playerID {
			return int64(index + 1), true
		}
	}
	return 0, false
}

// AddMember appends a player when the room has room and the player is new.
func (room Room) AddMember(playerID int64) (Room, error) {
	if playerID <= 0 {
		return room, ErrInvalid
	}
	if room.HasMember(playerID) {
		return room, nil
	}
	if len(room.Members) >= RoomMemberLimit {
		return room, ErrRefused
	}
	room.Members = append(room.Members, playerID)
	return room.Normalize(), nil
}

// RemoveMember drops a player; the room stays open.
func (room Room) RemoveMember(playerID int64) Room {
	members := make([]int64, 0, len(room.Members))
	for _, member := range room.Members {
		if member != playerID {
			members = append(members, member)
		}
	}
	room.Members = members
	if room.Owner == playerID {
		room.Finished = true
	}
	return room.Normalize()
}

// Full reports a room holding every member slot.
func (room Room) Full() bool {
	return len(room.Members) >= RoomMemberLimit
}

// GachaRowForSeed picks one gacha row by integer weight. The seed is stable
// for a (occurrence, player, sequence, pull) tuple, so a retried operation
// rolls the same items without consuming extra state.
func GachaRowForSeed(seed uint64) GachaRow {
	total := int64(0)
	for _, row := range GachaRows {
		total += row.DropRate
	}
	if total <= 0 {
		return GachaRows[0]
	}
	roll := int64(seed % uint64(total))
	for _, row := range GachaRows {
		if roll < row.DropRate {
			return row
		}
		roll -= row.DropRate
	}
	return GachaRows[len(GachaRows)-1]
}

// GachaSeed mixes the stable tuple into a 64-bit seed.
func GachaSeed(occurrenceID, playerID, sequence, pull int64) uint64 {
	hash := fnv.New64a()
	var buffer [8]byte
	for _, value := range []int64{occurrenceID, playerID, sequence, pull} {
		binary.LittleEndian.PutUint64(buffer[:], uint64(value))
		_, _ = hash.Write(buffer[:])
	}
	return hash.Sum64()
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

// MissionAwardReady reports whether every mission reaches its current level
// threshold, the task window's canAward condition (RagnarokTaskWindow.lua:45).
func (state State) MissionAwardReady() bool {
	for _, mission := range Missions {
		key := missionKey(mission.ID)
		condition, ok := mission.Condition(state.MissionLevels[key])
		if !ok || state.MissionCounts[key] < condition {
			return false
		}
	}
	return true
}

// AdvanceMissions applies one mission award: every mission moves to its next
// level (capped) and its count drops by the reached threshold.
func (state *State) AdvanceMissions() {
	for _, mission := range Missions {
		key := missionKey(mission.ID)
		condition, ok := mission.Condition(state.MissionLevels[key])
		if !ok {
			continue
		}
		if state.MissionLevels[key] < int64(len(mission.Conditions)) {
			state.MissionLevels[key]++
		}
		if state.MissionOffsets == nil {
			state.MissionOffsets = make(map[string]int64, len(Missions))
		}
		state.MissionOffsets[key] += condition
		if state.MissionCounts[key] >= condition {
			state.MissionCounts[key] -= condition
		} else {
			state.MissionCounts[key] = 0
		}
	}
}
