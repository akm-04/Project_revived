package flipgift

import (
	appevents "gxb.local/backend/v2/internal/application/events"
	"gxb.local/backend/v2/internal/domain/events"
)

// Module is one gift event's EA-17 registration: MID 229 details, the lifecycle
// child, the MID 231 cat claim, the pinned-catalogue gate and the settlement
// and purge arm.
func Module(child *Child) appevents.Module {
	return appevents.Module{
		ActivityID:          child.ActivityID,
		Archetype:           events.ArchetypeMinigame,
		Details:             child,
		Minigame:            child,
		TransactionalClaims: child,
		Catalogue:           child,
	}
}
