package events_test

import (
	"testing"

	"gxb.local/backend/v2/internal/adapters/postgres/contentstore"
	"gxb.local/backend/v2/internal/adapters/postgres/eventstore"
	appevents "gxb.local/backend/v2/internal/application/events"
	"gxb.local/backend/v2/internal/application/events/lvbu"
	"gxb.local/backend/v2/internal/application/events/recharge"
	"gxb.local/backend/v2/internal/application/events/skinconsume"
	"gxb.local/backend/v2/internal/application/events/zhuge"
	eventrecharge "gxb.local/backend/v2/internal/foundation/eventrecharge"
	eventskinconsume "gxb.local/backend/v2/internal/foundation/eventskinconsume"
)

// TestExtensionModuleRegistrationUsesCompletedClaimServices builds the same
// seven production modules the composition root builds and proves the one
// validated constructor derives every claim handler from that registry, so no
// second handwritten activity-id list remains.
func TestExtensionModuleRegistrationUsesCompletedClaimServices(t *testing.T) {
	modules, err := appevents.NewModules(append(appevents.CoreModules(),
		lvbu.Module(eventstore.Store{}, contentstore.Store{}, nil, lvbu.Service{}),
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
