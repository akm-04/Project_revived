package wavee12b

import "testing"

func TestValidateTables(t *testing.T) {
	if err := ValidateTables(); err != nil {
		t.Fatal(err)
	}
}

func boardState(poolID int64) State {
	return State{
		Round: 1, PoolID: poolID, MissionID: Missions[0].ID, RefreshDay: 7,
		DropItemIDs:  make([]int64, BalloonCells),
		DropItemNums: make([]int64, BalloonCells),
		DrawnRows:    make([]int64, BalloonCells),
	}
}

func TestDrawWithoutReplacement(t *testing.T) {
	box, found := BoxOf(Pools[0].BoxID)
	if !found {
		t.Fatal("box 1 is missing")
	}
	drawn := make([]int64, BalloonCells)
	seen := map[int64]bool{}
	for count := 0; count < BalloonCells; count++ {
		index, drop, err := drawRemaining(box, drawn, uint64(count)*7919)
		if err != nil {
			t.Fatalf("draw %d: %v", count, err)
		}
		if drawn[index] != 0 {
			t.Fatalf("row %d drawn twice", drop.ID)
		}
		drawn[index] = 1
		seen[drop.ID] = true
	}
	if len(seen) != BalloonCells {
		t.Fatalf("drawn rows = %d", len(seen))
	}

	state := boardState(1)
	seen = map[int64]bool{}
	special := 0
	for pos := int64(1); pos <= BalloonCells; pos++ {
		next, drop, err := Draw(state, pos, uint64(pos)*7919)
		if err != nil {
			t.Fatalf("draw %d: %v", pos, err)
		}
		if seen[drop.ID] {
			t.Fatalf("row %d drawn twice", drop.ID)
		}
		seen[drop.ID] = true
		if next.DropItemIDs[pos-1] != drop.ItemID || next.DropItemNums[pos-1] != drop.Amount {
			t.Fatalf("slot %d = %d/%d, want %d/%d", pos, next.DropItemIDs[pos-1], next.DropItemNums[pos-1], drop.ItemID, drop.Amount)
		}
		if next.DropTime != pos {
			t.Fatalf("drop_time = %d, want %d", next.DropTime, pos)
		}
		state = next
		if drop.ID == Pools[0].SpecialRowID {
			special++
			if next.GetSpecial != 1 {
				t.Fatal("the special row did not set get_special")
			}
		}
	}
	if len(seen) != BalloonCells || special != 1 {
		t.Fatalf("drawn rows = %d, special = %d", len(seen), special)
	}
	if _, _, err := Draw(state, 1, 1); err == nil {
		t.Fatal("a popped position was accepted")
	}
	if _, _, err := Draw(boardState(1), 17, 1); err == nil {
		t.Fatal("position 17 was accepted")
	}
}

func TestNextPoolGuaranteesSkinOnRoundSix(t *testing.T) {
	state := boardState(3)
	state.Round = 5
	state.GetSpecial = 1
	next, err := Next(state, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	if next.Round != RoundSpecial || next.PoolID != SkinPoolID || next.GetSkinPool != 1 || next.GetSpecial != 0 {
		t.Fatalf("round 6 = %#v", next)
	}
	if next.DrawnCount() != 0 || next.DropItemIDs[0] != 0 {
		t.Fatalf("round 6 board was not reset: %#v", next)
	}
	if _, err := Next(next, 0, 0); err == nil {
		t.Fatal("next pool without a special was accepted")
	}
	last := boardState(1)
	last.Round = RoundLimit
	last.GetSpecial = 1
	if _, err := Next(last, 0, 0); err == nil {
		t.Fatal("round 25 advanced past the limit")
	}
}

func TestRollPoolSkinRoundsSetReceived(t *testing.T) {
	// Round 4 is 8900 normal + 750 rare + 350 skin; 9700 lands in skin.
	pool, skin, err := rollPool(4, 0, 0, 9700, 0)
	if err != nil {
		t.Fatal(err)
	}
	if pool != SkinPoolID || skin != 1 {
		t.Fatalf("round 4 skin roll = %d/%d", pool, skin)
	}
	// Round 1 has no skin weight, so 9700 falls through to the rare pools.
	pool, skin, err = rollPool(1, 0, 0, 9700, 0)
	if err != nil {
		t.Fatal(err)
	}
	if pool < 7 || pool > 9 || skin != 0 {
		t.Fatalf("round 1 roll = %d/%d", pool, skin)
	}
}

func TestRollPoolNeverRepeatsTheSkinPool(t *testing.T) {
	for round := int64(1); round <= RoundLimit; round++ {
		for value := uint64(0); value < 10000; value++ {
			pool, skin, err := rollPool(round, 1, 0, value, 0)
			if err != nil {
				t.Fatalf("round %d value %d: %v", round, value, err)
			}
			if pool == SkinPoolID || skin != 1 {
				t.Fatalf("round %d value %d returned skin pool %d/%d", round, value, pool, skin)
			}
		}
	}
}

func TestRefreshPricingAndDailyReset(t *testing.T) {
	state := boardState(1)
	// Round 2 has no skin weight, so the reroll stays out of the skin pool.
	state.Round = 2
	for index := int64(0); index < RefreshLimit; index++ {
		next, price, err := Refresh(state, uint64(index), uint64(index))
		if err != nil {
			t.Fatalf("refresh %d: %v", index, err)
		}
		want := int64(index * 10)
		if price != want {
			t.Fatalf("refresh %d price = %d, want %d", index+1, price, want)
		}
		if next.DailyRefresh != index+1 {
			t.Fatalf("daily_refresh = %d", next.DailyRefresh)
		}
		if next.PoolID == state.PoolID {
			t.Fatalf("refresh %d repeated pool %d", index+1, next.PoolID)
		}
		state = next
	}
	if _, _, err := Refresh(state, 1, 1); err == nil {
		t.Fatal("the eleventh refresh was accepted")
	}
	reset := state.Normalize(state.RefreshDay + 1)
	if reset.DailyRefresh != 0 {
		t.Fatalf("new day daily_refresh = %d", reset.DailyRefresh)
	}
	skin := boardState(SkinPoolID)
	if _, _, err := Refresh(skin, 1, 1); err == nil {
		t.Fatal("the skin pool was refreshed")
	}
	complete := boardState(1)
	complete.GetSpecial = 1
	if _, _, err := Refresh(complete, 1, 1); err == nil {
		t.Fatal("a completed pool was refreshed")
	}
}

func TestMissionProgression(t *testing.T) {
	state := boardState(1)
	if IsComplete(state) != 0 || !MissionReady(state) {
		t.Fatalf("mission 10001 claimed=%d ready=%v", IsComplete(state), MissionReady(state))
	}
	first, firstMission, err := ClaimMission(state)
	if err != nil || firstMission.ID != 10001 || first.MissionID != 10002 || first.MissionClaimed != 0 {
		t.Fatalf("claim 10001 = %#v %v", first, err)
	}
	state = first
	for index, threshold := range []int64{10, 20, 35, 50} {
		state.DropTime = threshold - 1
		if MissionReady(state) || IsComplete(state) != 0 {
			t.Fatalf("mission %d is ready at %d darts", state.MissionID, state.DropTime)
		}
		if _, _, err := ClaimMission(state); err == nil {
			t.Fatalf("mission %d was claimed early", state.MissionID)
		}
		state.DropTime = threshold
		if !MissionReady(state) {
			t.Fatalf("mission %d is not ready at %d darts", state.MissionID, threshold)
		}
		claimed := state.MissionID
		next, mission, err := ClaimMission(state)
		if err != nil {
			t.Fatalf("claim %d: %v", index, err)
		}
		if mission.ID != claimed || mission.ItemID != DartItemID {
			t.Fatalf("claimed %d/%d", mission.ID, mission.ItemID)
		}
		state = next
	}
	if state.MissionID != 10005 || state.MissionClaimed != 1 || IsComplete(state) != 1 {
		t.Fatalf("finished chain = %#v", state)
	}
	if MissionReady(state) {
		t.Fatal("the finished chain is still claimable")
	}
	if _, _, err := ClaimMission(state); err == nil {
		t.Fatal("a finished chain was claimed again")
	}
	reset := state.Normalize(state.RefreshDay)
	if reset.MissionID != 10005 || reset.MissionClaimed != 1 {
		t.Fatalf("normalize dropped the finished mission: %#v", reset)
	}
}
