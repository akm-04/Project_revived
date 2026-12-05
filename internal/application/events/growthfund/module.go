package growthfund

import (
	appevents "gxb.local/backend/v2/internal/application/events"
	"gxb.local/backend/v2/internal/domain/events"
	d "gxb.local/backend/v2/internal/domain/events/growthfund"
)

// Module is event 1004's one entry in the composition root's list: the MID 229
// details, the MID 231 tier claims and the settlement/purge arm
// (I11A_EVENTS_WAVE_E1_V1 section 2.2).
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
