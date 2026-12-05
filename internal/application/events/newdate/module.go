package newdate

import (
	appevents "gxb.local/backend/v2/internal/application/events"
	"gxb.local/backend/v2/internal/domain/events"
)

// Module is one dating activity's entry in the composition root's event module
// list: its client id, the MINIGAME archetype, the exact details builder, the
// transactional MID 231 claim arm, the catalogue gate and the lifecycle child.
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
