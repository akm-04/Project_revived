package cardmatch

import (
	appevents "gxb.local/backend/v2/internal/application/events"
	"gxb.local/backend/v2/internal/domain/events"
	d "gxb.local/backend/v2/internal/domain/events/cardmatch"
)

// Module is event 1161's entry in the composition root's event module list:
// MID 229 details, MIDs 2580/2581, the MID 231 score shop, the pinned-catalogue
// gate and the settlement/purge arm.
func Module(child *Child) appevents.Module {
	return appevents.Module{
		ActivityID:          d.ActivityID,
		Archetype:           events.ArchetypeMinigame,
		Details:             child,
		Minigame:            child,
		TransactionalClaims: child,
		Catalogue:           child,
		RewardCounters:      []string{"scores"},
	}
}
