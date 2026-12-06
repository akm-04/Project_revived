package iappacks

import (
	appevents "gxb.local/backend/v2/internal/application/events"
	"gxb.local/backend/v2/internal/domain/events"
)

// Module is one Wave E4 IAP pack activity's EA-17 registration: the MID 229
// details read, the pinned gift catalogue gate and the lifecycle child. The
// purchase itself is the commerceprivilege tap's, so the module has no MID 231
// claim arm.
func Module(child Child) appevents.Module {
	return appevents.Module{
		ActivityID: child.ActivityID,
		Archetype:  events.ArchetypeMinigame,
		Details:    child,
		Minigame:   child,
		Catalogue:  child,
	}
}
