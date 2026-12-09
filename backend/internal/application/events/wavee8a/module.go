package wavee8a

import (
	appevents "gxb.local/backend/v2/internal/application/events"
	"gxb.local/backend/v2/internal/domain/events"
	d "gxb.local/backend/v2/internal/domain/events/wavee8a"
)

// ActivityIDs are the three login-gift client activity ids this package serves.
func ActivityIDs() []int64 {
	return []int64{d.SpringLoginActivityID, d.PeaceLoginActivityID, d.SakuraLoginActivityID}
}

// Module is one activity's entry in the composition root's event module list:
// its exact details builder, the transactional claim arm and the catalogue
// capability.
func Module(child *Child) appevents.Module {
	return appevents.Module{
		ActivityID:          child.ActivityID,
		Archetype:           events.ArchetypeMinigame,
		Details:             child,
		Minigame:            child,
		TransactionalClaims: child,
		Catalogue:           child,
	}
}
