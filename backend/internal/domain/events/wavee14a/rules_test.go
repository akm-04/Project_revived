package wavee14a

import (
	"errors"
	"testing"
)

func testRoll(values ...uint64) func(int64) uint64 {
	return func(ordinal int64) uint64 {
		if len(values) == 0 {
			return 0
		}
		return values[int(ordinal)%len(values)]
	}
}

func TestEffectivePoolRepeatsPoolEleven(t *testing.T) {
	cases := map[int64]int64{0: 1, 1: 1, 10: 10, 11: 11, 12: 11, 99: 11}
	for input, want := range cases {
		if got := EffectivePool(input); got != want {
			t.Fatalf("EffectivePool(%d) = %d, want %d", input, got, want)
		}
	}
	if len(PoolRowsFor(11)) != len(PoolRowsFor(12)) || len(PoolRowsFor(11)) == 0 {
		t.Fatal("pool 12 does not reuse pool 11's rows")
	}
}

func TestDrawLightExtractsEveryRowThenRepeats(t *testing.T) {
	state := NewGachaState()
	rows := PoolRowsFor(1)
	awards, state := state.DrawLight(int64(len(rows)), testRoll(0))
	if len(awards) != len(rows) {
		t.Fatalf("awards = %d, want %d", len(awards), len(rows))
	}
	seen := map[string]bool{}
	for _, award := range awards {
		if seen[poolKey(award.ID)] {
			t.Fatalf("row %d repeated before the pool completed", award.ID)
		}
		seen[poolKey(award.ID)] = true
	}
	if !PoolComplete(state.DropInfo, 1) {
		t.Fatalf("drop_info after a full pool = %#v", state.DropInfo)
	}
	repeated, after := state.DrawLight(2, testRoll(1, 2))
	if len(repeated) != 2 {
		t.Fatalf("repeat awards = %d, want 2", len(repeated))
	}
	if len(after.DropInfo) != len(state.DropInfo) {
		t.Fatalf("a completed pool grew drop_info: %#v", after.DropInfo)
	}
}

func TestNextPoolRequiresCompletionAndResetsDropInfo(t *testing.T) {
	state := NewGachaState()
	if _, err := state.NextPool(); !errors.Is(err, ErrPoolIncomplete) {
		t.Fatalf("next pool on a fresh pool = %v, want ErrPoolIncomplete", err)
	}
	_, state = state.DrawLight(int64(len(PoolRowsFor(1))), testRoll(0))
	state.PoolID = 11
	state.DropInfo = map[string]int64{}
	for _, row := range PoolRowsFor(11) {
		state.DropInfo[poolKey(row.ID)] = 1
	}
	next, err := state.NextPool()
	if err != nil {
		t.Fatal(err)
	}
	if next.PoolID != 12 || len(next.DropInfo) != 0 {
		t.Fatalf("next pool = %#v", next)
	}
	if EffectivePool(next.PoolID) != 11 {
		t.Fatalf("pool 12 does not reuse pool 11")
	}
}

func TestDrawDarkUsesRatesAndPity(t *testing.T) {
	state := NewGachaState()
	awards, state, err := state.DrawDark(1, 10, testRoll(0, 9999))
	if err != nil || len(awards) != 10 || state.AwardTimes != 10 {
		t.Fatalf("dark draw = %#v %d %v", awards, state.AwardTimes, err)
	}
	if _, _, err := state.DrawDark(3, 1, testRoll(0)); !errors.Is(err, ErrInvalid) {
		t.Fatalf("sub pool 3 = %v, want ErrInvalid", err)
	}
	_, state, err = state.DrawDark(2, 1, testRoll(0))
	if err != nil {
		t.Fatal(err)
	}
	if state.AwardTimes != 11 {
		t.Fatalf("award_times = %d, want 11", state.AwardTimes)
	}
	if len(DarkPoolOne) == 0 || len(DarkPoolTwo) == 0 {
		t.Fatal("dark pools are empty")
	}
}

func TestMapStateStarsAwardsAndUnlock(t *testing.T) {
	state := NewMapState()
	if !state.Unlocked(Campaigns[0]) {
		t.Fatal("the first campaign of a chain is locked")
	}
	campaign := Campaigns[1]
	state, first := state.Improve(campaign, 2)
	if !first || state.StarOf(campaign.ID) != 2 {
		t.Fatalf("first clear = %v star %d", first, state.StarOf(campaign.ID))
	}
	state, first = state.Improve(campaign, 1)
	if first || state.StarOf(campaign.ID) != 2 {
		t.Fatalf("lower result changed the best: %v %d", first, state.StarOf(campaign.ID))
	}
	if !state.Unlocked(Campaigns[2]) {
		t.Fatal("campaign 1003 not unlocked by 1002's star")
	}
	if _, _, err := state.ClaimStarAward(1); !errors.Is(err, ErrRefused) {
		t.Fatalf("star award before the threshold = %v, want ErrRefused", err)
	}
	for _, row := range Campaigns {
		state.Stars[poolKey(row.ID)] = 3
	}
	state, tier, err := state.ClaimStarAward(1)
	if err != nil || tier.Index != 1 {
		t.Fatalf("star award = %#v %v", tier, err)
	}
	if _, _, err := state.ClaimStarAward(1); !errors.Is(err, ErrRefused) {
		t.Fatalf("second claim = %v, want ErrRefused", err)
	}
	if flags := state.StarAwardFlags(); len(flags) != StarTiers || flags[0] != 1 || flags[1] != 0 {
		t.Fatalf("star award flags = %#v", flags)
	}
	if state.TotalStars() != int64(len(Campaigns))*3 {
		t.Fatalf("total stars = %d", state.TotalStars())
	}
}

func TestBossStateAwardsAndDays(t *testing.T) {
	state := NewBossState()
	if flags := state.AwardFlags(); len(flags) != MissionCount {
		t.Fatalf("person_awarded length = %d, want %d", len(flags), MissionCount)
	}
	first := Missions[0]
	if _, _, err := state.ClaimAward(1, first.Damage-1); !errors.Is(err, ErrRefused) {
		t.Fatalf("award under target = %v, want ErrRefused", err)
	}
	state, mission, err := state.ClaimAward(1, first.Damage)
	if err != nil || mission.Index != 1 {
		t.Fatalf("award = %#v %v", mission, err)
	}
	if _, _, err := state.ClaimAward(1, first.Damage); !errors.Is(err, ErrRefused) {
		t.Fatalf("second award = %v, want ErrRefused", err)
	}
	if len(mission.ItemIDs) == 0 || len(mission.ItemIDs) != len(mission.ItemNums) {
		t.Fatalf("mission items = %#v", mission)
	}
	if battle, ok := BossBattleForDay(1); !ok || battle != 119901 {
		t.Fatalf("day one boss = %d %v", battle, ok)
	}
	if _, ok := BossBattleForDay(15); ok {
		t.Fatal("day fifteen has a boss row")
	}
	if got := ClampBossDamage(2 * DamageCap); got != DamageCap {
		t.Fatalf("clamp = %d", got)
	}
}

func TestStockRowsAreComplete(t *testing.T) {
	if len(Campaigns) != 14 {
		t.Fatalf("campaigns = %d, want 14", len(Campaigns))
	}
	if len(StarAwards) != StarTiers || len(Missions) != MissionCount || len(BossDays) == 0 {
		t.Fatalf("tier=%d missions=%d days=%d", len(StarAwards), len(Missions), len(BossDays))
	}
	for _, campaign := range Campaigns {
		if campaign.FirstNum > 0 && campaign.FirstItem <= 0 {
			t.Fatalf("campaign %d has a first item without an id", campaign.ID)
		}
	}
	for _, tier := range StarAwards {
		if len(tier.ItemIDs) != len(tier.ItemNums) || len(tier.ItemIDs) == 0 {
			t.Fatalf("star tier %d = %#v", tier.Index, tier)
		}
	}
	for _, mission := range Missions {
		if mission.Damage <= 0 || len(mission.ItemIDs) != len(mission.ItemNums) || len(mission.ItemIDs) == 0 {
			t.Fatalf("mission %d = %#v", mission.Index, mission)
		}
	}
	if len(DropRowsFor(9119901)) != 2 {
		t.Fatalf("hard campaign drops = %#v", DropRowsFor(9119901))
	}
}
