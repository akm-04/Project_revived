package wavee2

import (
	appevents "gxb.local/backend/v2/internal/application/events"
	"gxb.local/backend/v2/internal/domain/events"
)

// Module is one Wave E2 activity's EA-17 registration: the MID 229 details,
// the transactional MID 231 claim, the lifecycle child and the pinned gift
// catalogue gate are all the same child value.
func Module(child Child) appevents.Module {
	return appevents.Module{
		ActivityID:          child.ActivityID,
		Archetype:           events.ArchetypeMinigame,
		Details:             child,
		Minigame:            child,
		TransactionalClaims: child,
		Catalogue:           child,
	}
}
