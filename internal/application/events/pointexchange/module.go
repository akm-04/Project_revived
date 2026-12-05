package pointexchange

import (
	appevents "gxb.local/backend/v2/internal/application/events"
	"gxb.local/backend/v2/internal/domain/events"
	d "gxb.local/backend/v2/internal/domain/events/pointexchange"
)

// Module is event 1018's one entry in the composition root's module list: the
// MID 229 details, the transactional MID 231 exchange, the lifecycle child and
// the pinned gift catalogue gate (EVENTS_MODULES_EA17_V1 section 2).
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
