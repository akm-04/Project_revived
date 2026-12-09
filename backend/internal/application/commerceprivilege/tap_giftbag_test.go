package commerceprivilege

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"testing"
	"time"

	gen "gxb.local/backend/v2/internal/application/generation"
	"gxb.local/backend/v2/internal/domain/grant"
	"gxb.local/backend/v2/internal/domain/identity"
	d "gxb.local/backend/v2/internal/domain/privilege"
	"gxb.local/backend/v2/internal/foundation/ids"
	"gxb.local/backend/v2/internal/foundation/operation"
)

func giftBagCatalog(crystal int64) d.ChargeCatalog {
	return d.ChargeCatalog{Policy: d.TapPolicy, Products: []d.ChargeProduct{{ID: 80001001, Diamond: 60}}, VipAwards: packAwards(),
		GiftBags: []d.GiftBagProduct{
			{ID: 90002002, GiftID: 90011002, Crystal: crystal, VIPXP: 30, Mana: 10000, Items: []int64{50001002}, ItemNums: []int64{5}, OneShot: true},
			{ID: 90002003, GiftID: 90011003, Crystal: 60, Items: []int64{50001003}, ItemNums: []int64{1}, OneShot: true, RequireCharge: 90002002},
		}}
}

func runGiftBagSettle(t *testing.T, store *tapLedgerStore, catalog d.ChargeCatalog, chargeID int64) error {
	t.Helper()
	operationID, err := ids.NewUUID()
	if err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 12, 6, 10, 0, 0, 0, time.UTC)
	timed, err := gen.NewTimedOperation(operation.Context{ID: operationID, StartedAt: at}, at)
	if err != nil {
		t.Fatal(err)
	}
	actor := identity.ActorContext{PlayerID: identity.PlayerID(7002), LogicalServerID: identity.LogicalServerID(2)}
	content := tapLedgerContent{charge: catalog, privilege: packPrivilegeCatalog()}
	service := Charge{Store: store, Content: content, Facts: tapLedgerFacts{}, Grants: &packGrants{}, Effects: tapLedgerEffects{}, Directory: tapLedgerDirectory{}}
	_, err = service.settle(context.Background(), gen.TimedScope{Operation: timed}, actor, TapRequest{ChargeID: chargeID, IntentID: "giftbag-" + strconv.FormatInt(chargeID, 10)}, strings.Repeat("b", 64), at)
	return err
}

// TestTapSettlesVipGiftBag proves the page-2 gift bag settles as one plan (its
// item vector plus its settleable scalars), the ledger records the gift crystal,
// and the VIP progress follows gift.lua's vip_exp.
func TestTapSettlesVipGiftBag(t *testing.T) {
	store := &tapLedgerStore{counts: map[int64]int64{}, tuning: d.ChargeTuning{Version: 1, Mode: d.TuningGrant, Products: map[string]d.ChargeOverride{}}}
	grants := &packGrants{}
	catalog := giftBagCatalog(60)
	content := tapLedgerContent{charge: catalog, privilege: packPrivilegeCatalog()}
	operationID, err := ids.NewUUID()
	if err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 12, 6, 10, 0, 0, 0, time.UTC)
	timed, err := gen.NewTimedOperation(operation.Context{ID: operationID, StartedAt: at}, at)
	if err != nil {
		t.Fatal(err)
	}
	actor := identity.ActorContext{PlayerID: identity.PlayerID(7002), LogicalServerID: identity.LogicalServerID(2)}
	service := Charge{Store: store, Content: content, Facts: tapLedgerFacts{}, Grants: grants, Effects: tapLedgerEffects{}, Directory: tapLedgerDirectory{}}
	body, err := service.settle(context.Background(), gen.TimedScope{Operation: timed}, actor, TapRequest{ChargeID: 90002002, IntentID: "giftbag-1"}, strings.Repeat("b", 64), at)
	if err != nil {
		t.Fatal(err)
	}
	if len(grants.plans) != 1 || grants.plans[0].Source.Operation != "tap-giftbag" {
		t.Fatalf("plans = %+v", grants.plans)
	}
	lines := grants.plans[0].Lines
	wantLines := []grant.Line{
		{Kind: grant.StackItem, ItemID: 50001002, Amount: 5},
		{Kind: grant.ScalarCurrency, ResourceKey: "crystal", Amount: 60},
		{Kind: grant.ScalarCurrency, ResourceKey: "mana", Amount: 10000},
	}
	if len(lines) != len(wantLines) {
		t.Fatalf("lines = %+v", lines)
	}
	for index, want := range wantLines {
		if lines[index].Kind != want.Kind || lines[index].ItemID != want.ItemID || lines[index].ResourceKey != want.ResourceKey || lines[index].Amount != want.Amount {
			t.Fatalf("line %d = %+v, want %+v", index, lines[index], want)
		}
	}
	if len(store.events) != 1 || store.events[0].QualifyingDiamonds != 60 || store.events[0].ChargeID != 90002002 {
		t.Fatalf("ledger = %+v", store.events)
	}
	if store.state.Charge != 30 || store.state.VIPLevel != 0 {
		t.Fatalf("privilege charge/level = %d/%d, want the gift's 30 vip xp", store.state.Charge, store.state.VIPLevel)
	}
	params, ok := body["recharge_event"].(map[string]any)["params"].(map[string]any)
	if !ok || params["delta"] != int64(60) || params["charge_id"] != int64(90002002) {
		t.Fatalf("recharge params = %#v", body["recharge_event"])
	}
	if store.counts[90002002] != 1 {
		t.Fatalf("purchase count = %d, want 1", store.counts[90002002])
	}
}

func TestTapRefusesGiftBagTerms(t *testing.T) {
	bought := map[int64]int64{90002002: 1}
	t.Run("one-shot already bought", func(t *testing.T) {
		store := &tapLedgerStore{counts: map[int64]int64{90002002: 1}, tuning: d.ChargeTuning{Version: 1, Mode: d.TuningGrant, Products: map[string]d.ChargeOverride{}}}
		if err := runGiftBagSettle(t, store, giftBagCatalog(60), 90002002); !errors.Is(err, d.ErrChargeRefused) {
			t.Fatalf("err = %v", err)
		}
	})
	t.Run("require_charge unbought", func(t *testing.T) {
		store := &tapLedgerStore{counts: map[int64]int64{}, tuning: d.ChargeTuning{Version: 1, Mode: d.TuningGrant, Products: map[string]d.ChargeOverride{}}}
		if err := runGiftBagSettle(t, store, giftBagCatalog(60), 90002003); !errors.Is(err, d.ErrChargeRefused) {
			t.Fatalf("err = %v", err)
		}
	})
	t.Run("require_charge satisfied", func(t *testing.T) {
		store := &tapLedgerStore{counts: bought, tuning: d.ChargeTuning{Version: 1, Mode: d.TuningGrant, Products: map[string]d.ChargeOverride{}}}
		if err := runGiftBagSettle(t, store, giftBagCatalog(60), 90002003); err != nil {
			t.Fatalf("err = %v", err)
		}
	})
	t.Run("D476 off", func(t *testing.T) {
		store := &tapLedgerStore{counts: map[int64]int64{}, tuning: d.ChargeTuning{Version: 1, Mode: d.TuningGrant, Products: map[string]d.ChargeOverride{"90002002": {Off: true}}}}
		if err := runGiftBagSettle(t, store, giftBagCatalog(60), 90002002); !errors.Is(err, d.ErrChargeRefused) {
			t.Fatalf("err = %v", err)
		}
	})
	t.Run("D476 disabled", func(t *testing.T) {
		store := &tapLedgerStore{counts: map[int64]int64{}, tuning: d.ChargeTuning{Version: 1, Mode: d.TuningDisabled, Products: map[string]d.ChargeOverride{}}}
		if err := runGiftBagSettle(t, store, giftBagCatalog(60), 90002002); !errors.Is(err, d.ErrChargeRefused) {
			t.Fatalf("err = %v", err)
		}
	})
}

// TestGiftBagRowsFollowHistory proves the 354 list advertises only bags a tap
// would accept: one-shot bags leave the list once bought, and a require_charge
// bag waits for its predecessor.
func TestGiftBagRows(t *testing.T) {
	catalog := giftBagCatalog(60)
	rows := giftBagRows(catalog, map[int64]d.Purchase{}, d.ChargeTuning{}, false)
	if len(rows) != 1 || rows[0].ChargeID != 90002002 || rows[0].EndTime != -1 {
		t.Fatalf("rows = %+v, want only 90002002 with no countdown", rows)
	}
	rows = giftBagRows(catalog, map[int64]d.Purchase{90002002: {ChargeID: 90002002, ChargeCount: 1, LastBuyTime: 7}}, d.ChargeTuning{}, false)
	if len(rows) != 1 || rows[0].ChargeID != 90002003 || rows[0].ChargeCount != 0 {
		t.Fatalf("rows = %+v, want the unlocked 90002003", rows)
	}
	off := d.ChargeTuning{Version: 1, Mode: d.TuningGrant, Products: map[string]d.ChargeOverride{"90002002": {Off: true}}}
	if rows = giftBagRows(catalog, map[int64]d.Purchase{}, off, true); len(rows) != 0 {
		t.Fatalf("rows = %+v, want the off bag hidden", rows)
	}
}
