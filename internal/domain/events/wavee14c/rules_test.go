package wavee14c

import "testing"

func TestCampaignRowsMatchStockClient(t *testing.T) {
	if len(Campaigns) != 6 {
		t.Fatalf("campaign rows = %d, want 6", len(Campaigns))
	}
	first, ok := CampaignFor(1001)
	if !ok || first.NextCampaignID != 1002 || first.FirstItemID != 50001947 || first.FirstNum != 1 {
		t.Fatalf("campaign 1001 = %#v", first)
	}
	last, ok := CampaignFor(1006)
	if !ok || last.NextCampaignID != 0 || last.FirstItemID != 50001949 || last.FirstNum != 2 {
		t.Fatalf("campaign 1006 = %#v", last)
	}
	if _, ok := CampaignFor(9999); ok {
		t.Fatal("unknown campaign resolved")
	}
}

func TestShopAndGachaShopRowsMatchStockClient(t *testing.T) {
	if len(ShopRows) != MaxShopRows || len(GachaShopRows) != MaxGachaShopRows {
		t.Fatalf("shop rows %d/%d", len(ShopRows), len(GachaShopRows))
	}
	hero, ok := ShopFor(2)
	if !ok || !hero.HeroItem || hero.GrantItemID() != 40001113 {
		t.Fatalf("shop row 2 = %#v", hero)
	}
	stack, ok := ShopFor(1)
	if !ok || stack.HeroItem || stack.GrantItemID() != 50005161 {
		t.Fatalf("shop row 1 = %#v", stack)
	}
	if _, ok := GachaShopFor(5); ok {
		t.Fatal("gacha shop row 5 resolved")
	}
	if row, _ := GachaShopFor(4); row.Price != 2 || row.LimitNum != 10 {
		t.Fatalf("gacha shop row 4 = %#v", row)
	}
}

func TestGiftExpansion(t *testing.T) {
	gift, ok := GiftFor(MissionGiftID)
	if !ok || len(gift.ItemIDs) != 2 || gift.ItemIDs[0] != 50001949 || gift.ItemIDs[1] != 50001948 || gift.Nums[1] != 5 {
		t.Fatalf("mission gift = %#v", gift)
	}
	if _, ok := GiftFor(1); ok {
		t.Fatal("unknown gift resolved")
	}
}

func TestBossAwardBrackets(t *testing.T) {
	cases := []struct {
		score int64
		gift  int64
		ok    bool
	}{
		{0, 0, false}, {79999, 0, false}, {80000, 91203117, true},
		{100000, 91203118, true}, {500000, 91203117, true},
	}
	for _, test := range cases {
		gift, ok := BossAwardGift(test.score)
		if ok != test.ok || gift != test.gift {
			t.Fatalf("BossAwardGift(%d) = %d,%v want %d,%v", test.score, gift, ok, test.gift, test.ok)
		}
	}
}

func TestRankGiftBrackets(t *testing.T) {
	if gift, ok := RankGift(false, 1); !ok || gift != 91203101 {
		t.Fatalf("score rank 1 = %d,%v", gift, ok)
	}
	if gift, ok := RankGift(true, 4); !ok || gift != 91203112 {
		t.Fatalf("carry rank 4 = %d,%v", gift, ok)
	}
	if _, ok := RankGift(false, 101); ok {
		t.Fatal("rank 101 paid")
	}
}

func TestStateNormalizeFillsTables(t *testing.T) {
	state := State{}.Normalize()
	if len(state.ShopTimes) != MaxShopRows || len(state.GachaShopTimes) != MaxGachaShopRows {
		t.Fatalf("shop arrays %d/%d", len(state.ShopTimes), len(state.GachaShopTimes))
	}
	if len(state.Single.MonsterDamage) != SingleMonsterCount || len(state.Single.MonsterDead) != SingleMonsterCount {
		t.Fatalf("monster arrays %d/%d", len(state.Single.MonsterDamage), len(state.Single.MonsterDead))
	}
	for _, mission := range Missions {
		if state.MissionLevels[missionKey(mission.ID)] != 1 {
			t.Fatalf("mission %d level default", mission.ID)
		}
	}
}

func TestMissionAwardReadyAndAdvance(t *testing.T) {
	state := NewState()
	if state.MissionAwardReady() {
		t.Fatal("a fresh state is award ready")
	}
	for _, mission := range Missions {
		condition, _ := mission.Condition(1)
		state.MissionCounts[missionKey(mission.ID)] = condition
	}
	if !state.MissionAwardReady() {
		t.Fatal("all level-one missions complete but not award ready")
	}
	state.AdvanceMissions()
	for _, mission := range Missions {
		key := missionKey(mission.ID)
		if state.MissionLevels[key] != 2 || state.MissionCounts[key] != 0 {
			t.Fatalf("mission %d after advance = level %d count %d", mission.ID, state.MissionLevels[key], state.MissionCounts[key])
		}
	}
}

func TestRoomMembershipLifecycle(t *testing.T) {
	room := NewRoom(7, 100)
	if room.RoomID != 7 || room.Owner != 100 || !room.IsPublic {
		t.Fatalf("new room = %#v", room)
	}
	room, _ = room.AddMember(101)
	room, _ = room.AddMember(102)
	if !room.HasMember(101) || !room.HasMember(102) {
		t.Fatalf("members = %#v", room.Members)
	}
	if _, err := room.AddMember(103); err != ErrRefused {
		t.Fatalf("fourth member error = %v, want refusal", err)
	}
	room = room.RemoveMember(101)
	if room.HasMember(101) || len(room.Members) != 2 {
		t.Fatalf("after removal = %#v", room.Members)
	}
	room = room.RemoveMember(100)
	if !room.Finished {
		t.Fatalf("owner removal did not close the room: %#v", room)
	}
}

func TestGachaPickIsDeterministic(t *testing.T) {
	first := GachaRowForSeed(GachaSeed(11, 22, 0, 0))
	second := GachaRowForSeed(GachaSeed(11, 22, 0, 0))
	if first.ID != second.ID {
		t.Fatalf("same seed rolled %d then %d", first.ID, second.ID)
	}
	seen := map[int64]bool{}
	for pull := int64(0); pull < 200; pull++ {
		seen[GachaRowForSeed(GachaSeed(11, 22, 0, pull)).ID] = true
	}
	if len(seen) < 3 {
		t.Fatalf("200 pulls reached only %d gacha rows", len(seen))
	}
}

func TestValidateFormation(t *testing.T) {
	if err := ValidateFormation([]int64{1, 2, 3}); err != nil {
		t.Fatal(err)
	}
	for _, bad := range [][]int64{nil, {}, {0}, {1, 1}, {1, 2, 3, 4, 5, 6}} {
		if err := ValidateFormation(bad); err != ErrInvalid {
			t.Fatalf("ValidateFormation(%v) = %v", bad, err)
		}
	}
}
