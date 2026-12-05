package petgift

import (
	appevents "gxb.local/backend/v2/internal/application/events"
	"gxb.local/backend/v2/internal/domain/events"
	"gxb.local/backend/v2/internal/foundation/eventpetgift"
)

// Module is event 1057's one entry in the composition root's event module
// list: its client id, the MINIGAME archetype, its details builder, its
// settlement/purge child, the transactional MID 231 arm and the catalogue
// readiness gate (EVENTS_MODULES_EA17_V1 section 2).
func Module(child Child) appevents.Module {
	return appevents.Module{
		ActivityID:          eventpetgift.ActivityID,
		Archetype:           events.ArchetypeMinigame,
		Details:             child,
		Minigame:            child,
		TransactionalClaims: child,
		Catalogue:           child,
	}
}
