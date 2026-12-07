package wavee14b

import "testing"

func TestGachaTableSums(t *testing.T) {
	total := int64(0)
	for _, row := range GachaRows {
		total += row.Rate
	}
	if total != WeightSum {
		t.Fatalf("gacha rates sum to %d, want %d", total, WeightSum)
	}
	if len(GachaRows) != 14 {
		t.Fatalf("gacha rows = %d", len(GachaRows))
	}
	if GachaRows[0].ItemID != RecycleGiftItemID || GachaRows[0].Rarity != 3 {
		t.Fatalf("first gacha row = %+v", GachaRows[0])
	}
	index, err := GachaIndex(0)
	if err != nil || index != 0 {
		t.Fatalf("GachaIndex(0) = %d %v", index, err)
	}
	if index, err = GachaIndex(uint64(WeightSum - 1)); err != nil || index != len(GachaRows)-1 {
		t.Fatalf("GachaIndex(last) = %d %v", index, err)
	}
	if index, err = GachaIndex(uint64(33)); err != nil || index != 1 {
		t.Fatalf("GachaIndex(33) = %d %v", index, err)
	}
}

func TestShopRows(t *testing.T) {
	small, ok := ShopRowFor(1)
	if !ok || small.CoinNum != 1 || small.Diamond != 100 {
		t.Fatalf("gear 1 = %+v %v", small, ok)
	}
	large, ok := ShopRowFor(2)
	if !ok || large.CoinNum != 10 || large.Diamond != 900 {
		t.Fatalf("gear 2 = %+v %v", large, ok)
	}
	if _, ok := ShopRowFor(3); ok {
		t.Fatal("unknown gear resolved")
	}
}

func TestLevelAndColor(t *testing.T) {
	if got := LevelForExp(0); got != 1 {
		t.Fatalf("level at 0 exp = %d", got)
	}
	if got := LevelForExp(25); got != 1 {
		t.Fatalf("level at 25 exp = %d", got)
	}
	if got := LevelForExp(55); got != 2 {
		t.Fatalf("level at 55 exp = %d", got)
	}
	if got := LevelForExp(MaxExp); got != MaxLevel {
		t.Fatalf("level at cap = %d", got)
	}
	if got := LevelForExp(MaxExp * 2); got != MaxLevel {
		t.Fatalf("level above cap = %d", got)
	}
	if got := ColorForLevel(1); got != 1 {
		t.Fatalf("color at 1 = %d", got)
	}
	if got := ColorForLevel(30); got != 2 {
		t.Fatalf("color at 30 = %d", got)
	}
	if got := ColorForLevel(MaxLevel); got != int64(len(ColorThresholds)) {
		t.Fatalf("color at cap = %d", got)
	}
}

func TestAddExp(t *testing.T) {
	state, err := AddExp(NewState(), 1)
	if err != nil {
		t.Fatalf("one item: %v", err)
	}
	if state.Exp != LevelItemExp || state.Level != LevelForExp(LevelItemExp) || state.Color != ColorForLevel(state.Level) {
		t.Fatalf("one item = exp %d level %d color %d", state.Exp, state.Level, state.Color)
	}
	state, err = AddExp(state, 6)
	if err != nil {
		t.Fatalf("six items: %v", err)
	}
	if state.Exp != 7*LevelItemExp || state.Level != LevelForExp(7*LevelItemExp) {
		t.Fatalf("seven items = exp %d level %d color %d", state.Exp, state.Level, state.Color)
	}
	if _, err = AddExp(NewState(), 0); err == nil {
		t.Fatal("zero items accepted")
	}
	atCap := NewState()
	atCap.Exp = MaxExp
	if _, err = AddExp(atCap, 1); err == nil {
		t.Fatal("level cap accepted more exp")
	}
	nearCap := NewState()
	nearCap.Exp = MaxExp - 1
	state, err = AddExp(nearCap, 1)
	if err != nil || state.Exp != MaxExp || state.Level != MaxLevel {
		t.Fatalf("clamp at the cap = %+v %v", state, err)
	}
}

func TestAddAttr(t *testing.T) {
	state, err := AddAttr(NewState(), []int64{1, 3}, []int64{4, 2})
	if err != nil {
		t.Fatalf("add attr: %v", err)
	}
	if state.PromoteAttrs[0] != 4 || state.PromoteAttrs[2] != 2 {
		t.Fatalf("attrs = %v", state.PromoteAttrs)
	}
	if _, err = AddAttr(state, []int64{1}, []int64{7}); err == nil {
		t.Fatal("attr above the cap accepted")
	}
	if _, err = AddAttr(state, []int64{1}, []int64{6}); err != nil {
		t.Fatalf("fill to the cap: %v", err)
	}
	if _, err = AddAttr(state, []int64{0}, []int64{1}); err == nil {
		t.Fatal("slot zero accepted")
	}
	if _, err = AddAttr(state, []int64{8}, []int64{1}); err == nil {
		t.Fatal("slot eight accepted")
	}
	if _, err = AddAttr(state, []int64{1}, []int64{0}); err == nil {
		t.Fatal("zero points accepted")
	}
	if _, err = AddAttr(state, []int64{1, 2}, []int64{1}); err == nil {
		t.Fatal("mismatched pairs accepted")
	}
}

func TestGachaAndRecycle(t *testing.T) {
	state := NewState()
	if _, _, err := DrawGacha(state, 0); err == nil {
		t.Fatal("a draw without a token was accepted")
	}
	state, err := BuyTokens(state, ShopRow{GearID: 1, CoinNum: 1, Diamond: 100})
	if err != nil || state.Coin != 1 {
		t.Fatalf("buy one token = %+v %v", state, err)
	}
	state, row, err := DrawGacha(state, 0)
	if err != nil || row.ItemID != RecycleGiftItemID {
		t.Fatalf("draw = %+v %+v %v", state, row, err)
	}
	if state.Coin != 0 || state.GachaCount != 1 {
		t.Fatalf("after draw = %+v", state)
	}
	if _, _, err := Recycle(state); err == nil {
		t.Fatal("recycle below the threshold accepted")
	}
	state.GachaCount = RecycleThreshold
	state, reward, err := Recycle(state)
	if err != nil || reward.ItemID != RecycleGiftItemID || reward.Amount != RecycleGiftNum {
		t.Fatalf("recycle = %+v %+v %v", state, reward, err)
	}
	if state.GachaCount != 0 {
		t.Fatalf("recycle counter = %d", state.GachaCount)
	}
}

func TestDefenseAndEffects(t *testing.T) {
	state, err := SetDefense(NewState(), []int64{100201, 100301})
	if err != nil || len(state.Defense) != 2 {
		t.Fatalf("set defense = %+v %v", state, err)
	}
	if _, err = SetDefense(NewState(), nil); err == nil {
		t.Fatal("empty defense accepted")
	}
	locked := NewState()
	if _, err = EquipEffect(locked, 3); err == nil {
		t.Fatal("effect 3 equipped at level 1")
	}
	unlocked := NewState()
	unlocked.Exp = MaxExp
	state, err = EquipEffect(unlocked, 3)
	if err != nil || state.EffectID != 3 {
		t.Fatalf("equip effect 3 = %+v %v", state, err)
	}
	if _, err = EquipEffect(unlocked, 99); err == nil {
		t.Fatal("unknown effect accepted")
	}
	if _, err = EquipEffect(unlocked, 4); err == nil {
		t.Fatal("an UNKNOWN requirement type must stay locked")
	}
}

func TestApplyFightAndNormalize(t *testing.T) {
	state := ApplyFight(NewState(), true)
	if state.Point != DefaultPoint+WinPoint {
		t.Fatalf("win point = %d", state.Point)
	}
	state = ApplyFight(state, false)
	if state.Point != DefaultPoint {
		t.Fatalf("loss floor = %d", state.Point)
	}
	state = ApplyFight(state, false)
	if state.Point != DefaultPoint {
		t.Fatalf("loss floor below default = %d", state.Point)
	}
	broken := State{Point: -5, Exp: 0, PromoteAttrs: []int64{-1, 99}}
	normalized := broken.Normalize()
	if normalized.Point != DefaultPoint || normalized.Level != 1 || normalized.Color != 1 {
		t.Fatalf("normalize = %+v", normalized)
	}
	if normalized.PromoteAttrs[0] != 0 || normalized.PromoteAttrs[1] != MaxAttrPoint || len(normalized.PromoteAttrs) != AttrSlots {
		t.Fatalf("normalized attrs = %v", normalized.PromoteAttrs)
	}
}

func TestEnemyList(t *testing.T) {
	state := SetEnemies(NewState(), []int64{11, 12, 13})
	if !state.EnemyAllowed(12) || state.EnemyAllowed(14) {
		t.Fatalf("enemy list = %v", state.Enemies)
	}
}
