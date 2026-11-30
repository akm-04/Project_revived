package zhuge_test

import (
	"errors"
	"testing"

	"gxb.local/backend/v2/internal/content/builtin"
	cd "gxb.local/backend/v2/internal/domain/combat"
	d "gxb.local/backend/v2/internal/domain/events/zhuge"
)

func testCatalog(t *testing.T) d.Catalog {
	t.Helper()
	catalog, err := builtin.Load()
	if err != nil {
		t.Fatal(err)
	}
	return catalog.EventZhuge.Catalog
}

func testStream(seed byte) *cd.Stream {
	var root [32]byte
	for index := range root {
		root[index] = seed
	}
	return cd.NewStream(root)
}

func stats(tableID, initID, star int64, pet bool) (int64, error) {
	base := int64(1000)
	if pet {
		base = 500
	}
	return base + tableID%1000 + star*10 + initID%7, nil
}

func initialState(t *testing.T, catalog d.Catalog) d.State {
	t.Helper()
	state, err := d.Initial(catalog, 100)
	if err != nil {
		t.Fatal(err)
	}
	return state
}

func resetState(t *testing.T, catalog d.Catalog, seed byte) d.State {
	t.Helper()
	reset, err := d.ResetAdventure(initialState(t, catalog), catalog, testStream(seed))
	if err != nil {
		t.Fatal(err)
	}
	return reset.State
}

// teamState resets the map first, because resetting clears the roster.
func teamState(t *testing.T, catalog d.Catalog) d.State {
	t.Helper()
	facts := d.TeamFacts{Heroes: map[int64]d.HeroFact{10001008: {BaseID: 10001008, TableID: 10001008, Star: 5}}, Pets: map[int64]d.PetFact{}, VIP: 10}
	result, err := d.BuildTeam(resetState(t, catalog, 11), catalog, d.TeamSelection{PartnerIDs: []int64{10001008}, RentPartnerIDs: []int64{10001002}, PetIDs: []int64{}, RentPetIDs: []int64{}}, facts, stats)
	if err != nil {
		t.Fatal(err)
	}
	return result.State
}

// TestShopRowThirtyOverlay pins the §7 owner row: ten Dot of Bamboo Stick
// for three Azure Shards, no condition, unlimited, backed by a named gift.
func TestShopRowThirtyOverlay(t *testing.T) {
	catalog := testCatalog(t)
	row, present := catalog.ShopItem(30)
	if !present || row.GiftID != 90009206 || row.Price != 3 || row.BuyLimit != -1 || row.Condition != 0 {
		t.Fatalf("shop row 30 %+v present=%v", row, present)
	}
	gift, present := catalog.Gift(90009206)
	if !present || gift.Drops != 0 || len(gift.Items) != 1 || gift.Items[0].ItemID != 60001129 || gift.Items[0].ItemNum != 10 {
		t.Fatalf("shop row 30 gift %+v present=%v", gift, present)
	}
	if len(catalog.ShopItems) != 30 || len(catalog.ShopItemOverlays) != 1 {
		t.Fatalf("shop rows %d overlays %d", len(catalog.ShopItems), len(catalog.ShopItemOverlays))
	}
}

func TestInitialCarriesEveryListingField(t *testing.T) {
	catalog := testCatalog(t)
	state := initialState(t, catalog)
	details := d.Details(state)
	base := details["base_info"].(map[string]any)
	if base["is_passed"] != int64(0) || base["day_count"] != int64(1) || base["cur_energy"] != int64(30) || base["block_num"] != int64(40) || base["free_times"] != int64(1) || base["status"] != int64(0) {
		t.Fatalf("initial base_info %#v", base)
	}
	if len(base) != 21 {
		t.Fatalf("base_info has %d fields", len(base))
	}
	if len(details["member_infos"].([]any)) != 0 {
		t.Fatal("initial roster is not empty")
	}
	if len(details["awards"].([]any)) != 0 {
		t.Fatal("awards must be empty")
	}
	boss := details["boss_info"].(map[string]any)
	if boss["total_hp"] != int64(10000000) || boss["free_times"] != int64(1) {
		t.Fatalf("boss %#v", boss)
	}
}

func TestResetDailyRestoresDailyCounters(t *testing.T) {
	catalog := testCatalog(t)
	state := initialState(t, catalog)
	state.Base.Missions[0] = 7
	state.Base.IsAwarded = 1
	state.Base.FreeTimes = 0
	state.Base.SweepEnergy = 3
	state.Boss.FreeTimes = 0
	state.Base.DayCount = 2
	out := d.ResetDaily(state, 103)
	if out.Base.DayCount != 5 || out.Base.IsAwarded != 0 || out.Base.FreeTimes != 1 || out.Base.SweepEnergy != 30 || out.Boss.FreeTimes != 1 || out.Base.Missions[0] != 0 {
		t.Fatalf("daily reset %+v", out.Base)
	}
}

func TestBuildTeamCostsRentAndLeadership(t *testing.T) {
	catalog := testCatalog(t)
	facts := d.TeamFacts{
		Heroes: map[int64]d.HeroFact{10001008: {BaseID: 10001008, TableID: 11001008, Star: 4}},
		Pets:   map[int64]d.PetFact{},
		VIP:    10,
	}
	result, err := d.BuildTeam(initialState(t, catalog), catalog,
		d.TeamSelection{PartnerIDs: []int64{10001008}, RentPartnerIDs: []int64{10001002}, PetIDs: []int64{}, RentPetIDs: []int64{10010001}}, facts, stats)
	if err != nil {
		t.Fatal(err)
	}
	if result.Cost.Crystal != 150 {
		t.Fatalf("team cost %d want 50 helper + 100 pet", result.Cost.Crystal)
	}
	if len(result.State.Members) != 3 || result.State.Base.ExtraPartnerNum != 2 {
		t.Fatalf("members=%d extra=%d", len(result.State.Members), result.State.Base.ExtraPartnerNum)
	}
	owned := result.State.Members[0]
	if owned.TableID != 11001008 || owned.InitID != 10001008 || owned.HP != owned.MaxHP || owned.PartnerType != 0 {
		t.Fatalf("owned member %+v", owned)
	}
	if result.State.Members[1].PartnerType != 1 || result.State.Members[1].TableID != 10001002 {
		t.Fatalf("rented member %+v", result.State.Members[1])
	}
	if result.State.Members[2].PartnerType != 3 {
		t.Fatalf("rented pet %+v", result.State.Members[2])
	}
}

func TestBuildTeamExcludesKongMing(t *testing.T) {
	catalog := testCatalog(t)
	facts := d.TeamFacts{Heroes: map[int64]d.HeroFact{10001144: {BaseID: 10001144, TableID: 10001144, Star: 5}}, Pets: map[int64]d.PetFact{}}
	_, err := d.BuildTeam(initialState(t, catalog), catalog, d.TeamSelection{PartnerIDs: []int64{10001144}}, facts, stats)
	if !errors.Is(err, d.ErrRefused) {
		t.Fatalf("err %v", err)
	}
}

func TestResetAdventureGeneratesFortyBlockMap(t *testing.T) {
	catalog := testCatalog(t)
	first, err := d.ResetAdventure(initialState(t, catalog), catalog, testStream(7))
	if err != nil {
		t.Fatal(err)
	}
	state := first.State
	if len(state.Map.Points) != d.BlockCount+1 || len(state.Map.Map) != d.MapRows {
		t.Fatalf("map %d points %d rows", len(state.Map.Points), len(state.Map.Map))
	}
	for x, row := range state.Map.Map {
		if len(row) != d.MapColumns {
			t.Fatalf("row %d columns %d", x, len(row))
		}
	}
	events := 0
	for index := 1; index <= d.BlockCount; index++ {
		point := state.Map.Points[index]
		if point.EventID != 0 {
			events++
			if point.Point != 0 {
				t.Fatalf("event area %d cost %d, want the client's point==0 object state", index, point.Point)
			}
			continue
		}
		if point.Point < 1 || point.Point > 7 {
			t.Fatalf("road area %d cost %d, want a zhuge_block_point 1..7", index, point.Point)
		}
	}
	if events != 8 {
		t.Fatalf("event cells %d", events)
	}
	wire := d.Details(state)["map_info"].(map[string]any)["points"].([]any)
	if len(wire) != d.BlockCount {
		t.Fatalf("wire points %d, want %d", len(wire), d.BlockCount)
	}
	firstWire := wire[0].(map[string]any)
	if firstWire["x"] != int64(1) || firstWire["y"] != int64(1) {
		t.Fatalf("wire points[1] = %#v, want the map's first cell", firstWire)
	}
	if state.Base.BlockNum != 40 || state.Base.CurEnergy != 30 || state.Base.PassCount != 0 || len(state.Members) != 0 {
		t.Fatalf("reset base %+v members %d", state.Base, len(state.Members))
	}
	second, err := d.ResetAdventure(initialState(t, catalog), catalog, testStream(7))
	if err != nil {
		t.Fatal(err)
	}
	for index := 1; index <= d.BlockCount; index++ {
		if state.Map.Points[index] != second.State.Map.Points[index] {
			t.Fatalf("map is not deterministic at %d", index)
		}
	}
}

func TestMoveChargesPointPlusOne(t *testing.T) {
	catalog := testCatalog(t)
	state := teamState(t, catalog)
	state.Base.CurPoint = 0
	index := int64(1)
	for state.Map.Points[index].EventID != 0 {
		index++
	}
	point := state.Map.Points[index].Point
	moved, err := d.Move(state, catalog, index, testStream(3))
	if err != nil {
		t.Fatal(err)
	}
	want := int64(30) - point - 1
	if moved.State.Base.CurEnergy != want || moved.State.Base.CurCost != point+1 {
		t.Fatalf("energy=%d cost=%d want %d", moved.State.Base.CurEnergy, moved.State.Base.CurCost, want)
	}
	if moved.State.Base.CurPoint != index || moved.State.Map.Points[index].IsPassed != 1 || moved.State.Base.Status != 1 || moved.State.Base.FreeTimes != 0 {
		t.Fatalf("move state %+v point %+v", moved.State.Base, moved.State.Map.Points[index])
	}
}

func TestDialogPairsResolveAndPassTheArea(t *testing.T) {
	catalog := testCatalog(t)
	var candidate d.State
	var eventIndex int64
	found := false
	for attempt := byte(0); attempt < 40 && !found; attempt++ {
		candidate = resetState(t, catalog, attempt+1)
		for index := int64(1); index <= d.BlockCount; index++ {
			if candidate.Map.Points[index].EventID != 0 && safeEvent(catalog, candidate.Map.Points[index].EventID) {
				eventIndex, found = index, true
				break
			}
		}
	}
	if !found {
		t.Fatal("no safe event cell generated")
	}
	facts := d.TeamFacts{Heroes: map[int64]d.HeroFact{10001008: {BaseID: 10001008, TableID: 10001008, Star: 5}}, Pets: map[int64]d.PetFact{}, VIP: 10}
	team, err := d.BuildTeam(candidate, catalog, d.TeamSelection{PartnerIDs: []int64{10001008}, RentPartnerIDs: []int64{10001002}, PetIDs: []int64{}, RentPetIDs: []int64{}}, facts, stats)
	if err != nil {
		t.Fatal(err)
	}
	moved, err := d.Move(team.State, catalog, eventIndex, testStream(4))
	if err != nil {
		t.Fatal(err)
	}
	event, _ := catalog.MazeEvent(moved.State.Map.Points[eventIndex].EventID)
	dialogID := event.Dialogs[0]
	selected, err := d.SelectDialog(moved.State, catalog, event.ID, dialogID, eventIndex)
	if err != nil {
		t.Fatal(err)
	}
	current := selected.State
	reply := selected.Reply
	for step := 0; step < 8; step++ {
		currentID := current.Map.Points[eventIndex].DialogID
		dialog, present := catalog.Dialog(currentID)
		if !present {
			t.Fatalf("dialog %d missing", currentID)
		}
		params := d.EndDialogParams{}
		if dialog.ResultType == 8 {
			params.OpenIndex = nextUnpassed(current, eventIndex)
		}
		resolved, err := d.EndDialog(current, catalog, event.ID, currentID, eventIndex, params, nil, testStream(5), 1700000000)
		if err != nil {
			t.Fatal(err)
		}
		current = resolved.State
		reply = resolved.Reply
		if current.Map.Points[eventIndex].IsPassed == 1 {
			break
		}
		if current.Map.Points[eventIndex].DialogID == currentID {
			t.Fatalf("dialog did not advance at %d", currentID)
		}
	}
	if current.Map.Points[eventIndex].IsPassed != 1 {
		t.Fatalf("area %d not passed after dialog", eventIndex)
	}
	if current.Base.PassCount < 1 {
		t.Fatalf("pass count %d", current.Base.PassCount)
	}
	if reply["map_info"] == nil || reply["base_info"] == nil {
		t.Fatalf("reply %#v", reply)
	}
}

func safeEvent(catalog d.Catalog, id int64) bool {
	event, present := catalog.MazeEvent(id)
	if !present {
		return false
	}
	for _, dialogID := range event.Dialogs {
		dialog, present := catalog.Dialog(dialogID)
		if !present {
			return false
		}
		for steps := 0; steps < 6 && dialog.ResultType == 0; steps++ {
			if len(dialog.Next) == 0 || dialog.Next[0] == -1 {
				break
			}
			if dialog = mustDialog(catalog, dialog.Next[0]); dialog.ID == 0 {
				return false
			}
		}
		if dialog.ResultType == 1 || dialog.ResultType == 2 || dialog.ResultType == 5 || dialog.ResultType == 7 {
			return false
		}
	}
	return true
}

func mustDialog(catalog d.Catalog, id int64) d.Dialog {
	dialog, _ := catalog.Dialog(id)
	return dialog
}

func nextUnpassed(state d.State, eventIndex int64) int64 {
	for index := int64(1); index <= d.BlockCount; index++ {
		if index != eventIndex && state.Map.Points[index].IsPassed == 0 {
			return index
		}
	}
	return 0
}

func TestRecoverEnergyUsesBoxesThenCrystal(t *testing.T) {
	catalog := testCatalog(t)
	state := initialState(t, catalog)
	state.Base.CurEnergy = 10
	withBoxes, err := d.RecoverEnergy(state, catalog, 2, 2, 3)
	if err != nil {
		t.Fatal(err)
	}
	if withBoxes.Cost.Crystal != 0 || len(withBoxes.Cost.Items) != 1 || withBoxes.Cost.Items[0].ItemNum != 2 || withBoxes.Reply["cost_type"] != int64(0) {
		t.Fatalf("box recovery %+v %#v", withBoxes.Cost, withBoxes.Reply)
	}
	if withBoxes.State.Base.CurEnergy != 30 {
		t.Fatalf("energy %d", withBoxes.State.Base.CurEnergy)
	}
	withCrystal, err := d.RecoverEnergy(state, catalog, 2, 2, 1)
	if err != nil {
		t.Fatal(err)
	}
	if withCrystal.Cost.Crystal != 600 || len(withCrystal.Cost.Items) != 0 || withCrystal.Reply["cost_type"] != int64(2) {
		t.Fatalf("crystal recovery %+v %#v", withCrystal.Cost, withCrystal.Reply)
	}
	if _, err := d.RecoverEnergy(stateAtFull(t, catalog), catalog, 1, 1, 0); !errors.Is(err, d.ErrRefused) {
		t.Fatalf("full stamina err %v", err)
	}
}

func stateAtFull(t *testing.T, catalog d.Catalog) d.State {
	state := initialState(t, catalog)
	state.Base.CurEnergy = 30
	return state
}

func TestSpyStepwiseCost(t *testing.T) {
	catalog := testCatalog(t)
	state := initialState(t, catalog)
	state.Base.LeastUseCost = 200
	near, err := d.Spy(state, catalog, 180)
	if err != nil {
		t.Fatal(err)
	}
	if near.Cost.Crystal != 320 || near.State.Base.LeastUseCost != 180 {
		t.Fatalf("spy 180 cost=%d least=%d", near.Cost.Crystal, near.State.Base.LeastUseCost)
	}
	far, err := d.Spy(state, catalog, 160)
	if err != nil {
		t.Fatal(err)
	}
	if far.Cost.Crystal != 680 {
		t.Fatalf("spy 160 cost=%d", far.Cost.Crystal)
	}
	if _, err := d.Spy(state, catalog, 90); !errors.Is(err, d.ErrRefused) {
		t.Fatalf("spy 90 err %v", err)
	}
}

func TestSkipCompletesRun(t *testing.T) {
	catalog := testCatalog(t)
	reset, err := d.ResetAdventure(teamState(t, catalog), catalog, testStream(9))
	if err != nil {
		t.Fatal(err)
	}
	skipped, err := d.Skip(reset.State, catalog)
	if err != nil {
		t.Fatal(err)
	}
	if skipped.Cost.Crystal != 1500 || !skipped.IsComplete || !skipped.IsFirstComplete {
		t.Fatalf("skip cost=%d complete=%v first=%v", skipped.Cost.Crystal, skipped.IsComplete, skipped.IsFirstComplete)
	}
	if skipped.State.Base.IsPassed != 1 || skipped.State.Base.PassCount != 40 || skipped.State.Base.CurCost < 150 || skipped.State.Base.LeastUseCost > 150 {
		t.Fatalf("skip base %+v", skipped.State.Base)
	}
	again, err := d.Skip(skipped.State, catalog)
	if err != nil {
		t.Fatal(err)
	}
	if again.IsFirstComplete {
		t.Fatal("second skip marked first complete")
	}
}

func TestSkipWithoutAGeneratedMapCompletes(t *testing.T) {
	catalog := testCatalog(t)
	skipped, err := d.Skip(initialState(t, catalog), catalog)
	if err != nil {
		t.Fatal(err)
	}
	if !skipped.IsComplete || skipped.State.Base.IsPassed != 1 || skipped.State.Base.PassCount != d.BlockCount {
		t.Fatalf("skip without a map: complete=%v base=%+v", skipped.IsComplete, skipped.State.Base)
	}
}

func sweepState(t *testing.T, catalog d.Catalog) d.State {
	t.Helper()
	state := initialState(t, catalog)
	state.Base.IsPassed = 1
	state.Base.LeastUseCost = 25
	state.Base.SkinLeastUseCost = 25
	state.Base.SweepEnergy = 30
	return state
}

func TestSweepDrawsTenBundles(t *testing.T) {
	catalog := testCatalog(t)
	state := sweepState(t, catalog)
	result, err := d.Sweep(state, catalog, 0, false, nil, 1700000000, testStream(3))
	if err != nil {
		t.Fatal(err)
	}
	if result.State.Base.SweepEnergy != 5 || result.State.Base.SkinLeastUseCost != 25 {
		t.Fatalf("sweep base %+v", result.State.Base)
	}
	bundles, ok := result.Reply["result_awards"].([]any)
	if !ok || len(bundles) != int(d.SweepDraws) {
		t.Fatalf("result_awards = %#v", result.Reply["result_awards"])
	}
	if len(result.Grants) != int(d.SweepDraws) {
		t.Fatalf("grants = %d", len(result.Grants))
	}
	for index, raw := range bundles {
		bundle := raw.([]any)
		if len(bundle) != 1 {
			t.Fatalf("bundle %d = %#v", index, bundle)
		}
		entry := bundle[0].([]any)
		if len(entry) != 1 {
			t.Fatalf("bundle %d entry = %#v", index, entry)
		}
		row := entry[0].(map[string]any)
		if row["table_id"].(int64) <= 0 || row["item_num"].(int64) <= 0 {
			t.Fatalf("bundle %d row = %#v", index, row)
		}
	}
	if len(result.State.ItemLog) != int(d.SweepDraws) {
		t.Fatalf("item log = %d", len(result.State.ItemLog))
	}
	if _, present := result.Reply["base_info"]; !present {
		t.Fatal("sweep reply has no base_info")
	}
}

func TestSweepDiscountAndRefusals(t *testing.T) {
	catalog := testCatalog(t)
	state := sweepState(t, catalog)
	result, err := d.Sweep(state, catalog, 0, true, nil, 1700000001, testStream(4))
	if err != nil {
		t.Fatal(err)
	}
	if result.State.Base.SweepEnergy != 15 || result.State.Base.SkinLeastUseCost != 15 {
		t.Fatalf("discounted sweep %+v", result.State.Base)
	}
	if _, err := d.Sweep(initialState(t, catalog), catalog, 0, false, nil, 0, testStream(1)); !errors.Is(err, d.ErrRefused) {
		t.Fatalf("sweep before passing err %v", err)
	}
	poor := sweepState(t, catalog)
	poor.Base.SweepEnergy = 5
	if _, err := d.Sweep(poor, catalog, 0, false, nil, 0, testStream(1)); !errors.Is(err, d.ErrRefused) {
		t.Fatalf("sweep without energy err %v", err)
	}
}

func summonBoxState(t *testing.T, catalog d.Catalog) d.State {
	t.Helper()
	state := initialState(t, catalog)
	state.Base.CurEnergy = 10
	return state
}

func TestSummonBoxGrantsBambooDotFromTheOverlay(t *testing.T) {
	catalog := testCatalog(t)
	found := false
	for seed := 0; seed < 200 && !found; seed++ {
		result, err := d.SummonBox(summonBoxState(t, catalog), catalog, 26, 1, 0, nil, 1700000000, testStream(byte(seed)))
		if err != nil {
			t.Fatal(err)
		}
		if result.Cost.Items[0].ItemID != 50001445 || result.Cost.Items[0].ItemNum != 1 {
			t.Fatalf("cost %+v", result.Cost)
		}
		awards := result.Reply["awards"].([]any)
		if len(awards) != 1 {
			t.Fatalf("awards = %#v", awards)
		}
		row := awards[0].(map[string]any)
		if row["table_id"] == int64(60001129) {
			if row["item_num"] != int64(3) {
				t.Fatalf("bamboo dot row = %#v", row)
			}
			if len(result.Grants) != 1 || result.Grants[0].ItemID != 60001129 || result.Grants[0].Amount != 3 {
				t.Fatalf("bamboo dot grants = %+v", result.Grants)
			}
			found = true
		}
	}
	if !found {
		t.Fatal("200 fixed streams never drew the §7 bamboo dot overlay")
	}
}

func TestSummonBoxTenDrawsAndHeroCard(t *testing.T) {
	catalog := testCatalog(t)
	result, err := d.SummonBox(summonBoxState(t, catalog), catalog, 27, 2, 0, nil, 1700000000, testStream(8))
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Reply["awards"].([]any)) != 10 || result.Cost.Items[0].ItemNum != 10 {
		t.Fatalf("ten box awards=%d cost=%+v", len(result.Reply["awards"].([]any)), result.Cost)
	}
	heroes := map[int64]d.HeroLine{40001144: {TableID: 10001144, Card: true}}
	found := false
	for seed := 0; seed < 200 && !found; seed++ {
		result, err := d.SummonBox(summonBoxState(t, catalog), catalog, 26, 1, 0, heroes, 1700000000, testStream(byte(seed)))
		if err != nil {
			t.Fatal(err)
		}
		row := result.Reply["awards"].([]any)[0].(map[string]any)
		if row["is_partner"] != true {
			continue
		}
		if len(result.HeroAwards) != 1 || result.HeroAwards[0].TableID != 10001144 || result.HeroAwards[0].Count < 1 {
			t.Fatalf("hero award = %+v", result.HeroAwards)
		}
		found = true
	}
	if !found {
		t.Fatal("200 fixed streams never drew a super-pool KongMing card")
	}
	if _, err := d.SummonBox(summonBoxState(t, catalog), catalog, 32, 1, 0, nil, 0, testStream(1)); !errors.Is(err, d.ErrRefused) {
		t.Fatalf("white-II without a three-star KongMing err %v", err)
	}
	if _, err := d.SummonBox(summonBoxState(t, catalog), catalog, 32, 1, 3, nil, 0, testStream(1)); err != nil {
		t.Fatalf("white-II with a three-star KongMing err %v", err)
	}
	if _, err := d.SummonBox(summonBoxState(t, catalog), catalog, 26, 3, 0, nil, 0, testStream(1)); !errors.Is(err, d.ErrInvalid) {
		t.Fatalf("summon index 3 err %v", err)
	}
	if _, err := d.SummonBox(summonBoxState(t, catalog), catalog, 30, 1, 0, nil, 0, testStream(1)); !errors.Is(err, d.ErrRefused) {
		t.Fatalf("summon type 30 err %v", err)
	}
}

func noteState(t *testing.T, catalog d.Catalog, black, white, selected int64) d.State {
	t.Helper()
	state := initialState(t, catalog)
	state.Note = d.NoteInfo{BlackTask: black, WhiteTask: white, CurSelect: selected}
	return state
}

func TestCompleteTaskPaysTheSelectedNote(t *testing.T) {
	catalog := testCatalog(t)
	black, err := d.CompleteTask(noteState(t, catalog, 1, 19, 1), catalog, true, nil, 1700000000)
	if err != nil {
		t.Fatal(err)
	}
	if len(black.Grants) != 1 || black.Grants[0].ItemID != 50001390 || black.Grants[0].Amount != 1 {
		t.Fatalf("black note grants %+v", black.Grants)
	}
	if black.State.Note.CurSelect != 0 || black.Reply["note_info"] == nil {
		t.Fatalf("black note state %+v reply %#v", black.State.Note, black.Reply)
	}
	white, err := d.CompleteTask(noteState(t, catalog, 1, 19, 19), catalog, true, nil, 1700000000)
	if err != nil {
		t.Fatal(err)
	}
	if len(white.Grants) != 1 || white.Grants[0].ItemID != 50001389 {
		t.Fatalf("white note grants %+v", white.Grants)
	}
	loss, err := d.CompleteTask(noteState(t, catalog, 1, 19, 1), catalog, false, nil, 1700000000)
	if err != nil {
		t.Fatal(err)
	}
	if len(loss.Grants) != 0 || loss.State.Note.CurSelect != 0 {
		t.Fatalf("lost note grants %+v state %+v", loss.Grants, loss.State.Note)
	}
	if _, err := d.CompleteTask(noteState(t, catalog, 1, 19, 0), catalog, true, nil, 0); !errors.Is(err, d.ErrRefused) {
		t.Fatalf("no selection err %v", err)
	}
	if _, err := d.CompleteTask(noteState(t, catalog, 1, 19, 5), catalog, true, nil, 0); !errors.Is(err, d.ErrRefused) {
		t.Fatalf("stale selection err %v", err)
	}
}

func TestFightBossClampsAndPaysOnce(t *testing.T) {
	catalog := testCatalog(t)
	state := initialState(t, catalog)
	first, err := d.FightBoss(state, catalog, 3000000, nil, 1700000000)
	if err != nil {
		t.Fatal(err)
		return
	}
	if first.State.Boss.CurDamage != 2000000 || first.State.Boss.FreeTimes != 0 || len(first.Cost.Items) != 0 || first.State.Boss.IsPassed != 0 {
		t.Fatalf("first hit %+v cost %+v", first.State.Boss, first.Cost)
	}
	current := first
	for hit := 0; hit < 4; hit++ {
		current, err = d.FightBoss(current.State, catalog, 9000000, nil, int64(1700000001+hit))
		if err != nil {
			t.Fatal(err)
		}
		if len(current.Cost.Items) != 1 || current.Cost.Items[0].ItemID != 50001391 || current.Cost.Items[0].ItemNum != 1 {
			t.Fatalf("hit %d cost %+v", hit, current.Cost)
		}
	}
	if current.State.Boss.CurDamage != 10000000 || current.State.Boss.IsPassed != 1 {
		t.Fatalf("last hit %+v", current.State.Boss)
	}
	if len(current.Grants) != 1 || current.Grants[0].ItemID != 50000000 || current.Grants[0].Amount != 1 {
		t.Fatalf("first clear grants %+v", current.Grants)
	}
	if _, err := d.FightBoss(current.State, catalog, 1, nil, 0); !errors.Is(err, d.ErrRefused) {
		t.Fatalf("already passed err %v", err)
	}
	if _, err := d.FightBoss(state, catalog, 0, nil, 0); !errors.Is(err, d.ErrInvalid) {
		t.Fatalf("zero damage err %v", err)
	}
}

func TestExchangeBookConditionAndLimit(t *testing.T) {
	catalog := testCatalog(t)
	result, err := d.ExchangeBook(initialState(t, catalog), catalog, 26, d.ShopFacts{}, nil, 1700000000)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Grants) != 1 || result.Grants[0].ItemID != 50002008 || result.Grants[0].Amount != 1 {
		t.Fatalf("exchange grants %+v", result.Grants)
	}
	if len(result.Cost.Items) != 1 || result.Cost.Items[0].ItemID != 50001391 || result.Cost.Items[0].ItemNum != 3 {
		t.Fatalf("exchange cost %+v", result.Cost)
	}
	if _, err := d.ExchangeBook(result.State, catalog, 26, d.ShopFacts{}, nil, 0); !errors.Is(err, d.ErrRefused) {
		t.Fatalf("buy limit err %v", err)
	}
	if _, err := d.ExchangeBook(initialState(t, catalog), catalog, 1, d.ShopFacts{}, nil, 0); !errors.Is(err, d.ErrRefused) {
		t.Fatalf("locked condition err %v", err)
	}
	unlocked := d.ShopFacts{Heroes: map[int64]d.HeroFact{10001144: {BaseID: 10001144, Star: 3}}}
	heroes := map[int64]d.HeroLine{10001242: {TableID: 10001242}}
	hero, err := d.ExchangeBook(initialState(t, catalog), catalog, 1, unlocked, heroes, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(hero.HeroAwards) != 1 || hero.HeroAwards[0].TableID != 10001242 || len(hero.Grants) != 0 {
		t.Fatalf("hero exchange %+v grants %+v", hero.HeroAwards, hero.Grants)
	}
	if _, err := d.ExchangeBook(initialState(t, catalog), catalog, 99, d.ShopFacts{}, nil, 0); !errors.Is(err, d.ErrRefused) {
		t.Fatalf("unknown exchange row err %v", err)
	}
}

func TestBuyShopItemCapsTheBag(t *testing.T) {
	catalog := testCatalog(t)
	result, err := d.BuyShopItem(initialState(t, catalog), catalog, 50001384, 1700000000)
	if err != nil {
		t.Fatal(err)
	}
	if result.Cost.Crystal != 50 || result.State.Base.CurShopNum != 1 || len(result.Grants) != 1 || result.Grants[0].ItemID != 50001384 {
		t.Fatalf("shop buy cost=%d state=%+v grants=%+v", result.Cost.Crystal, result.State.Base, result.Grants)
	}
	full := initialState(t, catalog)
	full.Base.CurShopNum = d.ShopBagMax
	if _, err := d.BuyShopItem(full, catalog, 50001384, 0); !errors.Is(err, d.ErrRefused) {
		t.Fatalf("full bag err %v", err)
	}
	if _, err := d.BuyShopItem(initialState(t, catalog), catalog, 50001389, 0); !errors.Is(err, d.ErrRefused) {
		t.Fatalf("unknown shop item err %v", err)
	}
}

func itemUseState(t *testing.T, catalog d.Catalog) d.State {
	t.Helper()
	state := initialState(t, catalog)
	state.Members = []d.MemberInfo{
		{TableID: 10001144, InitID: 10001144, HP: 500, MaxHP: 1000, Health: 0, MP: 0, PartnerType: 0},
		{TableID: 10001008, InitID: 10001008, HP: 0, MaxHP: 1000, Health: 2, MP: 0, PartnerType: 0},
	}
	state.Base.CurShopNum = 2
	return state
}

func TestUseItemEffects(t *testing.T) {
	catalog := testCatalog(t)
	state := itemUseState(t, catalog)
	healed, err := d.UseItem(state, catalog, 50001384, 10001144, 1)
	if err != nil {
		t.Fatal(err)
	}
	if healed.State.Members[0].HP != 800 || healed.State.Base.CurShopNum != 1 {
		t.Fatalf("heal %+v shop %d", healed.State.Members[0], healed.State.Base.CurShopNum)
	}
	tea, err := d.UseItem(state, catalog, 50001386, 10001144, 1)
	if err != nil {
		t.Fatal(err)
	}
	if tea.State.Members[0].MP != 500 {
		t.Fatalf("tea mp %d", tea.State.Members[0].MP)
	}
	revived, err := d.UseItem(state, catalog, 50001387, 10001008, 1)
	if err != nil {
		t.Fatal(err)
	}
	if revived.State.Members[1].Health != 1 || revived.State.Members[1].HP != 1000 {
		t.Fatalf("revive %+v", revived.State.Members[1])
	}
	awakened, err := d.UseItem(state, catalog, 50001398, 10001144, 1)
	if err != nil {
		t.Fatal(err)
	}
	if awakened.State.Members[0].TableID != 11001144 {
		t.Fatalf("awakened table %d", awakened.State.Members[0].TableID)
	}
	if _, err := d.UseItem(state, catalog, 50001398, 10001008, 1); !errors.Is(err, d.ErrRefused) {
		t.Fatalf("awaken a dead member err %v", err)
	}
	if _, err := d.UseItem(state, catalog, 50001384, 10001008, 1); !errors.Is(err, d.ErrRefused) {
		t.Fatalf("heal a dead member err %v", err)
	}
	if _, err := d.UseItem(state, catalog, 50001387, 10001144, 1); !errors.Is(err, d.ErrRefused) {
		t.Fatalf("revive an alive member err %v", err)
	}
	if _, err := d.UseItem(state, catalog, 50001384, 10001144, 0); !errors.Is(err, d.ErrRefused) {
		t.Fatalf("use an unowned item err %v", err)
	}
	if _, err := d.UseItem(state, catalog, 50001384, 99999999, 1); !errors.Is(err, d.ErrRefused) {
		t.Fatalf("use on a missing member err %v", err)
	}
}

func TestNotebookClaimOncePerDay(t *testing.T) {
	catalog := testCatalog(t)
	state := initialState(t, catalog)
	state.Base.Missions = []int64{100000, 100, 100, 100000, 100, 100000, 100000, 100, 100000, 100}
	claimed, err := d.ClaimNotebook(state, catalog)
	if err != nil {
		t.Fatal(err)
	}
	if claimed.State.Base.IsAwarded != 1 || len(claimed.Grants) != 1 || claimed.Grants[0].ItemID != 50001445 || claimed.Grants[0].Amount != 10 {
		t.Fatalf("claim %+v %+v", claimed.State.Base, claimed.Grants)
	}
	if _, err := d.ClaimNotebook(claimed.State, catalog); !errors.Is(err, d.ErrRefused) {
		t.Fatalf("second claim err %v", err)
	}
	missing := initialState(t, catalog)
	if _, err := d.ClaimNotebook(missing, catalog); !errors.Is(err, d.ErrRefused) {
		t.Fatalf("missing mission err %v", err)
	}
}

// TestResetDrawsEventPositionsPerMap proves the placement is per-map entropy,
// not the fixed every-fifth layout the first build shipped: two streams choose
// different event cells, one stream replays exactly, and the density stays the
// shipped one cell in five (the tables carry no position or count column).
func TestResetDrawsEventPositionsPerMap(t *testing.T) {
	catalog := testCatalog(t)
	positions := func(seed byte) map[int64]bool {
		state := resetState(t, catalog, seed)
		out := map[int64]bool{}
		for index := int64(1); index <= d.BlockCount; index++ {
			point := state.Map.Points[index]
			if point.EventID != 0 {
				if point.Point != 0 {
					t.Fatalf("event area %d cost %d, want 0", index, point.Point)
				}
				out[index] = true
				continue
			}
			if point.Point < 1 || point.Point > 7 {
				t.Fatalf("road area %d cost %d outside zhuge_block_point 1..7", index, point.Point)
			}
		}
		return out
	}
	first := positions(21)
	second := positions(22)
	if len(first) != 8 || len(second) != 8 {
		t.Fatalf("event cells %d/%d, want 8 each", len(first), len(second))
	}
	different := false
	for index := range first {
		if !second[index] {
			different = true
		}
	}
	if !different {
		t.Fatalf("two streams produced the same event positions: %v", first)
	}
	fixed := true
	for index := range first {
		if (index-1)%5 != 4 {
			fixed = false
		}
	}
	if fixed {
		t.Fatalf("event positions are still the fixed every-fifth layout: %v", first)
	}
	again := positions(21)
	if len(again) != len(first) {
		t.Fatalf("the same stream changed size: %v vs %v", again, first)
	}
	for index := range first {
		if !again[index] {
			t.Fatalf("the same stream is not deterministic: %v vs %v", again, first)
		}
	}
}

// TestDetailsHidesObjectsUntilRevealed pins the fog wire: a fresh map leaks no
// event id, a searched area reveals only itself and its orthogonal neighbours,
// the next page's same (x,y) stays hidden, and the current area is projected at
// zero cost so the stock window can re-anchor the avatar (ZhugeNewAdventureWindow
// .lua:64-82, :198-300, :479-489, :529-575, :307-311).
func TestDetailsHidesObjectsUntilRevealed(t *testing.T) {
	catalog := testCatalog(t)
	state := resetState(t, catalog, 31)
	state.Map.Points = make([]d.MapPoint, d.BlockCount+1)
	for index := 1; index <= d.BlockCount; index++ {
		state.Map.Points[index] = d.MapPoint{X: int64((index-1)/d.MapColumns + 1), Y: int64((index-1)%d.MapColumns + 1), Point: 3}
	}
	state.Map.Points[1] = d.MapPoint{X: 1, Y: 1, Point: 2, IsPassed: 1, IsSearched: 1}
	state.Map.Points[2] = d.MapPoint{X: 1, Y: 2, Point: 0, EventID: 8, DialogID: 8020}
	state.Map.Points[5] = d.MapPoint{X: 2, Y: 1, Point: 0, EventID: 9}
	state.Map.Points[3] = d.MapPoint{X: 1, Y: 3, Point: 0, EventID: 10}
	state.Map.Points[21] = d.MapPoint{X: 1, Y: 1, Point: 0, EventID: 11}
	state.Base.CurPoint = 1

	points := d.Details(state)["map_info"].(map[string]any)["points"].([]any)
	wire := func(index int64) map[string]any { return points[index-1].(map[string]any) }
	if wire(2)["event_id"] != int64(8) || wire(2)["dialog_id"] != int64(8020) || wire(5)["event_id"] != int64(9) {
		t.Fatalf("the searched area's neighbours stayed hidden: %#v %#v", wire(2), wire(5))
	}
	if wire(2)["point"] != int64(0) {
		t.Fatalf("the revealed object lost its point==0 icon state: %#v", wire(2))
	}
	if wire(3)["event_id"] != int64(0) || wire(3)["dialog_id"] != int64(0) || wire(21)["event_id"] != int64(0) {
		t.Fatalf("an unsearched or next-page object leaked: %#v %#v", wire(3), wire(21))
	}
	if wire(1)["point"] != int64(0) {
		t.Fatalf("the current area point = %#v, want the zero-cost anchor", wire(1)["point"])
	}
	if state.Map.Points[1].Point != 2 {
		t.Fatalf("projection mutated the stored cost: %d", state.Map.Points[1].Point)
	}
	fresh := resetState(t, catalog, 32)
	for index, raw := range d.Details(fresh)["map_info"].(map[string]any)["points"].([]any) {
		if raw.(map[string]any)["event_id"] != int64(0) {
			t.Fatalf("a fresh map leaked event index %d", index+1)
		}
	}
}

// TestMoveReentersAndWalksClearedAreas pins the stock window's move set: a
// first entry costs point+1, a searched area costs point, a cleared maze event
// is a free walk, and a resend of the current area is a no-op answer instead of
// a 409 "Not Available".
func TestMoveReentersAndWalksClearedAreas(t *testing.T) {
	catalog := testCatalog(t)
	state := teamState(t, catalog)
	state.Map.Map = make([][]int64, d.MapRows)
	for x := 0; x < d.MapRows; x++ {
		state.Map.Map[x] = make([]int64, d.MapColumns)
		for y := 0; y < d.MapColumns; y++ {
			state.Map.Map[x][y] = int64(x*d.MapColumns + y + 1)
		}
	}
	state.Map.Points = make([]d.MapPoint, d.BlockCount+1)
	for index := 1; index <= d.BlockCount; index++ {
		state.Map.Points[index] = d.MapPoint{X: int64((index-1)/d.MapColumns + 1), Y: int64((index-1)%d.MapColumns + 1), Point: 1}
	}
	state.Map.Points[1] = d.MapPoint{X: 1, Y: 1, Point: 2, IsPassed: 1, IsSearched: 1}
	state.Map.Points[2] = d.MapPoint{X: 1, Y: 2, Point: 3}
	state.Map.Points[5] = d.MapPoint{X: 2, Y: 1, Point: 0, EventID: 8, IsPassed: 1, IsSearched: 1}
	state.Base.CurPoint = 1
	state.Base.CurEnergy = d.MaxEnergy
	state.Base.PassCount = 0

	moved, err := d.Move(state, catalog, 2, testStream(5))
	if err != nil {
		t.Fatal(err)
	}
	if moved.State.Base.CurEnergy != d.MaxEnergy-4 || moved.State.Base.CurCost != 4 || moved.State.Base.CurPoint != 2 || moved.State.Map.Points[2].IsPassed != 1 || moved.State.Base.PassCount != 1 {
		t.Fatalf("first entry: %+v point %+v", moved.State.Base, moved.State.Map.Points[2])
	}
	wireMoved := moved.Reply["map_info"].(map[string]any)["points"].([]any)[1].(map[string]any)
	if wireMoved["point"] != int64(0) {
		t.Fatalf("the moved-to area is not the zero-cost anchor: %#v", wireMoved)
	}
	if moved.State.Map.Points[2].Point != 3 {
		t.Fatalf("the move reply mutated the stored cost: %d", moved.State.Map.Points[2].Point)
	}

	back, err := d.Move(moved.State, catalog, 1, testStream(6))
	if err != nil {
		t.Fatal(err)
	}
	if back.State.Base.CurEnergy != d.MaxEnergy-6 || back.State.Base.CurPoint != 1 || back.State.Base.PassCount != 1 {
		t.Fatalf("re-entry: %+v", back.State.Base)
	}

	cleared, err := d.Move(back.State, catalog, 5, testStream(7))
	if err != nil {
		t.Fatal(err)
	}
	if cleared.State.Base.CurEnergy != d.MaxEnergy-6 || cleared.State.Base.CurPoint != 5 || cleared.State.Base.PassCount != 1 {
		t.Fatalf("cleared event walk: %+v", cleared.State.Base)
	}

	cleared.State.Map.Points[6] = d.MapPoint{X: 2, Y: 2, Point: 0, EventID: 8}
	unresolved, err := d.Move(cleared.State, catalog, 6, testStream(8))
	if err != nil {
		t.Fatal(err)
	}
	if unresolved.State.Base.CurEnergy != d.MaxEnergy-7 || unresolved.State.Base.CurPoint != 6 || unresolved.State.Base.PassCount != 1 {
		t.Fatalf("unresolved event entry: %+v", unresolved.State.Base)
	}
	if unresolved.State.Map.Points[6].IsPassed != 0 || unresolved.State.Map.Points[6].IsSearched != 1 || unresolved.State.Map.Points[6].Point != 0 {
		t.Fatalf("the event area passed or lost its icon state on entry: %+v", unresolved.State.Map.Points[6])
	}
	wireEvent := unresolved.Reply["map_info"].(map[string]any)["points"].([]any)[5].(map[string]any)
	if wireEvent["event_id"] != int64(8) || wireEvent["point"] != int64(0) {
		t.Fatalf("the entered event is not the client's point==0 object: %#v", wireEvent)
	}

	again, err := d.Move(unresolved.State, catalog, 5, testStream(9))
	if err != nil {
		t.Fatal(err)
	}
	if again.State.Base.CurEnergy != d.MaxEnergy-7 || again.State.Base.CurPoint != 5 {
		t.Fatalf("cleared event walk back: %+v", again.State.Base)
	}

	same, err := d.Move(again.State, catalog, 5, testStream(10))
	if err != nil {
		t.Fatal(err)
	}
	if same.State.Base.CurEnergy != d.MaxEnergy-7 || same.State.Base.CurPoint != 5 {
		t.Fatalf("current-area resend: %+v", same.State.Base)
	}
}
