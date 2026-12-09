// Package wavee10g holds the pure rules of the two anniversary jigsaw
// activities: 1064 (first anniversary, dedicated MIDs 1168/1169) and 1186
// (jigsaw 2, MIDs 1173/1174). Both client windows read the same twenty piece
// missions and the same six reward rows; only the gifts differ. The package
// reads no clock, transaction or wire type.
//
// Client reads this package answers:
//   - Jigsaw.lua:20-60 / Jigsaw2.lua:20-60 updateRedMark and details
//     jig_infos[].is_put/count, can_award[] and is_awards[].
//   - JigSawWindow.lua:489-519 puts one piece with {jigsaw_id} and reads the
//     reply can_award/awards.
//   - JigSawWindow.lua:760-775 claims one reward row through MID 231 with the
//     row id as award_id and reads awards.
//   - data/tables/activity_anniversary_jigsaw.lua and
//     activity_anni_jigsaw_reward.lua (the 1186 tables are identical except for
//     the gift ids).
package wavee10g

import (
	"errors"
	"fmt"
)

const (
	// Activity1064ID is the first anniversary jigsaw (activity.lua 1064).
	Activity1064ID int64 = 1064
	// Activity1186ID is Jigsaw 2 (activity.lua 1186).
	Activity1186ID int64 = 1186
	// PolicyID is the receipt policy identity of both windows.
	PolicyID = "I11A_EVENTS_WAVE_E10G_V1"
	// PieceCount is the twenty row count of activity_anniversary_jigsaw.lua.
	PieceCount int64 = 20
	// PutPeriod marks one piece placement in the shared claim ledger.
	PutPeriod = "put"
	// MedalThreshold is the daily mission medal count of mission type 4.
	MedalThreshold int64 = 90
)

var (
	// ErrInvalid is a request, table or count the rules cannot express.
	ErrInvalid = errors.New("wave e10g invalid")
	// ErrRefused is one permanent rule refusal.
	ErrRefused = errors.New("wave e10g refused")
)

// Mission types are activity_anniversary_jigsaw.lua's type column.
const (
	PendantType      int64 = 1
	ScrollType       int64 = 2
	PvPBattleType    int64 = 3
	MedalDayType     int64 = 4
	DiamondSpendType int64 = 5
)

// Mission is one activity_anniversary_jigsaw.lua row.
type Mission struct {
	ID     int64
	Type   int64
	Amount int64
}

var missions = []Mission{
	{ID: 1, Type: PendantType, Amount: 1},
	{ID: 2, Type: PendantType, Amount: 2},
	{ID: 3, Type: PendantType, Amount: 3},
	{ID: 4, Type: PendantType, Amount: 5},
	{ID: 5, Type: ScrollType, Amount: 20},
	{ID: 6, Type: ScrollType, Amount: 50},
	{ID: 7, Type: ScrollType, Amount: 100},
	{ID: 8, Type: ScrollType, Amount: 500},
	{ID: 9, Type: PvPBattleType, Amount: 5},
	{ID: 10, Type: PvPBattleType, Amount: 10},
	{ID: 11, Type: PvPBattleType, Amount: 20},
	{ID: 12, Type: PvPBattleType, Amount: 50},
	{ID: 13, Type: MedalDayType, Amount: 1},
	{ID: 14, Type: MedalDayType, Amount: 2},
	{ID: 15, Type: MedalDayType, Amount: 3},
	{ID: 16, Type: MedalDayType, Amount: 5},
	{ID: 17, Type: DiamondSpendType, Amount: 1000},
	{ID: 18, Type: DiamondSpendType, Amount: 2000},
	{ID: 19, Type: DiamondSpendType, Amount: 5000},
	{ID: 20, Type: DiamondSpendType, Amount: 10000},
}

// Reward is one activity_anni_jigsaw_reward.lua row.
type Reward struct {
	ID       int64
	PieceIDs []int64
	GiftID   int64
}

var rewards1064 = []Reward{
	{ID: 1, PieceIDs: []int64{1, 5, 9, 13, 17}, GiftID: 90001382},
	{ID: 2, PieceIDs: []int64{2, 6, 10, 14, 18}, GiftID: 90001383},
	{ID: 3, PieceIDs: []int64{3, 7, 11, 15, 19}, GiftID: 90001384},
	{ID: 4, PieceIDs: []int64{4, 8, 12, 16, 20}, GiftID: 90001385},
	{ID: 5, PieceIDs: []int64{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16, 17, 18, 19, 20}, GiftID: 90001380},
	{ID: 6, PieceIDs: []int64{3, 6, 9, 12, 16, 18}, GiftID: 90001381},
}

var rewards1186 = []Reward{
	{ID: 1, PieceIDs: []int64{1, 5, 9, 13, 17}, GiftID: 99991032},
	{ID: 2, PieceIDs: []int64{2, 6, 10, 14, 18}, GiftID: 99991033},
	{ID: 3, PieceIDs: []int64{3, 7, 11, 15, 19}, GiftID: 99991034},
	{ID: 4, PieceIDs: []int64{4, 8, 12, 16, 20}, GiftID: 99991035},
	{ID: 5, PieceIDs: []int64{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16, 17, 18, 19, 20}, GiftID: 99991030},
	{ID: 6, PieceIDs: []int64{3, 6, 9, 12, 16, 18}, GiftID: 99991031},
}

// PendantItemIDs are the event pendant collectibles the client item table
// labels "pendant from event" (item.lua desc2): four five-item gacha sets. A
// gain of any one counts once, so mission type 1 is the number of distinct
// pendants the player obtained during the event.
//
// shortcut: the client tables never bind a pendant set to 1064 or 1186, so
// both activities count every event set; upgrade when the activity-to-pool
// table is known.
var pendantItemIDs = []int64{
	50001570, 50001571, 50001572, 50001573, 50001574,
	50001651, 50001652, 50001653, 50001654, 50001655,
	50001671, 50001672, 50001673, 50001674, 50001675,
	50001701, 50001702, 50001703, 50001704, 50001705,
}

// Activities returns both jigsaw activity ids.
func Activities() []int64 { return []int64{Activity1064ID, Activity1186ID} }

// Known reports one of the two jigsaw activities.
func Known(activityID int64) bool {
	return activityID == Activity1064ID || activityID == Activity1186ID
}

// Missions returns a copy of the twenty piece rows.
func Missions() []Mission { return append([]Mission(nil), missions...) }

// MissionOf returns one piece mission by its 1-based id.
func MissionOf(id int64) (Mission, bool) {
	if id < 1 || id > PieceCount {
		return Mission{}, false
	}
	return missions[id-1], true
}

// PendantItemIDs returns a copy of the event pendant item ids.
func PendantItemIDs() []int64 { return append([]int64(nil), pendantItemIDs...) }

// Rewards returns the six reward rows of one activity.
func Rewards(activityID int64) []Reward {
	switch activityID {
	case Activity1064ID:
		return append([]Reward(nil), rewards1064...)
	case Activity1186ID:
		return append([]Reward(nil), rewards1186...)
	default:
		return nil
	}
}

// RewardOf returns one reward row by its client id.
func RewardOf(activityID, rewardID int64) (Reward, bool) {
	for _, reward := range Rewards(activityID) {
		if reward.ID == rewardID {
			return reward, true
		}
	}
	return Reward{}, false
}

// GiftIDs lists every gift one activity's reward rows grant.
func GiftIDs(activityID int64) []int64 {
	rows := Rewards(activityID)
	out := make([]int64, 0, len(rows))
	for _, row := range rows {
		out = append(out, row.GiftID)
	}
	return out
}

// Counts is one live read of the five mission producers.
type Counts struct {
	Pendants     int64
	Scrolls      int64
	PvPBattles   int64
	MedalDays    int64
	DiamondSpent int64
}

// CountFor is one mission's current counter.
func CountFor(mission Mission, counts Counts) int64 {
	switch mission.Type {
	case PendantType:
		return counts.Pendants
	case ScrollType:
		return counts.Scrolls
	case PvPBattleType:
		return counts.PvPBattles
	case MedalDayType:
		return counts.MedalDays
	case DiamondSpendType:
		return counts.DiamondSpent
	default:
		return 0
	}
}

// DisplayedCount caps the counter the client formats as count/amount. Put
// gating always uses the uncapped value.
func DisplayedCount(raw, target int64) int64 {
	if raw > target {
		return target
	}
	if raw < 0 {
		return 0
	}
	return raw
}

// PutAllowed gates one placement: the mission must exist, the piece must not
// already be placed and the player's mission counter must reach its target.
func PutAllowed(missionID int64, alreadyPlaced bool, count int64) error {
	mission, found := MissionOf(missionID)
	if !found {
		return fmt.Errorf("%w: mission %d", ErrInvalid, missionID)
	}
	if alreadyPlaced {
		return fmt.Errorf("%w: piece %d is already placed", ErrRefused, missionID)
	}
	if count < mission.Amount {
		return fmt.Errorf("%w: piece %d needs %d, has %d", ErrRefused, missionID, mission.Amount, count)
	}
	return nil
}

// RewardUnlocked reports every piece of one reward row placed.
func RewardUnlocked(reward Reward, putPieces map[int64]bool) bool {
	for _, pieceID := range reward.PieceIDs {
		if !putPieces[pieceID] {
			return false
		}
	}
	return true
}

// CanAward is the client's can_award vector: 1 for an unlocked row.
func CanAward(activityID int64, putPieces map[int64]bool) []int64 {
	rows := Rewards(activityID)
	flags := make([]int64, len(rows))
	for index, row := range rows {
		if RewardUnlocked(row, putPieces) {
			flags[index] = 1
		}
	}
	return flags
}

// IsAwards is the client's is_awards vector: 1 for a claimed row.
func IsAwards(activityID int64, claimedRewards map[int64]bool) []int64 {
	rows := Rewards(activityID)
	flags := make([]int64, len(rows))
	for index, row := range rows {
		if claimedRewards[row.ID] {
			flags[index] = 1
		}
	}
	return flags
}

// PieceInfo is one jig_infos entry.
type PieceInfo struct {
	JigsawID int64
	IsPut    int64
	Count    int64
}

// Pieces builds the twenty jig_infos rows in mission order.
func Pieces(counts Counts, putPieces map[int64]bool) []PieceInfo {
	out := make([]PieceInfo, 0, len(missions))
	for _, mission := range missions {
		placed := int64(0)
		if putPieces[mission.ID] {
			placed = 1
		}
		out = append(out, PieceInfo{
			JigsawID: mission.ID,
			IsPut:    placed,
			Count:    DisplayedCount(CountFor(mission, counts), mission.Amount),
		})
	}
	return out
}

// Details is the details object both jigsaw windows read.
func Details(activityID int64, counts Counts, putPieces, claimedRewards map[int64]bool) (map[string]any, error) {
	if !Known(activityID) {
		return nil, fmt.Errorf("%w: activity %d", ErrInvalid, activityID)
	}
	infos := Pieces(counts, putPieces)
	rows := make([]map[string]any, 0, len(infos))
	for _, info := range infos {
		rows = append(rows, map[string]any{
			"jigsaw_id": info.JigsawID,
			"is_put":    info.IsPut,
			"count":     info.Count,
		})
	}
	return map[string]any{
		"jig_infos": rows,
		"can_award": CanAward(activityID, putPieces),
		"is_awards": IsAwards(activityID, claimedRewards),
	}, nil
}

// Record is one shared claim-ledger row this package projects.
type Record struct {
	Tier   int64
	Period string
}

// PutPieces keeps the tiers stored under the placement period.
func PutPieces(records []Record) map[int64]bool {
	out := make(map[int64]bool, len(records))
	for _, record := range records {
		if record.Period == PutPeriod {
			out[record.Tier] = true
		}
	}
	return out
}

// ClaimedRewards keeps the reward tiers stored under one period prefix.
func ClaimedRewards(activityID int64, records []Record, period string) map[int64]bool {
	valid := make(map[int64]bool, len(Rewards(activityID)))
	for _, row := range Rewards(activityID) {
		valid[row.ID] = true
	}
	out := make(map[int64]bool, len(records))
	for _, record := range records {
		if record.Period == period && valid[record.Tier] {
			out[record.Tier] = true
		}
	}
	return out
}
