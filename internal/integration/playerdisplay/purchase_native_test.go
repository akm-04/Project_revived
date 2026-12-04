//go:build postgres

package playerdisplay_test

import (
	"testing"

	"gxb.local/backend/v2/internal/adapters/postgres"
	appevents "gxb.local/backend/v2/internal/application/events"
	appi5 "gxb.local/backend/v2/internal/application/i5"
	domainevents "gxb.local/backend/v2/internal/domain/events"
	"gxb.local/backend/v2/internal/domain/identity"
)

const purchaseItemID = int64(50001003)

func purchaseCrystal(t *testing.T, p *postgres.Pool, a identity.ActorContext) int64 {
	t.Helper()
	var amount int64
	if err := p.QueryRow(ctx, "SELECT amount FROM player_currency_balances WHERE player_id=$1 AND resource_key='crystal'", int64(a.PlayerID)).Scan(&amount); err != nil {
		t.Fatal(err)
	}
	return amount
}

func purchaseStack(t *testing.T, p *postgres.Pool, a identity.ActorContext, itemID int64) int64 {
	t.Helper()
	var quantity int64
	err := p.QueryRow(ctx, "SELECT quantity FROM player_item_stacks WHERE player_id=$1 AND item_id=$2", int64(a.PlayerID), itemID).Scan(&quantity)
	if err != nil {
		return 0
	}
	return quantity
}

// TestExtensionPaidPurchaseSettlesAtomically proves one price, one grant and the
// mutation receipt commit in the same transaction through the production i5
// union seam.
func TestExtensionPaidPurchaseSettlesAtomically(t *testing.T) {
	p := pool(t)
	a := actor(t, p)
	extensionReset(t, p, extensionActivityID)
	cost := appi5.MaterialCost{Scalars: []appi5.ScalarMaterialCost{{ResourceKey: "crystal", Amount: 100}}}
	module := &extensionModule{entitlements: extensionEntitlements(p), catalogue: &extensionCatalogue{}, lines: extensionItemLine(),
		cost: &cost, activity: extensionActivityID, permanent: true}
	modules := extensionModules(t, module)
	extensionDeployAndSchedule(t, p, extensionActivityID, modules)
	service := extensionClaims(t, p, modules)

	crystalBefore := purchaseCrystal(t, p, a)
	stackBefore := purchaseStack(t, p, a, purchaseItemID)
	op := extensionOperation(t)
	result, err := service.Claim(ctx, a, op, appevents.RewardRequest{ActivityID: extensionActivityID, AwardID: 1, Choice: 1, HasAward: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Awards) != 2 {
		t.Fatalf("awards = %+v", result.Awards)
	}
	if got := purchaseCrystal(t, p, a); got != crystalBefore-100 {
		t.Fatalf("crystal = %d, want %d", got, crystalBefore-100)
	}
	if got := purchaseStack(t, p, a, purchaseItemID); got != stackBefore+2 {
		t.Fatalf("stack = %d, want %d", got, stackBefore+2)
	}
	var receipts int64
	if err := p.QueryRow(ctx, "SELECT count(*) FROM gxb_operation_receipts WHERE semantic_key=$1 AND domain='events'", op.ID.String()).Scan(&receipts); err != nil {
		t.Fatal(err)
	}
	if receipts != 1 {
		t.Fatalf("mutation receipts = %d, want one", receipts)
	}
}

// TestExtensionPaidPurchaseRollsBackOnGrantFailure forces the grant half of the
// union to fail after the debit plan was applied and proves the whole
// transaction, receipt included, rolls back.
func TestExtensionPaidPurchaseRollsBackOnGrantFailure(t *testing.T) {
	const activityID = int64(1213)
	p := pool(t)
	a := actor(t, p)
	extensionReset(t, p, activityID)
	cost := appi5.MaterialCost{Scalars: []appi5.ScalarMaterialCost{{ResourceKey: "crystal", Amount: 100}}}
	lines := []domainevents.RewardLine{{Kind: domainevents.RewardKindItem, ItemID: purchaseItemID, Amount: 1 << 60}}
	module := &extensionModule{entitlements: extensionEntitlements(p), catalogue: &extensionCatalogue{}, lines: lines,
		cost: &cost, activity: activityID, permanent: true}
	modules := extensionModules(t, module)
	extensionDeployAndSchedule(t, p, activityID, modules)
	service := extensionClaims(t, p, modules)

	crystalBefore := purchaseCrystal(t, p, a)
	stackBefore := purchaseStack(t, p, a, purchaseItemID)
	op := extensionOperation(t)
	if _, err := service.Claim(ctx, a, op, appevents.RewardRequest{ActivityID: activityID, AwardID: 1, Choice: 1, HasAward: true}); err == nil {
		t.Fatal("over-cap grant was accepted")
	}
	if got := purchaseCrystal(t, p, a); got != crystalBefore {
		t.Fatalf("rollback left crystal debited: %d want %d", got, crystalBefore)
	}
	if got := purchaseStack(t, p, a, purchaseItemID); got != stackBefore {
		t.Fatalf("rollback left stack granted: %d want %d", got, stackBefore)
	}
	var receipts, claims int64
	if err := p.QueryRow(ctx, "SELECT count(*) FROM gxb_operation_receipts WHERE semantic_key=$1 AND domain='events'", op.ID.String()).Scan(&receipts); err != nil {
		t.Fatal(err)
	}
	if err := p.QueryRow(ctx, "SELECT count(*) FROM player_event_claims WHERE player_id=$1 AND occurrence_id IN (SELECT id FROM event_occurrences WHERE activity_id=$2)", int64(a.PlayerID), activityID).Scan(&claims); err != nil {
		t.Fatal(err)
	}
	if receipts != 0 || claims != 0 {
		t.Fatalf("rollback left receipts=%d claims=%d", receipts, claims)
	}
}
