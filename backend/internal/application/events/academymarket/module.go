package academymarket

import (
	appevents "gxb.local/backend/v2/internal/application/events"
	"gxb.local/backend/v2/internal/domain/events"
	d "gxb.local/backend/v2/internal/domain/events/academymarket"
)

// Module is event 1185's EA-17 registration: MID 229 details, the lifecycle
// child and the settlement/purge arm. The cart MIDs are served by the
// stockruntime dispatcher, not MID 231.
func Module(child *Child) appevents.Module {
	return appevents.Module{
		ActivityID: d.ActivityID,
		Archetype:  events.ArchetypeMinigame,
		Details:    child,
		Minigame:   child,
		Catalogue:  child,
	}
}
