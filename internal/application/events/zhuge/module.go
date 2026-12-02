package zhuge

import (
	appevents "gxb.local/backend/v2/internal/application/events"
	"gxb.local/backend/v2/internal/domain/events"
	d "gxb.local/backend/v2/internal/domain/events/zhuge"
)

// ActivityID is event 1109, re-exported for the composition root.
const ActivityID = d.ActivityID

// Module is event 1109's one entry in the composition root's event module
// list: its client id, the archetype MID 229 lists, its details builder and its
// settlement/purge child (EA-17 section 2). Dropping it turns 1109 off.
func Module(store Store, content Content, claims appevents.MinigameClaim) appevents.Module {
	return appevents.Module{
		ActivityID: d.ActivityID,
		Archetype:  events.ArchetypeMinigame,
		Details:    Details{Store: store, Content: content},
		Minigame:   Child{Store: store},
		Claims:     claims,
	}
}
