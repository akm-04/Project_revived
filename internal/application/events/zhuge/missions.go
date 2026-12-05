package zhuge

import (
	"context"
	"sync"
	"time"

	appevents "gxb.local/backend/v2/internal/application/events"
	"gxb.local/backend/v2/internal/domain/events"
	d "gxb.local/backend/v2/internal/domain/events/zhuge"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/domain/modes"
	"gxb.local/backend/v2/internal/domain/objective"
	"gxb.local/backend/v2/internal/foundation/tx"
)

// NotebookReads are the optional Shared Event Foundation read ports the ten
// notebook counters consume. A nil port leaves that counter at its stored
// value, so pure domain fixtures keep working without a database.
type NotebookReads struct {
	Facts         appevents.FactReads
	Spends        appevents.SpendReads
	Gains         appevents.GainReads
	ScrollItemIDs []int64
}

type missionPorts struct {
	Facts           appevents.FactReads
	Spends          appevents.SpendReads
	Gains           appevents.GainReads
	ScrollResources []string
}

// campaignClearKinds are the win/sweep facts campaign/mode.go and
// campaign/sweep.go record for one cleared stage, trial or sweep action.
var campaignClearKinds = []string{
	"CAMPAIGN_NORMAL_WIN",
	"CAMPAIGN_SUPER_WIN",
	"CAMPAIGN_TRIAL_WIN",
	"CAMPAIGN_CHALLENGE_WIN",
	objective.CampaignSweepKind,
}

// pvpWinDomains are the two lobby modes zhuge_note_mission row 2 names (TF and
// 1 on 1); arena wins of the same fact kind do not count.
var pvpWinDomains = []string{"top-floor", "one-on-one"}

// notebookWindow is the game day [dayFrom, dayTo) with the lower bound raised
// to the occurrence start so activity before a fresh occurrence never leaks in.
func notebookWindow(occurrence events.Occurrence, at time.Time) (time.Time, time.Time) {
	day := modes.Day(at)
	from := modes.DayBegins(day)
	if occurrence.StartsAt.After(from) {
		from = occurrence.StartsAt.UTC()
	}
	return from, modes.DayBegins(day + 1)
}

// scrollGainResources is the item gain resource key set of every hero card or
// fragment the pinned content maps to a partner (ReadHeroPieceMappings).
func scrollGainResources(ctx context.Context, q tx.Queryer, content Content, revision string, override []int64) ([]string, error) {
	if override != nil {
		return itemGainResources(override), nil
	}
	if content == nil || revision == "" {
		return nil, nil
	}
	if cached, ok := scrollResourcesCache.Load(revision); ok {
		return cached.([]string), nil
	}
	pieces, err := content.HeroPieceMappingsTx(ctx, q, revision)
	if err != nil {
		return nil, err
	}
	ids := make([]int64, 0, len(pieces))
	for _, piece := range pieces {
		ids = append(ids, piece.ItemID)
	}
	resources := itemGainResources(ids)
	scrollResourcesCache.Store(revision, resources)
	return resources, nil
}

var scrollResourcesCache sync.Map

func itemGainResources(ids []int64) []string {
	out := make([]string, 0, len(ids))
	for _, id := range ids {
		if id > 0 {
			out = append(out, appevents.ItemGainResource(id))
		}
	}
	return out
}

// computeNotebookMissions fills the ten counters from the read ledgers and
// keeps the larger of the stored and the live value, so a state written before
// the ledgers existed still satisfies its stored progress.
func computeNotebookMissions(ctx context.Context, q tx.Queryer, playerID identity.PlayerID, occurrence events.Occurrence, at time.Time, stored []int64, ports missionPorts) ([]int64, error) {
	out := append([]int64(nil), stored...)
	if len(out) < d.NoteMissionRows {
		out = append(out, make([]int64, d.NoteMissionRows-len(out))...)
	}
	from, to := notebookWindow(occurrence, at)
	if !to.After(from) {
		return out, nil
	}
	highWater := func(index int, value int64) {
		if index < len(out) && value > out[index] {
			out[index] = value
		}
	}
	if ports.Facts != nil {
		wins, err := ports.Facts.SumFactDeltaByDomainsTx(ctx, q, playerID, objective.PVPWinKind, pvpWinDomains, from, to)
		if err != nil {
			return nil, err
		}
		highWater(1, wins)
		clears := int64(0)
		for _, kind := range campaignClearKinds {
			value, err := ports.Facts.SumFactDeltaTx(ctx, q, playerID, kind, from, to)
			if err != nil {
				return nil, err
			}
			clears += value
		}
		highWater(2, clears)
		medals, err := ports.Facts.SumFactDeltaTx(ctx, q, playerID, objective.DailyQuestMedalKind, from, to)
		if err != nil {
			return nil, err
		}
		highWater(3, medals)
		enchants, err := ports.Facts.SumFactDeltaTx(ctx, q, playerID, "EQUIPMENT_ENCHANTED", from, to)
		if err != nil {
			return nil, err
		}
		highWater(4, enchants)
		stage, err := ports.Facts.MaxFactValueTx(ctx, q, playerID, objective.ChampionStageClearKind, from, to)
		if err != nil {
			return nil, err
		}
		highWater(7, stage)
	}
	if ports.Gains != nil {
		mana, err := ports.Gains.GainWindowTx(ctx, q, playerID, appevents.ScalarGainResource("mana"), from, to)
		if err != nil {
			return nil, err
		}
		highWater(0, mana)
		energy, err := ports.Gains.GainWindowTx(ctx, q, playerID, appevents.TemporalGainResource("energy"), from, to)
		if err != nil {
			return nil, err
		}
		highWater(5, energy)
		if len(ports.ScrollResources) > 0 {
			scrolls, err := ports.Gains.GainResourcesWindowTx(ctx, q, playerID, ports.ScrollResources, from, to)
			if err != nil {
				return nil, err
			}
			highWater(9, scrolls)
		}
	}
	if ports.Spends != nil {
		energy, err := ports.Spends.SpendWindowTx(ctx, q, playerID, appevents.TemporalSpendResource("energy"), from, to)
		if err != nil {
			return nil, err
		}
		highWater(6, energy)
		crystal, err := ports.Spends.SpendWindowTx(ctx, q, playerID, appevents.ScalarSpendResource("crystal"), from, to)
		if err != nil {
			return nil, err
		}
		highWater(8, crystal)
	}
	return out, nil
}

func (s Service) notebookMissions(c context.Context, q tx.Queryer, playerID identity.PlayerID, occurrence *events.Occurrence, revision string, at time.Time, stored []int64) ([]int64, error) {
	if occurrence == nil || (s.Facts == nil && s.Spends == nil && s.Gains == nil) {
		return stored, nil
	}
	scrolls, err := scrollGainResources(c, q, s.Content, revision, s.ScrollItemIDs)
	if err != nil {
		return nil, err
	}
	return computeNotebookMissions(c, q, playerID, *occurrence, at, stored, missionPorts{
		Facts: s.Facts, Spends: s.Spends, Gains: s.Gains, ScrollResources: scrolls,
	})
}

func (b Details) notebookMissions(c context.Context, q tx.Queryer, playerID identity.PlayerID, occurrence events.Occurrence, revision string, at time.Time, stored []int64) ([]int64, error) {
	if b.Facts == nil && b.Spends == nil && b.Gains == nil {
		return stored, nil
	}
	scrolls, err := scrollGainResources(c, q, b.Content, revision, b.ScrollItemIDs)
	if err != nil {
		return nil, err
	}
	return computeNotebookMissions(c, q, playerID, occurrence, at, stored, missionPorts{
		Facts: b.Facts, Spends: b.Spends, Gains: b.Gains, ScrollResources: scrolls,
	})
}
