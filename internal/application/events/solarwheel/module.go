package solarwheel

import (
	appevents "gxb.local/backend/v2/internal/application/events"
	"gxb.local/backend/v2/internal/domain/events"
	"gxb.local/backend/v2/internal/foundation/eventsolarwheel"
)

// Module is event 1100's one entry in the composition root's list: MID 229
// details, the MID 231 shop, the MID 1555 summon child and the settlement and
// purge arm (I11A_EVENTS_X33_FAMILIES_V1 section 5, EA-17).
func Module(child *Child) appevents.Module {
	return appevents.Module{
		ActivityID:          eventsolarwheel.ActivityID,
		Archetype:           events.ArchetypeMinigame,
		Details:             child,
		Minigame:            child,
		TransactionalClaims: child,
		Catalogue:           child,
	}
}
