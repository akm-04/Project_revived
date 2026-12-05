package moonwheel

import (
	"testing"

	appevents "gxb.local/backend/v2/internal/application/events"
	"gxb.local/backend/v2/internal/domain/events"
	"gxb.local/backend/v2/internal/foundation/eventmoonwheel"
)

func TestModuleRegistration(t *testing.T) {
	child := &Child{}
	module := Module(child)
	if module.ActivityID != eventmoonwheel.ActivityID || module.Archetype != events.ArchetypeMinigame {
		t.Fatalf("module = %+v", module)
	}
	if module.Details != child || module.Minigame != child || module.TransactionalClaims != child || module.Catalogue != child {
		t.Fatalf("module capabilities are not the child")
	}
	modules, err := appevents.NewModules(module)
	if err != nil {
		t.Fatal(err)
	}
	if modules.Catalogue(eventmoonwheel.ActivityID) == nil {
		t.Fatal("catalogue capability missing")
	}
}
