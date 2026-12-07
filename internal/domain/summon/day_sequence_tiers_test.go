package summon

import (
	"fmt"
	"testing"
	"time"
)

func scheduleDate(day int64) string {
	return time.Unix(day*secondsPerDay, 0).UTC().Format(scheduleDateLayout)
}

func TestManualFeaturedScheduleWrapsAndKeepsHashBeforeStart(t *testing.T) {
	c := load(t)
	cohort := c.Policy.Cohorts.MediumFeatured
	schedule := []int64{cohort[0], cohort[1], cohort[2]}
	tuned, err := c.Tune(Tuning{Version: 1, MediumFeaturedOrder: "manual", MediumFeaturedSchedule: schedule, MediumFeaturedScheduleStart: scheduleDate(100)})
	if err != nil {
		t.Fatal(err)
	}
	for offset, want := range []int64{schedule[0], schedule[1], schedule[2], schedule[0], schedule[1]} {
		if got := tuned.Rotation(100 + int64(offset)).Partner; got != want {
			t.Fatalf("day %d partner=%d want=%d", 100+int64(offset), got, want)
		}
	}
	if got, want := tuned.Rotation(99).Partner, c.Rotation(99).Partner; got != want {
		t.Fatalf("day before start partner=%d want hash %d", got, want)
	}
	pinned := cohort[9]
	pinnedCatalog, err := c.Tune(Tuning{Version: 1, MediumFeaturedOrder: "manual", MediumFeaturedSchedule: schedule, MediumFeaturedScheduleStart: scheduleDate(100), Partner: pinned})
	if err != nil || pinnedCatalog.Rotation(100).Partner != pinned {
		t.Fatalf("partner pin must win over manual: %v", err)
	}
}

func TestShuffleVisitsEveryFeaturedGirlOncePerCycle(t *testing.T) {
	c := load(t)
	cohort := c.Policy.Cohorts.MediumFeatured
	start := int64(100)
	tuned, err := c.Tune(Tuning{Version: 1, MediumFeaturedOrder: "shuffle", MediumFeaturedScheduleStart: scheduleDate(start)})
	if err != nil {
		t.Fatal(err)
	}
	length := int64(len(cohort))
	previous := int64(0)
	for cycle := int64(0); cycle < 3; cycle++ {
		seen := map[int64]int{}
		for index := int64(0); index < length; index++ {
			day := start + cycle*length + index
			partner := tuned.Rotation(day).Partner
			seen[partner]++
			if index == 0 && cycle > 0 && partner == previous {
				t.Fatalf("cycle %d starts with the previous cycle's last girl %d", cycle, partner)
			}
			previous = partner
		}
		if len(seen) != len(cohort) {
			t.Fatalf("cycle %d visited %d girls, want %d", cycle, len(seen), len(cohort))
		}
		for id, count := range seen {
			if count != 1 {
				t.Fatalf("cycle %d girl %d appeared %d times", cycle, id, count)
			}
		}
	}
	if tuned.Rotation(start-1).Partner != c.Rotation(start-1).Partner {
		t.Fatal("day before start must use the hash rule")
	}
}

func TestShuffleHandlesTheSmallestCohortAtEveryCycleBoundary(t *testing.T) {
	c := load(t)
	cohort := []int64{c.Policy.Cohorts.MediumFeatured[0], c.Policy.Cohorts.MediumFeatured[1]}
	start := int64(100)
	tuned, err := c.Tune(Tuning{Version: 1, MediumFeatured: cohort, MediumFeaturedOrder: "shuffle", MediumFeaturedScheduleStart: scheduleDate(start)})
	if err != nil {
		t.Fatal(err)
	}
	previous := int64(0)
	for cycle := int64(0); cycle < 6; cycle++ {
		first := tuned.Rotation(start + cycle*2).Partner
		second := tuned.Rotation(start + cycle*2 + 1).Partner
		if first == second {
			t.Fatalf("cycle %d repeated %d inside the cycle", cycle, first)
		}
		if cycle > 0 && first == previous {
			t.Fatalf("cycle %d starts with the previous cycle's last girl %d", cycle, first)
		}
		previous = second
	}
}

func TestTenPullUsesItsOwnSuperAndFeaturedChance(t *testing.T) {
	c := load(t)
	super, err := c.Tune(Tuning{Version: 1, MediumTenSuperChance: 10000})
	if err != nil {
		t.Fatal(err)
	}
	single, _, err := super.Draw(Button{Family: Ticket, Pulls: 1}, super.NewState(1), 0, &fixed{})
	if err != nil || single[0].Kind != ItemKind {
		t.Fatalf("single Ticket slot=%+v err=%v, want an item at the source super chance", single, err)
	}
	ten, _, err := super.Draw(Button{Family: Ticket, Pulls: 10}, super.NewState(1), 0, &fixed{})
	if err != nil {
		t.Fatal(err)
	}
	for _, slot := range ten {
		if slot.Kind != HeroKind {
			t.Fatalf("ten Ticket slot=%+v, want a hero at the ten chance", slot)
		}
	}

	featured := int64(12345)
	featuredTuned, err := c.Tune(Tuning{Version: 1, MediumTenFeaturedChance: 10000})
	if err != nil {
		t.Fatal(err)
	}
	single, _, err = featuredTuned.Draw(Button{Family: Ticket, Pulls: 1}, featuredTuned.NewState(1), featured, &fixed{})
	if err != nil || single[0].ItemID == featured {
		t.Fatalf("single Ticket slot=%+v err=%v, want no featured hit at the source chance", single, err)
	}
	ten, _, err = featuredTuned.Draw(Button{Family: Ticket, Pulls: 10}, featuredTuned.NewState(1), featured, &fixed{})
	if err != nil {
		t.Fatal(err)
	}
	for _, slot := range ten {
		if slot.ItemID != featured {
			t.Fatalf("ten Ticket slot=%+v, want the featured hero at the ten chance", slot)
		}
	}
}

func TestStarWeightsRenormaliseOverTheStarsInThePool(t *testing.T) {
	c := &Catalog{
		pools:  map[int64]Pool{7: {ID: 7, Kind: HeroKind, Rows: [][3]int64{{101, 1, 10}, {301, 1, 10}}}},
		heroes: map[int64]Hero{101: {TableID: 101, InitialStar: 1}, 301: {TableID: 301, InitialStar: 3}},
	}
	c.tuning = Tuning{HeroStarWeights: map[string]int64{"1": 5000, "2": 5000, "3": 0}}
	family := Family{SuperPool: 7}
	for i := 0; i < 20; i++ {
		slot := c.guaranteed(family, HeroKind, false, false, &fixed{})
		if slot.ItemID != 101 {
			t.Fatalf("single picked %d, want star 1 after skipping the absent star 2 and the zero-weight star 3", slot.ItemID)
		}
	}
	c.tuning = Tuning{HeroStarWeights: map[string]int64{"1": 10000, "2": 0, "3": 0}, TenHeroStarWeights: map[string]int64{"1": 0, "2": 0, "3": 10000}}
	if slot := c.guaranteed(family, HeroKind, false, false, &fixed{}); slot.ItemID != 101 {
		t.Fatalf("single picked %d, want star 1 from hero_star_weights", slot.ItemID)
	}
	if slot := c.guaranteed(family, HeroKind, false, true, &fixed{}); slot.ItemID != 301 {
		t.Fatalf("ten picked %d, want star 3 from ten_hero_star_weights", slot.ItemID)
	}
}

func TestTenGuaranteeNoneAndItemForMedium(t *testing.T) {
	c := load(t)
	none, err := c.Tune(Tuning{Version: 1, MediumTenGuarantee: "none"})
	if err != nil {
		t.Fatal(err)
	}
	slots, _, err := none.Draw(Button{Family: Ticket, Pulls: 10}, none.NewState(1), 0, &fixed{})
	if err != nil {
		t.Fatal(err)
	}
	for _, slot := range slots {
		if slot.Kind != ItemKind {
			t.Fatalf("guarantee none changed a block: %+v", slots)
		}
	}
	source, _, err := c.Draw(Button{Family: Ticket, Pulls: 10}, c.NewState(1), 0, &fixed{})
	if err != nil || source[len(source)-1].Kind != HeroKind {
		t.Fatalf("source Medium guarantee must replace the last item: %+v err=%v", source, err)
	}
	item, err := c.Tune(Tuning{Version: 1, MediumTenGuarantee: "item", MediumTenSuperChance: 10000})
	if err != nil {
		t.Fatal(err)
	}
	slots, _, err = item.Draw(Button{Family: Ticket, Pulls: 10}, item.NewState(1), 0, &fixed{})
	if err != nil || slots[len(slots)-1].Kind != ItemKind {
		t.Fatalf("guarantee item must replace the last hero: %+v err=%v", slots, err)
	}
	for _, slot := range slots[:len(slots)-1] {
		if slot.Kind != HeroKind {
			t.Fatalf("guarantee item changed an earlier slot: %+v", slots)
		}
	}
}

func TestMagicFragmentWeightsReplaceTheTenPullRates(t *testing.T) {
	c := load(t)
	tuned, err := c.Tune(Tuning{Version: 1, MagicFragmentWeights: map[string]int64{"5": 0, "10": 0, "25": 0, "50": 10000}})
	if err != nil {
		t.Fatal(err)
	}
	b, ok := c.Button(33, 2)
	if !ok {
		t.Fatal("Magic ten button missing")
	}
	if _, fragments := tuned.DrawMagic(b, &fixed{}); fragments != 50 {
		t.Fatalf("tuned fragments=%d want 50", fragments)
	}
	if _, fragments := c.DrawMagic(b, &fixed{values: []uint64{0}}); fragments != 5 {
		t.Fatalf("source fragments=%d want 5", fragments)
	}
}

func TestDaySequenceAndTierValidationRefusals(t *testing.T) {
	c := load(t)
	cohort := c.Policy.Cohorts.MediumFeatured
	start := scheduleDate(100)
	tooLong := make([]int64, 61)
	for index := range tooLong {
		tooLong[index] = cohort[0]
	}
	rejected := []Tuning{
		{MediumFeaturedOrder: "sequence"},
		{MediumFeaturedOrder: "manual", MediumFeaturedScheduleStart: start, MediumFeaturedSchedule: []int64{99999999}},
		{MediumFeaturedOrder: "manual", MediumFeaturedScheduleStart: start, MediumFeaturedSchedule: tooLong},
		{MediumFeaturedOrder: "manual", MediumFeaturedSchedule: []int64{cohort[0]}},
		{MediumFeaturedOrder: "manual", MediumFeaturedScheduleStart: start},
		{MediumFeaturedOrder: "hash", MediumFeaturedScheduleStart: "2026-13-01"},
		{MediumFeaturedOrder: "shuffle"},
		{SmallTenSuperChance: 10001},
		{MediumTenSuperChance: -1},
		{MediumTenFeaturedChance: 10001},
		{HeroStarWeights: map[string]int64{"1": 5000, "2": 5000}},
		{HeroStarWeights: map[string]int64{"1": 5000, "2": 5000, "3": 1}},
		{TenHeroStarWeights: map[string]int64{"1": 0, "2": 0, "3": 0}},
		{SmallTenGuarantee: "fragment"},
		{MediumTenGuarantee: "girl"},
		{MagicFragmentWeights: map[string]int64{"5": 10000}},
		{MagicFragmentWeights: map[string]int64{"6": 2500, "10": 2500, "25": 2500, "50": 2500}},
	}
	for _, bad := range rejected {
		if _, err := c.Tune(bad); err == nil {
			t.Fatalf("accepted %s", fmt.Sprint(bad))
		}
	}
	accepted := Tuning{
		Version: 1, MediumFeaturedOrder: "manual",
		MediumFeaturedSchedule: []int64{cohort[0], cohort[0], cohort[1]}, MediumFeaturedScheduleStart: start,
		MediumTenSuperChance: 2000, MediumTenFeaturedChance: 800,
		HeroStarWeights:    map[string]int64{"1": 1000, "2": 3000, "3": 6000},
		TenHeroStarWeights: map[string]int64{"1": 0, "2": 0, "3": 10000},
		SmallTenGuarantee:  "none", MediumTenGuarantee: "item",
		MagicFragmentWeights: map[string]int64{"5": 5000, "10": 3000, "25": 1500, "50": 500},
	}
	if _, err := c.Tune(accepted); err != nil {
		t.Fatalf("valid overlay rejected: %v", err)
	}
}
