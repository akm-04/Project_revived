package lvbu_test

import (
	"encoding/json"
	"errors"
	"os"
	"slices"
	"testing"
	"time"

	cd "gxb.local/backend/v2/internal/domain/combat"
	d "gxb.local/backend/v2/internal/domain/events/lvbu"
	"gxb.local/backend/v2/internal/domain/modes"
)

func catalog(t *testing.T) d.Catalog {
	t.Helper()
	raw, err := os.ReadFile("../../../content/builtin/generated/event_lvbu_catalog.json")
	if err != nil {
		t.Fatal(err)
	}
	var value d.Catalog
	if err := json.Unmarshal(raw, &value); err != nil {
		t.Fatal(err)
	}
	if err := value.Validate(); err != nil {
		t.Fatal(err)
	}
	return value
}

func initial(t *testing.T, day int64) d.State {
	t.Helper()
	state, err := d.Initial(catalog(t), day)
	if err != nil {
		t.Fatal(err)
	}
	return state
}

func stream() *cd.Stream {
	return cd.NewStream([32]byte{1, 2, 3})
}

func TestInitialAndDailyReset(t *testing.T) {
	value := initial(t, 100)
	if value.Walk != d.DailyWalk || value.FreeChangeTimes != 1 || value.FreeSummonTimes != 1 || value.CampaignID != 0 || value.EventID != 0 {
		t.Fatalf("initial state %+v", value)
	}
	if len(value.IsAwards) != 5 || len(value.ExchangeTimes) != 14 || len(value.PartnerIDs) != 5 {
		t.Fatalf("initial arrays %+v", value)
	}
	value.CampaignID = 9
	value.LuckyStar = 4
	reset := d.ResetDaily(value, 101)
	if reset.Walk != 10 || reset.FreeChangeTimes != 1 || reset.FreeSummonTimes != 1 || reset.DailyEnter != 0 {
		t.Fatalf("reset counters %+v", reset)
	}
	if reset.CampaignID != 9 || reset.LuckyStar != 4 || reset.ResetDay != 101 {
		t.Fatalf("reset lost progress %+v", reset)
	}
	if again := d.ResetDaily(reset, 101); again.Walk != reset.Walk {
		t.Fatalf("same-day reset changed walk")
	}
}

func TestDailyResetTurnsAtFiveGMT8(t *testing.T) {
	zone := time.FixedZone("GMT+8", 8*3600)
	before := time.Date(2026, 11, 29, 4, 59, 59, 0, zone)
	after := time.Date(2026, 11, 29, 5, 0, 0, 0, zone)
	if modes.Day(before) == modes.Day(after) {
		t.Fatalf("day did not turn at 05:00 GMT+8: %d %d", modes.Day(before), modes.Day(after))
	}
	state := initial(t, modes.Day(before))
	state.Walk = 0
	state.DailyEnter = 1
	reset := d.ResetDaily(state, modes.Day(after))
	if reset.Walk != 10 || reset.DailyEnter != 0 {
		t.Fatalf("05:00 reset %+v", reset)
	}
}

func TestRandomTeamFreeThenPaid(t *testing.T) {
	state := initial(t, 1)
	first, err := d.RandomTeam(state, catalog(t), stream())
	if err != nil {
		t.Fatal(err)
	}
	if first.Cost.Crystal != 0 || first.State.FreeChangeTimes != 0 || len(first.State.RandomIDs) != 15 {
		t.Fatalf("free roll %+v", first)
	}
	if ids, ok := first.Reply["partner_ids"].([]int64); !ok || !slices.Equal(ids, first.State.RandomIDs) {
		t.Fatalf("free reply %+v", first.Reply)
	}
	second, err := d.RandomTeam(first.State, catalog(t), stream())
	if err != nil {
		t.Fatal(err)
	}
	if second.Cost.Crystal != 200 {
		t.Fatalf("paid roll cost %+v", second.Cost)
	}
}

// The window offers one group per pick (LvbuSelectHeroWindow.lua:241-312) and
// the server refuses a repeated hero, so a roll may never repeat a hero.
func TestRandomTeamRollsDistinctHeroes(t *testing.T) {
	state := initial(t, 1)
	for seed := 1; seed <= 400; seed++ {
		var key [32]byte
		for index := range key {
			key[index] = byte(seed + index)
		}
		result, err := d.RandomTeam(state, catalog(t), cd.NewStream(key))
		if err != nil {
			t.Fatal(err)
		}
		if len(result.State.RandomIDs) != 15 {
			t.Fatalf("seed %d rolled %d ids: %v", seed, len(result.State.RandomIDs), result.State.RandomIDs)
		}
		seen := make(map[int64]struct{}, len(result.State.RandomIDs))
		for _, id := range result.State.RandomIDs {
			if _, duplicate := seen[id]; duplicate {
				t.Fatalf("seed %d repeated hero %d: %v", seed, id, result.State.RandomIDs)
			}
			seen[id] = struct{}{}
		}
	}
}

func TestSetCurrentHeroRefusesDuplicateHero(t *testing.T) {
	state := initial(t, 1)
	roll, err := d.RandomTeam(state, catalog(t), stream())
	if err != nil {
		t.Fatal(err)
	}
	duplicate := []int64{roll.State.RandomIDs[0], roll.State.RandomIDs[0]}
	if _, err := d.SetCurrentHero(roll.State, duplicate); !errors.Is(err, d.ErrRefused) {
		t.Fatalf("duplicate hero: %v", err)
	}
}

func TestSetTeamRefusesOutsideCandidates(t *testing.T) {
	state := initial(t, 1)
	roll, err := d.RandomTeam(state, catalog(t), stream())
	if err != nil {
		t.Fatal(err)
	}
	outside := int64(1)
	for _, candidate := range roll.State.RandomIDs {
		if candidate != outside {
			break
		}
		outside++
	}
	bad := []int64{roll.State.RandomIDs[0], roll.State.RandomIDs[1], roll.State.RandomIDs[2], roll.State.RandomIDs[3], outside}
	if _, err := d.SetTeam(roll.State, bad); !errors.Is(err, d.ErrRefused) {
		t.Fatalf("outside candidate: %v", err)
	}
	good := roll.State.RandomIDs[:5]
	result, err := d.SetTeam(roll.State, good)
	if err != nil {
		t.Fatal(err)
	}
	if d.FormatPipeIDs(result.State.PartnerIDs) != d.FormatPipeIDs(good) || len(result.State.RandomIDs) != 0 {
		t.Fatalf("set team %+v", result.State)
	}
	if d.FormatPipeIDs(result.State.CurSelect) != d.FormatPipeIDs(good) {
		t.Fatalf("set team selection %+v", result.State.CurSelect)
	}
}

func TestGoForwardSuccessFailureAndFinalNode(t *testing.T) {
	state := initial(t, 1)
	success, err := d.GoForward(state, catalog(t), 0, 0, 1, 0, stream())
	if err != nil {
		t.Fatal(err)
	}
	if success.State.CampaignID != 1 || success.State.EventID != 10002 || success.State.Walk != 9 {
		t.Fatalf("first move %+v", success.State)
	}
	if success.Reply["campaign_id"] != int64(1) || success.Reply["walk"] != int64(9) {
		t.Fatalf("first reply %+v", success.Reply)
	}
	failure, err := d.GoForward(state, catalog(t), 0, 0, 0, 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	if failure.State.CampaignID != 0 || failure.State.Walk != 10 || len(failure.Grants) != 0 {
		t.Fatalf("failed move changed state %+v", failure)
	}
	last := initial(t, 1)
	last.CampaignID = 54
	last.EventID = 10021
	last.Walk = 4
	final, err := d.GoForward(last, catalog(t), 54, 10021, 1, 0, stream())
	if err != nil {
		t.Fatal(err)
	}
	if final.State.CampaignID != -1 || final.State.Walk != 3 {
		t.Fatalf("final node %+v", final.State)
	}
	if len(final.Grants) != 1 || final.Grants[0].ResourceKey != "lvbu_coin" || final.Grants[0].Amount != 800000 {
		t.Fatalf("final grant %+v", final.Grants)
	}
}

func TestGoForwardRequiresWalk(t *testing.T) {
	state := initial(t, 1)
	state.Walk = 0
	if _, err := d.GoForward(state, catalog(t), 0, 0, 1, 0, stream()); !errors.Is(err, d.ErrRefused) {
		t.Fatalf("walk 0: %v", err)
	}
}

func TestBuyWalkOnlyAtZero(t *testing.T) {
	state := initial(t, 1)
	if _, err := d.BuyWalk(state, catalog(t)); !errors.Is(err, d.ErrRefused) {
		t.Fatalf("buy with walk: %v", err)
	}
	state.Walk = 0
	result, err := d.BuyWalk(state, catalog(t))
	if err != nil {
		t.Fatal(err)
	}
	if result.Cost.Crystal != 200 || result.State.Walk != 10 || result.Reply["walk"] != int64(10) {
		t.Fatalf("buy walk %+v", result)
	}
}

func TestSelectionAndGiveUp(t *testing.T) {
	state := initial(t, 1)
	roll, err := d.RandomTeam(state, catalog(t), stream())
	if err != nil {
		t.Fatal(err)
	}
	subset := roll.State.RandomIDs[:3]
	selected, err := d.SetCurrentHero(roll.State, subset)
	if err != nil {
		t.Fatal(err)
	}
	if d.FormatPipeIDs(selected.State.CurSelect) != d.FormatPipeIDs(subset) {
		t.Fatalf("selection %+v", selected.State.CurSelect)
	}
	if _, err := d.SetCurrentHero(roll.State, []int64{outsideCandidate(roll.State.RandomIDs)}); !errors.Is(err, d.ErrRefused) {
		t.Fatalf("outside selection: %v", err)
	}
	given, err := d.GiveUpTeam(selected.State)
	if err != nil {
		t.Fatal(err)
	}
	if len(given.State.CurSelect) != 0 || len(given.State.RandomIDs) != 0 {
		t.Fatalf("give up %+v", given.State)
	}
	rule, err := d.ShowRule(given.State)
	if err != nil {
		t.Fatal(err)
	}
	if rule.State.DailyEnter != 1 {
		t.Fatalf("daily enter %+v", rule.State)
	}
}

func outsideCandidate(candidates []int64) int64 {
	inside := make(map[int64]struct{}, len(candidates))
	for _, id := range candidates {
		inside[id] = struct{}{}
	}
	for id := int64(1); ; id++ {
		if _, found := inside[id]; !found {
			return id
		}
	}
}

func TestCatalogueValidateRejectsDrift(t *testing.T) {
	value := catalog(t)
	bad := value
	bad.Campaign = append([]d.CampaignNode(nil), value.Campaign...)
	bad.Campaign[0].NextID = 2
	if err := bad.Validate(); err == nil {
		t.Fatal("broken campaign chain accepted")
	}
	bad = value
	bad.ShopItems = value.ShopItems[:22]
	if err := bad.Validate(); err == nil {
		t.Fatal("short shop accepted")
	}
}
