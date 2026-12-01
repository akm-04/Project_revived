package combat

// Player-facing names of the registered modes. Before CLIENT_BATTLE_ROUTE_V3's
// operator switch existed only the mode keys were shown; an operator choosing a
// battle route needs the name the player sees. The names follow the client's own
// window files (TopFloor, PeakArena, ChampionsLeague, OccultCampaign,
// WorldBoss, March, ...); ZHUGE_ENEMY keeps the client's own activity name from
// I11A_EVENT_ZHUGE_V1. One table, so the CLI, the GUI and their tests agree.
var modeDisplayNames = map[ModeKey]string{
	ModeAdventureDefense:    "Adventure Defense",
	ModeAdventureIllusion:   "Adventure Illusion",
	ModeAdventurePVP:        "Adventure PVP",
	ModeAdventureCoop:       "Adventure Co-op",
	ModeArena:               "Arena",
	ModeArenaPlayoffs:       "Peak Arena",
	ModeArenaFriendFight:    "Friend Fight",
	ModeAwakeningBlood:      "Awakening Blood",
	ModeCampaign:            "Campaign",
	ModeChampionsLeague:     "Champions League",
	ModeConquerSchool:       "Conquer School",
	ModeDodgeball:           "Dodgeball",
	ModeEventCentreBoard:    "Event Centre Board",
	ModeGodsTrial:           "God's Trial",
	ModeGuildCampaign:       "Guild Campaign",
	ModeIllusionSolo:        "Illusion",
	ModeIllusionTeam:        "Illusion Team",
	ModeLvbuTournament:      "Lvbu Tournament",
	ModeMarch:               "Champion March",
	ModeMemoirBattle:        "Memoir Battle",
	ModeMemoirPlayer:        "Memoir",
	ModeOccultSolo:          "Occult",
	ModeOccultTeam:          "Occult Team",
	ModeOneOnOne:            "One-on-One",
	ModePetCampaign:         "Pet Campaign",
	ModePetCampaignPractice: "Pet Campaign Practice",
	ModeTopFloor:            "Top Floor",
	ModeTopFloorTask:        "Top Floor Task",
	ModeWorkplace:           "Workplace",
	ModeWorldBoss:           "World Boss",
	ModeZhugeEnemy:          "KongMing's Forest",
}

// Simulation classes of a mode whose battle is either simulated by the server
// or already simulated on the player's device.
const (
	SimulationServer       = "SERVER"
	SimulationClientAlways = "CLIENT_ALWAYS"
)

// ModeDisplayName is the player-facing name; an unregistered key answers its
// own key so a caller never prints an empty cell.
func ModeDisplayName(key ModeKey) string {
	if name, found := modeDisplayNames[key]; found {
		return name
	}
	return string(key)
}

// Simulation answers who runs this mode's battle: SERVER for a server-resolved
// trust, CLIENT_ALWAYS for every trust the player's device already simulates.
func (m ModeRegistration) Simulation() string {
	if m.Trust.ServerResolution() {
		return SimulationServer
	}
	return SimulationClientAlways
}
