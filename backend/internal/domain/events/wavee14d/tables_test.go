package wavee14d

import "testing"

func TestValidateTables(t *testing.T) {
	if err := ValidateTables(); err != nil {
		t.Fatalf("compiled tables: %v", err)
	}
}

func TestMonopolyAdvanceWithoutWrap(t *testing.T) {
	state, segments, laps := MonopolyAdvance(MonopolyState{Position: 3, Round: 1}, 4)
	if laps != 0 || state.Position != 7 || state.Round != 1 {
		t.Fatalf("state %+v laps %d", state, laps)
	}
	if len(segments) != 1 || segments[0].Move != 4 || segments[0].Tile != 7 {
		t.Fatalf("segments %+v", segments)
	}
}

func TestMonopolyAdvanceSplitsWrap(t *testing.T) {
	state, segments, laps := MonopolyAdvance(MonopolyState{Position: 17, Round: 1}, 3)
	if laps != 1 || state.Position != 2 || state.Round != 2 {
		t.Fatalf("state %+v laps %d", state, laps)
	}
	if len(segments) != 2 {
		t.Fatalf("segments %+v, want two pieces", segments)
	}
	if segments[0].Move != 2 || segments[0].Tile != 1 {
		t.Fatalf("first piece %+v", segments[0])
	}
	if segments[1].Move != 1 || segments[1].Tile != 2 {
		t.Fatalf("second piece %+v", segments[1])
	}
}

func TestMonopolyAdvanceLandsOnStartTile(t *testing.T) {
	state, segments, laps := MonopolyAdvance(MonopolyState{Position: 18, Round: 1}, 1)
	if laps != 1 || state.Position != 1 {
		t.Fatalf("state %+v laps %d", state, laps)
	}
	if len(segments) != 1 || segments[0].Tile != 1 {
		t.Fatalf("segments %+v", segments)
	}
}

func TestMonopolyAdvanceFromEighteen(t *testing.T) {
	state, segments, laps := MonopolyAdvance(MonopolyState{Position: 18, Round: 1}, 2)
	if state.Position != 2 || laps != 1 {
		t.Fatalf("state %+v laps %d, want position 2 and one lap", state, laps)
	}
	if len(segments) != 2 || segments[0].Move != 1 || segments[0].Tile != 1 || segments[1].Move != 1 || segments[1].Tile != 2 {
		t.Fatalf("segments %+v", segments)
	}
}

func TestBossStageBands(t *testing.T) {
	band := BossTotalHP / BossStages
	for _, test := range []struct {
		damage int64
		stage  int64
	}{
		{0, 1}, {band - 1, 1}, {band, 2}, {2 * band, 3}, {3 * band, 4}, {BossTotalHP, 4},
	} {
		if got := BossStage(test.damage); got != test.stage {
			t.Fatalf("BossStage(%d) = %d, want %d", test.damage, got, test.stage)
		}
	}
}

func TestBossPointsScaleWithDifficulty(t *testing.T) {
	if BossPointsForDamage(0, 1) != 0 {
		t.Fatal("zero damage scored")
	}
	if got := BossPointsForDamage(1000, 1); got != 2 {
		t.Fatalf("difficulty one points = %d, want 2", got)
	}
	if got := BossPointsForDamage(1000, 4); got != 5 {
		t.Fatalf("difficulty four points = %d, want 5", got)
	}
}

func TestPartyExtraSenderPoints(t *testing.T) {
	if got := PartyExtraSenderPoints(0, 100); got != 20 {
		t.Fatalf("extra = %d, want 20", got)
	}
	if got := PartyExtraSenderPoints(450, 100); got != 10 {
		t.Fatalf("capped extra = %d, want 10", got)
	}
	if got := PartyExtraSenderPoints(500, 100); got != 0 {
		t.Fatalf("full day extra = %d, want 0", got)
	}
}

func TestWeightedIndexStaysInsideRows(t *testing.T) {
	for value := uint64(0); value < 100; value++ {
		index, err := WeightedIndex([]int64{1, 2, 0, 3}, value)
		if err != nil || index < 0 || index > 3 || index == 2 {
			t.Fatalf("value %d index %d err %v", value, index, err)
		}
	}
}

func TestGachaRemainingDropsDrawnRows(t *testing.T) {
	state := NewGachaState()
	state.Locked = true
	state.Pools = [][]int64{{1}, {4, 5}, {12, 13, 14}}
	remaining, err := GachaRemaining(state)
	if err != nil {
		t.Fatal(err)
	}
	if len(remaining) != 1+2+3+12 {
		t.Fatalf("remaining %d", len(remaining))
	}
	state.Drawn = []int64{1, 4}
	remaining, err = GachaRemaining(state)
	if err != nil {
		t.Fatal(err)
	}
	if len(remaining) != 1+2+3+12-2 {
		t.Fatalf("remaining after draws %d", len(remaining))
	}
}

func TestValidateFormation(t *testing.T) {
	if ValidateFormation(nil) == nil || ValidateFormation([]int64{1, 1}) == nil || ValidateFormation([]int64{0}) == nil {
		t.Fatal("invalid formation accepted")
	}
	if ValidateFormation([]int64{1, 2, 3}) != nil {
		t.Fatal("valid formation refused")
	}
}
