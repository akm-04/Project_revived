package combatresolver

import (
	"encoding/json"
	"testing"

	"gxb.local/backend/v2/internal/content/combatcorpus"
	"gxb.local/backend/v2/internal/domain/combat"
)

// I11A_EVENT_LVBU_L3_V1 §1: the tournament transform equalizes both teams to
// the client's Lvbu campus format (5 stars, red+1, level 100, max skills).
func TestLvbuTournamentTransformFormatsBothTeams(t *testing.T) {
	corpus, err := combatcorpus.Load()
	if err != nil {
		t.Fatal(err)
	}
	snapshot := templateSnapshot(t, []combat.Actor{TemplateHero(t, 10001001, 1, 1, 1), TemplateHero(t, 10001002, 2, 30, 3)},
		[]combat.Actor{TemplateHero(t, 10001003, 1, 1, 1), TemplateHero(t, 10001004, 3, 40, 4)})
	snapshot.Battle.CampaignType = 3
	snapshot.Battle.BattleID = 114001
	snapshot.Battle.Context = &combat.BattleContext{Transform: "LVBU_TOURNAMENT_TEMPLATE_V1"}
	before, err := json.Marshal(snapshot)
	if err != nil {
		t.Fatal(err)
	}
	result, err := Resolve(corpus, snapshot, [32]byte{1})
	if err != nil {
		t.Fatal(err)
	}
	var report struct {
		Fighters map[string]struct {
			Hero struct {
				Star   json.Number   `json:"star"`
				Level  json.Number   `json:"lev"`
				Color  json.Number   `json:"color"`
				Skills []json.Number `json:"skills"`
			} `json:"hero"`
			Summon int64 `json:"summon_type"`
		} `json:"fighter"`
	}
	if err := json.Unmarshal(result.Report, &report); err != nil {
		t.Fatal(err)
	}
	observed := 0
	for _, fighter := range report.Fighters {
		if fighter.Summon != 0 {
			continue
		}
		if fighter.Hero.Star != "5" || fighter.Hero.Level != "100" || fighter.Hero.Color != "16" {
			t.Fatalf("template level missing: %+v", fighter.Hero)
		}
		// The report carries NormalHero.toParams' +1 view of the source base
		// levels {100,100,80,60}: getSkillLevelByID clamps them to level 100.
		want := []string{"101", "101", "81", "61"}
		for slot, level := range want {
			if len(fighter.Hero.Skills) <= slot || fighter.Hero.Skills[slot] != json.Number(level) {
				t.Fatalf("skill %d of %+v is not at the level cap", slot+1, fighter.Hero.Skills)
			}
		}
		observed++
	}
	if observed != 4 {
		t.Fatalf("observed %d template fighters", observed)
	}
	after, _ := json.Marshal(snapshot)
	if string(before) != string(after) {
		t.Fatal("battle transform mutated the frozen canonical input")
	}
	if result.Outcome.Frames <= 0 {
		t.Fatal("the battle did not run")
	}
}
