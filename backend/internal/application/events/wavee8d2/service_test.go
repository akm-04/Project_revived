package wavee8d2

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	appevents "gxb.local/backend/v2/internal/application/events"
	"gxb.local/backend/v2/internal/application/generation"
	appi5 "gxb.local/backend/v2/internal/application/i5"
	"gxb.local/backend/v2/internal/domain/events"
	d "gxb.local/backend/v2/internal/domain/events/wavee8d2"
	"gxb.local/backend/v2/internal/domain/grant"
	"gxb.local/backend/v2/internal/domain/identity"
	dp "gxb.local/backend/v2/internal/domain/privilege"
	"gxb.local/backend/v2/internal/foundation/clock"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/payload"
	"gxb.local/backend/v2/internal/foundation/policy"
	"gxb.local/backend/v2/internal/foundation/tx"
)

type fakeQueryer struct{}

func (fakeQueryer) QueryRow(context.Context, string, ...any) tx.Row { return nil }

type fakeTx struct{ fakeQueryer }

func (fakeTx) Exec(context.Context, string, ...any) (tx.CommandTag, error) { return fakeTag{}, nil }
func (fakeTx) Commit(context.Context) error                                { return nil }
func (fakeTx) Rollback(context.Context) error                              { return nil }

type fakeTag struct{}

func (fakeTag) RowsAffected() int64 { return 1 }

type fakeCharges struct {
	window int64
}

func (f fakeCharges) PlayerChargeTx(context.Context, tx.Queryer, identity.PlayerID, time.Time, time.Time) (int64, error) {
	return f.window, nil
}
func (f fakeCharges) ServerChargeTx(context.Context, tx.Queryer, identity.LogicalServerID, time.Time, time.Time) (int64, error) {
	return 0, nil
}
func (f fakeCharges) PlayerChargedTx(context.Context, tx.Queryer, identity.PlayerID, time.Time, time.Time) (bool, error) {
	return f.window > 0, nil
}
func (fakeCharges) LifetimeChargeTx(context.Context, tx.Queryer, identity.PlayerID) (int64, bool, error) {
	return 0, false, nil
}

type ledgerClaim struct {
	tier   int64
	period string
	choice int
}

type fakeClaims struct{ rows []ledgerClaim }

func (f fakeClaims) ClaimsForPlayerTx(context.Context, tx.Queryer, int64, int64, int) ([]appevents.Claim, error) {
	out := make([]appevents.Claim, 0, len(f.rows))
	for _, row := range f.rows {
		out = append(out, appevents.Claim{Tier: row.tier, Period: row.period, Choice: row.choice})
	}
	return out, nil
}

type fakeLevels struct {
	level int64
	known bool
}

func (f fakeLevels) PlayerLevelTx(context.Context, tx.Queryer, identity.PlayerID) (int64, bool, error) {
	return f.level, f.known, nil
}

type fakeGifts struct {
	lines    []events.RewardLine
	found    bool
	lastGift int64
	seen     map[int64]bool
}

func (f *fakeGifts) GiftTxAtRevision(_ context.Context, _ tx.Queryer, _ string, giftID int64) ([]events.RewardLine, bool, error) {
	f.lastGift = giftID
	if f.seen == nil {
		f.seen = make(map[int64]bool)
	}
	f.seen[giftID] = true
	return f.lines, f.found, nil
}

type fakePurchases struct {
	buys map[int64]int64
}

func (f fakePurchases) PlayerProductLastBuysTx(context.Context, tx.Queryer, identity.PlayerID, []int64) (map[int64]int64, error) {
	out := make(map[int64]int64, len(f.buys))
	for key, value := range f.buys {
		out[key] = value
	}
	return out, nil
}

type fakeOccurrences struct {
	occurrence events.Occurrence
	found      bool
}

func (f fakeOccurrences) ActiveOccurrenceTx(context.Context, tx.Queryer, int64, int64, time.Time) (*events.Occurrence, error) {
	if !f.found {
		return nil, nil
	}
	occurrence := f.occurrence
	return &occurrence, nil
}

type fakeEntitlementStore struct {
	stored   *appevents.Claim
	inserted *appevents.Claim
}

func (f *fakeEntitlementStore) ClaimTx(context.Context, tx.Queryer, int64, int64, int64, string) (*appevents.Claim, error) {
	return f.stored, nil
}
func (f *fakeEntitlementStore) InsertClaimTx(_ context.Context, _ tx.Tx, claim appevents.Claim) (appevents.Claim, bool, error) {
	f.inserted = &claim
	return claim, true, nil
}
func (f *fakeEntitlementStore) UpdateClaimReplyTx(context.Context, tx.Tx, appevents.Claim, json.RawMessage) error {
	return nil
}

type fakeSettler struct {
	lastPlan grant.Plan
	grants   int
}

func (f *fakeSettler) SettleGrantTx(_ context.Context, _ tx.Tx, _ identity.ActorContext, plan grant.Plan, _ operation.Context, _ appi5.GrantTxOptions) (appi5.GrantResult, error) {
	f.lastPlan = plan
	f.grants++
	return appi5.GrantResult{}, nil
}

func itemLines() []events.RewardLine {
	return []events.RewardLine{{Kind: events.RewardKindItem, ItemID: 50001002, Amount: 10}}
}

func testChild(activityID int64, charges fakeCharges, levels fakeLevels, claims fakeClaims, gifts *fakeGifts) (Child, *fakeEntitlementStore, *fakeSettler) {
	store := &fakeEntitlementStore{}
	settler := &fakeSettler{}
	child := Child{
		ActivityID: activityID,
		Entitlements: appevents.Entitlements{Claims: store,
			Grant: appevents.ChoiceGrant{Grants: settler}},
		Claims: claims, Charges: charges, Levels: levels, Gifts: gifts,
		Purchases:   fakePurchases{},
		Occurrences: fakeOccurrences{},
	}
	return child, store, settler
}

func testAt() time.Time { return time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC) }

func testOccurrence(activityID int64, start time.Time) events.Occurrence {
	return events.Occurrence{ID: 77, LogicalServerID: 1, ActivityID: activityID, StartsAt: start}
}

func testScopeAt(t *testing.T, occurrence events.Occurrence, at time.Time) appevents.MutationScope {
	t.Helper()
	op, err := (operation.Factory{Clock: clock.System{}}).New(policy.Set{})
	if err != nil {
		t.Fatal(err)
	}
	timed, err := generation.NewTimedOperation(op, at)
	if err != nil {
		t.Fatal(err)
	}
	return appevents.MutationScope{Tx: fakeTx{}, Actor: identity.ActorContext{PlayerID: 5, LogicalServerID: 1},
		TimedOperation: timed, Occurrence: occurrence, ContentRevision: "revision"}
}

func testScope(t *testing.T, occurrence events.Occurrence) appevents.MutationScope {
	return testScopeAt(t, occurrence, testAt())
}

func TestDetailsPerActivity(t *testing.T) {
	start := testAt().Add(-time.Hour)
	actor := identity.PlayerID(5)
	dayPeriod := appevents.GameDayPeriod(testAt())
	for _, test := range []struct {
		name       string
		activityID int64
		charges    fakeCharges
		levels     fakeLevels
		claims     fakeClaims
		purchases  fakePurchases
		assert     func(t *testing.T, details map[string]any)
	}{
		{
			name: "1063", activityID: d.PetGrowthActivityID, charges: fakeCharges{window: 1980},
			claims: fakeClaims{rows: []ledgerClaim{{tier: 1, period: dayPeriod}}},
			assert: func(t *testing.T, details map[string]any) {
				if details["charge_count"] != int64(1980) {
					t.Fatalf("1063 charge = %#v", details)
				}
				if details["is_awards"].([]int64)[0] != 1 || details["can_award"].([]int64)[1] != 1 || details["can_award"].([]int64)[2] != 0 {
					t.Fatalf("1063 details = %#v", details)
				}
			},
		},
		{
			name: "1098", activityID: d.BarleyBankActivityID, charges: fakeCharges{window: 5000},
			claims: fakeClaims{rows: []ledgerClaim{{tier: 1, period: "bank:1"}}},
			assert: func(t *testing.T, details map[string]any) {
				if details["begin_time"] != start.Unix() || details["charge_count"].([]int64)[0] != 5000 || details["is_awarded"].([]int64)[0] != 1 {
					t.Fatalf("1098 details = %#v", details)
				}
			},
		},
		{
			name: "1205", activityID: d.MizhuVaultActivityID, charges: fakeCharges{window: 10000},
			claims: fakeClaims{rows: []ledgerClaim{{tier: 1, period: appevents.PermanentPeriod(), choice: 2}}},
			assert: func(t *testing.T, details map[string]any) {
				if details["charge_count"] != int64(10000) || details["is_award"].([]int64)[0] != 2 {
					t.Fatalf("1205 details = %#v", details)
				}
			},
		},
		{
			name: "1213", activityID: d.SupplyBoxActivityID, levels: fakeLevels{level: 20, known: true},
			purchases: fakePurchases{buys: map[int64]int64{80004026: testAt().Unix()}},
			assert: func(t *testing.T, details map[string]any) {
				infos := details["award_infos"].(map[string]any)
				if infos["1"].(map[string]any)["is_awarded"] != int64(1) || infos["2"].(map[string]any)["open_time"] != start.Unix() || infos["3"].(map[string]any)["open_time"] != int64(0) {
					t.Fatalf("1213 details = %#v", details)
				}
			},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			child, _, _ := testChild(test.activityID, test.charges, test.levels, test.claims, &fakeGifts{found: true})
			child.Purchases = test.purchases
			got, err := child.DetailsTx(context.Background(), fakeQueryer{}, actor, testOccurrence(test.activityID, start), testAt())
			if err != nil {
				t.Fatal(err)
			}
			test.assert(t, got)
		})
	}
}

func TestPetGrowthClaimMapsTheGiftChoice(t *testing.T) {
	start := testAt().Add(-time.Hour)
	child, store, settler := testChild(d.PetGrowthActivityID, fakeCharges{window: 1980}, fakeLevels{}, fakeClaims{}, &fakeGifts{lines: itemLines(), found: true})
	result, err := child.ClaimRewardTx(context.Background(), testScope(t, testOccurrence(d.PetGrowthActivityID, start)),
		appevents.RewardRequest{ActivityID: d.PetGrowthActivityID, AwardID: 2, HasAward: true, Choice: int(90001361)})
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Awards) == 0 || settler.grants != 1 {
		t.Fatalf("awards = %#v grants=%d", result.Awards, settler.grants)
	}
	if store.inserted == nil || store.inserted.Tier != 2 || store.inserted.Choice != 2 || store.inserted.Period != appevents.GameDayPeriod(testAt()) {
		t.Fatalf("claim = %+v", store.inserted)
	}
	if child.Gifts.(*fakeGifts).lastGift != 90001361 {
		t.Fatalf("expanded gift = %d", child.Gifts.(*fakeGifts).lastGift)
	}
}

func TestPetGrowthClaimGates(t *testing.T) {
	start := testAt().Add(-time.Hour)
	for _, test := range []struct {
		name    string
		charges fakeCharges
		request appevents.RewardRequest
		wantErr error
	}{
		{name: "below today's threshold", charges: fakeCharges{window: 1979},
			request: appevents.RewardRequest{ActivityID: d.PetGrowthActivityID, AwardID: 2, HasAward: true, Choice: int(90001360)},
			wantErr: appevents.ErrClaimRejected},
		{name: "gift outside the row", charges: fakeCharges{window: 1980},
			request: appevents.RewardRequest{ActivityID: d.PetGrowthActivityID, AwardID: 2, HasAward: true, Choice: int(90001002)},
			wantErr: appevents.ErrClaimMalformed},
		{name: "no award", charges: fakeCharges{window: 1980},
			request: appevents.RewardRequest{ActivityID: d.PetGrowthActivityID, HasAward: false},
			wantErr: appevents.ErrClaimMalformed},
		{name: "extra choice ids", charges: fakeCharges{window: 1980},
			request: appevents.RewardRequest{ActivityID: d.PetGrowthActivityID, AwardID: 2, HasAward: true, Choice: int(90001361), ChoiceIDs: []int64{90001361}},
			wantErr: appevents.ErrClaimMalformed},
	} {
		t.Run(test.name, func(t *testing.T) {
			child, _, _ := testChild(d.PetGrowthActivityID, test.charges, fakeLevels{}, fakeClaims{}, &fakeGifts{lines: itemLines(), found: true})
			_, err := child.ClaimRewardTx(context.Background(), testScope(t, testOccurrence(d.PetGrowthActivityID, start)), test.request)
			if !errors.Is(err, test.wantErr) {
				t.Fatalf("error = %v, want %v", err, test.wantErr)
			}
		})
	}
}

func TestBarleyBankPhaseWindowsGateTheClaim(t *testing.T) {
	start := testAt().Add(-8 * 24 * time.Hour)
	child, store, settler := testChild(d.BarleyBankActivityID, fakeCharges{window: 5000}, fakeLevels{}, fakeClaims{}, &fakeGifts{found: true})
	result, err := child.ClaimRewardTx(context.Background(), testScope(t, testOccurrence(d.BarleyBankActivityID, start)),
		appevents.RewardRequest{ActivityID: d.BarleyBankActivityID, AwardID: 1, HasAward: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(settler.lastPlan.Lines) != 1 || settler.lastPlan.Lines[0].ResourceKey != "crystal" || settler.lastPlan.Lines[0].Amount != 1000 {
		t.Fatalf("rebate lines = %#v", settler.lastPlan.Lines)
	}
	if store.inserted == nil || store.inserted.Tier != 1 || store.inserted.Period != "bank:1" || store.inserted.Choice != 1 {
		t.Fatalf("claim = %+v", store.inserted)
	}
	if len(result.Awards) != 1 || result.Awards[0]["crystal"] != int64(1000) {
		t.Fatalf("rebate awards = %#v", result.Awards)
	}

	fresh := testAt().Add(-4 * 24 * time.Hour)
	child, _, _ = testChild(d.BarleyBankActivityID, fakeCharges{window: 5000}, fakeLevels{}, fakeClaims{}, &fakeGifts{found: true})
	if _, err := child.ClaimRewardTx(context.Background(), testScope(t, testOccurrence(d.BarleyBankActivityID, fresh)),
		appevents.RewardRequest{ActivityID: d.BarleyBankActivityID, AwardID: 2, HasAward: true}); !errors.Is(err, appevents.ErrClaimRejected) {
		t.Fatalf("phase 2 before its end = %v", err)
	}
	child, _, _ = testChild(d.BarleyBankActivityID, fakeCharges{window: 0}, fakeLevels{}, fakeClaims{}, &fakeGifts{found: true})
	if _, err := child.ClaimRewardTx(context.Background(), testScope(t, testOccurrence(d.BarleyBankActivityID, start)),
		appevents.RewardRequest{ActivityID: d.BarleyBankActivityID, AwardID: 1, HasAward: true}); !errors.Is(err, appevents.ErrClaimRejected) {
		t.Fatalf("phase 1 without charge = %v", err)
	}
}

func TestMizhuVaultClaimUsesTheChosenChest(t *testing.T) {
	start := testAt().Add(-time.Hour)
	child, store, _ := testChild(d.MizhuVaultActivityID, fakeCharges{window: 2000}, fakeLevels{}, fakeClaims{}, &fakeGifts{lines: itemLines(), found: true})
	if _, err := child.ClaimRewardTx(context.Background(), testScope(t, testOccurrence(d.MizhuVaultActivityID, start)),
		appevents.RewardRequest{ActivityID: d.MizhuVaultActivityID, AwardID: 2, HasAward: true, Choice: 3}); err != nil {
		t.Fatal(err)
	}
	if store.inserted == nil || store.inserted.Tier != 2 || store.inserted.Choice != 3 || store.inserted.Period != appevents.PermanentPeriod() {
		t.Fatalf("claim = %+v", store.inserted)
	}
	if child.Gifts.(*fakeGifts).lastGift != 99002217 {
		t.Fatalf("expanded gift = %d", child.Gifts.(*fakeGifts).lastGift)
	}
	child, _, _ = testChild(d.MizhuVaultActivityID, fakeCharges{window: 1999}, fakeLevels{}, fakeClaims{}, &fakeGifts{lines: itemLines(), found: true})
	if _, err := child.ClaimRewardTx(context.Background(), testScope(t, testOccurrence(d.MizhuVaultActivityID, start)),
		appevents.RewardRequest{ActivityID: d.MizhuVaultActivityID, AwardID: 2, HasAward: true, Choice: 1}); !errors.Is(err, appevents.ErrClaimRejected) {
		t.Fatalf("below threshold = %v", err)
	}
	child, _, _ = testChild(d.MizhuVaultActivityID, fakeCharges{window: 2000}, fakeLevels{}, fakeClaims{}, &fakeGifts{lines: itemLines(), found: true})
	if _, err := child.ClaimRewardTx(context.Background(), testScope(t, testOccurrence(d.MizhuVaultActivityID, start)),
		appevents.RewardRequest{ActivityID: d.MizhuVaultActivityID, AwardID: 2, HasAward: true, Choice: 4}); !errors.Is(err, appevents.ErrClaimMalformed) {
		t.Fatalf("position 4 = %v", err)
	}
}

func TestDuplicateClaimAnswersTheStoredAwards(t *testing.T) {
	body, version, err := payload.Encode(map[string]any{"awards": []map[string]any{{"table_id": int64(50001002), "item_num": int64(10)}}})
	if err != nil {
		t.Fatal(err)
	}
	stored := appevents.Claim{Tier: 2, Period: appevents.PermanentPeriod(), Choice: 3, PayloadVersion: version, AwardBody: body}
	child, _, _ := testChild(d.MizhuVaultActivityID, fakeCharges{window: 2000}, fakeLevels{}, fakeClaims{}, &fakeGifts{found: false})
	child.Entitlements.Claims = &fakeEntitlementStore{stored: &stored}
	result, err := child.ClaimRewardTx(context.Background(), testScope(t, testOccurrence(d.MizhuVaultActivityID, testAt().Add(-time.Hour))),
		appevents.RewardRequest{ActivityID: d.MizhuVaultActivityID, AwardID: 2, HasAward: true, Choice: 3})
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(result.Awards)
	if err != nil {
		t.Fatal(err)
	}
	if string(raw) != "[{\"item_num\":10,\"table_id\":50001002}]" {
		t.Fatalf("stored awards = %s", raw)
	}
	child, _, _ = testChild(d.MizhuVaultActivityID, fakeCharges{window: 2000}, fakeLevels{}, fakeClaims{}, &fakeGifts{found: false})
	child.Entitlements.Claims = &fakeEntitlementStore{stored: &stored}
	if _, err := child.ClaimRewardTx(context.Background(), testScope(t, testOccurrence(d.MizhuVaultActivityID, testAt().Add(-time.Hour))),
		appevents.RewardRequest{ActivityID: d.MizhuVaultActivityID, AwardID: 2, HasAward: true, Choice: 1}); !errors.Is(err, appevents.ErrClaimRejected) {
		t.Fatalf("another chest = %v", err)
	}
}

func TestSupplyBoxPurchase(t *testing.T) {
	start := testAt().Add(-time.Hour)
	occurrence := testOccurrence(d.SupplyBoxActivityID, start)
	child, _, _ := testChild(d.SupplyBoxActivityID, fakeCharges{}, fakeLevels{level: 20, known: true}, fakeClaims{}, &fakeGifts{lines: itemLines(), found: true})
	child.Occurrences = fakeOccurrences{occurrence: occurrence, found: true}
	child.Purchases = fakePurchases{}
	product, lines, err := child.ResolveEventPackTx(context.Background(), fakeTx{}, identity.ActorContext{PlayerID: 5, LogicalServerID: 1},
		80004026, "revision", testAt(), operation.Context{})
	if err != nil {
		t.Fatal(err)
	}
	if product.ID != 80004026 || product.Diamond != 0 || len(lines) != 1 || lines[0].ItemID != 50001002 {
		t.Fatalf("product = %+v lines = %#v", product, lines)
	}

	child.Purchases = fakePurchases{buys: map[int64]int64{80004021: testAt().Unix()}}
	if _, _, err := child.ResolveEventPackTx(context.Background(), fakeTx{}, identity.ActorContext{PlayerID: 5, LogicalServerID: 1},
		80004026, "revision", testAt(), operation.Context{}); err == nil {
		t.Fatal("already bought purchase succeeded")
	}
	child.Purchases = fakePurchases{}
	child.Levels = fakeLevels{level: 9, known: true}
	if _, _, err := child.ResolveEventPackTx(context.Background(), fakeTx{}, identity.ActorContext{PlayerID: 5, LogicalServerID: 1},
		80004026, "revision", testAt(), operation.Context{}); err == nil {
		t.Fatal("below level purchase succeeded")
	}
	if !child.OwnsCharge(80004029) || child.OwnsCharge(80004031) {
		t.Fatal("charge ownership is wrong")
	}
}

func TestSupplyBoxDiscountExpiresAfterTwelveHours(t *testing.T) {
	start := testAt().Add(-time.Hour)
	occurrence := testOccurrence(d.SupplyBoxActivityID, start)
	child, _, _ := testChild(d.SupplyBoxActivityID, fakeCharges{}, fakeLevels{level: 20, known: true}, fakeClaims{}, &fakeGifts{lines: itemLines(), found: true})
	child.Occurrences = fakeOccurrences{occurrence: occurrence, found: true}
	child.Purchases = fakePurchases{}
	actor := identity.ActorContext{PlayerID: 5, LogicalServerID: 1}

	expired := start.Add(time.Duration(d.SupplyBoxDiscountSeconds)*time.Second + time.Second)
	if _, _, err := child.ResolveEventPackTx(context.Background(), fakeTx{}, actor, 80004026, "revision", expired, operation.Context{}); !errors.Is(err, dp.ErrChargeRefused) {
		t.Fatalf("expired discount err = %v", err)
	}
	if _, _, err := child.ResolveEventPackTx(context.Background(), fakeTx{}, actor, 80004021, "revision", expired, operation.Context{}); err != nil {
		t.Fatalf("normal charge after the discount err = %v", err)
	}
}

func TestCatalogueGateRequiresEveryGift(t *testing.T) {
	gifts := &fakeGifts{found: true, lines: itemLines()}
	present, _, _ := testChild(d.MizhuVaultActivityID, fakeCharges{}, fakeLevels{}, fakeClaims{}, gifts)
	if err := present.CheckCatalogueTx(context.Background(), fakeQueryer{}, d.MizhuVaultActivityID, "revision"); err != nil {
		t.Fatalf("present gift refused: %v", err)
	}
	if len(gifts.seen) != 21 {
		t.Fatalf("checked gifts = %d", len(gifts.seen))
	}
	missing, _, _ := testChild(d.MizhuVaultActivityID, fakeCharges{}, fakeLevels{}, fakeClaims{}, &fakeGifts{found: false})
	if err := missing.CheckCatalogueTx(context.Background(), fakeQueryer{}, d.MizhuVaultActivityID, "revision"); !errors.Is(err, appevents.ErrCatalogueMissing) {
		t.Fatalf("missing gift error = %v", err)
	}
	barley, _, _ := testChild(d.BarleyBankActivityID, fakeCharges{}, fakeLevels{}, fakeClaims{}, &fakeGifts{found: false})
	if err := barley.CheckCatalogueTx(context.Background(), fakeQueryer{}, d.BarleyBankActivityID, "revision"); err != nil {
		t.Fatalf("1098 has no gift to check: %v", err)
	}
	if err := present.CheckCatalogueTx(context.Background(), fakeQueryer{}, d.PetGrowthActivityID, "revision"); !errors.Is(err, appevents.ErrCatalogueMissing) {
		t.Fatalf("other activity error = %v", err)
	}
}

func TestModuleShape(t *testing.T) {
	if module := Module(Child{ActivityID: d.MizhuVaultActivityID}); module.TransactionalClaims == nil {
		t.Fatal("1205 must claim through MID 231")
	}
	if module := Module(Child{ActivityID: d.SupplyBoxActivityID}); module.TransactionalClaims != nil {
		t.Fatal("1213 must not expose a MID 231 claim arm")
	}
}
