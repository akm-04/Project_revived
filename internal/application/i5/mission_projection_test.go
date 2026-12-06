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

func TestMealRowsFollowTheOfferedSetAndTheirOwnWindow(t *testing.T) {
	zone := time.FixedZone("GMT+8", 8*3600)
	at := func(hour, minute int) time.Time { return time.Date(2026, 10, 26, hour, minute, 0, 0, zone) }
	root, err := objective.NewMissionRoot(100001, at(12, 30))
	if err != nil {
		t.Fatal(err)
	}
	definitions := []objective.MissionDefinition{
		{ObjectiveID: 10011, Presentation: objective.MissionPresentation{Condition: 111, Parameters: []int64{43200, 50400}}},
		{ObjectiveID: 10020, Presentation: objective.MissionPresentation{Condition: 118, Parameters: []int64{25200}}},
	}
	lunch := objective.Instance{PlayerID: 100001, ProgramID: "mission:1", ObjectiveID: 10011, GenerationID: "day:1", CompletedAt: ptrTime(at(12, 30))}
	allDay := objective.Instance{PlayerID: 100001, ProgramID: "mission:1", ObjectiveID: 10020, GenerationID: "day:1", CompletedAt: ptrTime(at(8, 0))}
	rowIDs := func(view MissionView, when time.Time) []int64 {
		rows := MissionProjection(view, when, objective.Daily)["mission_list"].([]any)
		ids := make([]int64, 0, len(rows))
		for _, row := range rows {
			ids = append(ids, row.(map[string]any)["table_id"].(int64))
		}
		return ids
	}
	view := MissionView{Root: root, Definitions: definitions, Instances: []objective.Instance{lunch}}
	if got := rowIDs(view, at(12, 30)); !slices.Equal(got, []int64{10011}) {
		t.Fatalf("inactive Event 1030 midday rows = %v, want [10011]", got)
	}
	if got := rowIDs(view, at(14, 30)); len(got) != 0 {
		t.Fatalf("condition 111 out of window still listed: %v", got)
	}
	if got := missionRedmarks(view, at(14, 30)); len(got) != 0 {
		t.Fatalf("condition 111 out of window kept red mark: %v", got)
	}
	view.MealAllDay = true
	if got := rowIDs(view, at(12, 30)); len(got) != 0 {
		t.Fatalf("condition 111 listed while Event 1030 is active: %v", got)
	}
	view = MissionView{Root: root, MealAllDay: true, Definitions: definitions, Instances: []objective.Instance{allDay}}
	if got := rowIDs(view, at(8, 0)); !slices.Equal(got, []int64{10020}) {
		t.Fatalf("active Event 1030 breakfast rows = %v, want [10020]", got)
	}
	view.MealAllDay = false
	if got := rowIDs(view, at(8, 0)); len(got) != 0 {
		t.Fatalf("condition 118 listed while Event 1030 is inactive: %v", got)
	}
	// Condition 118 previews within two hours before start (06:00 for 07:00 breakfast).
	view = MissionView{Root: root, MealAllDay: true, Definitions: definitions, Instances: []objective.Instance{allDay}}
	if got := rowIDs(view, at(6, 0)); !slices.Equal(got, []int64{10020}) {
		t.Fatalf("active Event 1030 06:00 preview rows = %v, want [10020]", got)
	}
	// Badge-only zero-time projection (awakeningRedmarksTx) must not clear 2701.
	view = MissionView{Root: root, Definitions: definitions, Instances: []objective.Instance{lunch}}
	if got := missionRedmarks(view, time.Time{}); !slices.Equal(got, []int64{2701}) {
		t.Fatalf("zero-time badge projection cleared 2701: %v", got)
	}
}

func TestMissionMealClaimableRejectsClaimsOutsideTheOfferedSet(t *testing.T) {
	zone := time.FixedZone("GMT+8", 8*3600)
	at := func(hour, minute int) time.Time { return time.Date(2026, 10, 26, hour, minute, 0, 0, zone) }
	lunch := objective.MissionDefinition{Presentation: objective.MissionPresentation{Condition: 111, Parameters: []int64{43200, 50400}}}
	breakfast := objective.MissionDefinition{Presentation: objective.MissionPresentation{Condition: 118, Parameters: []int64{25200}}}
	other := objective.MissionDefinition{Presentation: objective.MissionPresentation{Condition: 16, Parameters: []int64{7}}}
	cases := []struct {
		name       string
		definition objective.MissionDefinition
		allDay     bool
		when       time.Time
		want       bool
	}{
		{"condition 111 open", lunch, false, at(12, 0), true},
		{"condition 111 late claim", lunch, false, at(14, 30), false},
		{"condition 111 while 1030 runs", lunch, true, at(12, 30), false},
		{"condition 118 open", breakfast, true, at(8, 0), true},
		{"condition 118 before start", breakfast, true, at(6, 0), false},
		{"condition 118 while 1030 inactive", breakfast, false, at(8, 0), false},
		{"zero decision time", lunch, false, time.Time{}, false},
		{"non-meal mission", other, false, at(14, 30), true},
	}
	for _, c := range cases {
		if got := missionMealClaimable(c.definition, c.allDay, c.when); got != c.want {
			t.Errorf("%s = %v, want %v", c.name, got, c.want)
		}
	}
}

func ptrTime(value time.Time) *time.Time { return &value }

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
