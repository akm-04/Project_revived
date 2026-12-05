// Package openservice applies the event 1042 Launch Carnival (Open Service)
// rules (I11A_EVENTS_WAVE_E1_V1 section 2.4) as an EA-17 transactional
// MINIGAME module: MID 229 exact details, the MID 231 task claim through
// MutationRunner and Entitlements, and the MINIGAME settlement/purge arms.
package openservice

import (
	appevents "gxb.local/backend/v2/internal/application/events"
	"gxb.local/backend/v2/internal/domain/events"
	"gxb.local/backend/v2/internal/foundation/eventopenservice"
)

// Module is event 1042's one entry in the composition root's event module
// list.
func Module(child Child) appevents.Module {
	return appevents.Module{
		ActivityID:          eventopenservice.ActivityID,
		Archetype:           events.ArchetypeMinigame,
		Details:             child,
		Minigame:            child,
		TransactionalClaims: child,
		Catalogue:           child,
	}
}
