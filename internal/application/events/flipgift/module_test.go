package flipgift

import (
	"testing"

	appevents "gxb.local/backend/v2/internal/application/events"
	"gxb.local/backend/v2/internal/domain/events"
	d "gxb.local/backend/v2/internal/domain/events/flipgift"
)

func TestModuleRegistration(t *testing.T) {
	for _, activityID := range []int64{d.ConsumeGiftActivityID, d.ChargeGiftActivityID} {
		child := &Child{ActivityID: activityID}
		module := Module(child)
		if module.ActivityID != activityID || module.Archetype != events.ArchetypeMinigame {
			t.Fatalf("module = %+v", module)
		}
		if module.Details != child || module.Minigame != child || module.TransactionalClaims != child || module.Catalogue != child {
			t.Fatalf("activity %d capabilities are not the child", activityID)
		}
		modules, err := appevents.NewModules(module)
		if err != nil {
			t.Fatal(err)
		}
		if modules.Catalogue(activityID) == nil || modules.Minigame(activityID) == nil {
			t.Fatalf("activity %d capabilities missing", activityID)
		}
	}
}
