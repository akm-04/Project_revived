package skinconsume

import (
	appevents "gxb.local/backend/v2/internal/application/events"
	"gxb.local/backend/v2/internal/domain/events"
	eventskinconsume "gxb.local/backend/v2/internal/foundation/eventskinconsume"
)

// Module is event 1149's one entry in the composition root's event module
// list: its client id, the archetype MID 229 lists, its details builder and its
// settlement/purge child (EVENTS_MODULES_EA17_V1 section 2).
func Module(child Child) appevents.Module {
	return appevents.Module{
		ActivityID: eventskinconsume.ActivityID,
		Archetype:  events.ArchetypeMinigame,
		Details:    child,
		Minigame:   child,
		Claims:     child,
	}
}
