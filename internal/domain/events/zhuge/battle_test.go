package zhuge_test

import (
	"errors"
	"testing"

	d "gxb.local/backend/v2/internal/domain/events/zhuge"
)

// battleState puts one living owned hero on the first maze point and points
// that point at the type 7 dialog the generated catalogue carries.
func battleState(t *testing.T) (d.State, d.Catalog) {
	t.Helper()
	catalog := testCatalog(t)
	state := resetState(t, catalog, 11)
	state.Base.Status = 1
	state.Members = []d.MemberInfo{{TableID: 10001001, InitID: 10001001, HP: 1000, MaxHP: 1000, Health: 0, MP: 0, PartnerType: 0}}
	state.Map.Points[1] = d.MapPoint{X: 0, Y: 0, Point: 1, EventID: 1, DialogID: 13010, IsPassed: 0, IsSearched: 0}
	return state, catalog
}

func battleParams() d.EndDialogParams {
	return d.EndDialogParams{Team: []int64{10001001}}
}

func TestEndDialogBattleWinPassesThePointAndCarriesTheReport(t *testing.T) {
	state, catalog := battleState(t)
	report := "{\"fighter\":{}}"
	result, err := d.EndDialog(state, catalog, 1, 13010, 1, battleParams(), &d.BattleResult{Report: report, Star: 3}, testStream(7), 1700000000)
	if err != nil {
		t.Fatal(err)
	}
	if result.State.Map.Points[1].IsPassed != 1 || result.State.Base.PassCount != 1 {
		t.Fatalf("point passed=%d pass_count=%d", result.State.Map.Points[1].IsPassed, result.State.Base.PassCount)
	}
	if result.State.Base.FightFail != 0 {
		t.Fatalf("fight_fail=%d", result.State.Base.FightFail)
	}
	if got, _ := result.Reply["battle_report"].(string); got != report {
		t.Fatalf("battle_report=%q", got)
	}
	base, _ := result.Reply["base_info"].(map[string]any)
	if base == nil || base["fight_fail"] != int64(0) {
		t.Fatalf("base_info=%+v", base)
	}
}

func TestEndDialogBattleLossKeepsThePointAndSetsFightFail(t *testing.T) {
	state, catalog := battleState(t)
	report := "{\"fighter\":{}}"
	result, err := d.EndDialog(state, catalog, 1, 13010, 1, battleParams(), &d.BattleResult{Report: report, Star: 0}, testStream(7), 1700000000)
	if err != nil {
		t.Fatal(err)
	}
	if result.State.Map.Points[1].IsPassed != 0 || result.State.Base.PassCount != 0 {
		t.Fatalf("point passed=%d pass_count=%d", result.State.Map.Points[1].IsPassed, result.State.Base.PassCount)
	}
	if result.State.Base.FightFail != 1 {
		t.Fatalf("fight_fail=%d", result.State.Base.FightFail)
	}
	if got, _ := result.Reply["battle_report"].(string); got != report {
		t.Fatalf("battle_report=%q", got)
	}
	base, _ := result.Reply["base_info"].(map[string]any)
	if base == nil || base["fight_fail"] != int64(1) {
		t.Fatalf("base_info=%+v", base)
	}
}

func TestEndDialogBattleAppliesReportDeaths(t *testing.T) {
	state, catalog := battleState(t)
	result, err := d.EndDialog(state, catalog, 1, 13010, 1, battleParams(),
		&d.BattleResult{Report: "{}", Star: 3, Dead: []int64{10001001}}, testStream(7), 1700000000)
	if err != nil {
		t.Fatal(err)
	}
	if result.State.Members[0].Health != 2 || result.State.Members[0].HP != 0 {
		t.Fatalf("member %+v", result.State.Members[0])
	}
}

func TestEndDialogBattleRefusesWithoutAResult(t *testing.T) {
	state, catalog := battleState(t)
	_, err := d.EndDialog(state, catalog, 1, 13010, 1, battleParams(), nil, testStream(7), 1700000000)
	if !errors.Is(err, d.ErrUnavailable) {
		t.Fatalf("err=%v", err)
	}
}

func TestSelectBattleTeamRefusesEveryGuard(t *testing.T) {
	state, catalog := battleState(t)
	if _, err := d.SelectBattleTeam(state, catalog, 1, 13010, 1, d.EndDialogParams{}); !errors.Is(err, d.ErrRefused) {
		t.Fatalf("empty team err=%v", err)
	}
	if _, err := d.SelectBattleTeam(state, catalog, 1, 13010, 1, d.EndDialogParams{Team: []int64{10001001, 10001001}}); !errors.Is(err, d.ErrRefused) {
		t.Fatalf("duplicate team err=%v", err)
	}
	if _, err := d.SelectBattleTeam(state, catalog, 1, 13010, 1, d.EndDialogParams{Team: []int64{10001002}}); !errors.Is(err, d.ErrRefused) {
		t.Fatalf("unknown member err=%v", err)
	}
	if _, err := d.SelectBattleTeam(state, catalog, 1, 13010, 1, d.EndDialogParams{Team: []int64{10001001}, PartnerID: 1}); !errors.Is(err, d.ErrInvalid) {
		t.Fatalf("partner params err=%v", err)
	}
	dead := state
	dead.Members = []d.MemberInfo{{TableID: 10001001, InitID: 10001001, HP: 0, MaxHP: 1000, Health: 2, PartnerType: 0}}
	if _, err := d.SelectBattleTeam(dead, catalog, 1, 13010, 1, d.EndDialogParams{Team: []int64{10001001}}); !errors.Is(err, d.ErrRefused) {
		t.Fatalf("dead member err=%v", err)
	}
	if _, err := d.SelectBattleTeam(state, catalog, 1, 13010, 1, d.EndDialogParams{Team: []int64{10001001}, PetID: 10001001}); !errors.Is(err, d.ErrRefused) {
		t.Fatalf("pet as hero err=%v", err)
	}
}
