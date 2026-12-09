// Package wavee8e holds the pure rules of Wave E8E's four threshold events:
// 1140 Training Battle, 1146 Skin Warm-Up Event 2, 1164 Anniversary Voice Actor
// Warm-Up and 1197 Training Battle (Rerun). It serves the MID 229 details each
// window indexes and the MID 231 claims it sends; it reads no clock, transaction
// or wire type.
//
// Client reads this package answers:
//   - Activity1140.lua:125-133 base_info.is_awards[mission] and
//     mission_list[mission].is_complete; :202-267 the per-mission claim button,
//     count and has-get branch; :221 the MID 231 request carries award_id.
//   - Activity1146.lua:42/:218 details.server_count; :174-176
//     mission_list[mission].count/is_complete and base_info.is_awards[mission];
//     :205 the MID 231 request carries award_id for personal rows only.
//   - Activity1164.lua:91-102 base_info.is_awarded; :232-240
//     mission_list[].is_complete/is_award; :92 the MID 231 request carries no
//     award_id and the reply carries base_info.
//   - Activity1197.lua is Activity1140.lua on activity_girl_training2.
package wavee8e

import (
	"errors"
	"fmt"
)

// Client activity ids (enums.lua:1811,1814,1851; 1164 has no enum row and is
// addressed through activity.table_id, Activity1164.lua:92).
const (
	TrainingActivityID    int64 = 1140
	SkinWarmup2ActivityID int64 = 1146
	CvWarmupActivityID    int64 = 1164
	Training2ActivityID   int64 = 1197
)

// The fixed activity partner each training window animates and gates on:
// misc.lua activity_girl_training_partner 10001277 and
// activity_girl_training2_partner 10001265. The 1146 window has no single
// partner: misc.lua activity_skin_warmup_partner is "2|2" (a faction), so its
// battle mission cannot be scoped to one hero row.
const (
	TrainingPartnerID  int64 = 10001277
	Training2PartnerID int64 = 10001265
	// SkinWarmup2FactionID is misc.lua activity_skin_warmup_partner "2|2":
	// distance type 2 (faction), index 2 of DISTANCE_TYPE_NAMES (Rania).
	SkinWarmup2FactionID int64 = 2
)

// ShareRowID is 1164's one permanent claim row. Its window sends MID 231 with
// no award_id (Activity1164.lua:92) and only reads base_info.is_awarded back.
const ShareRowID int64 = 1

var (
	// ErrInvalid is a facts set, mission id or activity the rules cannot express.
	ErrInvalid = errors.New("wavee8e invalid")
	// ErrRefused is a claim the activity's own rules reject.
	ErrRefused = errors.New("wavee8e refused")
)

// Mission is one client mission table row. Type is the table's personal (1) or
// server (2) column; ReqType is req_type; GiftID is 0 for a display-only server
// row that has no claim button.
type Mission struct {
	ID      int64
	Type    int64
	ReqType int64
	Req     int64
	GiftID  int64
}

// trainingMissions is data/tables/activity_girl_training.lua:11-79 in row order.
var trainingMissions = []Mission{
	{ID: 1, Type: 1, ReqType: 1, Req: 5, GiftID: 90009401},
	{ID: 2, Type: 1, ReqType: 2, Req: 5, GiftID: 90009402},
	{ID: 3, Type: 1, ReqType: 3, Req: 4, GiftID: 90009403},
	{ID: 4, Type: 1, ReqType: 3, Req: 5, GiftID: 90009404},
	{ID: 5, Type: 2, ReqType: 4, Req: 50, GiftID: 90009405},
	{ID: 6, Type: 2, ReqType: 4, Req: 100, GiftID: 90009406},
	{ID: 7, Type: 2, ReqType: 4, Req: 200, GiftID: 90009407},
	{ID: 8, Type: 2, ReqType: 4, Req: 400, GiftID: 90009408},
	{ID: 9, Type: 1, ReqType: 5, Req: 80, GiftID: 90009409},
	{ID: 10, Type: 1, ReqType: 6, Req: 12, GiftID: 90009410},
	{ID: 11, Type: 1, ReqType: 7, Req: 1, GiftID: 90009411},
}

// training2Missions is data/tables/activity_girl_training2.lua:11-79; the goals
// match 1140 and only the gifts differ.
var training2Missions = []Mission{
	{ID: 1, Type: 1, ReqType: 1, Req: 5, GiftID: 9898001},
	{ID: 2, Type: 1, ReqType: 2, Req: 5, GiftID: 9898002},
	{ID: 3, Type: 1, ReqType: 3, Req: 4, GiftID: 9898003},
	{ID: 4, Type: 1, ReqType: 3, Req: 5, GiftID: 9898004},
	{ID: 5, Type: 2, ReqType: 4, Req: 50, GiftID: 9898005},
	{ID: 6, Type: 2, ReqType: 4, Req: 100, GiftID: 9898006},
	{ID: 7, Type: 2, ReqType: 4, Req: 200, GiftID: 9898007},
	{ID: 8, Type: 2, ReqType: 4, Req: 400, GiftID: 9898008},
	{ID: 9, Type: 1, ReqType: 5, Req: 80, GiftID: 9898009},
	{ID: 10, Type: 1, ReqType: 6, Req: 12, GiftID: 9898010},
	{ID: 11, Type: 1, ReqType: 7, Req: 1, GiftID: 9898011},
}

// skinWarmup2Missions is data/tables/activity_skin_warmup2.lua:11-56. Rows 1-3
// are the personal rows the window can claim; rows 4-6 are server-wide
// population thresholds with gift 0 and no claim button (Activity1146.lua:182-245
// shows btn_get only on the PERSONAL branch, :188-245).
var skinWarmup2Missions = []Mission{
	{ID: 1, Type: 1, ReqType: 1, Req: 5, GiftID: 90009501},
	{ID: 2, Type: 1, ReqType: 2, Req: 5, GiftID: 90009502},
	{ID: 3, Type: 1, ReqType: 3, Req: 2, GiftID: 90009503},
	{ID: 4, Type: 2, ReqType: 4, Req: 600, GiftID: 0},
	{ID: 5, Type: 2, ReqType: 4, Req: 1200, GiftID: 0},
	{ID: 6, Type: 2, ReqType: 4, Req: 2000, GiftID: 0},
}

// PartyMissionIDs is data/tables/activity_party_mission.lua:11-124 in row
// order. Activity1164.lua:232-240 only iterates mission_list for its unused
// canAward helper; no window renders a row. No verified producer for any
// condition exists yet, so every row is served incomplete and unawarded.
var partyMissionIDs = []int64{
	1001, 1002, 1003, 1004, 1005,
	2001, 2002, 2003, 2004, 2005, 2006, 2007, 2008, 2009, 2010, 2011, 2012,
}

// Missions returns a copy of the activity's mission rows, or nil for an
// activity this package does not serve.
func Missions(activityID int64) []Mission {
	switch activityID {
	case TrainingActivityID:
		return append([]Mission(nil), trainingMissions...)
	case Training2ActivityID:
		return append([]Mission(nil), training2Missions...)
	case SkinWarmup2ActivityID:
		return append([]Mission(nil), skinWarmup2Missions...)
	default:
		return nil
	}
}

// MissionOf returns one mission by its 1-based row id.
func MissionOf(activityID, missionID int64) (Mission, bool) {
	for _, mission := range Missions(activityID) {
		if mission.ID == missionID {
			return mission, true
		}
	}
	return Mission{}, false
}

// PartnerID is the fixed hero each training window reads state from; zero for
// an activity with no single partner.
func PartnerID(activityID int64) int64 {
	switch activityID {
	case TrainingActivityID:
		return TrainingPartnerID
	case Training2ActivityID:
		return Training2PartnerID
	default:
		return 0
	}
}

// GiftIDs lists every gift one activity's claim path can grant. 1164 shares
// no gift: its claim only records participation.
func GiftIDs(activityID int64) []int64 {
	if activityID == CvWarmupActivityID {
		return nil
	}
	var ids []int64
	for _, mission := range Missions(activityID) {
		if mission.GiftID > 0 {
			ids = append(ids, mission.GiftID)
		}
	}
	return ids
}

// Facts are the counters one read produced. Every counter is either an existing
// owner read or 0 for a producer this server does not have yet.
type Facts struct {
	// PartnerStar, PartnerLevel and PartnerColor are the best owned hero row of
	// the activity partner; HasPartner is false when the player owns none.
	PartnerStar  int64
	PartnerLevel int64
	PartnerColor int64
	HasPartner   bool
	// ServerCount is 1146's number of players who completed all personal
	// missions (the shared claim ledger) and 1140/1197's number of players on the
	// occurrence's logical server who own the activity partner row.
	ServerCount int64
	// Claimed is the claim ledger's 1-based mission rows.
	Claimed []int64
	// ShareClaimed is 1164's one participation row.
	ShareClaimed bool
	// PartnerPVPBattles and PartnerCampaignWins are the occurrence-windowed
	// settlement facts scoped to the activity partner.
	PartnerPVPBattles   int64
	PartnerCampaignWins int64
	// PartnerPromotions is the in-occurrence count of promotions that brought
	// the partner to orange from below it.
	PartnerPromotions int64
	// FactionPVPBattles and FactionCampaignWins are the same counters for 1146's
	// faction instead of one partner.
	FactionPVPBattles   int64
	FactionCampaignWins int64
}

// Progress is a mission's current counter. Producers the server does not have
// report 0, so those missions never complete here.
//
// UNKNOWN: event_player_facts records no formation or faction, so the server
// cannot prove the activity partner or the 1146 faction joined a battle. The
// partner/faction battle rows report 0 instead of counting every fight.
func Progress(activityID int64, mission Mission, facts Facts) int64 {
	switch activityID {
	case TrainingActivityID, Training2ActivityID:
		// The client gates every row on owning the fixed partner: a player
		// without her cannot use her in battle or campaign (Activity1140.lua:131,
		// :242), so no counter advances.
		if !facts.HasPartner {
			return 0
		}
		switch mission.ReqType {
		case 1:
			return facts.PartnerPVPBattles
		case 2:
			return facts.PartnerCampaignWins
		case 3:
			return facts.PartnerStar
		case 4:
			return facts.ServerCount
		case 5:
			return facts.PartnerLevel
		case 6:
			// "Promote to orange" compares the hero color on the 1..16 quality
			// scale (xyd.EquipQuality.ORANGE = 12, enums.lua:741; the same
			// scale campaign/mode.go:376 reads purple from). 1197 excludes a
			// girl already orange and no promotion history exists, so its row
			// stays UNKNOWN.
			if activityID == Training2ActivityID {
				return facts.PartnerPromotions
			}
			return facts.PartnerColor
		default:
			return 0
		}
	case SkinWarmup2ActivityID:
		switch mission.ReqType {
		case 1:
			return facts.FactionPVPBattles
		case 2:
			return facts.FactionCampaignWins
		case 3:
			return PersonalCompleteCount(activityID, facts)
		case 4:
			return facts.ServerCount
		default:
			return 0
		}
	default:
		return 0
	}
}

// IsComplete reports whether one mission's progress reaches its requirement.
// 1197's table exceptions are exact matches: "level is 80(Except lv>80)" and
// "Promote to orange(Except been orange)" exclude rows above the requirement.
func IsComplete(activityID int64, mission Mission, facts Facts) bool {
	if activityID == Training2ActivityID && mission.ID == 9 {
		return facts.HasPartner && facts.PartnerLevel == mission.Req
	}
	return Progress(activityID, mission, facts) >= mission.Req
}

// PersonalCompleteCount is 1146's row 3 counter: the number of completed
// personal rows 1 and 2 (the table description "complete personal mission 1
// and personal mission 2", req 2).
func PersonalCompleteCount(activityID int64, facts Facts) int64 {
	var complete int64
	for _, mission := range Missions(activityID) {
		if mission.Type != 1 || mission.ID == 3 {
			continue
		}
		if IsComplete(activityID, mission, facts) {
			complete++
		}
	}
	return complete
}

// IsClaimed reports whether one mission row is already awarded.
func IsClaimed(facts Facts, missionID int64) bool {
	for _, tier := range facts.Claimed {
		if tier == missionID {
			return true
		}
	}
	return false
}

// Details is the MID 229 object of one window.
func Details(activityID int64, facts Facts) (map[string]any, error) {
	switch activityID {
	case TrainingActivityID, Training2ActivityID, SkinWarmup2ActivityID:
		return thresholdDetails(activityID, facts)
	case CvWarmupActivityID:
		return cvWarmupDetails(facts), nil
	default:
		return nil, fmt.Errorf("%w: activity %d", ErrInvalid, activityID)
	}
}

func thresholdDetails(activityID int64, facts Facts) (map[string]any, error) {
	missions := Missions(activityID)
	if len(missions) == 0 {
		return nil, fmt.Errorf("%w: activity %d", ErrInvalid, activityID)
	}
	isAwards := make([]int64, len(missions))
	list := make([]map[string]any, 0, len(missions))
	for index, mission := range missions {
		if IsClaimed(facts, mission.ID) {
			isAwards[index] = 1
		}
		list = append(list, map[string]any{
			"mission_id":  mission.ID,
			"count":       Progress(activityID, mission, facts),
			"is_complete": flag(IsComplete(activityID, mission, facts)),
		})
	}
	details := map[string]any{
		"mission_list": list,
		"base_info":    map[string]any{"is_awards": isAwards},
	}
	if activityID == SkinWarmup2ActivityID {
		// Activity1146.lua:42 and :218 read details.server_count beside the list.
		details["server_count"] = facts.ServerCount
	}
	return details, nil
}

func cvWarmupDetails(facts Facts) map[string]any {
	list := make([]map[string]any, 0, len(partyMissionIDs))
	for _, missionID := range partyMissionIDs {
		list = append(list, map[string]any{
			"mission_id":  missionID,
			"is_complete": int64(0),
			"is_award":    int64(0),
		})
	}
	return map[string]any{
		"mission_list": list,
		"base_info":    map[string]any{"is_awarded": flag(facts.ShareClaimed)},
	}
}

// BaseInfo is the refreshed base_info block a window assigns after its claim:
// 1164 reads is_awarded (Activity1164.lua:98-102) and the threshold windows read
// is_awards (Activity1140.lua:125-133, Activity1146.lua:174-176).
func BaseInfo(activityID int64, facts Facts) (map[string]any, error) {
	if activityID == CvWarmupActivityID {
		return map[string]any{"is_awarded": flag(facts.ShareClaimed)}, nil
	}
	details, err := thresholdDetails(activityID, facts)
	if err != nil {
		return nil, err
	}
	base, _ := details["base_info"].(map[string]any)
	return base, nil
}

// PersonalClaimTiers are the 1146 personal rows whose claims prove a player
// completed all personal missions; row 3 completes once rows 1 and 2 do.
func PersonalClaimTiers(activityID int64) []int64 {
	if activityID != SkinWarmup2ActivityID {
		return nil
	}
	return []int64{1, 2}
}

// Claimable is the fresh-claim gate of one mission row. The claim ledger owns
// "already claimed", so this gate only proves the row and its completion.
func Claimable(activityID, missionID int64, facts Facts) (Mission, error) {
	mission, found := MissionOf(activityID, missionID)
	if !found {
		return Mission{}, fmt.Errorf("%w: mission %d of %d", ErrInvalid, missionID, activityID)
	}
	if mission.GiftID <= 0 {
		return Mission{}, fmt.Errorf("%w: mission %d has no award", ErrRefused, missionID)
	}
	if !IsComplete(activityID, mission, facts) {
		return Mission{}, fmt.Errorf("%w: mission %d is not complete", ErrRefused, missionID)
	}
	return mission, nil
}

func flag(value bool) int64 {
	if value {
		return 1
	}
	return 0
}
