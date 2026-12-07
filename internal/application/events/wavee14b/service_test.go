package wavee14b

import (
	"encoding/json"
	"testing"
	"time"

	d "gxb.local/backend/v2/internal/domain/events/wavee14b"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/ids"
	"gxb.local/backend/v2/internal/foundation/operation"
)

func TestDetailsShape(t *testing.T) {
	state := d.NewState()
	state.Coin = 4
	state.GachaCount = 9
	state.EffectID = 0
	state.Defense = []int64{31, 32}
	state.Exp = d.ExpTotals[59]
	base := Details(state, identity.PlayerID(7))
	info := base["base_info"].(map[string]any)
	if info["coin"] != int64(4) || info["gacha_count"] != int64(9) || info["effect_id"] != int64(0) {
		t.Fatalf("base_info = %v", info)
	}
	snowman := base["snowman_info"].(map[string]any)
	if snowman["partner_id"] != d.PartnerID || snowman["table_id"] != d.PartnerID || snowman["lev"] != int64(60) {
		t.Fatalf("snowman_info = %v", snowman)
	}
	if len(snowman["promote_attrs"].([]any)) != d.AttrSlots {
		t.Fatalf("promote_attrs = %v", snowman["promote_attrs"])
	}
	arena := base["arena_info"].(map[string]any)
	if arena["point"] != d.DefaultPoint || len(arena["defense"].([]any)) != 2 {
		t.Fatalf("arena_info = %v", arena)
	}
	effects := base["unlock_effects"].([]any)
	if len(effects) != 2 || effects[0] != int64(1) || effects[1] != int64(2) {
		t.Fatalf("unlock_effects = %v", effects)
	}
}

func TestEnemyInfoBody(t *testing.T) {
	enemy := d.NewState()
	enemy.Exp = d.ExpTotals[79]
	enemy.Defense = []int64{101, 102}
	body := enemyInfoBody(enemy, 55)
	heroes := body["hero_infos"].([]any)
	if len(heroes) != 2 {
		t.Fatalf("hero_infos = %v", heroes)
	}
	first := heroes[0].(map[string]any)
	if first["partner_id"] != int64(101) || first["lev"] != int64(80) {
		t.Fatalf("hero_info = %v", first)
	}
	partner := body["act_partner_info"].(map[string]any)
	if partner["player_id"] != int64(55) || partner["partner_id"] != d.PartnerID || partner["lev"] != int64(80) {
		t.Fatalf("act_partner_info = %v", partner)
	}
}

func TestRecordReplyShape(t *testing.T) {
	record := d.Record{
		AttackPlayerID: 7, AttackName: "attacker", AttackEffectID: 2, AttackLevel: 90, AttackRegion: 1,
		DefensePlayerID: 8, DefenseName: "defender", DefenseEffectID: 0, DefenseLevel: 80, DefenseRegion: 1,
		IsWin: 1, Time: 1700000000, ReportKey: 12345,
	}
	reply := recordReply(record)
	if reply["is_win"] != int64(1) || reply["report_key"] != "12345" || reply["time"] != int64(1700000000) {
		t.Fatalf("record reply = %v", reply)
	}
	attack := reply["attack_player_info"].(map[string]any)
	if attack["player_name"] != "attacker" || attack["lev"] != int64(90) {
		t.Fatalf("attack info = %v", attack)
	}
	if reply["defense_act_info"].(map[string]any)["effect_id"] != int64(0) {
		t.Fatalf("defense effect = %v", reply["defense_act_info"])
	}
}

func TestRobotStateAndNames(t *testing.T) {
	for id := int64(-1); id >= -3; id-- {
		state := robotState(id)
		if state.Level < 40 || state.Level >= 100 || state.Color != d.ColorForLevel(state.Level) {
			t.Fatalf("robot %d = %+v", id, state)
		}
		if robotName(id) == "" {
			t.Fatalf("robot %d has no name", id)
		}
	}
	if a, b := robotState(-1), robotState(-2); a.Point == b.Point && a.Level == b.Level {
		t.Fatalf("robots are not distinct: %+v %+v", a, b)
	}
}

func TestFightTierIsBoundedAndUnique(t *testing.T) {
	left, _ := ids.NewUUID()
	right, _ := ids.NewUUID()
	at := idsTime()
	first := fightTier(at, left)
	second := fightTier(at, right)
	if first <= 0 || second <= 0 {
		t.Fatalf("tiers = %d %d", first, second)
	}
	if first == second {
		t.Fatalf("two fights in one millisecond collided: %d", first)
	}
	later := fightTier(at.Add(time.Millisecond), left)
	if later <= first {
		t.Fatalf("a later fight did not sort after: %d <= %d", later, first)
	}
}

func TestFightFingerprintChanges(t *testing.T) {
	op := testOperation()
	base, err := fightFingerprint(op, FightRequest{EnemyID: 5, Formation: []int64{1, 2}}, 9, 10, 10)
	if err != nil {
		t.Fatal(err)
	}
	changed, err := fightFingerprint(op, FightRequest{EnemyID: 6, Formation: []int64{1, 2}}, 9, 10, 10)
	if err != nil {
		t.Fatal(err)
	}
	if base == changed {
		t.Fatal("a different enemy kept the fingerprint")
	}
	if base != mustFingerprint(t, op, FightRequest{EnemyID: 5, Formation: []int64{1, 2}}, 9, 10, 10) {
		t.Fatal("the fingerprint is not deterministic")
	}
}

func TestPartnerInfoJSON(t *testing.T) {
	state := d.NewState()
	state.Exp = d.ExpTotals[49]
	state.PromoteAttrs = []int64{1, 2, 3, 4, 5, 6, 7}
	info := partnerInfo(state, 12)
	if _, err := json.Marshal(info); err != nil {
		t.Fatalf("partner info is not JSON: %v", err)
	}
	if info["color"] != d.ColorForLevel(d.LevelForExp(state.Exp)) {
		t.Fatalf("color = %v", info["color"])
	}
}

func idsTime() time.Time { return time.Unix(1700000000, 0) }

func testOperation() operation.Context {
	id, err := ids.NewUUID()
	if err != nil {
		panic(err)
	}
	return operation.Context{ID: id, StartedAt: idsTime()}
}

func mustFingerprint(t *testing.T, op operation.Context, request FightRequest, occurrenceID, selfLevel, enemyLevel int64) string {
	t.Helper()
	value, err := fightFingerprint(op, request, occurrenceID, selfLevel, enemyLevel)
	if err != nil {
		t.Fatal(err)
	}
	return value
}
