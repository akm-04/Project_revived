package monthgift

import (
	appevents "gxb.local/backend/v2/internal/application/events"
	"gxb.local/backend/v2/internal/domain/events"
	d "gxb.local/backend/v2/internal/domain/events/monthgift"
)

// Module is event 1228's one entry in the composition root's list: the MID 229
// details, the pinned catalogue gate and the settlement/purge arm. The weekly
// claim rides its own MID 3032 command, not MID 231
// (I11A_EVENTS_WAVE_E2_V1 section 2.4).
func Module(child *Child) appevents.Module {
	return appevents.Module{
		ActivityID: d.ActivityID,
		Archetype:  events.ArchetypeMinigame,
		Details:    child,
		Minigame:   child,
		Catalogue:  child,
	}
}
