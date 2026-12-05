package commerceprivilege

import (
	"context"
	"errors"
	"testing"
	"time"

	gen "gxb.local/backend/v2/internal/application/generation"
	"gxb.local/backend/v2/internal/application/i5"
	"gxb.local/backend/v2/internal/domain/grant"
	"gxb.local/backend/v2/internal/domain/identity"
	d "gxb.local/backend/v2/internal/domain/privilege"
	"gxb.local/backend/v2/internal/foundation/ids"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/tx"
)

type packResolver struct {
	product d.ChargeProduct
	lines   []grant.Line
	err     error
	calls   int
	charge  int64
}

func (r *packResolver) ResolveEventPackTx(_ context.Context, _ tx.Tx, _ identity.ActorContext, chargeID int64, _ string, _ time.Time, _ operation.Context) (d.ChargeProduct, []grant.Line, error) {
	r.calls++
	r.charge = chargeID
	return r.product, r.lines, r.err
}

type packGrants struct {
	tapLedgerGrants
	plans []grant.Plan
}

func (g *packGrants) SettleGrantTx(_ context.Context, _ tx.Tx, _ identity.ActorContext, plan grant.Plan, _ operation.Context, _ i5.GrantTxOptions) (i5.GrantResult, error) {
	g.plans = append(g.plans, plan)
	return i5.GrantResult{}, nil
}

func packPrivilegeCatalog() d.Catalog {
	rows := make([]d.Threshold, 16)
	for index := range rows {
		rows[index] = d.Threshold{Level: int64(index), Charge: int64(index) * 100, SkillCap: 10}
	}
	return d.Catalog{SchemaVersion: 1, PolicyID: d.CatalogPolicy, Rows: rows}
}

func packAwards() []d.VipAward {
	awards := make([]d.VipAward, 15)
	for index := range awards {
		awards[index] = d.VipAward{Level: int64(index + 1), GiftID: 1, Items: []int64{1}, ItemNums: []int64{1}}
	}
	return awards
}

func runPackSettle(t *testing.T, service Charge) error {
	t.Helper()
	operationID, err := ids.NewUUID()
	if err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 12, 5, 10, 0, 0, 0, time.UTC)
	timed, err := gen.NewTimedOperation(operation.Context{ID: operationID, StartedAt: at}, at)
	if err != nil {
		t.Fatal(err)
	}
	actor := identity.ActorContext{PlayerID: identity.PlayerID(7001), LogicalServerID: identity.LogicalServerID(2)}
	_, err = service.settle(context.Background(), gen.TimedScope{Operation: timed}, actor, TapRequest{ChargeID: 80003001, IntentID: "e4-pack"}, packRevision, at)
	return err
}

const packRevision = "rev-e4"

// TestTapSettlesEventPack proves the optional resolver is reached for a charge
// id the base catalogue does not list, that its crystals and gift lines settle
// atomically and that the paid row records the pack's diamonds.
func TestTapSettlesEventPack(t *testing.T) {
	store := &tapLedgerStore{tuning: d.ChargeTuning{Version: 1, Mode: d.TuningGrant, Products: map[string]d.ChargeOverride{}}}
	content := tapLedgerContent{
		charge:    d.ChargeCatalog{Policy: d.TapPolicy, Products: []d.ChargeProduct{{ID: 80001001, Diamond: 60}}, VipAwards: packAwards()},
		privilege: packPrivilegeCatalog(),
	}
	resolver := &packResolver{product: d.ChargeProduct{ID: 80003001, Diamond: 500}, lines: []grant.Line{{Kind: grant.StackItem, ItemID: 50001517, Amount: 1}}}
	grants := &packGrants{}
	service := Charge{Store: store, Content: content, Facts: tapLedgerFacts{}, Grants: grants, Effects: tapLedgerEffects{}, Directory: tapLedgerDirectory{}, EventPacks: resolver}
	if err := runPackSettle(t, service); err != nil {
		t.Fatal(err)
	}
	if resolver.calls != 1 || resolver.charge != 80003001 {
		t.Fatalf("resolver calls = %d charge = %d", resolver.calls, resolver.charge)
	}
	if len(grants.plans) != 2 {
		t.Fatalf("grant plans = %d, want the crystal plan and the gift plan", len(grants.plans))
	}
	if crystal := grants.plans[0]; len(crystal.Lines) != 1 || crystal.Lines[0].ResourceKey != "crystal" || crystal.Lines[0].Amount != 500 {
		t.Fatalf("crystal plan = %+v", crystal)
	}
	if gifts := grants.plans[1]; len(gifts.Lines) != 1 || gifts.Lines[0].ItemID != 50001517 || gifts.Lines[0].Amount != 1 {
		t.Fatalf("gift plan = %+v", gifts)
	}
	if len(store.events) != 1 || store.events[0].ChargeID != 80003001 || store.events[0].QualifyingDiamonds != 500 {
		t.Fatalf("ledger = %+v", store.events)
	}
	if store.state.Charge != 500 || store.state.VIPLevel != 5 {
		t.Fatalf("privilege charge/level = %d/%d", store.state.Charge, store.state.VIPLevel)
	}
}

// TestTapSettlesItemOnlyPack proves a zero-diamond pack (1233) still settles
// its gift lines and writes no paid row, because the ledger holds diamonds only.
func TestTapSettlesItemOnlyPack(t *testing.T) {
	store := &tapLedgerStore{tuning: d.ChargeTuning{Version: 1, Mode: d.TuningGrant, Products: map[string]d.ChargeOverride{}}}
	content := tapLedgerContent{
		charge:    d.ChargeCatalog{Policy: d.TapPolicy, Products: []d.ChargeProduct{{ID: 80001001, Diamond: 60}}, VipAwards: packAwards()},
		privilege: packPrivilegeCatalog(),
	}
	resolver := &packResolver{product: d.ChargeProduct{ID: 80003001}, lines: []grant.Line{{Kind: grant.PartnerEntity, ItemID: 10001211, Amount: 1}}}
	grants := &packGrants{}
	service := Charge{Store: store, Content: content, Facts: tapLedgerFacts{}, Grants: grants, Effects: tapLedgerEffects{}, Directory: tapLedgerDirectory{}, EventPacks: resolver}
	if err := runPackSettle(t, service); err != nil {
		t.Fatal(err)
	}
	if len(grants.plans) != 1 || grants.plans[0].Lines[0].Kind != grant.PartnerEntity {
		t.Fatalf("grant plans = %+v", grants.plans)
	}
	if len(store.events) != 0 {
		t.Fatalf("ledger rows = %+v, want none for a zero-diamond pack", store.events)
	}
}

func TestTapRefusesEventPack(t *testing.T) {
	store := &tapLedgerStore{tuning: d.ChargeTuning{Version: 1, Mode: d.TuningGrant, Products: map[string]d.ChargeOverride{}}}
	content := tapLedgerContent{
		charge:    d.ChargeCatalog{Policy: d.TapPolicy, Products: []d.ChargeProduct{{ID: 80001001, Diamond: 60}}, VipAwards: packAwards()},
		privilege: packPrivilegeCatalog(),
	}
	t.Run("resolver refusal", func(t *testing.T) {
		service := Charge{Store: store, Content: content, Facts: tapLedgerFacts{}, Grants: &packGrants{}, Effects: tapLedgerEffects{}, Directory: tapLedgerDirectory{}, EventPacks: &packResolver{err: d.ErrChargeRefused}}
		if err := runPackSettle(t, service); !errors.Is(err, d.ErrChargeRefused) {
			t.Fatalf("err = %v, want ErrChargeRefused", err)
		}
	})
	t.Run("no resolver keeps the base refusal", func(t *testing.T) {
		service := Charge{Store: store, Content: content, Facts: tapLedgerFacts{}, Grants: &packGrants{}, Effects: tapLedgerEffects{}, Directory: tapLedgerDirectory{}}
		if err := runPackSettle(t, service); !errors.Is(err, d.ErrChargeRefused) {
			t.Fatalf("err = %v, want ErrChargeRefused", err)
		}
	})
}
