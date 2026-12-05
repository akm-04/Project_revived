package smallmonthcard

import (
	appevents "gxb.local/backend/v2/internal/application/events"
	"gxb.local/backend/v2/internal/domain/events"
	d "gxb.local/backend/v2/internal/domain/events/smallmonthcard"
)

// Module is event 1097's one entry in the composition root's module list: the
// MID 229 details, the no-award MID 231 daily claim, the lifecycle child and
// the pinned catalogue gate. MID 1888 watering rides its own dispatcher.
func Module(child *Child) appevents.Module {
	return appevents.Module{
		ActivityID:          d.ActivityID,
		Archetype:           events.ArchetypeMinigame,
		Details:             child,
		Minigame:            child,
		TransactionalClaims: child,
		Catalogue:           child,
	}
}
