package anniversarygacha

import (
	appevents "gxb.local/backend/v2/internal/application/events"
	"gxb.local/backend/v2/internal/domain/events"
	d "gxb.local/backend/v2/internal/domain/events/anniversarygacha"
)

// ActivityID is event 1187's client id (activity.lua row 1187).
const ActivityID = d.ActivityID

// Module is event 1187's entry in the composition root's event module list:
// MID 229 details, the award-less MID 231 pull, the MID 3107 guarantee claim,
// the pinned-catalogue gate and the settlement/purge arm.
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
