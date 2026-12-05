package characterhero

import (
	"context"
	"testing"
	"time"

	"gxb.local/backend/v2/internal/domain/character"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/tx"
)

type fakeSkillDiscountHooks struct {
	value int64
}

func (hooks fakeSkillDiscountHooks) SkillDiscountBasisPointsTx(context.Context, tx.Queryer, int64, time.Time) (int64, error) {
	return hooks.value, nil
}

func TestLowestSkillDiscountBasisPoints(t *testing.T) {
	if got := LowestSkillDiscountBasisPoints([]int64{7500, 5000, 0, 12000}); got != 5000 {
		t.Fatalf("lowest = %d, want 5000", got)
	}
	if got := LowestSkillDiscountBasisPoints(nil); got != 0 {
		t.Fatalf("empty lowest = %d, want 0", got)
	}
}

func TestSkillDiscountBasisPointsTxUsesActiveAndFallsBack(t *testing.T) {
	actor := identity.ActorContext{LogicalServerID: 7}
	at := time.Now()
	active := HeroSkillLevelService{DiscountBasisPoints: 10000, SkillDiscountHooks: fakeSkillDiscountHooks{value: 5000}}
	got, err := active.skillDiscountBasisPointsTx(context.Background(), nil, actor, at)
	if err != nil {
		t.Fatal(err)
	}
	if got != 5000 {
		t.Fatalf("active discount = %d, want 5000", got)
	}
	inactive := HeroSkillLevelService{DiscountBasisPoints: 10000, SkillDiscountHooks: fakeSkillDiscountHooks{value: 0}}
	got, err = inactive.skillDiscountBasisPointsTx(context.Background(), nil, actor, at)
	if err != nil {
		t.Fatal(err)
	}
	if got != 10000 {
		t.Fatalf("inactive discount = %d, want 10000", got)
	}
	nilHooks := HeroSkillLevelService{DiscountBasisPoints: 10000}
	got, err = nilHooks.skillDiscountBasisPointsTx(context.Background(), nil, actor, at)
	if err != nil {
		t.Fatal(err)
	}
	if got != 10000 {
		t.Fatalf("nil hooks discount = %d, want 10000", got)
	}
}

func TestHeroSkillLevelCostHalvesWithDiscount(t *testing.T) {
	hero := character.Hero{}
	hero.RawSkills.Levels = [6]int64{1, 0, 0, 0, 0, 0}
	skillIDs := [6]int64{101, 102, 103, 104, 105, 106}
	changes := []HeroSkillLevelChange{{Slot: 1, Count: 1}}
	full, points, ok := heroSkillLevelCost(hero, character.NormalHero, skillIDs, changes, 100, 10000)
	if !ok || points != 1 || full <= 0 {
		t.Fatalf("full cost = %d/%d ok=%v", full, points, ok)
	}
	half, _, ok := heroSkillLevelCost(hero, character.NormalHero, skillIDs, changes, 100, 5000)
	if !ok || half*2 != full {
		t.Fatalf("half cost = %d, full = %d", half, full)
	}
}
