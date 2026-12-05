package moonwheel

import (
	appevents "gxb.local/backend/v2/internal/application/events"
	"gxb.local/backend/v2/internal/domain/events"
	"gxb.local/backend/v2/internal/foundation/eventmoonwheel"
)

// Module is event 1090's one entry in the composition root's list: MID 229
// details, the MID 231 shop, the MID 1554 summon child and the settlement and
// purge arm (I11A_EVENTS_WAVE_E6_V1 section 1.1, EA-17).
func Module(child *Child) appevents.Module {
	return appevents.Module{
		ActivityID:          eventmoonwheel.ActivityID,
		Archetype:           events.ArchetypeMinigame,
		Details:             child,
		Minigame:            child,
		TransactionalClaims: child,
		Catalogue:           child,
	}
}
