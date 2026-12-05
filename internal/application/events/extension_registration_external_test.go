package events_test

import (
	"os"
	"testing"
	"time"

	"gxb.local/backend/v2/internal/adapters/combatresolver"
	"gxb.local/backend/v2/internal/adapters/postgres/contentstore"
	"gxb.local/backend/v2/internal/adapters/postgres/eventstore"
	appcombat "gxb.local/backend/v2/internal/application/combat"
	appevents "gxb.local/backend/v2/internal/application/events"
	"gxb.local/backend/v2/internal/application/events/lvbu"
	"gxb.local/backend/v2/internal/application/events/recharge"
	"gxb.local/backend/v2/internal/application/events/skinconsume"
	"gxb.local/backend/v2/internal/application/events/zhuge"
	cd "gxb.local/backend/v2/internal/domain/combat"
	eventrecharge "gxb.local/backend/v2/internal/foundation/eventrecharge"
	eventskinconsume "gxb.local/backend/v2/internal/foundation/eventskinconsume"
)

// productionEventModules builds the same modules the composition root builds.
func productionEventModules() appevents.Modules {
	modules, err := appevents.NewModules(append(appevents.CoreModules(),
		lvbu.Module(eventstore.Store{}, contentstore.Store{}, nil, &lvbu.Service{}),
		recharge.Module(recharge.Child{ActivityID: eventrecharge.MizhuActivityID}),
		recharge.Module(recharge.Child{ActivityID: eventrecharge.GoddessActivityID}),
		skinconsume.Module(skinconsume.Child{}),
		zhuge.Module(eventstore.Store{}, contentstore.Store{}, zhuge.Service{}),
	)...)
	if err != nil {
		panic(err)
	}
	return modules
}

// TestMain registers the event battle rows then freezes, as composition does.
func TestMain(m *testing.M) {
	if err := productionEventModules().RegisterBattleModes(); err != nil {
		panic(err)
	}
	if err := cd.FreezeModes(combatresolver.RegisteredTransformIDs()); err != nil {
		panic(err)
	}
	os.Exit(m.Run())
}

// TestEventModulesDeclareTheirBattleModes proves EVENT_BATTLE_BRIDGE_V1 B1/B3:
// LVBU and ZHUGE rows reach the domain registry through the module seam with
// their derived source, bench policy and retention intact.
func TestEventModulesDeclareTheirBattleModes(t *testing.T) {
	tournament, found := cd.LookupMode(cd.ModeLvbuTournament)
	if !found {
		t.Fatal("LVBU_TOURNAMENT is not registered")
	}
	if tournament.Source != "event:1083" || !tournament.ClientCapable || !tournament.Bench.OwnerScoped {
		t.Fatalf("LVBU_TOURNAMENT row=%+v", tournament)
	}
	if tournament.Retention == nil || tournament.Retention.ID != "I11A_LVBU_TOURNAMENT_REPORT_RETENTION_V1" || tournament.Retention.Window != 15*24*time.Hour {
		t.Fatalf("LVBU_TOURNAMENT retention=%+v", tournament.Retention)
	}
	enemy, found := cd.LookupMode(cd.ModeZhugeEnemy)
	if !found {
		t.Fatal("ZHUGE_ENEMY is not registered")
	}
	if enemy.Source != "event:1109" || enemy.ClientCapable || !enemy.Bench.Excluded || enemy.Bench.Reason == "" {
		t.Fatalf("ZHUGE_ENEMY row=%+v", enemy)
	}
}

// TestEventBattleModesJoinTheDefaultBenchSet proves the registration feeds the
// operator bench: the owner-scoped LVBU row is sampled, the excluded ZHUGE row
// is not.
func TestEventBattleModesJoinTheDefaultBenchSet(t *testing.T) {
	keys := make(map[cd.ModeKey]bool)
	for _, key := range appcombat.DefaultBenchModeKeys() {
		keys[key] = true
	}
	if !keys[cd.ModeLvbuTournament] {
		t.Fatal("LVBU_TOURNAMENT is missing from the default bench set")
	}
	if keys[cd.ModeZhugeEnemy] {
		t.Fatal("ZHUGE_ENEMY is in the default bench set")
	}
}

// TestDisabledModuleRegistersNoBattleMode proves a disabled module declares its
// compiled shape but admits no row; the frozen registry is never touched.
func TestDisabledModuleRegistersNoBattleMode(t *testing.T) {
	disabled := lvbu.Module(eventstore.Store{}, contentstore.Store{}, nil, &lvbu.Service{})
	disabled.Disabled = true
	modules, err := appevents.NewModules(disabled)
	if err != nil {
		t.Fatal(err)
	}
	if err := modules.RegisterBattleModes(); err != nil {
		t.Fatalf("a disabled module touched the frozen registry: %v", err)
	}
}

// TestExtensionModuleRegistrationUsesCompletedClaimServices builds the same
// seven production modules the composition root builds and proves the one
// validated constructor derives every claim handler from that registry, so no
// second handwritten activity-id list remains.
func TestExtensionModuleRegistrationUsesCompletedClaimServices(t *testing.T) {
	modules, err := appevents.NewModules(append(appevents.CoreModules(),
		lvbu.Module(eventstore.Store{}, contentstore.Store{}, nil, &lvbu.Service{}),
		recharge.Module(recharge.Child{ActivityID: eventrecharge.MizhuActivityID}),
		recharge.Module(recharge.Child{ActivityID: eventrecharge.GoddessActivityID}),
		skinconsume.Module(skinconsume.Child{}),
		zhuge.Module(eventstore.Store{}, contentstore.Store{}, zhuge.Service{}),
	)...)
	if err != nil {
		t.Fatalf("production modules: %v", err)
	}
	if got := modules.MinigameIDs(); len(got) != 5 {
		t.Fatalf("minigame ids = %v, want the five MINIGAME modules", got)
	}
	for _, activityID := range []int64{1008, 1071} {
		if _, served := modules.Served(activityID); !served {
			t.Fatalf("core module %d is not served", activityID)
		}
	}
	service, err := appevents.NewClaimService(appevents.ClaimService{Modules: modules})
	if err != nil {
		t.Fatalf("claim service: %v", err)
	}
	want := map[int64]bool{1083: true, eventrecharge.MizhuActivityID: true, eventrecharge.GoddessActivityID: true, eventskinconsume.ActivityID: true, zhuge.ActivityID: true}
	if len(service.Minigames) != len(want) {
		t.Fatalf("derived claims = %d, want %d", len(service.Minigames), len(want))
	}
	for activityID := range want {
		if service.Minigames[activityID] == nil {
			t.Fatalf("activity %d has no derived claim handler", activityID)
		}
	}
	for activityID := range service.Minigames {
		if !want[activityID] {
			t.Fatalf("unexpected derived claim handler %d", activityID)
		}
	}
	if _, err := appevents.NewClaimService(appevents.ClaimService{Modules: modules, Minigames: service.Minigames}); err == nil {
		t.Fatal("a competing handwritten claim map was accepted")
	}
}
