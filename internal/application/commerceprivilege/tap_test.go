package commerceprivilege

import (
	"context"
	"strconv"
	"strings"
	"testing"
	"time"

	"gxb.local/backend/v2/internal/application/directorysync"
	gen "gxb.local/backend/v2/internal/application/generation"
	"gxb.local/backend/v2/internal/application/i5"
	"gxb.local/backend/v2/internal/domain/grant"
	"gxb.local/backend/v2/internal/domain/identity"
	d "gxb.local/backend/v2/internal/domain/privilege"
	"gxb.local/backend/v2/internal/foundation/ids"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/tx"
)

// The embedded interfaces stand in for ports settle never reaches; an
// unexpected call panics instead of quietly faking success.
type tapLedgerStore struct {
	ChargeStore
	tuning d.ChargeTuning
	events []d.ChargeEvent
	state  d.State
	// counts is nil for the legacy tests, which expect a prior purchase of 1;
	// a gift-bag test sets it to hold the real per-charge history.
	counts map[int64]int64
}

func (s *tapLedgerStore) ReadPrivilegeTx(context.Context, tx.Queryer, identity.PlayerID, bool) (d.State, bool, error) {
	return d.State{}, false, nil
}
func (s *tapLedgerStore) ReadPurchaseCountTx(_ context.Context, _ tx.Queryer, _ identity.PlayerID, chargeID int64) (int64, error) {
	if s.counts == nil {
		return 1, nil
	}
	return s.counts[chargeID], nil
}
func (s *tapLedgerStore) LockCardsTx(context.Context, tx.Queryer, identity.PlayerID) (d.Cards, error) {
	return d.Cards{}, nil
}
func (s *tapLedgerStore) ChargeTuningTx(context.Context, tx.Queryer) (d.ChargeTuning, bool, error) {
	return s.tuning, true, nil
}
func (s *tapLedgerStore) SavePrivilegeTx(_ context.Context, _ tx.Tx, _ int64, next d.State) error {
	s.state = next
	return nil
}
func (s *tapLedgerStore) SavePurchaseTx(_ context.Context, _ tx.Tx, _ identity.PlayerID, chargeID int64, _ int64) error {
	if s.counts != nil {
		s.counts[chargeID]++
	}
	return nil
}
func (s *tapLedgerStore) InsertChargeEventTx(_ context.Context, _ tx.Tx, event d.ChargeEvent) error {
	s.events = append(s.events, event)
	return nil
}
func (s *tapLedgerStore) SaveCardsTx(context.Context, tx.Tx, identity.PlayerID, d.Cards, time.Time) error {
	return nil
}

type tapLedgerContent struct {
	ChargeContent
	charge    d.ChargeCatalog
	privilege d.Catalog
}

func (c tapLedgerContent) ChargeCatalogTx(context.Context, tx.Queryer, string) (d.ChargeCatalog, error) {
	return c.charge, nil
}
func (c tapLedgerContent) PrivilegeCatalogTx(context.Context, tx.Queryer, string) (d.Catalog, error) {
	return c.privilege, nil
}

type tapLedgerFacts struct{}

func (tapLedgerFacts) PrepareTx(ctx context.Context, _ tx.Tx, _ identity.PlayerID, _ gen.TimedOperation) (context.Context, error) {
	return ctx, nil
}

type tapLedgerGrants struct{}

func (tapLedgerGrants) SettleGrantTx(context.Context, tx.Tx, identity.ActorContext, grant.Plan, operation.Context, i5.GrantTxOptions) (i5.GrantResult, error) {
	return i5.GrantResult{}, nil
}
func (tapLedgerGrants) CrystalBalanceTx(context.Context, tx.Tx, identity.PlayerID, time.Time) (int64, error) {
	return 60, nil
}

type tapLedgerEffect struct{}

func (tapLedgerEffect) Apply(context.Context, tx.Tx) error { return nil }

type tapLedgerEffects struct{}

func (tapLedgerEffects) PreparePrivilegeTransitionTx(context.Context, tx.Tx, identity.PlayerID, int64, int64, int64, time.Time) (i5.PreparedPrivilegeTransition, error) {
	return tapLedgerEffect{}, nil
}

type tapLedgerProjection struct{}

func (tapLedgerProjection) Apply(context.Context, tx.Tx) error { return nil }

type tapLedgerDirectory struct{}

func (tapLedgerDirectory) PrepareVIPProjectionTx(context.Context, tx.Tx, identity.PlayerID, int64, time.Time) (directorysync.PreparedVIPProjection, error) {
	return tapLedgerProjection{}, nil
}

// I11A_EVENT_RECHARGE_V1 section 1: an operator vip_xp override moves the VIP
// transition but must never move or create a commerce_charge_events row.
func TestTapChargeLedgerIgnoresVipXpOverride(t *testing.T) {
	const chargeID = int64(80001002)
	revision := strings.Repeat("a", 64)
	at := time.Date(2026, 12, 4, 10, 0, 0, 0, time.UTC)
	withdrawn, inflated, crystal := int64(0), int64(500), int64(60)
	tests := []struct {
		name         string
		diamond      int64
		vipXP        *int64
		crystal      *int64
		wantDiamonds []int64
		wantCharge   int64
		wantVIPLevel int64
	}{
		{"vip xp withdrawn", 60, &withdrawn, nil, []int64{60}, 0, 0},
		{"vip xp inflated", 60, &inflated, nil, []int64{60}, 500, 5},
		{"no base diamonds", 0, &inflated, &crystal, nil, 500, 5},
	}
	rows := make([]d.Threshold, 16)
	for index := range rows {
		rows[index] = d.Threshold{Level: int64(index), Charge: int64(index) * 100, SkillCap: 10}
	}
	privilegeCatalog := d.Catalog{SchemaVersion: 1, PolicyID: d.CatalogPolicy, Rows: rows}
	awards := make([]d.VipAward, 15)
	for index := range awards {
		awards[index] = d.VipAward{Level: int64(index + 1), GiftID: 1, Items: []int64{1}, ItemNums: []int64{1}}
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			store := &tapLedgerStore{tuning: d.ChargeTuning{Version: 1, Mode: d.TuningGrant, Products: map[string]d.ChargeOverride{
				strconv.FormatInt(chargeID, 10): {VIPXP: test.vipXP, Crystal: test.crystal},
			}}}
			content := tapLedgerContent{
				charge:    d.ChargeCatalog{Policy: d.TapPolicy, Products: []d.ChargeProduct{{ID: chargeID, Diamond: test.diamond}}, VipAwards: awards},
				privilege: privilegeCatalog,
			}
			service := Charge{Store: store, Content: content, Facts: tapLedgerFacts{}, Grants: tapLedgerGrants{}, Effects: tapLedgerEffects{}, Directory: tapLedgerDirectory{}}
			operationID, err := ids.NewUUID()
			if err != nil {
				t.Fatal(err)
			}
			timed, err := gen.NewTimedOperation(operation.Context{ID: operationID, StartedAt: at}, at)
			if err != nil {
				t.Fatal(err)
			}
			actor := identity.ActorContext{PlayerID: identity.PlayerID(7001), LogicalServerID: identity.LogicalServerID(2)}
			if _, err = service.settle(context.Background(), gen.TimedScope{Operation: timed}, actor, TapRequest{ChargeID: chargeID, IntentID: "d08-" + test.name}, revision, at); err != nil {
				t.Fatal(err)
			}
			if len(store.events) != len(test.wantDiamonds) {
				t.Fatalf("ledger rows = %d, want %d", len(store.events), len(test.wantDiamonds))
			}
			for index, diamonds := range test.wantDiamonds {
				event := store.events[index]
				if event.QualifyingDiamonds != diamonds || event.ChargeID != chargeID || event.OperationID != operationID {
					t.Fatalf("ledger row = %+v, want %d diamonds for charge %d and operation %s", event, diamonds, chargeID, operationID)
				}
			}
			if store.state.Charge != test.wantCharge || store.state.VIPLevel != test.wantVIPLevel {
				t.Fatalf("privilege charge/level = %d/%d, want %d/%d from the tuned VIP xp", store.state.Charge, store.state.VIPLevel, test.wantCharge, test.wantVIPLevel)
			}
		})
	}
}
