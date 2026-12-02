package lvbu

import (
	appevents "gxb.local/backend/v2/internal/application/events"
	"gxb.local/backend/v2/internal/domain/events"
	d "gxb.local/backend/v2/internal/domain/events/lvbu"
)

// Module is event 1083's one entry in the composition root's event module
// list: its client id, the archetype MID 229 lists, its details builder and
// its settlement/purge child (EA-17 section 2).
func Module(store Store, content Content, mail SettlementMailer, claims appevents.MinigameClaim) appevents.Module {
	return appevents.Module{
		ActivityID: d.ActivityID,
		Archetype:  events.ArchetypeMinigame,
		Details:    Details{Store: store, Content: content},
		Minigame:   Child{Store: store, Content: content, Mail: mail},
		Claims:     claims,
	}
}
