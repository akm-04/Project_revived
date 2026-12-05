package combat

import (
	"testing"
	"time"
)

func TestModeRegistryRows(t *testing.T) {
	keys := []ModeKey{
		ModeAdventureDefense, ModeAdventureIllusion, ModeAdventurePVP, ModeAdventureCoop,
		ModeArena, ModeArenaPlayoffs, ModeArenaFriendFight,
		ModeAwakeningBlood, ModeCampaign, ModeChampionsLeague, ModeConquerSchool, ModeDodgeball,
		ModeEventCentreBoard, ModeGodsTrial, ModeGuildCampaign, ModeIllusionSolo, ModeIllusionTeam,
		ModeLvbuTournament, ModeMarch, ModeMemoirBattle, ModeMemoirPlayer, ModeOccultSolo, ModeOccultTeam, ModeOneOnOne,
		ModePetCampaign, ModePetCampaignPractice, ModeTopFloor, ModeTopFloorTask, ModeWorkplace, ModeWorldBoss,
		ModeZhugeEnemy,
	}
	if len(modeRegistrations) != len(keys) {
		t.Fatalf("registry has %d rows, want %d", len(modeRegistrations), len(keys))
	}
	seen := map[ModeKey]bool{}
	for _, registration := range modeRegistrations {
		if registration.Key == "" || seen[registration.Key] {
			t.Fatalf("duplicate or empty key %q", registration.Key)
		}
		if !registration.Trust.Registered() {
			t.Fatalf("%s names an unregistered trust profile", registration.Key)
		}
		if registration.Producer != ProducerProfileID && registration.Producer != "" {
			t.Fatalf("%s names an unregistered producer %q", registration.Key, registration.Producer)
		}
		seen[registration.Key] = true
	}
	for _, key := range keys {
		if !seen[key] {
			t.Fatalf("key %q is not registered", key)
		}
	}
	retentions := map[ModeKey]struct {
		id     string
		window time.Duration
	}{
		ModeArena:            {"C5D_ARENA_REPORT_RETENTION_V1", RetentionCeiling},
		ModeArenaPlayoffs:    {"I9_ARENA_TOURNAMENT_REPORT_RETENTION_V1", RetentionCeiling},
		ModeArenaFriendFight: {"I9_ARENA_TOURNAMENT_REPORT_RETENTION_V1", RetentionCeiling},
		ModeChampionsLeague:  {"C5F_LEAGUE_REPORT_RETENTION_V1", 5 * 24 * time.Hour},
		ModeLvbuTournament:   {"I11A_LVBU_TOURNAMENT_REPORT_RETENTION_V1", 15 * 24 * time.Hour},
		ModeOneOnOne:         {"C5C_ONE_ON_ONE_REPORT_RETENTION_V1", RetentionCeiling},
		ModeTopFloor:         {"C5B_TOP_FLOOR_REPORT_RETENTION_V1", RetentionCeiling},
		ModeTopFloorTask:     {"C5B_TOP_FLOOR_REPORT_RETENTION_V1", RetentionCeiling},
	}
	for key, want := range retentions {
		registration, ok := LookupMode(key)
		if !ok || registration.Retention == nil || registration.Retention.ID != want.id || registration.Retention.Window != want.window {
			t.Fatalf("%s retention = %+v", key, registration.Retention)
		}
	}
	for _, registration := range modeRegistrations {
		if _, replayed := retentions[registration.Key]; replayed == (registration.Retention == nil) {
			t.Fatalf("%s retention presence is wrong", registration.Key)
		}
	}
}

func TestModeChoiceChangeRules(t *testing.T) {
	for _, registration := range modeRegistrations {
		switch registration.Trust {
		case ServerReport:
			if registration.OnChoiceChange != ChoiceReplaysFrozen {
				t.Fatalf("%s: server-report mode does not replay the frozen START on a choice change", registration.Key)
			}
		case ClientSummaryAttested:
			if registration.OnChoiceChange != ChoiceSupersedes {
				t.Fatalf("%s: client-attested mode does not supersede on a choice change", registration.Key)
			}
		}
		switch registration.OnChoiceChange {
		case ChoiceReplaysFrozen, ChoiceSupersedes, ChoiceRefusedWhileOpen:
		default:
			t.Fatalf("%s does not state a choice-change rule", registration.Key)
		}
	}
}

func TestModeRegistrationGuards(t *testing.T) {
	duplicate := append([]ModeRegistration{}, modeRegistrations...)
	duplicate = append(duplicate, modeRegistrations[0])
	if err := validateModeRegistrations(duplicate); err == nil {
		t.Fatal("duplicate key accepted")
	}
	unregistered := ModeRegistration{Key: "FIXTURE_MODE", Family: "FIXTURE", Trust: TrustProfile{"NO_SUCH_PROFILE_V1", 1}, Replay: ReplaySpec{Response: ReplayOK}, Producer: ProducerProfileID}
	if err := validateModeRegistrations([]ModeRegistration{unregistered}); err == nil {
		t.Fatal("unregistered trust profile accepted")
	}
	badProducer := modeRegistrations[0]
	badProducer.Key = ModeKey("FIXTURE_MODE")
	badProducer.Producer = "NO_SUCH_PRODUCER_V1"
	if err := validateModeRegistrations([]ModeRegistration{badProducer}); err == nil {
		t.Fatal("unregistered producer accepted")
	}
	serverSupersede := MustMode(ModeArena)
	serverSupersede.Key = ModeKey("FIXTURE_MODE")
	serverSupersede.OnChoiceChange = ChoiceSupersedes
	if err := validateModeRegistrations([]ModeRegistration{serverSupersede}); err == nil {
		t.Fatal("server-report mode accepted a supersede on a choice change")
	}
	clientReplay := MustMode(ModeCampaign)
	clientReplay.Key = ModeKey("FIXTURE_MODE")
	clientReplay.OnChoiceChange = ChoiceReplaysFrozen
	if err := validateModeRegistrations([]ModeRegistration{clientReplay}); err == nil {
		t.Fatal("client-attested mode accepted a replay on a choice change")
	}
	unstated := MustMode(ModeCampaign)
	unstated.Key = ModeKey("FIXTURE_MODE")
	unstated.OnChoiceChange = ""
	if err := validateModeRegistrations([]ModeRegistration{unstated}); err == nil {
		t.Fatal("mode without a choice-change rule accepted")
	}
	unknown := MustMode(ModeCampaign)
	unknown.Key = ModeKey("FIXTURE_MODE")
	unknown.OnChoiceChange = ChoiceChangeRule("NO_SUCH_RULE")
	if err := validateModeRegistrations([]ModeRegistration{unknown}); err == nil {
		t.Fatal("unknown choice-change rule accepted")
	}
	refusedPractice := MustMode(ModePetCampaignPractice)
	refusedPractice.Key = ModeKey("FIXTURE_MODE")
	refusedPractice.OnChoiceChange = ChoiceRefusedWhileOpen
	if err := validateModeRegistrations([]ModeRegistration{refusedPractice}); err != nil {
		t.Fatalf("an unpinned profile may name the refusal rule: %v", err)
	}
	refusedServer := MustMode(ModeArena)
	refusedServer.Key = ModeKey("FIXTURE_MODE")
	refusedServer.OnChoiceChange = ChoiceRefusedWhileOpen
	if err := validateModeRegistrations([]ModeRegistration{refusedServer}); err == nil {
		t.Fatal("server-report mode accepted the refusal rule")
	}
	refusedClient := MustMode(ModeCampaign)
	refusedClient.Key = ModeKey("FIXTURE_MODE")
	refusedClient.OnChoiceChange = ChoiceRefusedWhileOpen
	if err := validateModeRegistrations([]ModeRegistration{refusedClient}); err == nil {
		t.Fatal("client-attested mode accepted the refusal rule")
	}
	if _, ok := LookupMode("NO_SUCH_MODE"); ok {
		t.Fatal("unknown mode looked up")
	}
	defer func() {
		if recover() == nil {
			t.Fatal("MustMode accepted an unknown mode")
		}
	}()
	MustMode("NO_SUCH_MODE")
}

func TestRegisterModesAfterFreezeRefused(t *testing.T) {
	row := MustMode(ModeCampaign)
	row.Key = ModeKey("EVT_9999_AFTER_FREEZE")
	row.Family = "EVT_9999_AFTER_FREEZE"
	row.DisplayName = "After Freeze"
	row.Source = "event:9999"
	if err := RegisterModes(row); err == nil {
		t.Fatal("registration after freeze was accepted")
	}
	if _, found := LookupMode(row.Key); found {
		t.Fatal("a refused registration entered the frozen registry")
	}
	if err := FreezeModes(nil); err == nil {
		t.Fatal("a second freeze was accepted")
	}
}

func TestFreezeValidationCoversBothSources(t *testing.T) {
	transforms := map[string]bool{}
	for _, row := range modeRegistrations {
		if row.Transform != "" {
			transforms[row.Transform] = true
		}
	}
	registered := MustMode(ModeCampaign)
	registered.Key = ModeKey("EVT_9999_VALIDATION")
	registered.Family = "EVT_9999_VALIDATION"
	registered.DisplayName = "Validation Fixture"
	registered.Source = "event:9999"
	if err := validateModeRegistrations(append([]ModeRegistration{}, modeRegistrations...), transforms); err != nil {
		t.Fatalf("the live table must validate with the resolver transform set: %v", err)
	}

	duplicate := registered
	duplicate.Key = modeRegistrations[0].Key
	if err := validateModeRegistrations(append(append([]ModeRegistration{}, modeRegistrations...), duplicate), transforms); err == nil {
		t.Fatal("a registered row duplicating a built-in key was accepted")
	}

	unknownTransform := registered
	unknownTransform.Transform = "NO_SUCH_TRANSFORM_V1"
	if err := validateModeRegistrations([]ModeRegistration{unknownTransform}, transforms); err == nil {
		t.Fatal("a transform the resolver does not embed was accepted")
	}

	missingName := registered
	missingName.DisplayName = ""
	if err := validateModeRegistrations([]ModeRegistration{missingName}, transforms); err == nil {
		t.Fatal("a row without a display name was accepted")
	}

	missingFamily := registered
	missingFamily.Family = ""
	if err := validateModeRegistrations([]ModeRegistration{missingFamily}, transforms); err == nil {
		t.Fatal("a row without a family was accepted")
	}

	serverOnlyCapable := registered
	serverOnlyCapable.ServerOnlyReason = "server-only fixture"
	serverOnlyCapable.ClientCapable = true
	if err := validateModeRegistrations([]ModeRegistration{serverOnlyCapable}, transforms); err == nil {
		t.Fatal("a server-only row was accepted as CLIENT_CAPABLE")
	}

	if err := validateModeRegistrations([]ModeRegistration{registered}, transforms); err != nil {
		t.Fatalf("a valid registered row was refused: %v", err)
	}
}

func TestZhugeBenchExclusionComesFromTheRegistration(t *testing.T) {
	row := MustMode(ModeZhugeEnemy)
	if !row.Bench.Excluded || row.Bench.Reason == "" {
		t.Fatalf("ZHUGE_ENEMY bench policy=%+v", row.Bench)
	}
	if !row.Trust.ServerResolution() {
		t.Fatal("the bench exclusion fixture is no longer server-resolved")
	}
}
