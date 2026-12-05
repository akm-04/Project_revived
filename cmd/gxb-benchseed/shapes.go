//go:build postgres

package main

import (
	"context"
	"fmt"
	"sort"
	"strconv"
	"time"

	"gxb.local/backend/v2/internal/adapters/postgres/contentstore"
	"gxb.local/backend/v2/internal/adapters/postgres/i4store"
	"gxb.local/backend/v2/internal/adapters/postgres/topfloorstore"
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
	dmarch "gxb.local/backend/v2/internal/domain/march"
	dmemoir "gxb.local/backend/v2/internal/domain/memoir"
	doccult "gxb.local/backend/v2/internal/domain/occult"
	dtopfloor "gxb.local/backend/v2/internal/domain/topfloor"
	"gxb.local/backend/v2/internal/foundation/tx"
)

// representativeBattle freezes the largest battle each mode's own START
// allows: every seat, its full hero roster, and every pet START admits.
// Stand-in actors are TEMPLATE source-param rows, so no player-owned facet is
// read; a TEMPLATE actor has the same table and fighter class the mode's owned
// actor freezes. Each case names the application/domain file:line it mirrors.
func representativeBattle(ctx context.Context, query tx.Queryer, key d.ModeKey, service appcombat.Service, content contentstore.Store, revision string, actor identity.ActorContext) (appcombat.BattleRequest, error) {
	switch key {
	case d.ModeChampionsLeague:
		// championsleague/fight.go:49-60,127: Lineup.Valid(false) allows
		// MaxHeroes a side and one optional pet; participants freezes both.
		petsA, err := templatePets(ctx, query, service, content, revision, 0, dchamp.MaxPets)
		if err != nil {
			return appcombat.BattleRequest{}, err
		}
		petsB, err := templatePets(ctx, query, service, content, revision, dchamp.MaxPets, dchamp.MaxPets)
		if err != nil {
			return appcombat.BattleRequest{}, err
		}
		heroes := templateHeroes(dchamp.MaxHeroes)
		defenders, err := templateDefenders(service, dchamp.MaxHeroes, heroes)
		if err != nil {
			return appcombat.BattleRequest{}, err
		}
		return appcombat.BattleRequest{CampaignType: dchamp.CampaignType, BattleID: dchamp.BattleID,
			TeamA: heroes, PetsA: petsA, WavesB: [][]appcombat.Participant{defenders}, PetsB: petsB}, nil
	case d.ModeWorkplace:
		// workplace/jobs.go:126-135: a full crew (Policy.MaxCombatCrew) and
		// the robot WorkplaceOpponentTx selects from that crew's mean level.
		// START builds no pet here.
		catalog, err := content.WorkplaceCatalogTx(ctx, query, revision)
		if err != nil {
			return appcombat.BattleRequest{}, err
		}
		tops, err := content.TopFloorCatalogTx(ctx, query, revision)
		if err != nil {
			return appcombat.BattleRequest{}, err
		}
		enemies, err := (topfloor.Service{Content: content}).WorkplaceOpponentTx(ctx, query, largestRobotLevel(tops))
		if err != nil {
			return appcombat.BattleRequest{}, err
		}
		return appcombat.BattleRequest{CampaignType: catalog.Policy.CampaignType, BattleID: catalog.Policy.BattleID,
			TeamA: templateHeroes(catalog.Policy.MaxCombatCrew), WavesB: [][]appcombat.Participant{enemies}}, nil
	case d.ModeMemoirPlayer:
		// memoir/battle.go:40-48 and player.go:121-164: BattleID is the
		// encounter id carried on the board, the formation has TeamLimit
		// heroes and one optional pet, and the carry transform gets both
		// carried status maps from the run state.
		catalog, err := content.MemoirCatalogTx(ctx, query, revision)
		if err != nil {
			return appcombat.BattleRequest{}, err
		}
		encounter, enemies, err := memoirFight(ctx, query, service, content, revision, actor, catalog)
		if err != nil {
			return appcombat.BattleRequest{}, err
		}
		heroes := templateHeroes(dmemoir.TeamLimit)
		pets, err := templatePets(ctx, query, service, content, revision, 0, 1)
		if err != nil {
			return appcombat.BattleRequest{}, err
		}
		parameters, err := d.CanonicalJSON(map[string]any{"heroes_status": statusByPartner(heroIDs(heroes)), "enemy_status": statusByPartner(heroIDs(flatten(enemies)))})
		if err != nil {
			return appcombat.BattleRequest{}, err
		}
		return appcombat.BattleRequest{CampaignType: dmemoir.PlayerCampaignType, BattleID: encounter,
			TeamA: heroes, PetsA: pets, WavesB: enemies,
			Context: &d.BattleContext{Transform: d.MustMode(key).Transform, Parameters: parameters}}, nil
	case d.ModeEventCentreBoard:
		// eventcentre/board.go:149,465-469: the mission leader plus
		// BoardMaxPartners partners, all from one logical server, against
		// the mission's table-id wave. START builds no pet here.
		catalog, err := content.WorkshopInputsTx(ctx, query, revision)
		if err != nil {
			return appcombat.BattleRequest{}, err
		}
		mission, found := largestMission(catalog)
		if !found {
			return appcombat.BattleRequest{}, fmt.Errorf("no board mission with enemies")
		}
		return appcombat.BattleRequest{CampaignType: dec.BoardCampaignType, BattleID: mission.FightID,
			TeamA: templateHeroes(1 + dec.BoardMaxPartners), WavesB: tableHeroes(mission.EnemyIDs)}, nil
	case d.ModeAdventurePVP:
		// adventure/pvp.go:132-143 and service.go:162-170: a full
		// DefenseRoomCapacity formation with one pet against the opponent's
		// full wave and its one defense pet.
		petsA, err := templatePets(ctx, query, service, content, revision, 0, 1)
		if err != nil {
			return appcombat.BattleRequest{}, err
		}
		petsB, err := templatePets(ctx, query, service, content, revision, 1, 1)
		if err != nil {
			return appcombat.BattleRequest{}, err
		}
		heroes := templateHeroes(dadv.DefenseRoomCapacity)
		defenders, err := templateDefenders(service, dadv.DefenseRoomCapacity, heroes)
		if err != nil {
			return appcombat.BattleRequest{}, err
		}
		return appcombat.BattleRequest{CampaignType: darena.CampaignType, BattleID: darena.BattleID,
			TeamA: heroes, PetsA: petsA, WavesB: [][]appcombat.Participant{defenders}, PetsB: petsB,
			Context: &d.BattleContext{Transform: darena.Transform}}, nil
	case d.ModeAdventureCoop:
		// adventure/coop.go:411,583-608: IllusionCoopSeats members, each
		// with IllusionHeroes heroes and one optional pet; START appends a
		// pet for every member whose pick has one. The enemy is the largest
		// battle a fantasy campaign's fight row lets START freeze.
		pets, err := templatePets(ctx, query, service, content, revision, 0, dadv.IllusionCoopSeats)
		if err != nil {
			return appcombat.BattleRequest{}, err
		}
		campaign, waves, err := largestIllusionFight(ctx, query, service, content, revision)
		if err != nil {
			return appcombat.BattleRequest{}, err
		}
		return appcombat.BattleRequest{CampaignType: appadventure.CoopCampaignType, BattleID: campaign.FightID,
			TeamA: templateHeroes(dadv.IllusionCoopSeats * dadv.IllusionHeroes), PetsA: pets, WavesB: waves}, nil
	case d.ModeIllusionTeam:
		// illusion/team_fight.go:287-349 and domain/illusion/team.go:28-55:
		// TeamSeats seats with MasterHeroes + 2*MateHeroes heroes; the
		// master's pet is mandatory and Validate refuses mate pets.
		pets, err := templatePets(ctx, query, service, content, revision, 0, 1)
		if err != nil {
			return appcombat.BattleRequest{}, err
		}
		campaign, waves, err := largestIllusionFight(ctx, query, service, content, revision)
		if err != nil {
			return appcombat.BattleRequest{}, err
		}
		return appcombat.BattleRequest{CampaignType: campaign.CampaignType, RentalMode: dillusion.RentalCampaignType,
			BattleID: campaign.FightID, TeamA: templateHeroes(dillusion.MasterHeroes + 2*dillusion.MateHeroes), PetsA: pets, WavesB: waves}, nil
	case d.ModeOccultTeam:
		// occult/teamfight.go:436-478,592-606 and domain/occult/catalog.go:19:
		// RoomCapacity members with TeamHeroSlots heroes and one pet each;
		// the carry transform gets enemy_status and member_status from the
		// room's carried state, not empty maps.
		pets, err := templatePets(ctx, query, service, content, revision, 0, doccult.RoomCapacity)
		if err != nil {
			return appcombat.BattleRequest{}, err
		}
		fightID, waves, err := largestOccultFight(ctx, query, service, content, revision)
		if err != nil {
			return appcombat.BattleRequest{}, err
		}
		heroes := templateHeroes(doccult.RoomCapacity * doccult.TeamHeroSlots)
		memberStatus := map[string]any{}
		for seat := 0; seat < doccult.RoomCapacity; seat++ {
			for _, hero := range heroes[seat*doccult.TeamHeroSlots : (seat+1)*doccult.TeamHeroSlots] {
				// A TEMPLATE hero freezes with player_id 0 (freeze.go:259-263);
				// MEMOIR_CARRY_V1.lua:12 looks up that id, not the room seat.
				memberStatus[memberStatusKey(0, hero.Identity)] = carriedStatus()
			}
		}
		parameters, err := d.CanonicalJSON(map[string]any{"enemy_status": statusByPartner(heroIDs(flatten(waves))), "member_status": memberStatus})
		if err != nil {
			return appcombat.BattleRequest{}, err
		}
		return appcombat.BattleRequest{CampaignType: appoccult.TeamCombatCampaignType, BattleID: fightID,
			TeamA: heroes, PetsA: pets, WavesB: waves,
			Context: &d.BattleContext{Transform: d.MustMode(key).Transform, Parameters: parameters}}, nil
	default:
		return appcombat.BattleRequest{}, fmt.Errorf("no representative battle for mode %s", key)
	}
}

const attackerHeroBase int64 = 10001001

// templateHeroes builds table-shaped TEMPLATE heroes with valid fighter classes.
func templateHeroes(count int) []appcombat.Participant {
	out := make([]appcombat.Participant, 0, count)
	for index := 0; index < count; index++ {
		out = append(out, templateHero(attackerHeroBase+int64(index)))
	}
	return out
}

// templateDefenders finds valid partner ids distinct from the attacker's, so
// both sides freeze real table-shaped heroes under the deployed corpus.
func templateDefenders(service appcombat.Service, count int, attackers []appcombat.Participant) ([]appcombat.Participant, error) {
	taken := map[int64]bool{}
	for _, actor := range attackers {
		taken[actor.Identity] = true
	}
	out := make([]appcombat.Participant, 0, count)
	for candidate := attackerHeroBase; len(out) < count && candidate < attackerHeroBase+1000; candidate++ {
		if taken[candidate] {
			continue
		}
		if _, present, _ := service.Rules.FighterClass("partner", candidate); present {
			out = append(out, templateHero(candidate))
		}
	}
	if len(out) != count {
		return nil, fmt.Errorf("corpus has only %d free partner tables for a defender", len(out))
	}
	return out, nil
}

// petTables takes the pet ids from the active TopFloor catalog and keeps
// only those the deployed corpus can freeze.
func petTables(ctx context.Context, query tx.Queryer, service appcombat.Service, content contentstore.Store, revision string) ([]int64, error) {
	catalog, err := content.TopFloorCatalogTx(ctx, query, revision)
	if err != nil {
		return nil, err
	}
	ids := make([]int64, 0, len(catalog.PetPool))
	for _, pet := range catalog.PetPool {
		if _, present, _ := service.Rules.FighterClass("pet", pet.TableID); present {
			ids = append(ids, pet.TableID)
		}
	}
	sort.Slice(ids, func(left, right int) bool { return ids[left] < ids[right] })
	if len(ids) == 0 {
		return nil, fmt.Errorf("corpus has no playable pet table in the active catalog")
	}
	return ids, nil
}

func templatePets(ctx context.Context, query tx.Queryer, service appcombat.Service, content contentstore.Store, revision string, start, count int) ([]appcombat.Participant, error) {
	tables, err := petTables(ctx, query, service, content, revision)
	if err != nil {
		return nil, err
	}
	if start+count > len(tables) {
		return nil, fmt.Errorf("corpus has only %d playable pet tables", len(tables))
	}
	out := make([]appcombat.Participant, 0, count)
	for index := start; index < start+count; index++ {
		id := tables[index]
		params := map[string]any{"player_id": 0, "pet_id": id, "table_id": id, "star": 3, "lev": 20, "color": 2,
			"birthday": 0, "is_born": 1, "equips": []any{0, 0, 0, 0, 0, 0}, "fumos": []any{0, 0, 0, 0, 0, 0},
			"practice_attr": []any{0, 0, 0}, "skills": []any{1, 1, 1, 1, 1}}
		out = append(out, appcombat.Participant{Origin: d.Template, Kind: d.PetActor, Identity: id, TemplateParams: params})
	}
	return out, nil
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

func flatten(waves [][]appcombat.Participant) []appcombat.Participant {
	out := []appcombat.Participant{}
	for _, wave := range waves {
		out = append(out, wave...)
	}
	return out
}

func heroIDs(actors []appcombat.Participant) []int64 {
	out := make([]int64, 0, len(actors))
	for _, actor := range actors {
		out = append(out, actor.Identity)
	}
	return out
}

func carriedStatus() map[string]any {
	return map[string]any{"hp": 100.5, "mp": 500, "is_reborn": 0}
}

func statusByPartner(ids []int64) map[string]any {
	out := map[string]any{}
	for _, id := range ids {
		out[strconv.FormatInt(id, 10)] = carriedStatus()
	}
	return out
}

func memberStatusKey(playerID, heroID int64) string {
	return strconv.FormatInt(playerID, 10) + ":" + strconv.FormatInt(heroID, 10)
}

// largestMission picks the mission with the most enemies, so the bench pays
// for the largest wave the board can freeze.
func largestMission(catalog dec.Catalog) (dec.MissionRule, bool) {
	keys := make([]int64, 0, len(catalog.Missions))
	for key := range catalog.Missions {
		keys = append(keys, key)
	}
	sort.Slice(keys, func(left, right int) bool { return keys[left] < keys[right] })
	mission, found := dec.MissionRule{}, false
	for _, key := range keys {
		candidate := catalog.Missions[key]
		enemies := positiveEnemyIDs(candidate.EnemyIDs)
		if candidate.FightID <= 0 || len(enemies) == 0 {
			continue
		}
		if !found || len(enemies) > len(positiveEnemyIDs(mission.EnemyIDs)) {
			mission, found = candidate, true
		}
	}
	return mission, found
}

// largestRobotLevel is the crew mean level that WorkplaceOpponentTx maps to
// the robot with the largest roster: START selects the closest-level robot.
func largestRobotLevel(catalog dtopfloor.Catalog) int64 {
	best, size := int64(0), -1
	for _, robot := range catalog.Robots {
		if len(robot.Heroes) > size {
			best, size = robot.Level, len(robot.Heroes)
		}
	}
	return best
}

// positiveEnemyIDs mirrors the START filter that skips nonpositive table ids
// (application/eventcentre/board.go:454-461).
func positiveEnemyIDs(ids []int64) []int64 {
	out := make([]int64, 0, len(ids))
	for _, id := range ids {
		if id > 0 {
			out = append(out, id)
		}
	}
	return out
}

// memoirFight freezes the largest encounter PlayerFight can resolve: each
// floor slices its opponent range and renumbers candidates from 1, and the
// board enemy id is looked up in that floor's renumbered map
// (memoir/commands.go:70-90, memoir/player.go:121-134, memoir/battle.go:40-48).
func memoirFight(ctx context.Context, query tx.Queryer, service appcombat.Service, content contentstore.Store, revision string, actor identity.ActorContext, catalog dmemoir.Catalog) (int64, [][]appcombat.Participant, error) {
	if len(catalog.Floors) == 0 {
		return 0, nil, fmt.Errorf("memoir catalog has no floor")
	}
	for _, floor := range catalog.Floors {
		if len(floor.Opponents) != 2 {
			return 0, nil, fmt.Errorf("memoir catalog has no floor opponent range")
		}
	}
	candidates, err := (topfloor.Service{Store: topfloorstore.Store{}, Content: content,
		Directory: i4store.PlayerDirectoryReader{Queryer: query}}).MarchCandidatesTx(ctx, query, actor, time.Now().UTC(), 1000, true)
	if err != nil {
		return 0, nil, err
	}
	if len(candidates) == 0 {
		return 0, nil, fmt.Errorf("memoir has no opponent candidates")
	}
	bestHeroes, bestFloor, bestIndex := -1, -1, -1
	var bestEnemy dmarch.Enemy
	for floorIndex, floor := range catalog.Floors {
		first := min(max(floor.Opponents[0]-1, 0), len(candidates)-1)
		last := min(max(floor.Opponents[1], 1), len(candidates))
		if last <= first {
			last = first + 1
		}
		slice := candidates[first:last]
		floorHeroes, floorBest := -1, -1
		for index, candidate := range slice {
			if len(candidate.Heroes) > floorHeroes {
				floorHeroes, floorBest = len(candidate.Heroes), index
			}
		}
		if floorHeroes > bestHeroes || (floorHeroes == bestHeroes && floorIndex >= bestFloor) {
			bestHeroes, bestFloor, bestIndex = floorHeroes, floorIndex, floorBest
			bestEnemy = slice[floorBest]
		}
	}
	if bestHeroes <= 0 || bestIndex < 0 {
		return 0, nil, fmt.Errorf("memoir floors have no opponent heroes")
	}
	waves, err := opponentWaves(bestEnemy)
	if err != nil {
		return 0, nil, err
	}
	return int64(bestIndex + 1), waves, nil
}

// opponentWaves freezes one candidate exactly as PlayerFight freezes it:
// sorted, renumbered hero keys carrying the candidate's own table params
// (application/memoir/player.go:130-151).
func opponentWaves(opponent dmarch.Enemy) ([][]appcombat.Participant, error) {
	keys := make([]string, 0, len(opponent.Heroes))
	for key := range opponent.Heroes {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	wave := make([]appcombat.Participant, 0, len(keys))
	for _, key := range keys {
		identifier, err := strconv.ParseInt(key, 10, 64)
		if err != nil || identifier <= 0 {
			return nil, fmt.Errorf("memoir opponent hero %q: %w", key, d.ErrInvalid)
		}
		parameters := map[string]any{}
		for name, value := range opponent.Heroes[key] {
			parameters[name] = value
		}
		parameters["partner_id"], parameters["player_id"] = identifier, int64(0)
		wave = append(wave, appcombat.Participant{Origin: d.Template, Kind: d.HeroActor, Identity: identifier, TemplateParams: parameters})
	}
	return [][]appcombat.Participant{wave}, nil
}

// waveLine is the bench cost of a frozen enemy lineup: positive-id enemies
// summed over every wave, then the wave count for the larger-stage tie-break.
func waveLine(waves [][]appcombat.Participant) (int, int) {
	enemies := 0
	for _, wave := range waves {
		for _, actor := range wave {
			if actor.Identity > 0 {
				enemies++
			}
		}
	}
	return enemies, len(waves)
}

// largestIllusionFight scans every fantasy campaign START can bind and freezes
// the biggest battle row: most positive-id enemies, then most waves, then the
// later campaign in catalog order (coop.go:430 and team_fight.go:80 bind a
// campaign by id, so every catalog row is reachable).
func largestIllusionFight(ctx context.Context, query tx.Queryer, service appcombat.Service, content contentstore.Store, revision string) (dillusion.Campaign, [][]appcombat.Participant, error) {
	catalog, err := content.IllusionCatalogTx(ctx, query, revision)
	if err != nil {
		return dillusion.Campaign{}, nil, err
	}
	best, bestWaves := dillusion.Campaign{}, [][]appcombat.Participant(nil)
	bestEnemies, bestWaveCount := -1, -1
	for _, campaign := range catalog.Campaigns {
		waves, err := service.MonsterWaves(campaign.FightID)
		if err != nil {
			continue
		}
		enemies, waveCount := waveLine(waves)
		if enemies > bestEnemies || (enemies == bestEnemies && waveCount >= bestWaveCount) {
			best, bestWaves, bestEnemies, bestWaveCount = campaign, waves, enemies, waveCount
		}
	}
	if bestEnemies <= 0 {
		return dillusion.Campaign{}, nil, fmt.Errorf("illusion catalog has no campaign with a wave")
	}
	return best, bestWaves, nil
}

// largestOccultFight scans every MultiCampaignType campaign and every stage a
// room can select (teamfight.go:449 uses stageOf's index into FightIDs) and
// freezes the biggest battle row with the same tie-breaks as illusion.
func largestOccultFight(ctx context.Context, query tx.Queryer, service appcombat.Service, content contentstore.Store, revision string) (int64, [][]appcombat.Participant, error) {
	catalog, err := content.OccultCatalogTx(ctx, query, revision)
	if err != nil {
		return 0, nil, err
	}
	bestFight, bestWaves := int64(0), [][]appcombat.Participant(nil)
	bestEnemies, bestWaveCount := -1, -1
	for _, campaign := range catalog.Campaigns {
		if campaign.CampaignType != doccult.MultiCampaignType {
			continue
		}
		for _, fightID := range campaign.FightIDs {
			waves, err := service.MonsterWaves(fightID)
			if err != nil {
				continue
			}
			enemies, waveCount := waveLine(waves)
			if enemies > bestEnemies || (enemies == bestEnemies && waveCount >= bestWaveCount) {
				bestFight, bestWaves, bestEnemies, bestWaveCount = fightID, waves, enemies, waveCount
			}
		}
	}
	if bestEnemies <= 0 {
		return 0, nil, fmt.Errorf("occult catalog has no multi fight with a wave")
	}
	return bestFight, bestWaves, nil
}
