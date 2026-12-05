package combat

import (
	"errors"
	"fmt"
	"sort"
	"sync"
	"sync/atomic"
	"time"
)

// ModeKey names one registered combat mode family; it cannot be the Locator
// domain_kind because several modes share one kind with different tuples.
type ModeKey string

const (
	ModeAdventureDefense    ModeKey = "ADVENTURE_DEFENSE"
	ModeAdventureIllusion   ModeKey = "ADVENTURE_ILLUSION"
	ModeAdventurePVP        ModeKey = "ADVENTURE_PVP"
	ModeAdventureCoop       ModeKey = "ADVENTURE_COOP"
	ModeArena               ModeKey = "ARENA"
	ModeArenaPlayoffs       ModeKey = "ARENA_PLAYOFFS"
	ModeArenaFriendFight    ModeKey = "ARENA_FRIEND_FIGHT"
	ModeAwakeningBlood      ModeKey = "AWAKENING_BLOOD"
	ModeCampaign            ModeKey = "CAMPAIGN"
	ModeChampionsLeague     ModeKey = "CHAMPIONS_LEAGUE"
	ModeConquerSchool       ModeKey = "CONQUER_SCHOOL"
	ModeDodgeball           ModeKey = "DODGEBALL"
	ModeEventCentreBoard    ModeKey = "EVENT_CENTRE_BOARD"
	ModeGodsTrial           ModeKey = "GODS_TRIAL"
	ModeGuildCampaign       ModeKey = "GUILD_CAMPAIGN"
	ModeIllusionSolo        ModeKey = "ILLUSION_SOLO"
	ModeIllusionTeam        ModeKey = "ILLUSION_TEAM"
	ModeLvbuTournament      ModeKey = "LVBU_TOURNAMENT"
	ModeMarch               ModeKey = "MARCH"
	ModeMemoirBattle        ModeKey = "MEMOIR_BATTLE"
	ModeMemoirPlayer        ModeKey = "MEMOIR_PLAYER"
	ModeOccultSolo          ModeKey = "OCCULT_SOLO"
	ModeOccultTeam          ModeKey = "OCCULT_TEAM"
	ModeOneOnOne            ModeKey = "ONE_ON_ONE"
	ModePetCampaign         ModeKey = "PET_CAMPAIGN"
	ModePetCampaignPractice ModeKey = "PET_CAMPAIGN_PRACTICE"
	ModeTopFloor            ModeKey = "TOP_FLOOR"
	ModeTopFloorTask        ModeKey = "TOP_FLOOR_TASK"
	ModeWorkplace           ModeKey = "WORKPLACE"
	ModeWorldBoss           ModeKey = "WORLD_BOSS"
	ModeZhugeEnemy          ModeKey = "ZHUGE_ENEMY"
)

// ChoiceChangeRule is a mode's registered answer to a same-stage START whose
// player choices differ from the open attempt's (I8 generation_supersede rule 2).
type ChoiceChangeRule string

const (
	ChoiceReplaysFrozen    ChoiceChangeRule = "REPLAYS_FROZEN"
	ChoiceSupersedes       ChoiceChangeRule = "SUPERSEDES"
	ChoiceRefusedWhileOpen ChoiceChangeRule = "REFUSED_WHILE_OPEN"
)

// ModeSourceBuiltin is the status source of a row from the compiled table. A
// runtime registration names its own source ("event:<activity id>").
const ModeSourceBuiltin = "builtin"

// BenchPolicy is a mode's server-resolver bench admission. Excluded modes stay
// out of the default bench selection and say why in route status.
type BenchPolicy struct {
	Excluded bool   `json:"excluded"`
	Reason   string `json:"reason,omitempty"`
	// OwnerScoped samples the mode through the attempt actor's logical server when the frozen authority scope is an occurrence id (H6).
	OwnerScoped bool `json:"owner_scoped,omitempty"`
}

// ModeRegistration is the frozen tuple an I8-4 mode registers: its Locator
// family, trust profile, choice-change rule, duplicate-terminal answer, resolver
// transform, snapshot producer profile and replay retention (nil = no replay read).
type ModeRegistration struct {
	Key    ModeKey
	Family string
	// DisplayName is the player-facing name the operator page shows.
	DisplayName string
	// Source names where the row came from: ModeSourceBuiltin for the compiled
	// table, "event:<activity id>" for a runtime registration.
	Source string
	// Trust is the mode's legacy/registered profile. A CLIENT_CAPABLE mode
	// builds new attempts with NewAttemptTrust() and keeps this profile as the
	// accepted legacy trust of attempts opened before the flag.
	Trust          TrustProfile
	OnChoiceChange ChoiceChangeRule
	Replay         ReplaySpec
	Transform      string
	Producer       string
	Retention      *Retention
	// Bench is the server-resolver bench admission policy.
	Bench BenchPolicy
	// ServerOnlyReason is non-empty for a mode no player request can ever run
	// (a reconciler stages and resolves it). Such a mode is never CLIENT_CAPABLE
	// and route status prints this reason.
	ServerOnlyReason string
	// ClientCapable marks a mode whose new attempts freeze the client stream and
	// the server-issued trust profile, set per mode only after its route
	// conformance (CLIENT_BATTLE_ROUTE_V3 rulings 1 and 9). Every row defaults
	// false so a live START keeps the legacy policy until a mode is qualified.
	ClientCapable bool
}

// NewAttemptTrust is the trust profile a START of this mode freezes: the
// server-issued profile for a CLIENT_CAPABLE server-resolved mode, else the
// mode's registered profile (CLIENT_BATTLE_ROUTE_V3 ruling 1).
func (m ModeRegistration) NewAttemptTrust() TrustProfile {
	if m.ClientCapable && m.Trust == ServerReport {
		return ServerIssuedClientOrServer
	}
	return m.Trust
}

// AcceptsTrust reports whether an attempt frozen under profile may be replayed
// or settled by this mode: its new-attempt trust and, for a CLIENT_CAPABLE
// mode, the ServerReport trust attempts opened before the flag froze. START
// replay compares the attempt's frozen trust, never the request's new default.
func (m ModeRegistration) AcceptsTrust(profile TrustProfile) bool {
	return profile == m.NewAttemptTrust() || profile == m.Trust
}

// EntropyPolicy is the stream a new attempt of this mode freezes: the client
// generator only for a CLIENT_CAPABLE mode, the legacy counter otherwise
// (CLIENT_BATTLE_ROUTE_V3 ruling 13).
func (m ModeRegistration) EntropyPolicy() string {
	if m.ClientCapable {
		return ClientEntropyPolicyVersion
	}
	return EntropyPolicyVersion
}

// A server-resolved mode replays the frozen START whatever the chosen team; a
// client-attested result supersedes. Dodgeball refuses a changed mark while its
// occurrence is open; memoir battle sends no team choice.
//
// ClientCapable is set only for the CLIENT_BATTLE_ROUTE_V3 modes whose
// section-4 conformance passed: wave 1 (T0075) TOP_FLOOR, TOP_FLOOR_TASK,
// WORKPLACE, MEMOIR_PLAYER, ADVENTURE_PVP; ARENA (T0096 synchronous-issue
// seam); wave 2a (T0089) ONE_ON_ONE, LVBU_TOURNAMENT, EVENT_CENTRE_BOARD;
// wave 2b rooms (T0097) ADVENTURE_COOP, ILLUSION_TEAM, OCCULT_TEAM, whose start
// player is the only request the room lets through; CHAMPIONS_LEAGUE (T0098).
// ZHUGE_ENEMY stays unflagged until its client path is off hold. The stored
// route default stays SERVER.
const reasonServerOnlyTournament = "server-only by design: the tournament scheduler stages and resolves the battle with no requesting device"

var modeRegistrations = []ModeRegistration{
	{Key: ModeAdventureDefense, Family: "ADVENTURE_DEFENSE", DisplayName: "Adventure Defense", Trust: ClientSummaryAttested, OnChoiceChange: ChoiceSupersedes, Replay: ReplaySpec{Response: ReplayOK}, Producer: ProducerProfileID},
	{Key: ModeAdventureIllusion, Family: "ADVENTURE_ILLUSION", DisplayName: "Adventure Illusion", Trust: ClientSummaryAttested, OnChoiceChange: ChoiceSupersedes, Replay: ReplaySpec{Response: ReplayOK}, Producer: ProducerProfileID},
	{Key: ModeAdventurePVP, Family: "ADVENTURE_PVP", DisplayName: "Adventure PVP", Trust: ServerReport, OnChoiceChange: ChoiceReplaysFrozen, Replay: ReplaySpec{Response: ReplayStoredReport}, Transform: "REGION_ARENA_SEASON_AWARDS_V1", Producer: ProducerProfileID, ClientCapable: true},
	{Key: ModeAdventureCoop, Family: "ADVENTURE_ILLUSION", DisplayName: "Adventure Co-op", Trust: ServerReport, OnChoiceChange: ChoiceReplaysFrozen, Replay: ReplaySpec{Response: ReplayStoredReport}, Producer: ProducerProfileID, ClientCapable: true},
	{Key: ModeArena, Family: "ARENA", DisplayName: "Arena", Trust: ServerReport, OnChoiceChange: ChoiceReplaysFrozen, Replay: ReplaySpec{Response: ReplayStoredReport}, Transform: "REGION_ARENA_SEASON_AWARDS_V1", Producer: ProducerProfileID, ClientCapable: true,
		Retention: &Retention{ID: "C5D_ARENA_REPORT_RETENTION_V1", Version: 1, Window: RetentionCeiling}},
	{Key: ModeArenaPlayoffs, Family: "ARENA_PLAYOFFS", DisplayName: "Peak Arena", Trust: ServerReport, OnChoiceChange: ChoiceReplaysFrozen, Replay: ReplaySpec{Response: ReplayStoredReport}, Transform: "REGION_ARENA_PLAYOFFS_AWAKE_V1", Producer: ProducerProfileID, ServerOnlyReason: reasonServerOnlyTournament,
		Retention: &Retention{ID: "I9_ARENA_TOURNAMENT_REPORT_RETENTION_V1", Version: 1, Window: RetentionCeiling}},
	{Key: ModeArenaFriendFight, Family: "FRIEND_FIGHT", DisplayName: "Friend Fight", Trust: ServerReport, OnChoiceChange: ChoiceReplaysFrozen, Replay: ReplaySpec{Response: ReplayStoredReport}, Transform: "REGION_ARENA_PLAYOFFS_AWAKE_V1", Producer: ProducerProfileID, ServerOnlyReason: reasonServerOnlyTournament,
		Retention: &Retention{ID: "I9_ARENA_TOURNAMENT_REPORT_RETENTION_V1", Version: 1, Window: RetentionCeiling}},
	{Key: ModeAwakeningBlood, Family: "AWAKENING_BLOOD", DisplayName: "Awakening Blood", Trust: ClientSummaryAttested, OnChoiceChange: ChoiceSupersedes, Replay: ReplaySpec{Response: ReplayOK}, Producer: ProducerProfileID},
	{Key: ModeCampaign, Family: "CAMPAIGN", DisplayName: "Campaign", Trust: ClientSummaryAttested, OnChoiceChange: ChoiceSupersedes, Replay: ReplaySpec{Response: ReplayOK}, Producer: ProducerProfileID},
	{Key: ModeChampionsLeague, Family: "ACADEMY_LEAGUE", DisplayName: "Champions League", Trust: ServerReport, OnChoiceChange: ChoiceReplaysFrozen, Replay: ReplaySpec{Response: ReplayStoredReport}, Producer: ProducerProfileID, ClientCapable: true,
		Retention: &Retention{ID: "C5F_LEAGUE_REPORT_RETENTION_V1", Version: 1, Window: 5 * 24 * time.Hour}},
	{Key: ModeConquerSchool, Family: "CONQUER_SCHOOL", DisplayName: "Conquer School", Trust: ClientSummaryAttested, OnChoiceChange: ChoiceSupersedes, Replay: ReplaySpec{Response: ReplayOK}, Producer: ProducerProfileID},
	{Key: ModeDodgeball, Family: "dodgeball", DisplayName: "Dodgeball", Trust: ServerEntropyClientDerived, OnChoiceChange: ChoiceRefusedWhileOpen, Replay: ReplaySpec{Response: ReplayFightExist, ErrorCode: FightExistCode}},
	{Key: ModeEventCentreBoard, Family: "EVENT_CENTRE_BOARD", DisplayName: "Event Centre Board", Trust: ServerReport, OnChoiceChange: ChoiceReplaysFrozen, Replay: ReplaySpec{Response: ReplayStoredReport}, Producer: ProducerProfileID, ClientCapable: true},
	{Key: ModeGodsTrial, Family: "godstrial", DisplayName: "God's Trial", Trust: ClientSummaryAttested, OnChoiceChange: ChoiceSupersedes, Replay: ReplaySpec{Response: ReplayFightExist, ErrorCode: FightExistCode}, Producer: ProducerProfileID},
	{Key: ModeGuildCampaign, Family: "GUILD_CAMPAIGN", DisplayName: "Guild Campaign", Trust: ClientSummaryAttested, OnChoiceChange: ChoiceSupersedes, Replay: ReplaySpec{Response: ReplayOK}, Producer: ProducerProfileID},
	{Key: ModeIllusionSolo, Family: "ILLUSION", DisplayName: "Illusion", Trust: ClientSummaryAttested, OnChoiceChange: ChoiceSupersedes, Replay: ReplaySpec{Response: ReplayOK}, Producer: ProducerProfileID},
	{Key: ModeIllusionTeam, Family: "ILLUSION", DisplayName: "Illusion Team", Trust: ServerReport, OnChoiceChange: ChoiceReplaysFrozen, Replay: ReplaySpec{Response: ReplayStoredReport}, Producer: ProducerProfileID, ClientCapable: true},
	{Key: ModeLvbuTournament, Family: "LVBU_TOURNAMENT", DisplayName: "Lvbu Tournament", Trust: ServerReport, OnChoiceChange: ChoiceReplaysFrozen, Replay: ReplaySpec{Response: ReplayStoredReport}, Transform: "LVBU_TOURNAMENT_TEMPLATE_V1", Producer: ProducerProfileID, ClientCapable: true,
		Bench:     BenchPolicy{OwnerScoped: true},
		Retention: &Retention{ID: "I11A_LVBU_TOURNAMENT_REPORT_RETENTION_V1", Version: 1, Window: 15 * 24 * time.Hour, Ceiling: 15 * 24 * time.Hour}},
	{Key: ModeMarch, Family: "CHAMPION_MARCH", DisplayName: "Champion March", Trust: ClientFullReportAttested, OnChoiceChange: ChoiceRefusedWhileOpen, Replay: ReplaySpec{Response: ReplayFightExist, ErrorCode: FightExistCode}, Producer: ProducerProfileID},
	{Key: ModeMemoirBattle, Family: "MEMOIR", DisplayName: "Memoir Battle", Trust: ClientFullReportAttested, OnChoiceChange: ChoiceReplaysFrozen, Replay: ReplaySpec{Response: ReplayFightExist, ErrorCode: FightExistCode}, Transform: "MEMOIR_CARRY_V1", Producer: ProducerProfileID},
	{Key: ModeMemoirPlayer, Family: "MEMOIR", DisplayName: "Memoir", Trust: ServerReport, OnChoiceChange: ChoiceReplaysFrozen, Replay: ReplaySpec{Response: ReplayStoredReport}, Transform: "MEMOIR_CARRY_V1", Producer: ProducerProfileID, ClientCapable: true},
	{Key: ModeOccultSolo, Family: "OCCULT", DisplayName: "Occult", Trust: ClientSummaryAttested, OnChoiceChange: ChoiceSupersedes, Replay: ReplaySpec{Response: ReplayOK}, Producer: ProducerProfileID},
	{Key: ModeOccultTeam, Family: "OCCULT", DisplayName: "Occult Team", Trust: ServerReport, OnChoiceChange: ChoiceReplaysFrozen, Replay: ReplaySpec{Response: ReplayStoredReport}, Transform: "MEMOIR_CARRY_V1", Producer: ProducerProfileID, ClientCapable: true},
	{Key: ModeOneOnOne, Family: "ONE_ON_ONE", DisplayName: "One-on-One", Trust: ServerReport, OnChoiceChange: ChoiceReplaysFrozen, Replay: ReplaySpec{Response: ReplayStoredReport}, Transform: "SUPER_ARENA_ROUND_V1", Producer: ProducerProfileID, ClientCapable: true,
		Retention: &Retention{ID: "C5C_ONE_ON_ONE_REPORT_RETENTION_V1", Version: 1, Window: RetentionCeiling}},
	{Key: ModePetCampaign, Family: "petcampaign", DisplayName: "Pet Campaign", Trust: ClientSummaryAttested, OnChoiceChange: ChoiceSupersedes, Replay: ReplaySpec{Response: ReplayOK}, Producer: ProducerProfileID},
	{Key: ModePetCampaignPractice, Family: "petcampaign-practice", DisplayName: "Pet Campaign Practice", Trust: PracticeNoValue, OnChoiceChange: ChoiceSupersedes, Replay: ReplaySpec{Response: ReplayOK}, Producer: ProducerProfileID},
	{Key: ModeTopFloor, Family: "TOP_FLOOR", DisplayName: "Top Floor", Trust: ServerReport, OnChoiceChange: ChoiceReplaysFrozen, Replay: ReplaySpec{Response: ReplayStoredReport}, Producer: ProducerProfileID, ClientCapable: true,
		Retention: &Retention{ID: "C5B_TOP_FLOOR_REPORT_RETENTION_V1", Version: 1, Window: RetentionCeiling}},
	{Key: ModeTopFloorTask, Family: "TOP_FLOOR_TASK", DisplayName: "Top Floor Task", Trust: ServerReport, OnChoiceChange: ChoiceReplaysFrozen, Replay: ReplaySpec{Response: ReplayStoredReport}, Transform: "TOP_FLOOR_TASK_V1", Producer: ProducerProfileID, ClientCapable: true,
		Retention: &Retention{ID: "C5B_TOP_FLOOR_REPORT_RETENTION_V1", Version: 1, Window: RetentionCeiling}},
	{Key: ModeWorkplace, Family: "WORKPLACE_JOB_RIVAL", DisplayName: "Workplace", Trust: ServerReport, OnChoiceChange: ChoiceReplaysFrozen, Replay: ReplaySpec{Response: ReplayStoredReport}, Producer: ProducerProfileID, ClientCapable: true},
	{Key: ModeWorldBoss, Family: "WORLD_BOSS", DisplayName: "World Boss", Trust: ClientSummaryAttested, OnChoiceChange: ChoiceSupersedes, Replay: ReplaySpec{Response: ReplayOK}, Producer: ProducerProfileID},
	{Key: ModeZhugeEnemy, Family: "ZHUGE_ENEMY", DisplayName: "KongMing's Forest", Trust: ServerReport, OnChoiceChange: ChoiceReplaysFrozen, Replay: ReplaySpec{Response: ReplayStoredReport}, Transform: "ZHUGE_TEAM_TEMPLATE_V1", Producer: ProducerProfileID,
		Bench: BenchPolicy{Excluded: true, OwnerScoped: true, Reason: "held back until the 1109 forest is off hold"}},
}

// The registry has two sources: the compiled table above and runtime rows an
// event family registers during composition (EVENT_BATTLE_BRIDGE_V1 B1). Both
// are validated together when composition freezes the registry; after that the
// map is immutable and every lookup reads it without a lock.
var (
	modeRegistryMutex sync.Mutex
	modeRegistryRows  []ModeRegistration
	modes             atomic.Pointer[map[ModeKey]ModeRegistration]
	modesFrozen       atomic.Bool
)

func init() {
	// Built-in rows are validated here so a broken compiled table panics before
	// serving; the transform set is only known to the composition root, so the
	// transform check runs again at FreezeModes.
	if err := validateModeRegistrations(modeRegistrations, nil); err != nil {
		panic(err)
	}
	for index := range modeRegistrations {
		modeRegistrations[index].Source = ModeSourceBuiltin
	}
	modeRegistryRows = append([]ModeRegistration(nil), modeRegistrations...)
	builtin := modeIndex(modeRegistrations)
	modes.Store(&builtin)
}

// RegisterModes admits runtime rows before composition freezes the registry.
// A row's Source names where it came from ("event:<activity id>"); the built-in
// table keeps ModeSourceBuiltin. Validation happens once, at FreezeModes.
func RegisterModes(rows ...ModeRegistration) error {
	modeRegistryMutex.Lock()
	defer modeRegistryMutex.Unlock()
	if modesFrozen.Load() {
		return errors.New("combat: mode registry is frozen; register modes before FreezeModes")
	}
	modeRegistryRows = append(modeRegistryRows, rows...)
	return nil
}

// FreezeModes validates the built-in and registered rows together and makes the
// combined map immutable. transforms is the resolver's embedded transform id set
// ("" is always allowed), passed in so this package does not import the adapter.
func FreezeModes(transforms map[string]bool) error {
	modeRegistryMutex.Lock()
	defer modeRegistryMutex.Unlock()
	if modesFrozen.Load() {
		return errors.New("combat: mode registry is already frozen")
	}
	rows := make([]ModeRegistration, 0, len(modeRegistryRows))
	rows = append(rows, modeRegistrations...)
	for _, registration := range modeRegistryRows[len(modeRegistrations):] {
		if registration.Source == "" {
			return fmt.Errorf("combat: registered mode %s names no source", registration.Key)
		}
		if registration.Source == ModeSourceBuiltin {
			return fmt.Errorf("combat: registered mode %s claims the builtin source", registration.Key)
		}
		rows = append(rows, registration)
	}
	if err := validateModeRegistrations(rows, transforms); err != nil {
		return err
	}
	combined := modeIndex(rows)
	modes.Store(&combined)
	modeRegistryRows = rows
	modesFrozen.Store(true)
	return nil
}

func modeIndex(rows []ModeRegistration) map[ModeKey]ModeRegistration {
	index := make(map[ModeKey]ModeRegistration, len(rows))
	for _, registration := range rows {
		index[registration.Key] = registration
	}
	return index
}

// registryIndex answers the lookup map: the built-in rows until composition
// freezes, then built-in plus registered rows. Registered rows are never visible
// half-built, and a binary that registers nothing needs no freeze.
func registryIndex() map[ModeKey]ModeRegistration {
	return *modes.Load()
}

// validateModeRegistrations refuses a table that could never be looked up
// safely; it is split out so a test can copy and corrupt the live table. A nil
// transforms set skips the resolver-transform check (used by package init).
func validateModeRegistrations(rows []ModeRegistration, transformSets ...map[string]bool) error {
	var transforms map[string]bool
	if len(transformSets) > 0 {
		transforms = transformSets[0]
	}
	seen := make(map[ModeKey]bool, len(rows))
	for _, registration := range rows {
		if registration.Key == "" || seen[registration.Key] {
			return fmt.Errorf("combat: duplicate or empty mode key %q", registration.Key)
		}
		seen[registration.Key] = true
		if registration.Family == "" {
			return fmt.Errorf("combat: mode %s names no family", registration.Key)
		}
		if registration.DisplayName == "" {
			return fmt.Errorf("combat: mode %s names no display name", registration.Key)
		}
		if transforms != nil && registration.Transform != "" && !transforms[registration.Transform] {
			return fmt.Errorf("combat: mode %s names a transform the resolver does not embed %q", registration.Key, registration.Transform)
		}
		if registration.ServerOnlyReason != "" && registration.ClientCapable {
			return fmt.Errorf("combat: server-only mode %s cannot be CLIENT_CAPABLE", registration.Key)
		}
		if !registration.Trust.Registered() {
			return fmt.Errorf("combat: mode %s names an unregistered trust profile", registration.Key)
		}
		if registration.OnChoiceChange != ChoiceReplaysFrozen && registration.OnChoiceChange != ChoiceSupersedes && registration.OnChoiceChange != ChoiceRefusedWhileOpen {
			return fmt.Errorf("combat: mode %s names an unregistered choice-change rule %q", registration.Key, registration.OnChoiceChange)
		}
		if registration.Trust.ServerResolution() && registration.OnChoiceChange != ChoiceReplaysFrozen {
			return fmt.Errorf("combat: server-resolution mode %s must replay the frozen START on a choice change", registration.Key)
		}
		if registration.ClientCapable && registration.Trust != ServerReport {
			return fmt.Errorf("combat: client-capable mode %s must register the server-report trust", registration.Key)
		}
		if registration.Trust == ServerIssuedClientOrServer && !registration.ClientCapable {
			return fmt.Errorf("combat: mode %s registers the server-issued trust without CLIENT_CAPABLE", registration.Key)
		}
		if !registration.NewAttemptTrust().Registered() {
			return fmt.Errorf("combat: mode %s names an unregistered new-attempt trust profile", registration.Key)
		}
		if registration.Trust == ClientSummaryAttested && registration.OnChoiceChange != ChoiceSupersedes {
			return fmt.Errorf("combat: client-attested mode %s must supersede on a choice change", registration.Key)
		}
		if registration.Producer != ProducerProfileID && registration.Producer != "" {
			return fmt.Errorf("combat: mode %s names an unregistered producer profile %q", registration.Key, registration.Producer)
		}
		if registration.Retention != nil && !registration.Retention.Valid() {
			return fmt.Errorf("combat: mode %s names an invalid retention", registration.Key)
		}
	}
	return nil
}

// LookupMode returns the registered tuple for key.
func LookupMode(key ModeKey) (ModeRegistration, bool) {
	index := registryIndex()
	if index == nil {
		return ModeRegistration{}, false
	}
	registration, ok := index[key]
	return registration, ok
}

// ModeClientCapable reports the CLIENT_BATTLE_ROUTE_V3 ruling 9 flag. Every
// mode starts false; a mode joins the client route only after its conformance.
func ModeClientCapable(key ModeKey) bool {
	registration, ok := LookupMode(key)
	return ok && registration.ClientCapable
}

// RegisteredModeKeys lists every registered mode key in ascending order.
func RegisteredModeKeys() []ModeKey {
	index := registryIndex()
	keys := make([]ModeKey, 0, len(index))
	for key := range index {
		keys = append(keys, key)
	}
	sort.Slice(keys, func(left, right int) bool { return keys[left] < keys[right] })
	return keys
}

// MustMode is LookupMode for callers that own a statically registered mode.
func MustMode(key ModeKey) ModeRegistration {
	registration, ok := LookupMode(key)
	if !ok {
		panic("combat: unregistered mode " + string(key))
	}
	return registration
}
