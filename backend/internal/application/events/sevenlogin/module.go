package sevenlogin

import (
	appevents "gxb.local/backend/v2/internal/application/events"
	"gxb.local/backend/v2/internal/domain/events"
	"gxb.local/backend/v2/internal/foundation/eventsevenlogin"
)

// Module is event 1003's one entry in the composition root's event module
// list: its client id, the archetype MID 229 lists, the exact details builder,
// the catalogue capability and the transactional daily claim arm (EA-17).
func Module(child Child) appevents.Module {
	return appevents.Module{
		ActivityID:          eventsevenlogin.ActivityID,
		Archetype:           events.ArchetypeMinigame,
		Details:             child,
		Minigame:            child,
		TransactionalClaims: child,
		Catalogue:           child,
	}
}
