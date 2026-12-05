//go:build postgres

package main

import (
	"context"
	"fmt"
	"sort"

	"gxb.local/backend/v2/internal/adapters/postgres/contentstore"
	appadventure "gxb.local/backend/v2/internal/application/adventure"
	appcombat "gxb.local/backend/v2/internal/application/combat"
	appoccult "gxb.local/backend/v2/internal/application/occult"
	"gxb.local/backend/v2/internal/application/topfloor"
	dadv "gxb.local/backend/v2/internal/domain/adventure"
	darena "gxb.local/backend/v2/internal/domain/arena"
	dchamp "gxb.local/backend/v2/internal/domain/championsleague"
	d "gxb.local/backend/v2/internal/domain/combat"
	dec "gxb.local/backend/v2/internal/domain/eventcentre"
	"gxb.local/backend/v2/internal/domain/identity"
	dillusion "gxb.local/backend/v2/internal/domain/illusion"
	dmemoir "gxb.local/backend/v2/internal/domain/memoir"
	doccult "gxb.local/backend/v2/internal/domain/occult"
	"gxb.local/backend/v2/internal/foundation/tx"
)

// representativeBattle freezes the battle shape that each mode's own START
// freezes: roster size per side (every member of a team mode), campaign type,
// battle id, rental mode and the registered transform. Stand-in actors are
// TEMPLATE source-param rows, so no player-owned facet is read; a TEMPLATE
// actor has the same table and fighter class the mode's owned actor freezes.
// Each case names the application file:line whose builder it mirrors. The
// native test calls this same function to derive its expected shape.
func representativeBattle(ctx context.Context, query tx.Queryer, key d.ModeKey, service appcombat.Service, content contentstore.Store, revision string, player identity.PlayerID) (appcombat.BattleRequest, error) {
	switch key {
	case d.ModeChampionsLeague:
		// mirrors internal/application/championsleague/fight.go:34-39,127:
		// up to five heroes per lineup, one opponent wave, no pet.
		return appcombat.BattleRequest{CampaignType: dchamp.CampaignType, BattleID: dchamp.BattleID,
			TeamA: templateHeroes(5), WavesB: [][]appcombat.Participant{templateHeroes(5)}}, nil
	case d.ModeWorkplace:
		// mirrors internal/application/workplace/jobs.go:109-150: the crew's
		// allies (up to Policy.MaxCombatCrew) against one robot's hero wave.
		catalog, err := content.WorkplaceCatalogTx(ctx, query, revision)
		if err != nil {
			return appcombat.BattleRequest{}, err
		}
		allies := templateHeroes(catalog.Policy.MaxCombatCrew)
		enemies, err := (topfloor.Service{Content: content}).WorkplaceOpponentTx(ctx, query, 42)
		if err != nil {
			return appcombat.BattleRequest{}, err
		}
		return appcombat.BattleRequest{CampaignType: catalog.Policy.CampaignType, BattleID: catalog.Policy.BattleID,
			TeamA: allies, WavesB: [][]appcombat.Participant{enemies}}, nil
	case d.ModeMemoirPlayer:
		// mirrors internal/application/memoir/player.go:121-164: a full owned
		// formation against one template enemy wave, with the mode's carry
		// transform and its canonical status parameters.
		parameters, err := d.CanonicalJSON(map[string]any{"heroes_status": map[string]any{}, "enemy_status": map[string]any{}})
		if err != nil {
			return appcombat.BattleRequest{}, err
		}
		return appcombat.BattleRequest{CampaignType: 53, BattleID: 53,
			TeamA:   templateHeroes(dmemoir.TeamLimit),
			WavesB:  [][]appcombat.Participant{templateHeroes(dmemoir.TeamLimit)},
			Context: &d.BattleContext{Transform: d.MustMode(key).Transform, Parameters: parameters}}, nil
	case d.ModeEventCentreBoard:
		// mirrors internal/application/eventcentre/board.go:449-489: the leader
		// plus one partner against the mission's enemy table-id wave.
		catalog, err := content.WorkshopInputsTx(ctx, query, revision)
		if err != nil {
			return appcombat.BattleRequest{}, err
		}
		mission, found := firstMission(catalog)
		if !found {
			return appcombat.BattleRequest{}, fmt.Errorf("no board mission with enemies")
		}
		waves := tableHeroes(mission.EnemyIDs)
		if len(waves[0]) == 0 {
			return appcombat.BattleRequest{}, fmt.Errorf("board mission %d has no enemies", mission.ID)
		}
		return appcombat.BattleRequest{CampaignType: dec.BoardCampaignType, BattleID: mission.FightID,
			TeamA: templateHeroes(2), WavesB: waves}, nil
	case d.ModeAdventurePVP:
		// mirrors internal/application/adventure/pvp.go:132-141: a full owned
		// formation against one arena opponent wave, with the arena transform.
		return appcombat.BattleRequest{CampaignType: darena.CampaignType, BattleID: darena.BattleID,
			TeamA:   templateHeroes(dadv.DefenseRoomCapacity),
			WavesB:  [][]appcombat.Participant{templateHeroes(dadv.DefenseRoomCapacity)},
			Context: &d.BattleContext{Transform: darena.Transform}}, nil
	case d.ModeAdventureCoop:
		// mirrors internal/application/adventure/coop.go:583-585 and :597-601:
		// two room members, each fielding IllusionHeroes heroes, against the
		// campaign's real monster wave.
		campaign, err := firstIllusionCampaign(ctx, query, content, revision)
		if err != nil {
			return appcombat.BattleRequest{}, err
		}
		waves, err := service.MonsterWaves(campaign.FightID)
		if err != nil {
			return appcombat.BattleRequest{}, err
		}
		return appcombat.BattleRequest{CampaignType: appadventure.CoopCampaignType, BattleID: campaign.FightID,
			TeamA: templateHeroes(2 * dadv.IllusionHeroes), WavesB: waves}, nil
	case d.ModeIllusionTeam:
		// mirrors internal/application/illusion/team_fight.go:333-336 and :303-324:
		// a master's MasterHeroes and one mate's MateHeroes, against the
		// campaign's real monster wave, under the rent-window campaign type.
		campaign, err := firstIllusionCampaign(ctx, query, content, revision)
		if err != nil {
			return appcombat.BattleRequest{}, err
		}
		waves, err := service.MonsterWaves(campaign.FightID)
		if err != nil {
			return appcombat.BattleRequest{}, err
		}
		return appcombat.BattleRequest{CampaignType: campaign.CampaignType, RentalMode: dillusion.RentalCampaignType,
			BattleID: campaign.FightID, TeamA: templateHeroes(dillusion.MasterHeroes + dillusion.MateHeroes), WavesB: waves}, nil
	case d.ModeOccultTeam:
		// mirrors internal/application/occult/teamfight.go:460-472, :27-28:
		// two members, each fielding TeamHeroSlots heroes, against one stage's
		// real monster wave, with the mode's carry transform and parameters.
		campaign, err := firstOccultCampaign(ctx, query, content, revision)
		if err != nil {
			return appcombat.BattleRequest{}, err
		}
		if len(campaign.FightIDs) == 0 {
			return appcombat.BattleRequest{}, fmt.Errorf("occult campaign %d has no fight", campaign.ID)
		}
		waves, err := service.MonsterWaves(campaign.FightIDs[0])
		if err != nil {
			return appcombat.BattleRequest{}, err
		}
		parameters, err := d.CanonicalJSON(map[string]any{"enemy_status": map[string]any{}, "member_status": map[string]any{}})
		if err != nil {
			return appcombat.BattleRequest{}, err
		}
		return appcombat.BattleRequest{CampaignType: appoccult.TeamCombatCampaignType, BattleID: campaign.FightIDs[0],
			TeamA: templateHeroes(2 * doccult.TeamHeroSlots), WavesB: waves,
			Context: &d.BattleContext{Transform: d.MustMode(key).Transform, Parameters: parameters}}, nil
	default:
		return appcombat.BattleRequest{}, fmt.Errorf("no representative battle for mode %s", key)
	}
}

// templateHeroes builds table-shaped TEMPLATE heroes with valid fighter classes.
func templateHeroes(count int) []appcombat.Participant {
	out := make([]appcombat.Participant, 0, count)
	for index := 0; index < count; index++ {
		out = append(out, templateHero(10001001+int64(index)))
	}
	return out
}

// tableHeroes builds the mission-style enemy wave: one table-id TEMPLATE hero
// per enemy, exactly as eventcentre/board.go:467-471 freezes it.
func tableHeroes(ids []int64) [][]appcombat.Participant {
	wave := make([]appcombat.Participant, 0, len(ids))
	for _, id := range ids {
		if id <= 0 {
			continue
		}
		wave = append(wave, appcombat.Participant{Origin: d.Template, Kind: d.HeroActor, Identity: id,
			TemplateParams: map[string]any{"table_id": id}})
	}
	return [][]appcombat.Participant{wave}
}

func firstMission(catalog dec.Catalog) (dec.MissionRule, bool) {
	keys := make([]int64, 0, len(catalog.Missions))
	for key := range catalog.Missions {
		keys = append(keys, key)
	}
	sort.Slice(keys, func(left, right int) bool { return keys[left] < keys[right] })
	for _, key := range keys {
		mission := catalog.Missions[key]
		if len(mission.EnemyIDs) > 0 && mission.FightID > 0 {
			return mission, true
		}
	}
	return dec.MissionRule{}, false
}

func firstIllusionCampaign(ctx context.Context, query tx.Queryer, content contentstore.Store, revision string) (dillusion.Campaign, error) {
	catalog, err := content.IllusionCatalogTx(ctx, query, revision)
	if err != nil {
		return dillusion.Campaign{}, err
	}
	if len(catalog.Campaigns) == 0 {
		return dillusion.Campaign{}, fmt.Errorf("illusion catalog has no campaign")
	}
	return catalog.Campaigns[0], nil
}

func firstOccultCampaign(ctx context.Context, query tx.Queryer, content contentstore.Store, revision string) (doccult.Campaign, error) {
	catalog, err := content.OccultCatalogTx(ctx, query, revision)
	if err != nil {
		return doccult.Campaign{}, err
	}
	for _, campaign := range catalog.Campaigns {
		if campaign.CampaignType == doccult.MultiCampaignType && len(campaign.FightIDs) > 0 {
			return campaign, nil
		}
	}
	return doccult.Campaign{}, fmt.Errorf("occult catalog has no multi campaign with a fight")
}
