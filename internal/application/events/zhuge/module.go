package zhuge

import (
	appevents "gxb.local/backend/v2/internal/application/events"
	cd "gxb.local/backend/v2/internal/domain/combat"
	"gxb.local/backend/v2/internal/domain/events"
	d "gxb.local/backend/v2/internal/domain/events/zhuge"
)

// ActivityID is event 1109, re-exported for the composition root.
const ActivityID = d.ActivityID

// EnemyMode is event 1109's ZHUGE_ENEMY combat row. B5 keeps the key so a
// stored route document written before the bridge still names the mode; the
// bench exclusion keeps the row out of the default sample set until the forest
// is off hold.
func EnemyMode() cd.ModeRegistration {
	return cd.ModeRegistration{
		Key: cd.ModeZhugeEnemy, Family: d.BattleFamily, DisplayName: "KongMing's Forest",
		Trust: cd.ServerReport, OnChoiceChange: cd.ChoiceReplaysFrozen,
		Replay:    cd.ReplaySpec{Response: cd.ReplayStoredReport},
		Producer:  cd.ProducerProfileID,
		Transform: d.BattleTransform,
		Bench:     cd.BenchPolicy{Excluded: true, OwnerScoped: true, Reason: "held back until the 1109 forest is off hold"},
	}
}

// Module is event 1109's one entry in the composition root's event module
// list: its client id, the archetype MID 229 lists, its details builder and its
// settlement/purge child (EA-17 section 2). Dropping it turns 1109 off.
func Module(store Store, content Content, claims appevents.MinigameClaim, reads ...NotebookReads) appevents.Module {
	var notebook NotebookReads
	if len(reads) > 0 {
		notebook = reads[0]
	}
	return appevents.Module{
		ActivityID: d.ActivityID,
		Archetype:  events.ArchetypeMinigame,
		Details: Details{
			Store: store, Content: content,
			Facts: notebook.Facts, Spends: notebook.Spends, Gains: notebook.Gains, ScrollItemIDs: notebook.ScrollItemIDs,
		},
		Minigame:    Child{Store: store},
		Claims:      claims,
		BattleModes: []cd.ModeRegistration{EnemyMode()},
	}
}
