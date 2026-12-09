package monthcard

import (
	appevents "gxb.local/backend/v2/internal/application/events"
	"gxb.local/backend/v2/internal/domain/events"
	d "gxb.local/backend/v2/internal/domain/events/monthcard"
)

// Module is event 1173's one entry in the composition root's module list: the
// MID 229 details, the no-award MID 231 gift claim, the lifecycle child and the
// pinned gift catalogue gate.
func Module(child Child) appevents.Module {
	return appevents.Module{
		ActivityID:          d.ActivityID,
		Archetype:           events.ArchetypeMinigame,
		Details:             child,
		Minigame:            child,
		TransactionalClaims: child,
		Catalogue:           child,
	}
}
