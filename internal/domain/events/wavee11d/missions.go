package wavee11d

// Client truth: data/tables/activity_decode_mission.lua rows 1..17, each with
// id, content, num and energy. The window ActivityDecodeTaskWindow.lua:149-170
// reads mission_list[] with mission_id, count and is_award, and the main window
// Activity1171.lua:288-301 reads details.energy as the decoder count.

// DecodeMissionRows is the activity_decode_mission.lua row count.
const DecodeMissionRows = 17

// DecodeMissionKind names the live producer of one mission row.
type DecodeMissionKind int64

const (
	// DecodeMissionStaminaSpent is spend ledger temporal:energy.
	DecodeMissionStaminaSpent DecodeMissionKind = iota + 1
	// DecodeMissionDiamondsSpent is spend ledger scalar:crystal.
	DecodeMissionDiamondsSpent
	// DecodeMissionCoinsGained is gain ledger scalar:mana (the coin wallet).
	DecodeMissionCoinsGained
	// DecodeMissionNormalCampaignWins is fact CAMPAIGN_NORMAL_WIN.
	DecodeMissionNormalCampaignWins
	// DecodeMissionEliteCampaignWins is fact CAMPAIGN_SUPER_WIN.
	DecodeMissionEliteCampaignWins
	// DecodeMissionHorcruxLevels has no live producer; its count stays 0.
	DecodeMissionHorcruxLevels
	// DecodeMissionGodsTrailClears is fact GODS_TRIAL_CLEARED.
	DecodeMissionGodsTrailClears
	// DecodeMissionSkyTowerBattles is fact SKY_CITY_BATTLE, recorded by
	// petcampaign only on a won Sky Tower battle (petcampaign/commands.go:93).
	DecodeMissionSkyTowerBattles
	// DecodeMissionTopFloorOrOneOnOneFinishes is fact PVP_FIGHT scoped to the
	// top-floor and one-on-one domains.
	DecodeMissionTopFloorOrOneOnOneFinishes
	// DecodeMissionStorePurchases is the SHOP_PURCHASE fact count.
	DecodeMissionStorePurchases
	// DecodeMissionChampionBlock is the highest CHAMPION_STAGE_CLEAR value.
	DecodeMissionChampionBlock
	// DecodeMissionTopFloorOrOneOnOneWins is fact PVP_WIN scoped to the
	// top-floor and one-on-one domains.
	DecodeMissionTopFloorOrOneOnOneWins
	// DecodeMissionScrollsGained is the gain ledger over the hero-scroll item
	// set the pinned content maps to a partner.
	DecodeMissionScrollsGained
	// DecodeMissionScrollsSent is fact TEA_PARTY_DONATED, one per guild-tea
	// scroll donation (guildtea Present, 1810).
	DecodeMissionScrollsSent
	// DecodeMissionEliteScrollsGained cannot be scoped to elite campaign: the
	// gain ledger records no source, so its count stays 0.
	DecodeMissionEliteScrollsGained
	// DecodeMissionDiamondsGained is gain ledger scalar:crystal.
	DecodeMissionDiamondsGained
	// DecodeMissionVoyages is fact VOYAGE_FINISHED.
	DecodeMissionVoyages
)

// DecodeMission is one activity_decode_mission.lua row.
type DecodeMission struct {
	ID     int64
	Kind   DecodeMissionKind
	Target int64
	Energy int64
}

// DecodeMissionTable is activity_decode_mission.lua in id order.
var DecodeMissionTable = []DecodeMission{
	{ID: 1, Kind: DecodeMissionStaminaSpent, Target: 500, Energy: 2},
	{ID: 2, Kind: DecodeMissionDiamondsSpent, Target: 500, Energy: 2},
	{ID: 3, Kind: DecodeMissionCoinsGained, Target: 500000, Energy: 2},
	{ID: 4, Kind: DecodeMissionNormalCampaignWins, Target: 10, Energy: 2},
	{ID: 5, Kind: DecodeMissionEliteCampaignWins, Target: 5, Energy: 2},
	{ID: 6, Kind: DecodeMissionHorcruxLevels, Target: 3, Energy: 2},
	{ID: 7, Kind: DecodeMissionGodsTrailClears, Target: 5, Energy: 2},
	{ID: 8, Kind: DecodeMissionSkyTowerBattles, Target: 1, Energy: 2},
	{ID: 9, Kind: DecodeMissionTopFloorOrOneOnOneFinishes, Target: 5, Energy: 2},
	{ID: 10, Kind: DecodeMissionStorePurchases, Target: 15, Energy: 2},
	{ID: 11, Kind: DecodeMissionChampionBlock, Target: 10, Energy: 2},
	{ID: 12, Kind: DecodeMissionTopFloorOrOneOnOneWins, Target: 1, Energy: 2},
	{ID: 13, Kind: DecodeMissionScrollsGained, Target: 50, Energy: 2},
	{ID: 14, Kind: DecodeMissionScrollsSent, Target: 5, Energy: 2},
	{ID: 15, Kind: DecodeMissionEliteScrollsGained, Target: 8, Energy: 2},
	{ID: 16, Kind: DecodeMissionDiamondsGained, Target: 400, Energy: 2},
	{ID: 17, Kind: DecodeMissionVoyages, Target: 4, Energy: 2},
}

// DecodeMissionCounts is one live read of the mission producers.
type DecodeMissionCounts struct {
	StaminaSpent               int64
	DiamondsSpent              int64
	CoinsGained                int64
	NormalCampaignWins         int64
	EliteCampaignWins          int64
	GodsTrailClears            int64
	SkyTowerBattles            int64
	TopFloorOrOneOnOneFinishes int64
	StorePurchases             int64
	ChampionBlock              int64
	TopFloorOrOneOnOneWins     int64
	ScrollsGained              int64
	ScrollsSent                int64
	DiamondsGained             int64
	Voyages                    int64
}

// DecodeMissionOf returns one mission row.
func DecodeMissionOf(id int64) (DecodeMission, bool) {
	for _, mission := range DecodeMissionTable {
		if mission.ID == id {
			return mission, true
		}
	}
	return DecodeMission{}, false
}

// DecodeMissionProgress is one mission's raw count. Missions with no live
// producer report 0.
func DecodeMissionProgress(mission DecodeMission, counts DecodeMissionCounts) int64 {
	switch mission.Kind {
	case DecodeMissionStaminaSpent:
		return counts.StaminaSpent
	case DecodeMissionDiamondsSpent:
		return counts.DiamondsSpent
	case DecodeMissionCoinsGained:
		return counts.CoinsGained
	case DecodeMissionNormalCampaignWins:
		return counts.NormalCampaignWins
	case DecodeMissionEliteCampaignWins:
		return counts.EliteCampaignWins
	case DecodeMissionGodsTrailClears:
		return counts.GodsTrailClears
	case DecodeMissionSkyTowerBattles:
		return counts.SkyTowerBattles
	case DecodeMissionTopFloorOrOneOnOneFinishes:
		return counts.TopFloorOrOneOnOneFinishes
	case DecodeMissionStorePurchases:
		return counts.StorePurchases
	case DecodeMissionChampionBlock:
		return counts.ChampionBlock
	case DecodeMissionTopFloorOrOneOnOneWins:
		return counts.TopFloorOrOneOnOneWins
	case DecodeMissionScrollsGained:
		return counts.ScrollsGained
	case DecodeMissionScrollsSent:
		return counts.ScrollsSent
	case DecodeMissionDiamondsGained:
		return counts.DiamondsGained
	case DecodeMissionVoyages:
		return counts.Voyages
	default:
		return 0
	}
}

// DecodeMissionComplete reports whether the row's target is reached.
func DecodeMissionComplete(mission DecodeMission, counts DecodeMissionCounts) bool {
	return DecodeMissionProgress(mission, counts) >= mission.Target
}

// DecodeMissionDisplayed caps the count the window formats as count/num.
func DecodeMissionDisplayed(mission DecodeMission, counts DecodeMissionCounts) int64 {
	raw := DecodeMissionProgress(mission, counts)
	if raw > mission.Target {
		return mission.Target
	}
	if raw < 0 {
		return 0
	}
	return raw
}

// DecodeEarnedEnergy is the sum of the energy rows of every completed mission.
func DecodeEarnedEnergy(counts DecodeMissionCounts) int64 {
	var earned int64
	for _, mission := range DecodeMissionTable {
		if DecodeMissionComplete(mission, counts) {
			earned += mission.Energy
		}
	}
	return earned
}

// DecodeAvailableEnergy is earned energy minus the decoder draws already spent.
func DecodeAvailableEnergy(counts DecodeMissionCounts, spent int64) int64 {
	available := DecodeEarnedEnergy(counts) - spent
	if available < 0 {
		return 0
	}
	return available
}

// DecodeMissionList is the mission_list the task window renders.
func DecodeMissionList(counts DecodeMissionCounts) []map[string]any {
	list := make([]map[string]any, 0, len(DecodeMissionTable))
	for _, mission := range DecodeMissionTable {
		complete := DecodeMissionComplete(mission, counts)
		list = append(list, map[string]any{
			"mission_id": mission.ID,
			"count":      DecodeMissionDisplayed(mission, counts),
			"is_award":   decodeFlag(complete),
			"is_awarded": decodeFlag(complete),
		})
	}
	return list
}

func decodeFlag(value bool) int64 {
	if value {
		return 1
	}
	return 0
}
