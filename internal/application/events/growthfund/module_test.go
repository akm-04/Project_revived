package growthfund

import (
	"testing"

	appevents "gxb.local/backend/v2/internal/application/events"
	"gxb.local/backend/v2/internal/domain/events"
	d "gxb.local/backend/v2/internal/domain/events/growthfund"
)

func TestModuleRegistration(t *testing.T) {
	child := &Child{}
	module := Module(child)
	if module.ActivityID != d.ActivityID || module.Archetype != events.ArchetypeMinigame {
		t.Fatalf("module = %+v", module)
	}
	if module.Details != child || module.Minigame != child || module.TransactionalClaims != child || module.Catalogue != child {
		t.Fatal("module capabilities are not the child")
	}
	modules, err := appevents.NewModules(module)
	if err != nil {
		t.Fatal(err)
	}
	if modules.Catalogue(d.ActivityID) == nil {
		t.Fatal("catalogue capability missing")
	}
}
