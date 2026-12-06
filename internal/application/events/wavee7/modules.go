package wavee7

import (
	appevents "gxb.local/backend/v2/internal/application/events"
	"gxb.local/backend/v2/internal/domain/events"
	d "gxb.local/backend/v2/internal/domain/events/wavee7"
)

// LevelChargeModule is event 1136's entry in the composition root's list.
func LevelChargeModule(child *LevelCharge) appevents.Module {
	return appevents.Module{
		ActivityID: d.LevelChargeActivityID,
		Archetype:  events.ArchetypeMinigame,
		Details:    child,
		Minigame:   child,
		Catalogue:  child,
	}
}

// CultivateModule is event 1156's entry.
func CultivateModule(child *Cultivate) appevents.Module {
	return appevents.Module{
		ActivityID:          d.CultivateActivityID,
		Archetype:           events.ArchetypeMinigame,
		Details:             child,
		Minigame:            child,
		TransactionalClaims: child,
		Catalogue:           child,
	}
}

// FundNewModule is event 1166's entry.
func FundNewModule(child *FundNew) appevents.Module {
	return appevents.Module{
		ActivityID:          d.FundNewActivityID,
		Archetype:           events.ArchetypeMinigame,
		Details:             child,
		Minigame:            child,
		TransactionalClaims: child,
		Catalogue:           child,
	}
}
