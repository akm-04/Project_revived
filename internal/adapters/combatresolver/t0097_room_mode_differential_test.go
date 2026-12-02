package combatresolver

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"gxb.local/backend/v2/internal/content/combatcorpus"
	"gxb.local/backend/v2/internal/domain/combat"
)

// T0097: the wave-2b room modes must run on the client engine. Each fixture is
// the mode's frozen battle shape (a multi-member owned team, its campaign type
// and monsters), and the client engine's report bytes must equal the Go
// resolver's for the same input and seed, so the upload's report hash and
// outcome are the server's. OCCULT_TEAM carries MEMOIR_CARRY_V1, so the carried
// health and the projected end state prove the transform is applied on the
// client too.

// t0097OwnedBase is one genuine owned actor of the I8-3B fixture: its params
// pass the producer profile, so a cloned room team validates.
func t0097OwnedBase(t *testing.T) (combat.Actor, combat.Actor, combat.PlayerContext) {
	t.Helper()
	raw := readFile(t, filepath.Join("testdata", "i8_3b_owned_snapshot.json"))
	sum := sha256.Sum256(raw)
	owned, err := combat.DecodeSnapshot(raw, fmt.Sprintf("%x", sum))
	if err != nil {
		t.Fatal(err)
	}
	if len(owned.Battle.TeamA) == 0 || len(owned.Battle.PetsA) == 0 || len(owned.Players) == 0 {
		t.Fatal("the I8-3B fixture has no owned actor, pet or player")
	}
	return owned.Battle.TeamA[0], owned.Battle.PetsA[0], owned.Players[0]
}

// t0097CloneActor is one room member's owned actor: the genuine fixture's params
// with this player's and partner's ids, so a three-player team validates.
func t0097CloneActor(t *testing.T, base combat.Actor, player, identity int64, origin combat.Origin) combat.Actor {
	t.Helper()
	var params map[string]json.RawMessage
	if err := json.Unmarshal(base.Params, &params); err != nil {
		t.Fatal(err)
	}
	playerRaw, _ := json.Marshal(player)
	identityRaw, _ := json.Marshal(identity)
	params["player_id"] = playerRaw
	if _, hero := params["partner_id"]; hero {
		params["partner_id"] = identityRaw
	}
	canonical, err := combat.CanonicalJSON(params)
	if err != nil {
		t.Fatal(err)
	}
	clone := base
	clone.Origin, clone.Player, clone.Identity, clone.Params = origin, player, identity, canonical
	return clone
}

func t0097Monster(t *testing.T, corpus *combatcorpus.Corpus, tableID int64) combat.Actor {
	t.Helper()
	params, err := combat.CanonicalJSON(map[string]any{"table_id": tableID})
	if err != nil {
		t.Fatal(err)
	}
	class, present, known := corpus.FighterClass("monster", tableID)
	if !known || !present {
		t.Fatalf("monster %d has no fighter class", tableID)
	}
	return combat.Actor{Origin: combat.Template, Kind: combat.HeroActor, Identity: tableID, TableID: tableID, FighterClass: class, Params: params}
}

// t0097RoomSnapshot freezes a room fight: three owned members with their heroes
// (the convener first, the other seats OWNED_MEMBER), the convener's pet and the
// campaign's real monsters.
func t0097RoomSnapshot(t *testing.T, corpus *combatcorpus.Corpus, campaignType, fightID int64, players []int64) combat.Snapshot {
	t.Helper()
	heroBase, petBase, playerBase := t0097OwnedBase(t)
	waves, _, err := corpus.BattleLineup(fightID)
	if err != nil || len(waves) == 0 {
		t.Fatalf("fight %d lineup: %v", fightID, err)
	}
	battle := combat.Battle{CampaignType: campaignType, BattleID: fightID}
	teamPlayers := make([]combat.PlayerContext, 0, len(players))
	for index, player := range players {
		origin := combat.OwnedSelf
		if index > 0 {
			origin = combat.OwnedMember
		}
		for slot := int64(0); slot < 2; slot++ {
			identity := int64(index)*2 + slot + 1
			battle.TeamA = append(battle.TeamA, t0097CloneActor(t, heroBase, player, identity, origin))
		}
		member := playerBase
		member.Player = player
		teamPlayers = append(teamPlayers, member)
	}
	battle.PetsA = append(battle.PetsA, t0097CloneActor(t, petBase, players[0], petBase.Identity, combat.OwnedSelf))
	enemies := make([]combat.Actor, 0, len(waves[0]))
	for _, id := range waves[0] {
		enemies = append(enemies, t0097Monster(t, corpus, id))
	}
	battle.WavesB = [][]combat.Actor{enemies}
	return combat.Snapshot{
		Schema: combat.SnapshotSchema, ProducerProfile: combat.ProducerProfileID, Contract: combat.ContractID,
		ContentRevision: strings.Repeat("a", 64), CorpusID: corpus.ID(), SourceArchiveSHA256: corpus.SourceArchiveSHA256(),
		TrustProfile: combat.TrustProfileID, EntropyPolicy: combat.ClientEntropyPolicyVersion,
		AdapterPolicy: combat.AdapterPolicyVersion, CollectionPolicy: combat.CollectionPolicy,
		DecidedAt: time.Unix(1700000000, 0).UTC(), Battle: battle, Players: teamPlayers,
	}
}

func TestT0097RoomModeReportBytesMatchServerLuaJIT(t *testing.T) {
	luajit := luajitBinary(t)
	corpus, err := combatcorpus.Load()
	if err != nil {
		t.Fatal(err)
	}
	_, _, playerBase := t0097OwnedBase(t)
	players := []int64{playerBase.Player, playerBase.Player + 1, playerBase.Player + 2}
	coop := t0097RoomSnapshot(t, corpus, 61, 1500001, players)
	illusionTeam := t0097RoomSnapshot(t, corpus, 8, 1500001, players)
	occultTeam := t0097RoomSnapshot(t, corpus, 56, 9901101, players)
	parameters, err := combat.CanonicalJSON(map[string]any{"enemy_status": map[string]any{},
		"member_status": map[string]any{fmt.Sprintf("%d:1", players[0]): map[string]any{"hp": 500, "mp": 300, "is_reborn": 0}}})
	if err != nil {
		t.Fatal(err)
	}
	occultTeam.Battle.Context = &combat.BattleContext{Transform: "MEMOIR_CARRY_V1", Parameters: parameters}
	fixtures := []struct {
		name      string
		transform string
		snapshot  combat.Snapshot
	}{
		{"ADVENTURE_COOP room", combat.NoBattleTransform, coop},
		{"ILLUSION_TEAM room", combat.NoBattleTransform, illusionTeam},
		{"OCCULT_TEAM MEMOIR_CARRY_V1", "MEMOIR_CARRY_V1", occultTeam},
	}
	servers := make([]Result, len(fixtures))
	roots := make([][32]byte, len(fixtures))
	for index, fixture := range fixtures {
		if err := fixture.snapshot.Validate(); err != nil {
			t.Fatalf("%s: snapshot: %v", fixture.name, err)
		}
		prepared, err := PrepareInput(fixture.snapshot)
		if err != nil {
			t.Fatalf("%s: prepared input: %v", fixture.name, err)
		}
		if prepared.TransformID != fixture.transform {
			t.Fatalf("%s: transform %q, want %q", fixture.name, prepared.TransformID, fixture.transform)
		}
		roots[index] = sha256.Sum256([]byte("t0097-" + fixture.name))
		servers[index], err = Resolve(corpus, fixture.snapshot, roots[index])
		if err != nil {
			t.Fatalf("%s: server resolver: %v", fixture.name, err)
		}
	}
	engineRoot := deviceRoot(t)
	for _, mode := range []struct {
		name   string
		jitOff bool
	}{{name: "jit-on"}, {name: "jit-off", jitOff: true}} {
		t.Run(mode.name, func(t *testing.T) {
			for index, fixture := range fixtures {
				planPath := filepath.Join(t.TempDir(), "plan.lua")
				writePlan(t, planPath, corpus.ID(), []enginePlanJob{{
					name: fixture.name, input: jobInput(t, fixture.snapshot), seed: combat.ClientSeed(roots[index]),
				}})
				output := runDeviceHarnessJIT(t, luajit, engineRoot, planPath, "source", mode.jitOff)
				if output.Thrown != "" {
					t.Fatalf("%s: runner.run threw: %s", fixture.name, output.Thrown)
				}
				if output.Result == nil || output.Result.Result != "UPLOADED" {
					t.Fatalf("%s: result %+v", fixture.name, output.Result)
				}
				server, client := servers[index], output.Result
				if client.Outcome == nil {
					t.Fatalf("%s: no outcome", fixture.name)
				}
				want := clientOutcome{Star: float64(server.Outcome.Star), TimedOut: server.Outcome.TimedOut, Frames: float64(server.Outcome.Frames), ReportError: server.Outcome.ReportError}
				if *client.Outcome != want {
					t.Fatalf("%s: outcome client %+v server %+v", fixture.name, *client.Outcome, want)
				}
				if client.Draws != server.EntropyDraws || client.Reseeds != server.EntropyReseeds {
					t.Fatalf("%s: draws/reseeds client %d/%d server %d/%d", fixture.name, client.Draws, client.Reseeds, server.EntropyDraws, server.EntropyReseeds)
				}
				offset := firstReportByteDifference(server.Report, []byte(client.Report))
				if offset >= 0 {
					t.Fatalf("%s: report bytes differ first at %d\n  server %q\n  client %q", fixture.name, offset,
						reportByteExcerpt(server.Report, offset, 40), reportByteExcerpt([]byte(client.Report), offset, 40))
				}
				if sha256.Sum256(server.Report) != sha256.Sum256([]byte(client.Report)) {
					t.Fatalf("%s: equal bytes hashed differently", fixture.name)
				}
				if fixture.transform == "MEMOIR_CARRY_V1" {
					t0097ProveMemoirCarry(t, fixture.name, []byte(client.Report), players[0])
				}
			}
		})
	}
}

// t0097ProveMemoirCarry proves the client applied MEMOIR_CARRY_V1, not just the
// generic engine: the carried hero starts at the parameter's health and every
// fighter carries the transform's projected end state.
func t0097ProveMemoirCarry(t *testing.T, label string, report []byte, carried int64) {
	t.Helper()
	var parsed struct {
		Fighter map[string]struct {
			Summon  int            `json:"summon_type"`
			Initial map[string]any `json:"health_status"`
			Final   *struct {
				HP     float64 `json:"hp"`
				MP     float64 `json:"mp"`
				Reborn int64   `json:"is_reborn"`
			} `json:"memoir_final_status"`
			Hero struct {
				PlayerID int64 `json:"player_id"`
				Partner  int64 `json:"partner_id"`
			} `json:"hero"`
		} `json:"fighter"`
	}
	if err := json.Unmarshal(report, &parsed); err != nil {
		t.Fatalf("%s: report: %v", label, err)
	}
	carriedSeen := false
	for _, fighter := range parsed.Fighter {
		if fighter.Final == nil {
			t.Fatalf("%s: a fighter has no memoir_final_status", label)
		}
		if fighter.Summon != 0 {
			continue
		}
		if fighter.Hero.PlayerID == carried && fighter.Hero.Partner == 1 && fighter.Initial["hp"] == 500.0 {
			carriedSeen = true
		}
	}
	if !carriedSeen {
		t.Fatalf("%s: the carried hero's initial health is missing", label)
	}
}
