package stoneexchange

import (
	appevents "gxb.local/backend/v2/internal/application/events"
	"gxb.local/backend/v2/internal/domain/events"
	d "gxb.local/backend/v2/internal/domain/events/stoneexchange"
)

// Module is event 1229's one entry in the composition root's module list: the
// MID 229 details, the pinned catalogue gate and the settlement/purge arm. The
// purchase rides MID 3033, not MID 231 (I11A_EVENTS_WAVE_E5_V1 section 1.1).
func Module(child *Child) appevents.Module {
	return appevents.Module{
		ActivityID: d.ActivityID,
		Archetype:  events.ArchetypeMinigame,
		Details:    child,
		Minigame:   child,
		Catalogue:  child,
	}
}
