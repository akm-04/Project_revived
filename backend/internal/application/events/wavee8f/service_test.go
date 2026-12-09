package wavee8f

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"testing"
	"time"

	appevents "gxb.local/backend/v2/internal/application/events"
	"gxb.local/backend/v2/internal/application/generation"
	appi5 "gxb.local/backend/v2/internal/application/i5"
	"gxb.local/backend/v2/internal/domain/events"
	d "gxb.local/backend/v2/internal/domain/events/wavee8f"
	"gxb.local/backend/v2/internal/domain/grant"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/ids"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/tx"
)

type fakeQueryer struct{ tx.Tx }

type fakeOccurrences struct {
	preorder *events.Occurrence
	lastAt   time.Time
	from, to time.Time
}

func (o *fakeOccurrences) ClaimOccurrenceTx(_ context.Context, _ tx.Queryer, _ int64, activityID int64, at time.Time) (*events.Occurrence, error) {
	o.lastAt = at
	if activityID == d.PreorderActivityID && o.preorder != nil && !o.preorder.StartsAt.After(at) {
		return o.preorder, nil
	}
	return nil, nil
}

type fakeCharges struct {
	server int64
	player int64
	from   time.Time
	to     time.Time
}

func (c *fakeCharges) PlayerChargeTx(_ context.Context, _ tx.Queryer, _ identity.PlayerID, from, to time.Time) (int64, error) {
	c.from, c.to = from, to
	return c.player, nil
}

func (c *fakeCharges) ServerChargeTx(_ context.Context, _ tx.Queryer, _ identity.LogicalServerID, from, to time.Time) (int64, error) {
	c.from, c.to = from, to
	return c.server, nil
}

func (c *fakeCharges) PlayerChargedTx(context.Context, tx.Queryer, identity.PlayerID, time.Time, time.Time) (bool, error) {
	return false, nil
}

func (c *fakeCharges) LifetimeChargeTx(context.Context, tx.Queryer, identity.PlayerID) (int64, bool, error) {
	return 0, false, nil
}

// windowCharges answers the pre-order and the sale window separately.
type windowCharges struct {
	preorderStart time.Time
	server        int64
	preorderOwn   int64
	saleOwn       int64
	windows       []string
}

func (c *windowCharges) PlayerChargeTx(_ context.Context, _ tx.Queryer, _ identity.PlayerID, from, _ time.Time) (int64, error) {
	if from.Equal(c.preorderStart) {
		return c.preorderOwn, nil
	}
	return c.saleOwn, nil
}

func (c *windowCharges) ServerChargeTx(_ context.Context, _ tx.Queryer, _ identity.LogicalServerID, from, to time.Time) (int64, error) {
	c.windows = append(c.windows, fmt.Sprintf("%d..%d", from.Unix(), to.Unix()))
	return c.server, nil
}

func (c *windowCharges) PlayerChargedTx(context.Context, tx.Queryer, identity.PlayerID, time.Time, time.Time) (bool, error) {
	return false, nil
}

func (c *windowCharges) LifetimeChargeTx(context.Context, tx.Queryer, identity.PlayerID) (int64, bool, error) {
	return 0, false, nil
}

type giftRows struct{ missing int64 }

func (g giftRows) GiftTxAtRevision(_ context.Context, _ tx.Queryer, _ string, giftID int64) ([]events.RewardLine, bool, error) {
	if giftID == g.missing {
		return nil, false, nil
	}
	return []events.RewardLine{
		{Kind: events.RewardKindItem, ItemID: 50001806, Amount: 1},
		{Kind: events.RewardKindItem, ItemID: 120001154, Amount: 1},
	}, true, nil
}

type claimLedger struct{ rows map[string]appevents.Claim }

func newLedger() *claimLedger { return &claimLedger{rows: map[string]appevents.Claim{}} }

func ledgerKey(playerID, occurrenceID, rowID int64, period string) string {
	return fmt.Sprintf("%d:%d:%d:%s", playerID, occurrenceID, rowID, period)
}

func (l *claimLedger) ClaimTx(_ context.Context, _ tx.Queryer, playerID, occurrenceID, rowID int64, period string) (*appevents.Claim, error) {
	claim, found := l.rows[ledgerKey(playerID, occurrenceID, rowID, period)]
	if !found {
		return nil, nil
	}
	return &claim, nil
}

func (l *claimLedger) InsertClaimTx(_ context.Context, _ tx.Tx, claim appevents.Claim) (appevents.Claim, bool, error) {
	key := ledgerKey(claim.PlayerID, claim.OccurrenceID, claim.Tier, claim.Period)
	if stored, found := l.rows[key]; found {
		return stored, false, nil
	}
	l.rows[key] = claim
	return claim, true, nil
}

func (l *claimLedger) UpdateClaimReplyTx(_ context.Context, _ tx.Tx, claim appevents.Claim, body json.RawMessage) error {
	claim.AwardBody = body
	l.rows[ledgerKey(claim.PlayerID, claim.OccurrenceID, claim.Tier, claim.Period)] = claim
	return nil
}

type countingSettler struct{ calls int }

func (s *countingSettler) SettleGrantTx(context.Context, tx.Tx, identity.ActorContext, grant.Plan, operation.Context, appi5.GrantTxOptions) (appi5.GrantResult, error) {
	s.calls++
	return appi5.GrantResult{}, nil
}

type fixture struct {
	child     Child
	ledger    *claimLedger
	settler   *countingSettler
	charges   appevents.ChargeReads
	preorder  *events.Occurrence
	scope     appevents.MutationScope
	startedAt time.Time
}

func newFixture(t *testing.T, activityID int64, charges appevents.ChargeReads, preorder *events.Occurrence) *fixture {
	t.Helper()
	ledger := newLedger()
	settler := &countingSettler{}
	child := Child{
		ActivityID: activityID, Occurrences: &fakeOccurrences{preorder: preorder}, Charges: charges, Gifts: giftRows{},
		Entitlements: appevents.Entitlements{Claims: ledger, Grant: appevents.ChoiceGrant{Grants: settler}},
	}
	startedAt := time.Now().UTC()
	timed, err := generation.NewTimedOperation(operation.Context{ID: mustID(t), StartedAt: startedAt}, startedAt)
	if err != nil {
		t.Fatal(err)
	}
	occurrence := events.Occurrence{ID: 9, ActivityID: activityID, LogicalServerID: 1, StartsAt: startedAt.Add(-time.Hour)}
	return &fixture{child: child, ledger: ledger, settler: settler, charges: charges, preorder: preorder, startedAt: startedAt,
		scope: appevents.MutationScope{Tx: fakeQueryer{}, TimedOperation: timed, Occurrence: occurrence,
			Actor: identity.ActorContext{PlayerID: 7, LogicalServerID: 1}, ContentRevision: "rev"}}
}

func (f *fixture) claim() (appevents.ClaimResult, error) {
	return f.child.ClaimRewardTx(context.Background(), f.scope, appevents.RewardRequest{ActivityID: f.child.ActivityID})
}

func TestPreorderDetailsProjectTheServerHeatAndTheBookingCharge(t *testing.T) {
	charges := &fakeCharges{server: 500, player: 400}
	f := newFixture(t, d.PreorderActivityID, charges, nil)
	details, err := f.child.DetailsTx(context.Background(), fakeQueryer{}, 7, f.scope.Occurrence, time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	if details["total_heat"] != int64(1500) {
		t.Fatalf("total_heat = %#v", details["total_heat"])
	}
	base, ok := details["base_info"].(map[string]any)
	if !ok {
		t.Fatalf("base_info = %#v", details["base_info"])
	}
	if base["is_award"] != int64(0) || base["is_order"] != int64(1) || base["total_charge"] != int64(400) {
		t.Fatalf("base_info = %#v", base)
	}
	if len(details) != 2 {
		t.Fatalf("1189 details = %#v", details)
	}
}

func TestSaleDetailsReadThePreorderWindowForHeatAndBooking(t *testing.T) {
	preorderStart := time.Now().UTC().Add(-48 * time.Hour)
	preorderEnd := preorderStart.Add(24 * time.Hour)
	preorder := &events.Occurrence{ID: 8, ActivityID: d.PreorderActivityID, LogicalServerID: 1, StartsAt: preorderStart, EndsAt: &preorderEnd}
	charges := &windowCharges{preorderStart: preorderStart, server: 500, preorderOwn: 500, saleOwn: 5000}
	f := newFixture(t, d.SaleActivityID, charges, preorder)
	details, err := f.child.DetailsTx(context.Background(), fakeQueryer{}, 7, f.scope.Occurrence, time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	if details["server_discount"] != 0.7 {
		t.Fatalf("server_discount = %#v", details["server_discount"])
	}
	if details["preorder_discount"] != int64(600) {
		t.Fatalf("preorder_discount = %#v", details["preorder_discount"])
	}
	base := details["base_info"].(map[string]any)
	if base["is_award"] != int64(0) || base["charge"] != int64(5000) || len(base) != 2 {
		t.Fatalf("base_info = %#v", base)
	}
	// The heat read is the finished pre-order run, clipped at its own end.
	if len(charges.windows) != 1 || charges.windows[0] != fmt.Sprintf("%d..%d", preorderStart.Unix(), preorderEnd.Unix()) {
		t.Fatalf("heat windows = %v", charges.windows)
	}
}

func TestSaleIgnoresPreorderStartedAfterSaleBegan(t *testing.T) {
	now := time.Now().UTC()
	laterPreorderStart := now.Add(-10 * time.Minute)
	laterPreorderEnd := now.Add(24 * time.Hour)
	laterPreorder := &events.Occurrence{ID: 9, ActivityID: d.PreorderActivityID, LogicalServerID: 1, StartsAt: laterPreorderStart, EndsAt: &laterPreorderEnd}
	charges := &windowCharges{preorderStart: laterPreorderStart, server: 500, preorderOwn: 500, saleOwn: 5000}
	f := newFixture(t, d.SaleActivityID, charges, laterPreorder)
	// f.scope.Occurrence.StartsAt is earlier than laterPreorderStart.
	f.scope.Occurrence.StartsAt = now.Add(-1 * time.Hour)
	details, err := f.child.DetailsTx(context.Background(), fakeQueryer{}, 7, f.scope.Occurrence, now)
	if err != nil {
		t.Fatal(err)
	}
	if details["server_discount"] != 1.0 {
		t.Fatalf("later preorder must not affect server_discount: got %#v", details["server_discount"])
	}
	if details["preorder_discount"] != int64(0) {
		t.Fatalf("later preorder must not affect preorder_discount: got %#v", details["preorder_discount"])
	}
}

func TestPreorderClaimNeedsTheBookingCharge(t *testing.T) {
	f := newFixture(t, d.PreorderActivityID, &fakeCharges{server: 500, player: 299}, nil)
	if _, err := f.claim(); !errors.Is(err, appevents.ErrClaimRejected) {
		t.Fatalf("299 charged claim error = %v", err)
	}
	if f.settler.calls != 0 {
		t.Fatalf("a refused claim settled %d grants", f.settler.calls)
	}
	f = newFixture(t, d.PreorderActivityID, &fakeCharges{server: 500, player: 300}, nil)
	result, err := f.claim()
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Awards) != 2 {
		t.Fatalf("awards = %#v", result.Awards)
	}
	if result.BaseInfo["is_award"] != int64(1) || result.BaseInfo["is_order"] != int64(1) {
		t.Fatalf("base_info = %#v", result.BaseInfo)
	}
	if f.settler.calls != 1 {
		t.Fatalf("settler calls = %d", f.settler.calls)
	}
}

func TestSaleClaimNeedsTheDiscountedPriceAndRefusesASecondClaim(t *testing.T) {
	preorderStart := time.Now().UTC().Add(-48 * time.Hour)
	preorder := &events.Occurrence{ID: 8, ActivityID: d.PreorderActivityID, LogicalServerID: 1, StartsAt: preorderStart}
	charges := &windowCharges{preorderStart: preorderStart, server: 500, preorderOwn: 500, saleOwn: 2400}
	f := newFixture(t, d.SaleActivityID, charges, preorder)
	if _, err := f.claim(); !errors.Is(err, appevents.ErrClaimRejected) {
		t.Fatalf("2400 charged sale error = %v", err)
	}
	charges.saleOwn = 2401
	result, err := f.claim()
	if err != nil {
		t.Fatal(err)
	}
	if result.BaseInfo["is_award"] != int64(1) || result.BaseInfo["charge"] != int64(2401) {
		t.Fatalf("base_info = %#v", result.BaseInfo)
	}
	if f.settler.calls != 1 {
		t.Fatalf("settler calls = %d", f.settler.calls)
	}
	if _, err := f.claim(); !errors.Is(err, appevents.ErrClaimRejected) {
		t.Fatalf("second claim error = %v", err)
	}
	if f.settler.calls != 1 {
		t.Fatalf("a repeated claim settled %d grants", f.settler.calls)
	}
}

func TestClaimRefusesARequestShapeTheClientNeverSends(t *testing.T) {
	f := newFixture(t, d.PreorderActivityID, &fakeCharges{player: 400}, nil)
	requests := []appevents.RewardRequest{
		{ActivityID: d.PreorderActivityID, HasAward: true, AwardID: 1},
		{ActivityID: d.PreorderActivityID, SubAwardID: 1},
		{ActivityID: d.PreorderActivityID, Choice: 1},
		{ActivityID: d.PreorderActivityID, ChoiceIDs: []int64{1}},
		{ActivityID: d.SaleActivityID},
	}
	for _, request := range requests {
		if _, err := f.child.ClaimRewardTx(context.Background(), f.scope, request); !errors.Is(err, appevents.ErrClaimMalformed) {
			t.Fatalf("request %#v error = %v", request, err)
		}
	}
}

func TestClaimRefusesAClosedWindowAndAMissingCatalogue(t *testing.T) {
	f := newFixture(t, d.PreorderActivityID, &fakeCharges{player: 400}, nil)
	ended := time.Now().UTC().Add(-time.Minute)
	f.scope.Occurrence.EndsAt = &ended
	if _, err := f.claim(); !errors.Is(err, appevents.ErrClaimRejected) {
		t.Fatalf("closed window error = %v", err)
	}
	f = newFixture(t, d.PreorderActivityID, &fakeCharges{player: 400}, nil)
	f.child.Gifts = giftRows{missing: 90094001}
	if err := f.child.CheckCatalogueTx(context.Background(), fakeQueryer{}, d.PreorderActivityID, "rev"); !errors.Is(err, appevents.ErrCatalogueMissing) {
		t.Fatalf("missing gift error = %v", err)
	}
	if err := f.child.CheckCatalogueTx(context.Background(), fakeQueryer{}, d.SaleActivityID, "rev"); !errors.Is(err, appevents.ErrCatalogueMissing) {
		t.Fatalf("foreign activity error = %v", err)
	}
}

func TestModuleServesTheNoAwardClaimArmOnly(t *testing.T) {
	module := Module(Child{ActivityID: d.SaleActivityID})
	if module.ActivityID != d.SaleActivityID || module.Archetype != events.ArchetypeMinigame ||
		module.TransactionalClaims == nil || module.Catalogue == nil || module.Minigame == nil || module.Details == nil {
		t.Fatalf("module = %#v", module)
	}
	daily, ok := module.TransactionalClaims.(appevents.TransactionalDailyClaims)
	if !ok || !daily.AllowsNoAwardClaim() {
		t.Fatal("1190 must accept the stock no-award MID 231 request")
	}
	if ids := ActivityIDs(); len(ids) != 2 || ids[0] != d.PreorderActivityID || ids[1] != d.SaleActivityID {
		t.Fatalf("activity ids = %v", ids)
	}
}

func mustID(t *testing.T) ids.UUID {
	t.Helper()
	id, err := ids.NewUUID()
	if err != nil {
		t.Fatal(err)
	}
	return id
}
