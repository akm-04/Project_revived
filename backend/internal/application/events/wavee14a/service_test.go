package wavee14a

import (
	"strconv"
	"testing"
	"time"

	appevents "gxb.local/backend/v2/internal/application/events"
	appgen "gxb.local/backend/v2/internal/application/generation"
	"gxb.local/backend/v2/internal/application/playerdirectory"
	"gxb.local/backend/v2/internal/domain/events"
	d "gxb.local/backend/v2/internal/domain/events/wavee14a"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/ids"
	"gxb.local/backend/v2/internal/foundation/operation"
)

func TestInfoReplyShape(t *testing.T) {
	occurrence := events.Occurrence{
		ID: 1, ActivityID: d.ActivityID,
		StartsAt: time.Unix(1_800_000_000, 0).UTC(), EndsAt: timePtr(time.Unix(1_801_209_600, 0).UTC()),
	}
	gacha := d.NewGachaState()
	gacha.AwardTimes = 7
	body := InfoReply(occurrence, gacha, 3, 1234, []int64{1, 0}, 2)
	if body["start_time"] != occurrence.StartsAt.Unix() || body["end_time"] != occurrence.EndsAt.Unix() {
		t.Fatalf("times = %#v", body)
	}
	for _, key := range []string{"fruit", "AllNight_slot", "stage", "pool_info", "gacha_info", "boss_info"} {
		if _, present := body[key]; !present {
			t.Fatalf("2880 reply lacks %s: %#v", key, body)
		}
	}
	pool := body["pool_info"].(map[string]any)
	if _, present := pool["drop_info"]; !present {
		t.Fatalf("2880 pool_info lacks drop_info: %#v", pool)
	}
	boss := body["boss_info"].(map[string]any)
	flags := boss["person_awarded"].([]int64)
	if len(flags) != d.MissionCount || flags[0] != 1 || flags[1] != 0 {
		t.Fatalf("person_awarded = %#v", flags)
	}
	if gachaInfo := body["gacha_info"].(map[string]any); gachaInfo["award_times"] != int64(7) {
		t.Fatalf("award_times = %#v", gachaInfo)
	}
}

func TestCampaignInfoReplyKeys(t *testing.T) {
	state := d.NewMapState()
	firstID := strconv.FormatInt(d.Campaigns[0].ID, 10)
	state.Stars[firstID] = 3
	body := CampaignInfoReply(state)
	list := body["campaign_list"].(map[string]any)
	if len(list) != len(d.Campaigns) {
		t.Fatalf("campaign_list = %d rows, want %d", len(list), len(d.Campaigns))
	}
	if row := list[firstID].(map[string]any); row["star"] != int64(3) {
		t.Fatalf("campaign %s = %#v", firstID, row)
	}
	base := body["base_info"].(map[string]any)
	if base["first_enter"] != int64(1) || base["total_star"] != int64(3) {
		t.Fatalf("base_info = %#v", base)
	}
	if flags := base["star_award"].([]int64); len(flags) != d.StarTiers {
		t.Fatalf("star_award = %#v", flags)
	}
}

func TestBossRankAndAwardReplies(t *testing.T) {
	ranks := []appevents.RankEntry{{PlayerID: 100001, Rank: 1, Score: 5000}}
	profiles := map[identity.PlayerID]playerdirectory.Profile{100001: {Name: "night", Level: 40}}
	body := BossRankReply(ranks, profiles, 9)
	list := body["rank_list"].([]any)
	if len(list) != 1 {
		t.Fatalf("rank_list = %#v", list)
	}
	info := list[0].(map[string]any)["player_info"].(map[string]any)
	if info["player_name"] != "night" || info["region"] != int64(9) {
		t.Fatalf("player_info = %#v", info)
	}
	result := BossResultReply(1, 5000, EmptyPreNPC(), []map[string]any{}, 30005)
	if result["error_code"] != int64(30005) || result["self_damage"] != int64(5000) {
		t.Fatalf("boss result = %#v", result)
	}
	if _, present := BossResultReply(1, 5000, EmptyPreNPC(), []map[string]any{}, 0)["error_code"]; present {
		t.Fatal("a success body carries error_code")
	}
}

func TestSweepReplyShape(t *testing.T) {
	campaign, found := d.CampaignByID(d.Campaigns[0].ID)
	if !found {
		t.Fatal("campaign missing")
	}
	rows := [][]map[string]any{{{"item_id": int64(1), "item_num": int64(2)}}}
	body := SweepReply(rows, campaign)
	for _, key := range []string{"items", "economys", "additional", "award_infos", "campaign"} {
		if _, present := body[key]; !present {
			t.Fatalf("2884 reply lacks %s: %#v", key, body)
		}
	}
	if len(body["economys"].([]any)) != 1 {
		t.Fatalf("economys = %#v", body["economys"])
	}
}

func TestPhaseGuards(t *testing.T) {
	at := time.Unix(1_800_000_000, 0).UTC()
	timed, err := appgen.NewTimedOperation(operation.Context{ID: randomID(t), StartedAt: at}, at)
	if err != nil {
		t.Fatal(err)
	}
	running := appevents.MutationScope{
		TimedOperation: timed,
		Occurrence:     events.Occurrence{ID: 1, ActivityID: d.ActivityID, StartsAt: at.Add(-time.Hour), EndsAt: timePtr(at.Add(time.Hour))},
	}
	if err := requireRunning(running); err != nil {
		t.Fatalf("running phase refused: %v", err)
	}
	closed := running
	closed.Occurrence = events.Occurrence{ID: 1, ActivityID: d.ActivityID, StartsAt: at.Add(-3 * time.Hour), EndsAt: timePtr(at.Add(-time.Hour)), ClaimUntil: timePtr(at.Add(time.Hour))}
	if err := requireRunning(closed); err == nil {
		t.Fatal("a closed activity still starts mutations")
	}
	if err := requireAwardable(closed); err != nil {
		t.Fatalf("claim window refused an award: %v", err)
	}
}

func TestModuleIsMinigame(t *testing.T) {
	module := Module(&Child{})
	if module.ActivityID != d.ActivityID || module.Archetype != events.ArchetypeMinigame || module.Minigame == nil || module.Details == nil {
		t.Fatalf("module = %#v", module)
	}
}

func timePtr(value time.Time) *time.Time { return &value }

func randomID(t *testing.T) ids.UUID {
	t.Helper()
	var id ids.UUID
	for index := range id {
		id[index] = byte(index + 1)
	}
	return id
}
