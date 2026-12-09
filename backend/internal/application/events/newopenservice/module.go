// Package newopenservice applies event 1167 Opening Carnival (NewOpenService)
// rules: exact MID 229/234 details, the MID 231 mission and milestone claims
// through MutationRunner and Entitlements, and the MINIGAME settlement/purge
// arms. It reuses the 1042 Open Service seams (claim ledger, content gifts,
// facts, spends, levels and campaign clears) without the generated 1042 table.
package newopenservice

import (
	appevents "gxb.local/backend/v2/internal/application/events"
	"gxb.local/backend/v2/internal/domain/events"
)

// Module is event 1167's one entry in the composition root's event module
// list.
func Module(child Child) appevents.Module {
	return appevents.Module{
		ActivityID:          ActivityID,
		Archetype:           events.ArchetypeMinigame,
		Details:             child,
		Minigame:            child,
		TransactionalClaims: child,
		Catalogue:           child,
	}
}
