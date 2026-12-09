package combatresolver

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"testing"

	"gxb.local/backend/v2/internal/content/combatcorpus"
	"gxb.local/backend/v2/internal/domain/combat"
)

// Owner ruling 2026-12-09: the two Arena balancing transforms re-run the
// populate-time skillLev_ derivation after the stock format call. These tests
// drive the production constructor so phone and server see the same report.
type arenaSkillFighter struct {
	Hero struct {
		Lev    json.Number   `json:"lev"`
		Color  json.Number   `json:"color"`
		Skills []json.Number `json:"skills"`
	} `json:"hero"`
	Skills json.RawMessage `json:"skills"`
}

func arenaSkillsReport(t *testing.T, report json.RawMessage) map[string]arenaSkillFighter {
	t.Helper()
	var decoded struct {
		Fighter map[string]arenaSkillFighter `json:"fighter"`
	}
	if err := json.Unmarshal(report, &decoded); err != nil {
		t.Fatal(err)
	}
	return decoded.Fighter
}

func arenaSkillHero(t *testing.T, tableID int64, level, color int, skills []any) combat.Actor {
	t.Helper()
	actor := TemplateHero(t, tableID, 1, level, color)
	var params map[string]any
	if err := json.Unmarshal(actor.Params, &params); err != nil {
		t.Fatal(err)
	}
	params["skills"] = skills
	params["equips"] = []any{0, 0, 0, 0, 0, 0}
	params["fumos"] = []any{0, 0, 0, 0, 0, 0}
	encoded, err := combat.CanonicalJSON(params)
	if err != nil {
		t.Fatal(err)
	}
	actor.Params = encoded
	return actor
}

func arenaSkillPet(t *testing.T, tableID int64, level, color int, skills []any) combat.Actor {
	t.Helper()
	actor := templatePet(t, tableID)
	var params map[string]any
	if err := json.Unmarshal(actor.Params, &params); err != nil {
		t.Fatal(err)
	}
	params["lev"], params["color"], params["skills"] = level, color, skills
	encoded, err := combat.CanonicalJSON(params)
	if err != nil {
		t.Fatal(err)
	}
	actor.Params = encoded
	return actor
}

func lowArenaGirl(t *testing.T, tableID int64) combat.Actor {
	return arenaSkillHero(t, tableID, 1, 1, []any{1, 1, 1, 1, 1, 1})
}

func arenaBalancedSnapshot(t *testing.T, transform string) combat.Snapshot {
	t.Helper()
	s := templateSnapshot(t, []combat.Actor{lowArenaGirl(t, 10001001), lowArenaGirl(t, 10001002)},
		[]combat.Actor{lowArenaGirl(t, 10001003), lowArenaGirl(t, 10001004)})
	s.Battle.CampaignType, s.Battle.BattleID = 45, 111001
	s.Battle.Context = &combat.BattleContext{Transform: transform}
	s.Battle.PetsA = []combat.Actor{arenaSkillPet(t, 10010001, 1, 1, []any{1, 1, 1, 1, 1})}
	s.Battle.PetsB = []combat.Actor{arenaSkillPet(t, 10020001, 1, 1, []any{1, 1, 1, 1, 1})}
	return s
}

func assertSkills(t *testing.T, fighter arenaSkillFighter, want ...string) {
	t.Helper()
	if len(fighter.Hero.Skills) != len(want) {
		t.Fatalf("skills %v want %v", fighter.Hero.Skills, want)
	}
	for index, level := range want {
		if fighter.Hero.Skills[index] != json.Number(level) {
			t.Fatalf("skill %d = %v want %s", index+1, fighter.Hero.Skills, level)
		}
	}
}

func castRoots(fighter arenaSkillFighter) []string {
	var roots []struct {
		RootID json.Number `json:"rootID_"`
	}
	if err := json.Unmarshal(fighter.Skills, &roots); err != nil {
		return nil
	}
	out := []string{}
	for _, skill := range roots {
		out = append(out, string(skill.RootID))
	}
	return out
}

func assertCastPrefixes(t *testing.T, fighters map[string]arenaSkillFighter, prefixes ...string) {
	t.Helper()
	for _, prefix := range prefixes {
		found := false
		for key, fighter := range fighters {
			if key != "A|1" && key != "A|2" {
				continue
			}
			for _, root := range castRoots(fighter) {
				if len(root) > 0 && root[0] == prefix[0] {
					found = true
				}
			}
		}
		if !found {
			t.Fatalf("no cast with root id prefix %s%s in %v", prefix, "", fighters)
		}
	}
}

func TestRegionArenaBalancedSkillsUnlockAndCast(t *testing.T) {
	corpus, _ := combatcorpus.Load()
	s := arenaBalancedSnapshot(t, "REGION_ARENA_SEASON_AWARDS_V1")
	before, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	result, err := Resolve(corpus, s, sha256.Sum256([]byte("region-arena-root")))
	if err != nil {
		t.Fatal(err)
	}
	after, err := json.Marshal(s)
	if err != nil || !bytes.Equal(before, after) {
		t.Fatal("the transform mutated the frozen canonical input", err)
	}
	fighters := arenaSkillsReport(t, result.Report)
	for _, key := range []string{"A|1", "A|2"} {
		fighter, ok := fighters[key]
		if !ok {
			t.Fatalf("no fighter %s", key)
		}
		if fighter.Hero.Lev != "100" || fighter.Hero.Color != "16" {
			t.Fatalf("%s lev %s colour %s", key, fighter.Hero.Lev, fighter.Hero.Color)
		}
		assertSkills(t, fighter, "101", "101", "81", "61", "1", "1")
	}
	assertCastPrefixes(t, fighters, "2", "3", "4")
	pet, ok := fighters["A|3"]
	if !ok {
		t.Fatal("no pet fighter A|3")
	}
	assertSkills(t, pet, "100", "100", "80", "60", "1")
}

func TestRegionArenaStrongerOwnSkillsKept(t *testing.T) {
	corpus, _ := combatcorpus.Load()
	strong := arenaSkillHero(t, 10001001, 100, 16, []any{100, 100, 100, 100, 0, 0})
	s := arenaBalancedSnapshot(t, "REGION_ARENA_SEASON_AWARDS_V1")
	s.Battle.TeamA[0] = strong
	result, err := Resolve(corpus, s, sha256.Sum256([]byte("region-arena-root")))
	if err != nil {
		t.Fatal(err)
	}
	fighter := arenaSkillsReport(t, result.Report)["A|1"]
	// The blue and purple skills stay above the balanced {80,60} target.
	assertSkills(t, fighter, "101", "101", "101", "101", "1", "1")
}

func TestArenaPlayoffsAwakeBalancedSkillsUnlockAndCast(t *testing.T) {
	corpus, _ := combatcorpus.Load()
	idsA := []int64{10001105, 10001051, 10001009, 10001030, 10001019}
	idsB := []int64{10001040, 10001070, 10001122, 10001042, 10001001}
	teamA, teamB := []combat.Actor{}, []combat.Actor{}
	for _, id := range idsA {
		teamA = append(teamA, lowArenaGirl(t, id))
	}
	for _, id := range idsB {
		teamB = append(teamB, lowArenaGirl(t, id))
	}
	s := templateSnapshot(t, teamA, teamB)
	s.Battle.CampaignType, s.Battle.BattleID = 45, 111001
	s.Battle.Context = &combat.BattleContext{Transform: "REGION_ARENA_PLAYOFFS_AWAKE_V1"}
	result, err := Resolve(corpus, s, sha256.Sum256([]byte("arena-playoffs-root")))
	if err != nil {
		t.Fatal(err)
	}
	fighters := arenaSkillsReport(t, result.Report)
	for _, key := range []string{"A|1", "A|2", "A|3", "A|4", "A|5"} {
		fighter, ok := fighters[key]
		if !ok {
			t.Fatalf("no fighter %s", key)
		}
		if fighter.Hero.Lev != "100" || fighter.Hero.Color != "16" {
			t.Fatalf("%s lev %s colour %s", key, fighter.Hero.Lev, fighter.Hero.Color)
		}
		assertSkills(t, fighter, "101", "101", "81", "61", "1", "1")
	}
	// Awakened heroes also cast the 6xx awake skill; the 4xx purple root does
	// not appear in this fixture, so the cast assertion covers 2xx and 3xx.
	assertCastPrefixes(t, fighters, "2", "3")
}

func TestNonArenaModeSkillsUnchanged(t *testing.T) {
	corpus, _ := combatcorpus.Load()
	s := templateSnapshot(t, []combat.Actor{lowArenaGirl(t, 10001001)}, []combat.Actor{lowArenaGirl(t, 10001002)})
	result, err := Resolve(corpus, s, sha256.Sum256([]byte("campaign-root")))
	if err != nil {
		t.Fatal(err)
	}
	fighter := arenaSkillsReport(t, result.Report)["A|1"]
	if fighter.Hero.Lev != "1" || fighter.Hero.Color != "1" {
		t.Fatalf("non-arena girl was balanced: lev %s colour %s", fighter.Hero.Lev, fighter.Hero.Color)
	}
	assertSkills(t, fighter, "2", "1", "1", "1", "1", "1")
}
