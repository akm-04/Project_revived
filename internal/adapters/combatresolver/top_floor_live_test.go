package combatresolver

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"gxb.local/backend/v2/internal/content/builtin"
	"gxb.local/backend/v2/internal/content/combatcorpus"
	"gxb.local/backend/v2/internal/domain/combat"
	"gxb.local/backend/v2/internal/domain/topfloor"
)

// T0084: a live TOP_FLOOR fight carries the player's owned heroes and, when
// one is deployed, an owned pet in PetsA. The bench fixture omitted the pet, so
// this differential proves the client engine and the server resolver still
// agree on the live shape (owned pet, robot defenders from the real ladder
// catalog, and the low/mid/high/boss floor strengths).
func TestTopFloorLiveShapedClientEngineDifferential(t *testing.T) {
	luajitBinary(t)
	corpus, err := combatcorpus.Load()
	if err != nil {
		t.Fatal(err)
	}
	dir := exportCorpus(t, corpus)
	catalog := topFloorRobotCatalog(t)
	heroBase, petBase, player, playerID := topFloorOwnedBases(t)
	attacker := func(index int) combat.Actor {
		return t0097CloneActor(t, heroBase, playerID, int64(index+1), combat.OwnedSelf)
	}
	ownedPet := t0097CloneActor(t, petBase, playerID, petBase.Identity, combat.OwnedSelf)
	defenders := func(rank int64) []combat.Actor {
		team := topfloor.RobotTeams + 1 - rank
		params, ok := catalog.RobotHeroesAt(team, rank)
		if !ok {
			t.Fatalf("robot team %d at rank %d has no heroes", team, rank)
		}
		out := make([]combat.Actor, 0, len(params))
		for _, hero := range params {
			out = append(out, topFloorRobotHero(t, corpus, hero))
		}
		return out
	}
	defenderPet := func(rank int64) []combat.Actor {
		team := topfloor.RobotTeams + 1 - rank
		params, ok := catalog.RobotPet(team, rank)
		if !ok {
			return nil
		}
		return []combat.Actor{topFloorRobotPet(t, corpus, params)}
	}
	sixDefenders := func() []combat.Actor {
		out := defenders(1)
		used := map[int64]bool{}
		for _, actor := range out {
			used[actor.Identity] = true
		}
		for _, hero := range catalog.RobotHeroes {
			if used[hero.PartnerID] {
				continue
			}
			params, ok := catalog.RobotHeroParams(hero.ID)
			if !ok {
				continue
			}
			return append(out, topFloorRobotHero(t, corpus, params))
		}
		t.Fatal("the catalog has no sixth distinct robot hero")
		return nil
	}
	fixtures := []struct {
		name    string
		teamA   []combat.Actor
		petsA   []combat.Actor
		defense []combat.Actor
		petsB   []combat.Actor
	}{
		{"owned pet with enemy pet", topFloorAttackers(attacker, 5), []combat.Actor{ownedPet}, defenders(1), defenderPet(1)},
		{"owned pet without enemy pet", topFloorAttackers(attacker, 5), []combat.Actor{ownedPet}, defenders(50), nil},
		{"low floor", topFloorAttackers(attacker, 5), nil, defenders(topfloor.RobotTeams), nil},
		{"mid floor", topFloorAttackers(attacker, 5), nil, defenders(250), nil},
		{"high floor", topFloorAttackers(attacker, 5), nil, defenders(50), nil},
		{"boss floor", topFloorAttackers(attacker, 5), nil, defenders(1), defenderPet(1)},
		{"one against five", topFloorAttackers(attacker, 1), nil, defenders(500), nil},
		{"six against six", topFloorAttackers(attacker, 6), nil, sixDefenders(), nil},
	}
	for _, fixture := range fixtures {
		t.Run(fixture.name, func(t *testing.T) {
			snapshot := combat.Snapshot{
				Schema: combat.SnapshotSchema, ProducerProfile: combat.ProducerProfileID, Contract: combat.ContractID,
				ContentRevision: strings.Repeat("a", 64), CorpusID: corpus.ID(), SourceArchiveSHA256: corpus.SourceArchiveSHA256(),
				TrustProfile: combat.TrustProfileID, EntropyPolicy: combat.ClientEntropyPolicyVersion,
				AdapterPolicy: combat.AdapterPolicyVersion, CollectionPolicy: combat.CollectionPolicy,
				DecidedAt: time.Unix(1700000000, 0).UTC(),
				Battle: combat.Battle{
					CampaignType: topfloor.CampaignType, BattleID: topfloor.BattleID,
					TeamA: fixture.teamA, PetsA: fixture.petsA, WavesB: [][]combat.Actor{fixture.defense}, PetsB: fixture.petsB,
				},
				Players: []combat.PlayerContext{player},
			}
			if err := snapshot.Validate(); err != nil {
				t.Fatalf("live-shaped snapshot: %v", err)
			}
			root := sha256.Sum256([]byte("t0084-" + fixture.name))
			differential(t, dir, corpus, snapshot, root)
		})
	}
}

func topFloorAttackers(clone func(int) combat.Actor, count int) []combat.Actor {
	out := make([]combat.Actor, 0, count)
	for index := 0; index < count; index++ {
		out = append(out, clone(index))
	}
	return out
}

// topFloorOwnedBases returns the recorded fight's owned hero and player plus the
// I8-3B fixture's genuine owned pet, so both shapes pass the producer profile.
func topFloorOwnedBases(t *testing.T) (combat.Actor, combat.Actor, combat.PlayerContext, int64) {
	t.Helper()
	raw := readFile(t, filepath.Join("testdata", "i9_10_topfloor_manchong_mirror.json"))
	sum := sha256.Sum256(raw)
	recorded, err := combat.DecodeSnapshot(raw, fmt.Sprintf("%x", sum))
	if err != nil {
		t.Fatal(err)
	}
	_, petBase, _ := t0097OwnedBase(t)
	if len(recorded.Battle.TeamA) == 0 || len(recorded.Players) == 0 {
		t.Fatal("the recorded TOP_FLOOR fixture has no owned hero or player")
	}
	player := recorded.Players[0]
	return recorded.Battle.TeamA[0], petBase, player, player.Player
}

func topFloorRobotCatalog(t *testing.T) topfloor.Catalog {
	t.Helper()
	raw, err := builtin.GeneratedFile("top_floor_catalog.json")
	if err != nil {
		t.Fatal(err)
	}
	var catalog topfloor.Catalog
	if err := json.Unmarshal(raw, &catalog); err != nil {
		t.Fatal(err)
	}
	if err := catalog.Validate(); err != nil {
		t.Fatal(err)
	}
	return catalog
}

func topFloorRobotHero(t *testing.T, corpus *combatcorpus.Corpus, params map[string]any) combat.Actor {
	t.Helper()
	raw, err := combat.CanonicalJSON(params)
	if err != nil {
		t.Fatal(err)
	}
	tableID := params["table_id"].(int64)
	identity := params["partner_id"].(int64)
	class, present, known := corpus.FighterClass("partner", tableID)
	if !known || !present {
		t.Fatalf("robot hero %d has no fighter class", tableID)
	}
	return combat.Actor{Origin: combat.Template, Kind: combat.HeroActor, Identity: identity, TableID: tableID, FighterClass: class, Params: raw}
}

func topFloorRobotPet(t *testing.T, corpus *combatcorpus.Corpus, params map[string]any) combat.Actor {
	t.Helper()
	raw, err := combat.CanonicalJSON(params)
	if err != nil {
		t.Fatal(err)
	}
	tableID := params["table_id"].(int64)
	identity := params["pet_id"].(int64)
	class, present, known := corpus.FighterClass("pet", tableID)
	if !known || !present {
		t.Fatalf("robot pet %d has no fighter class", tableID)
	}
	return combat.Actor{Origin: combat.Template, Kind: combat.PetActor, Identity: identity, TableID: tableID, FighterClass: class, Params: raw}
}
