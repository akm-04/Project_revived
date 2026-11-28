package i5

import (
	"slices"
	"testing"
	"time"

	"gxb.local/backend/v2/internal/domain/objective"
)

func TestMissionPartnerReadAndCommonHookHaveTheirOwnSourceShapes(t *testing.T) {
	at := time.Unix(100000, 0).UTC()
	root, err := objective.NewMissionRoot(100001, at)
	if err != nil {
		t.Fatal(err)
	}
	view := MissionView{Root: root, Instances: []objective.Instance{{ProgramID: "mission:6", ObjectiveID: 70001, GenerationID: "hero:123", CompletedAt: &at}}}
	read := MissionProjection(view, at, objective.Partner)
	if rows := read["mission_list"].(map[string]any)["123"].([]any); len(rows) != 1 || rows[0].(map[string]any)["table_id"] != int64(70001) {
		t.Fatal(read)
	}
	hook := MissionProjection(view, at, 0)
	if rows := hook["partner_mission_"].([]any); len(rows) != 1 || rows[0].(map[string]any)["123"].(map[string]any)["table_id"] != int64(70001) {
		t.Fatal(hook)
	}
	if marks := hook["redmarks_"].(map[string]any)["27"].(map[string]any)["redmark_list"].([]int64); len(marks) != 1 || marks[0] != 2706 {
		t.Fatal(hook)
	}
}

func TestActivityFlagsAndReadyChestRedmark(t *testing.T) {
	at := time.Unix(100000, 0).UTC()
	root, err := objective.NewMissionRoot(100001, at)
	if err != nil {
		t.Fatal(err)
	}
	root.DayHuoyue = 30
	root.WeekHuoyue = 500
	view := MissionView{Root: root, Activity: &objective.ActivityCatalog{Rules: []objective.ActivityRule{{Period: "DAY", Index: 1, Medal: 30}, {Period: "WEEK", Index: 1, Medal: 500}}}}
	marked := func() bool {
		body := MissionProjection(view, at, 0)
		marks := body["redmarks_"].(map[string]any)["27"].(map[string]any)["redmark_list"].([]int64)
		return len(marks) == 1 && marks[0] == 2701
	}
	if !marked() {
		t.Fatal("ready chest missing daily redmark")
	}
	view.Root.DayAward = []int64{1}
	if !marked() {
		t.Fatal("weekly chest missing daily redmark")
	}
	view.Root.WeekAward = []int64{1}
	if marked() {
		t.Fatal("claimed chest still marked")
	}
	info := MissionProjection(view, at, objective.Daily)["extra_info"].(map[string]any)["huoyue_info"].(map[string]any)
	flags := info["day_award"].([]int64)
	if len(flags) != 5 || flags[0] != 1 || flags[1] != 0 {
		t.Fatalf("stock flags %v", flags)
	}
}

func TestInscriptionDailyRowCarriesInscriptID(t *testing.T) {
	at := time.Unix(100000, 0).UTC()
	root, err := objective.NewMissionRoot(100001, at)
	if err != nil {
		t.Fatal(err)
	}
	definition := objective.MissionDefinition{ObjectiveID: 10031, Presentation: objective.MissionPresentation{InscriptionPool: []objective.InscriptionChoice{{ItemID: 160400101, Weight: 8}}}}
	view := MissionView{Root: root, Definitions: []objective.MissionDefinition{definition}, Instances: []objective.Instance{
		{PlayerID: 100001, ProgramID: "mission:1", ObjectiveID: 10031, GenerationID: "day:1"},
		{PlayerID: 100001, ProgramID: "mission:1", ObjectiveID: 10002, GenerationID: "day:1"}}}
	rows := MissionProjection(view, at, objective.Daily)["mission_list"].([]any)
	if rows[0].(map[string]any)["inscript_id"] != int64(160400101) {
		t.Fatal(rows)
	}
	if _, ok := rows[1].(map[string]any)["inscript_id"]; ok {
		t.Fatal(rows)
	}
}

func TestAwakeningBadgeComposesWithOtherTaskBadges(t *testing.T) {
	at := time.Unix(100000, 0).UTC()
	view := MissionView{AwakeningReady: true, Instances: []objective.Instance{{ProgramID: "mission:6", ObjectiveID: 70001, GenerationID: "hero:123", CompletedAt: &at}}}
	marks := MissionProjection(view, at, 0)["redmarks_"].(map[string]any)["27"].(map[string]any)["redmark_list"].([]int64)
	if len(marks) != 2 || marks[0] != 2705 || marks[1] != 2706 {
		t.Fatal(marks)
	}
	view.AwakeningReady = false
	marks = MissionProjection(view, at, 0)["redmarks_"].(map[string]any)["27"].(map[string]any)["redmark_list"].([]int64)
	if len(marks) != 1 || marks[0] != 2706 {
		t.Fatal("unrelated badge cleared", marks)
	}
}

func missionRedmarks(view MissionView, at time.Time) []int64 {
	return MissionProjection(view, at, 0)["redmarks_"].(map[string]any)["27"].(map[string]any)["redmark_list"].([]int64)
}

func TestHiddenMissionRowsKeepTheirRowsButSkipTabBadges(t *testing.T) {
	at := time.Unix(100000, 0).UTC()
	root, err := objective.NewMissionRoot(100001, at)
	if err != nil {
		t.Fatal(err)
	}
	definition := func(id int64, hidden bool) objective.MissionDefinition {
		return objective.MissionDefinition{ObjectiveID: id, Presentation: objective.MissionPresentation{Hidden: hidden}}
	}
	completed := func(program string, id int64) objective.Instance {
		return objective.Instance{ProgramID: program, ObjectiveID: id, GenerationID: "day:1", CompletedAt: &at}
	}
	for _, testCase := range []struct {
		name        string
		definitions []objective.MissionDefinition
		instances   []objective.Instance
		want        []int64
	}{
		{name: "hidden grow only", definitions: []objective.MissionDefinition{definition(50001, true)}, instances: []objective.Instance{completed("mission:2", 50001)}, want: []int64{}},
		{name: "hidden daily 10005", definitions: []objective.MissionDefinition{definition(10005, true)}, instances: []objective.Instance{completed("mission:1", 10005)}, want: []int64{}},
		{name: "hidden daily 10024", definitions: []objective.MissionDefinition{definition(10024, true)}, instances: []objective.Instance{completed("mission:1", 10024)}, want: []int64{}},
		{name: "visible completed grow", definitions: []objective.MissionDefinition{definition(50001, false)}, instances: []objective.Instance{completed("mission:2", 50001)}, want: []int64{2702}},
		{name: "catalogue revision without hidden field", definitions: []objective.MissionDefinition{{ObjectiveID: 50001}}, instances: []objective.Instance{completed("mission:2", 50001)}, want: []int64{2702}},
		{name: "mixed hidden and visible", definitions: []objective.MissionDefinition{definition(50001, true), definition(50002, false)}, instances: []objective.Instance{completed("mission:2", 50001), completed("mission:2", 50002)}, want: []int64{2702}},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			view := MissionView{Root: root, Definitions: testCase.definitions, Instances: testCase.instances}
			if got := missionRedmarks(view, at); !slices.Equal(got, testCase.want) {
				t.Fatalf("redmarks = %v, want %v", got, testCase.want)
			}
		})
	}
	view := MissionView{Root: root, Definitions: []objective.MissionDefinition{definition(50001, true)}, Instances: []objective.Instance{completed("mission:2", 50001)}}
	rows := MissionProjection(view, at, objective.GrowMain)["mission_list"].([]any)
	if len(rows) != 1 || rows[0].(map[string]any)["table_id"] != int64(50001) {
		t.Fatalf("hidden rows must stay listed for the client filter: %v", rows)
	}
}

func TestHiddenDailyMissionDoesNotSuppressReadyDayChest(t *testing.T) {
	at := time.Unix(100000, 0).UTC()
	root, err := objective.NewMissionRoot(100001, at)
	if err != nil {
		t.Fatal(err)
	}
	root.DayHuoyue = 30
	view := MissionView{
		Root:        root,
		Activity:    &objective.ActivityCatalog{Rules: []objective.ActivityRule{{Period: "DAY", Index: 1, Medal: 30}}},
		Definitions: []objective.MissionDefinition{{ObjectiveID: 10005, Presentation: objective.MissionPresentation{Hidden: true}}},
		Instances:   []objective.Instance{{ProgramID: "mission:1", ObjectiveID: 10005, GenerationID: "day:1", CompletedAt: &at}},
	}
	if got := missionRedmarks(view, at); !slices.Equal(got, []int64{2701}) {
		t.Fatalf("ready day chest redmarks = %v, want [2701]", got)
	}
}
