package kitelogin

import (
	appevents "gxb.local/backend/v2/internal/application/events"
	"gxb.local/backend/v2/internal/domain/events"
	d "gxb.local/backend/v2/internal/domain/events/sevenlogin"
)

// ActivityID is event 1054's client activity id.
const ActivityID int64 = d.KiteActivityID

// Module is event 1054's entry in the composition root's event module list.
func Module(child *Child) appevents.Module {
	return appevents.Module{
		ActivityID:          ActivityID,
		Archetype:           events.ArchetypeMinigame,
		Details:             child,
		Minigame:            child,
		TransactionalClaims: child,
		Catalogue:           child,
	}
}
