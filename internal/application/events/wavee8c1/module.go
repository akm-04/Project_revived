package wavee8c1

import (
	appevents "gxb.local/backend/v2/internal/application/events"
	"gxb.local/backend/v2/internal/domain/events"
	d "gxb.local/backend/v2/internal/domain/events/wavee8c1"
)

// ActivityIDs are the four holiday and anniversary client activity ids this
// package serves.
func ActivityIDs() []int64 {
	return []int64{
		d.HalloweenActivityID,
		d.LanternActivityID,
		d.AnniversaryCakeActivityID,
		d.AnniversaryShareActivityID,
	}
}

// Module is one activity's entry in the composition root's event module list.
// 1041 has no MID 231 claim: its rewards arrive through the unbuilt riddle
// answer reply, so it registers details and the lifecycle child only.
func Module(child Child) appevents.Module {
	module := appevents.Module{
		ActivityID: child.ActivityID,
		Archetype:  events.ArchetypeMinigame,
		Details:    child,
		Minigame:   child,
	}
	if child.ActivityID != d.LanternActivityID {
		module.TransactionalClaims = child
		module.Catalogue = child
	}
	return module
}
