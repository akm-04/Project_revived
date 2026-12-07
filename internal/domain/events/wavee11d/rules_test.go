package wavee11d

import "testing"

func TestWeightedIndexEdges(t *testing.T) {
	if index, err := WeightedIndex([]int64{0, 2, 0}, 0); err != nil || index != 1 {
		t.Fatalf("first weighted pick = %d %v", index, err)
	}
	if index, err := WeightedIndex([]int64{2, 2}, 3); err != nil || index != 1 {
		t.Fatalf("last weighted pick = %d %v", index, err)
	}
	if _, err := WeightedIndex([]int64{0, 0}, 0); err == nil {
		t.Fatal("empty weight table must refuse")
	}
}

func TestDecodeRules(t *testing.T) {
	state := NewDecodeState()
	state.Score = 10

	next, err := DecodePick(state, 5)
	if err != nil || next.Score != 5 || next.Numbers[4] != 1 {
		t.Fatalf("pick = %+v %v", next, err)
	}
	if _, err := DecodePick(next, 5); err == nil {
		t.Fatal("a decoded number must refuse a second pick")
	}
	if _, err := DecodePick(next, 1); err == nil {
		t.Fatal("the pendant cell must refuse a pick")
	}

	next, number, err := DecodeRandom(next, 1, 100)
	if err != nil || number < 2 || number > 35 || next.SpentEnergy != 1 {
		t.Fatalf("random = %+v %d %v", next, number, err)
	}
	if _, _, err := DecodeRandom(next, 0, 0); err == nil {
		t.Fatal("a random draw without energy must refuse")
	}
	if got := DecodeBuyScore(next).Score; got != next.Score+1 {
		t.Fatalf("bought score = %d", got)
	}

	numbers := DecodeNumberMap(next, DecodePendantNeed)
	if numbers[0] != 1 || numbers[35] != 0 {
		t.Fatalf("three pendants opened %v", numbers)
	}
	numbers = DecodeNumberMap(next, DecodePendantNeedFull)
	if numbers[35] != 1 {
		t.Fatalf("five pendants did not open 36: %v", numbers)
	}
}

func TestDecodeRewardReady(t *testing.T) {
	row, found := DecodeRewardOf(1)
	if !found || len(row.Required) != 6 {
		t.Fatalf("row 1 = %+v %v", row, found)
	}
	numbers := make([]int64, DecodeCells)
	for _, required := range row.Required {
		numbers[required-1] = 1
	}
	if !DecodeRewardReady(row, numbers) {
		t.Fatal("row 1 must be ready")
	}
	numbers[5] = 0
	if DecodeRewardReady(row, numbers) {
		t.Fatal("row 1 must not be ready with a gap")
	}
}

func TestScratchRules(t *testing.T) {
	state := NewScratchState(1, 100)
	if state.Serial != 1 || state.GroupID <= 0 || len(state.Cards) != ScratchPositions {
		t.Fatalf("initial scratch state = %+v", state)
	}
	next, _, _, err := ScratchReveal(state, 1)
	if err == nil {
		t.Fatal("an unwashed board must refuse a scratch")
	}
	state = ScratchWashed(state)
	next, card, payout, err := ScratchReveal(state, 1)
	if err != nil || payout != 1 || next.ScratchTimes != 1 || next.Revealed[0] != 1 || next.Steps[0] != 1 {
		t.Fatalf("first scratch = %+v %+v %d %v", next, card, payout, err)
	}
	if _, _, _, err := ScratchReveal(next, 1); err == nil {
		t.Fatal("a scratched position must refuse a second scratch")
	}
	if cost, err := ScratchCost(1); err != nil || cost != 1 {
		t.Fatalf("second scratch cost = %d %v", cost, err)
	}
	changed := ScratchChangeGroup(next, 2, 100)
	if changed.Serial != 2 || changed.ScratchTimes != 0 || changed.Revealed[0] != 0 || !changed.Washed {
		t.Fatalf("changed group = %+v", changed)
	}
	details := ScratchDetails(changed, true)
	for _, key := range []string{"rand_card_group", "card_group", "card_pos", "scratch_status"} {
		values, ok := details[key].([]any)
		if !ok || len(values) != ScratchPositions {
			t.Fatalf("details[%s] = %#v", key, details[key])
		}
	}
	if details["is_has_free_coin"] != int64(1) {
		t.Fatalf("free coin flag = %#v", details["is_has_free_coin"])
	}
}

func TestScratchGroupsRespectLevelLimit(t *testing.T) {
	want := map[int64]int64{8: 80, 9: 80, 10: 80, 11: 80, 13: 80, 14: 60, 15: 60}
	for _, group := range ScratchGroups {
		if group.LevelLimit != want[group.ID] {
			t.Fatalf("group %d level_limit = %d, want %d", group.ID, group.LevelLimit, want[group.ID])
		}
	}
	for seed := uint64(0); seed < 512; seed++ {
		for level := int64(0); level <= 80; level++ {
			if group := pickScratchGroup(seed, level); group.LevelLimit > level {
				t.Fatalf("level %d rolled group %d with limit %d", level, group.ID, group.LevelLimit)
			}
			if state := NewScratchState(seed, level); groupOf(t, state.GroupID).LevelLimit > level {
				t.Fatalf("level %d new board rolled gated group %d", level, state.GroupID)
			}
			if state := ScratchChangeGroup(NewScratchState(seed, level), seed, level); groupOf(t, state.GroupID).LevelLimit > level {
				t.Fatalf("level %d group change rolled gated group %d", level, state.GroupID)
			}
		}
	}
}

func groupOf(t *testing.T, id int64) ScratchGroup {
	t.Helper()
	group, found := ScratchGroupOf(id)
	if !found {
		t.Fatalf("group %d is not in the table", id)
	}
	return group
}

func TestScratchMultiplier(t *testing.T) {
	state := ScratchWashed(NewScratchState(1, 100))
	state.Cards = []int64{10001, 10081, 10002, 10003, 10004, 10005, 10006, 10007}
	state, card, payout, err := ScratchReveal(state, 1)
	if err != nil || payout != 1 || card.ID != 10001 {
		t.Fatalf("plain card = %+v %+v %d %v", state, card, payout, err)
	}
	state, card, payout, err = ScratchReveal(state, 2)
	if err != nil || card.More != 2 || payout != 0 || state.MoreNum != 2 {
		t.Fatalf("boost card = %+v %+v %d %v", state, card, payout, err)
	}
	state, card, payout, err = ScratchReveal(state, 3)
	if err != nil || card.ID != 10002 || payout != 2 || state.MoreNum != 0 {
		t.Fatalf("boosted card = %+v %+v %d %v", state, card, payout, err)
	}
}

func TestScratchGiftIDs(t *testing.T) {
	gifts := ScratchGiftIDs()
	if len(gifts) != 80 {
		t.Fatalf("scratch gift count = %d, want 80", len(gifts))
	}
	for _, gift := range gifts {
		if gift < 90010001 || gift > 90010080 {
			t.Fatalf("unexpected scratch gift %d", gift)
		}
	}
}

func TestDecodeMissionEnergy(t *testing.T) {
	counts := DecodeMissionCounts{CoinsGained: 600000}
	mission, found := DecodeMissionOf(3)
	if !found || mission.Target != 500000 || mission.Energy != 2 {
		t.Fatalf("mission 3 = %+v %v", mission, found)
	}
	if !DecodeMissionComplete(mission, counts) {
		t.Fatal("mission 3 must complete at 500000 coins")
	}
	if got := DecodeMissionDisplayed(mission, counts); got != 500000 {
		t.Fatalf("displayed count = %d, want the target cap", got)
	}
	if DecodeMissionComplete(DecodeMissionTable[5], counts) {
		t.Fatal("the Horcrux mission has no producer and must stay incomplete")
	}
	if earned := DecodeEarnedEnergy(counts); earned != 2 {
		t.Fatalf("earned energy = %d, want 2", earned)
	}
	list := DecodeMissionList(counts)
	if len(list) != DecodeMissionRows || list[2]["mission_id"] != int64(3) || list[2]["is_award"] != int64(1) {
		t.Fatalf("mission list = %#v", list)
	}
	if list[3]["is_award"] != int64(0) {
		t.Fatalf("mission 4 is not complete: %#v", list[3])
	}

	state := NewDecodeState()
	if available := DecodeAvailableEnergy(counts, state.SpentEnergy); available != 2 {
		t.Fatalf("available energy = %d, want 2", available)
	}
	next, number, err := DecodeRandom(state, 2, 100)
	if err != nil || number < 2 || number > 35 || next.SpentEnergy != 1 {
		t.Fatalf("random = %+v %d %v", next, number, err)
	}
	if available := DecodeAvailableEnergy(counts, next.SpentEnergy); available != 1 {
		t.Fatalf("available after one draw = %d, want 1", available)
	}
	if _, _, err := DecodeRandom(next, 0, 0); err == nil {
		t.Fatal("a draw beyond the earned energy must refuse")
	}
}
