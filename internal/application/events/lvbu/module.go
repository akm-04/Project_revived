package lvbu

import (
	"time"

	appevents "gxb.local/backend/v2/internal/application/events"
	cd "gxb.local/backend/v2/internal/domain/combat"
	"gxb.local/backend/v2/internal/domain/events"
	d "gxb.local/backend/v2/internal/domain/events/lvbu"
)

// TournamentMode is event 1083's LVBU_TOURNAMENT combat row. B5 keeps the key
// so a stored route document written before the bridge still names the mode.
func TournamentMode() cd.ModeRegistration {
	return cd.ModeRegistration{
		Key: cd.ModeLvbuTournament, Family: d.TournamentFamily, DisplayName: "Lvbu Tournament",
		Trust: cd.ServerReport, OnChoiceChange: cd.ChoiceReplaysFrozen,
		Replay:        cd.ReplaySpec{Response: cd.ReplayStoredReport},
		Producer:      cd.ProducerProfileID,
		Transform:     d.TournamentTemplateProfileID,
		ClientCapable: true,
		Bench:         cd.BenchPolicy{OwnerScoped: true},
		Retention:     &cd.Retention{ID: "I11A_LVBU_TOURNAMENT_REPORT_RETENTION_V1", Version: 1, Window: 15 * 24 * time.Hour, Ceiling: 15 * 24 * time.Hour},
	}
}

// Module is event 1083's one entry in the composition root's event module
// list: its client id, the archetype MID 229 lists, its details builder, its
// settlement/purge child and its MID 231 and closed-run arms (EA-17 section 2).
// The service is a pointer so an arm wired after the module is built (Combat)
// is the one the reconciler runs with.
func Module(store Store, content Content, mail SettlementMailer, service *Service) appevents.Module {
	module := appevents.Module{
		ActivityID:  d.ActivityID,
		Archetype:   events.ArchetypeMinigame,
		Details:     Details{Store: store, Content: content},
		Minigame:    Child{Store: store, Content: content, Mail: mail},
		BattleModes: []cd.ModeRegistration{TournamentMode()},
	}
	if service != nil {
		module.Claims = service
		module.PendingBattleRuns = service
	}
	return module
}
