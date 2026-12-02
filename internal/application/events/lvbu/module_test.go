package lvbu

import (
	"testing"

	appevents "gxb.local/backend/v2/internal/application/events"
	"gxb.local/backend/v2/internal/domain/events"
	d "gxb.local/backend/v2/internal/domain/events/lvbu"
)

// TestModuleOwnsEvent1083 is EA-17 section 2: the child exports one value with
// its id, details builder and settler, so the composition root lists it once.
func TestModuleOwnsEvent1083(t *testing.T) {
	module := Module(nil, nil, nil, nil)
	if module.ActivityID != d.ActivityID || module.Archetype != events.ArchetypeMinigame {
		t.Fatalf("module = %+v", module)
	}
	if module.Details == nil || module.Minigame == nil {
		t.Fatalf("module must carry its details builder and child: %+v", module)
	}
	modules, err := appevents.NewModules(append(appevents.CoreModules(), module)...)
	if err != nil {
		t.Fatal(err)
	}
	if archetype, served := modules.Served(d.ActivityID); !served || archetype != events.ArchetypeMinigame {
		t.Fatalf("Served(1083) = %s %v", archetype, served)
	}
	if modules.Details(d.ActivityID) == nil || modules.Minigame(d.ActivityID) == nil {
		t.Fatal("the module must own 1083's details builder and child")
	}
}
