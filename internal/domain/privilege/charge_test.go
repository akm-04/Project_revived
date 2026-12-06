package privilege

import "testing"

func TestDecideGrantFirstBonusAndVIPDiamondOnly(t *testing.T) {
	p := ChargeProduct{ID: 80001002, Diamond: 10000, FirstExtraDiamond: 10000}
	first, e := DecideGrant(p, 0, ChargeTuning{}, false)
	if e != nil || first.Crystal != 20000 || first.VIPXP != 10000 {
		t.Fatalf("first=%+v e=%v", first, e)
	}
	second, e := DecideGrant(p, 1, ChargeTuning{}, false)
	if e != nil || second.Crystal != 10000 || second.VIPXP != 10000 {
		t.Fatalf("second=%+v e=%v", second, e)
	}
}

func TestGiftBagCatalogValidation(t *testing.T) {
	valid := ChargeCatalog{Policy: TapPolicy, Products: []ChargeProduct{{ID: 80001001, Diamond: 60}}, VipAwards: validAwards(),
		GiftBags: []GiftBagProduct{
			{ID: 90002002, GiftID: 90011002, Crystal: 60, Items: []int64{50001002}, ItemNums: []int64{5}},
			{ID: 90002003, GiftID: 90011003, Crystal: 60, Items: []int64{50001003}, ItemNums: []int64{1}, OneShot: true, RequireCharge: 90002002},
		}}
	if e := valid.Validate(); e != nil {
		t.Fatalf("valid gift bags refused: %v", e)
	}
	dangling := valid
	dangling.GiftBags = append([]GiftBagProduct(nil), valid.GiftBags...)
	dangling.GiftBags[1].RequireCharge = 90002999
	if e := dangling.Validate(); e != ErrUnavailable {
		t.Fatalf("dangling require_charge admitted: %v", e)
	}
	clash := valid
	clash.GiftBags = append([]GiftBagProduct(nil), valid.GiftBags...)
	clash.GiftBags[0].ID = 80001001
	if e := clash.Validate(); e != ErrUnavailable {
		t.Fatalf("gift bag reusing a product id admitted: %v", e)
	}
}

func TestDecideGiftBagGrantTerms(t *testing.T) {
	bag := GiftBagProduct{ID: 90002002, GiftID: 90011002, Crystal: 60, VIPXP: 30, Items: []int64{50001002}, ItemNums: []int64{5}, OneShot: true}
	if _, e := DecideGiftBagGrant(bag, 1, 0, ChargeTuning{}, false); e != ErrChargeRefused {
		t.Fatalf("one-shot rebuy admitted: %v", e)
	}
	granted, e := DecideGiftBagGrant(bag, 0, 0, ChargeTuning{}, false)
	if e != nil || granted.Crystal != 60 || granted.VIPXP != 30 || len(granted.Items) != 1 {
		t.Fatalf("grant = %+v e = %v", granted, e)
	}
	chained := bag
	chained.RequireCharge = 90002002
	if _, e = DecideGiftBagGrant(chained, 0, 0, ChargeTuning{}, false); e != ErrChargeRefused {
		t.Fatalf("unbought prerequisite admitted: %v", e)
	}
	crystal := int64(7)
	tuned, e := DecideGiftBagGrant(bag, 0, 0, ChargeTuning{Version: 1, Mode: TuningGrant, Products: map[string]ChargeOverride{"90002002": {Crystal: &crystal}}}, true)
	if e != nil || tuned.Crystal != 7 {
		t.Fatalf("D476 crystal override = %+v e = %v", tuned, e)
	}
	if _, e = DecideGiftBagGrant(bag, 0, 0, ChargeTuning{Version: 1, Mode: TuningDisabled}, true); e != ErrChargeRefused {
		t.Fatalf("DISABLED admitted: %v", e)
	}
}

func validAwards() []VipAward {
	awards := make([]VipAward, 15)
	for index := range awards {
		awards[index] = VipAward{Level: int64(index + 1), GiftID: 1, Items: []int64{1}, ItemNums: []int64{1}}
	}
	return awards
}

func TestDecideGrantRefusesProductGrantingNothing(t *testing.T) {
	if _, e := DecideGrant(ChargeProduct{ID: 80001028}, 0, ChargeTuning{}, false); e != ErrChargeRefused {
		t.Fatalf("e=%v", e)
	}
}

func TestDecideGrantTuning(t *testing.T) {
	p := ChargeProduct{ID: 7, Diamond: 100}
	if _, e := DecideGrant(p, 0, ChargeTuning{Version: 1, Mode: TuningDisabled}, true); e != ErrChargeRefused {
		t.Fatalf("disabled e=%v", e)
	}
	crystal := int64(5)
	tuned, e := DecideGrant(p, 0, ChargeTuning{Version: 1, Mode: TuningGrant, Products: map[string]ChargeOverride{"7": {Crystal: &crystal}}}, true)
	if e != nil || tuned.Crystal != 5 || tuned.VIPXP != 100 {
		t.Fatalf("tuned=%+v e=%v", tuned, e)
	}
	invalid, e := DecideGrant(p, 0, ChargeTuning{Version: 0, Mode: TuningDisabled}, true)
	if e != nil || invalid.Crystal != 100 {
		t.Fatalf("invalid overlay must keep source: %+v e=%v", invalid, e)
	}
}

func TestDecideGrantOffProduct(t *testing.T) {
	p := ChargeProduct{ID: 7, Diamond: 100}
	off := ChargeTuning{Version: 1, Mode: TuningGrant, Products: map[string]ChargeOverride{"7": {Off: true}}}
	if !off.ProductOff(7) || off.ProductOff(8) {
		t.Fatalf("off flag: %+v", off.Products)
	}
	if _, e := DecideGrant(p, 0, off, true); e != ErrChargeRefused {
		t.Fatalf("off product tap e=%v", e)
	}
	if kept, e := DecideGrant(p, 0, off, false); e != nil || kept.Crystal != 100 {
		t.Fatalf("absent overlay must keep source: %+v e=%v", kept, e)
	}
}

func TestChargeCatalogBindsVipAwards(t *testing.T) {
	catalog := ChargeCatalog{Policy: TapPolicy, Products: []ChargeProduct{{ID: 1, Diamond: 1}}, VipAwards: make([]VipAward, 15)}
	for index := range catalog.VipAwards {
		catalog.VipAwards[index] = VipAward{Level: int64(index + 1), GiftID: 1, Items: []int64{1}, ItemNums: []int64{1}}
	}
	if e := catalog.Validate(); e != nil {
		t.Fatalf("valid catalog rejected: %v", e)
	}
	short := catalog
	short.VipAwards = catalog.VipAwards[:14]
	if e := short.Validate(); e == nil {
		t.Fatal("14 awards admitted; ClaimVIPAward would index past the slice")
	}
	mismatched := catalog
	mismatched.VipAwards[14] = VipAward{Level: 14, GiftID: 1, Items: []int64{1}, ItemNums: []int64{1}}
	if e := mismatched.Validate(); e == nil {
		t.Fatal("level order mismatch admitted")
	}
}

func TestPrivilegeSkillMaxOverlay(t *testing.T) {
	source := int64(10)
	if got := (ChargeTuning{}).PrivilegeSkillMaxValue(source); got != source {
		t.Fatalf("absent overlay = %d", got)
	}
	tunedValue := int64(25)
	tuned := ChargeTuning{Version: 1, Mode: TuningGrant, PrivilegeSkillMax: &tunedValue}
	if got := tuned.PrivilegeSkillMaxValue(source); got != 25 {
		t.Fatalf("tuned overlay = %d", got)
	}
	negative := int64(-1)
	if err := (ChargeTuning{Version: 1, Mode: TuningGrant, PrivilegeSkillMax: &negative}).Validate(); err == nil {
		t.Fatal("negative privilege skill max admitted")
	}
	invalid := ChargeTuning{Version: 0, Mode: TuningGrant, PrivilegeSkillMax: &tunedValue}
	if got := invalid.PrivilegeSkillMaxValue(source); got != source {
		t.Fatalf("invalid overlay applied %d", got)
	}
}

func skillCapCatalog() Catalog {
	catalog := Catalog{SchemaVersion: 1, PolicyID: CatalogPolicy, Rows: make([]Threshold, 16)}
	for level := range catalog.Rows {
		catalog.Rows[level] = Threshold{Level: int64(level), Charge: int64(level) * 100, SkillCap: 10}
	}
	return catalog
}

func TestVipSkillCapOverlay(t *testing.T) {
	source := skillCapCatalog()
	tuned := (ChargeTuning{Version: 1, Mode: TuningGrant, VipSkillCap: map[string]int64{"2": 7}}).TunedCatalog(source)
	if got, e := tuned.SkillCap(2); e != nil || got != 7 {
		t.Fatalf("tuned level 2 cap = %d e=%v", got, e)
	}
	if got, e := tuned.SkillCap(3); e != nil || got != 10 {
		t.Fatalf("absent level 3 cap = %d e=%v", got, e)
	}
	if got, e := source.SkillCap(2); e != nil || got != 10 {
		t.Fatalf("source catalog mutated: %d e=%v", got, e)
	}
	if got, e := (ChargeTuning{Version: 1, Mode: TuningGrant}).TunedCatalog(source).SkillCap(2); e != nil || got != 10 {
		t.Fatalf("absent overlay = %d e=%v", got, e)
	}
	for name, tuning := range map[string]ChargeTuning{
		"unknown level": {Version: 1, Mode: TuningGrant, VipSkillCap: map[string]int64{"16": 5}},
		"not a number":  {Version: 1, Mode: TuningGrant, VipSkillCap: map[string]int64{"two": 5}},
		"negative":      {Version: 1, Mode: TuningGrant, VipSkillCap: map[string]int64{"2": -1}},
	} {
		if tuning.Validate() == nil {
			t.Fatalf("%s admitted", name)
		}
		if got, e := tuning.TunedCatalog(source).SkillCap(2); e != nil || got != 10 {
			t.Fatalf("%s applied: %d e=%v", name, got, e)
		}
	}
}

func TestTunedCatalogKeepsAnInvalidSource(t *testing.T) {
	invalid := Catalog{SchemaVersion: 1, PolicyID: CatalogPolicy, Rows: []Threshold{{Level: 0, Charge: 0, SkillCap: 10}}}
	tuning := ChargeTuning{Version: 1, Mode: TuningGrant, VipSkillCap: map[string]int64{"2": 7}}
	tuned := tuning.TunedCatalog(invalid)
	if len(tuned.Rows) != 1 || tuned.Rows[0] != invalid.Rows[0] {
		t.Fatalf("invalid source rewritten: %+v", tuned)
	}
}

func TestCardsStackDaysAndLeftDaysRoundUp(t *testing.T) {
	const now = int64(1000000)
	c := Cards{}.Extended(CardMonth, 30, now)
	if c.MonthCardStart != now || c.MonthCardEnd != now+30*secondsPerDay {
		t.Fatalf("new=%+v", c)
	}
	c = c.Extended(CardMonth, 30, now+1)
	if c.MonthCardStart != now || c.MonthCardEnd != now+60*secondsPerDay {
		t.Fatalf("stacked=%+v", c)
	}
	if LeftDays(now+1, now) != 1 || LeftDays(now, now) != 0 || LeftDays(now+secondsPerDay, now) != 1 {
		t.Fatal("left days")
	}
	c = Cards{MonthCardStart: 1, MonthCardEnd: 2}.Extended(CardMonth, 1, now)
	if c.MonthCardStart != now || c.MonthCardEnd != now+secondsPerDay {
		t.Fatalf("expired=%+v", c)
	}
}
