package wavee8c2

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
	d "gxb.local/backend/v2/internal/domain/events/wavee8c2"
	"gxb.local/backend/v2/internal/domain/grant"
	"gxb.local/backend/v2/internal/domain/identity"
	itemsenergy "gxb.local/backend/v2/internal/domain/itemsenergy"
	"gxb.local/backend/v2/internal/foundation/clock"
	"gxb.local/backend/v2/internal/foundation/operation"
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

type fakeCharges struct{ lifetime int64 }

func (fakeCharges) PlayerChargeTx(context.Context, tx.Queryer, identity.PlayerID, time.Time, time.Time) (int64, error) {
	return 0, nil
}
func (fakeCharges) ServerChargeTx(context.Context, tx.Queryer, identity.LogicalServerID, time.Time, time.Time) (int64, error) {
	return 0, nil
}
func (fakeCharges) PlayerChargedTx(context.Context, tx.Queryer, identity.PlayerID, time.Time, time.Time) (bool, error) {
	return false, nil
}
func (f fakeCharges) LifetimeChargeTx(context.Context, tx.Queryer, identity.PlayerID) (int64, bool, error) {
	return f.lifetime, f.lifetime > 0, nil
}

type fakePrivileges struct{ monthCard bool }

func (f fakePrivileges) SnapshotTx(context.Context, tx.Queryer, identity.PlayerID, time.Time) (appi5.PrivilegeSnapshot, error) {
	return appi5.PrivilegeSnapshot{MonthCardActive: f.monthCard}, nil
}

type ledger struct {
	rows     []appevents.Claim
	stored   *appevents.Claim
	inserted *appevents.Claim
}

func (l *ledger) ClaimsForPlayerTx(context.Context, tx.Queryer, int64, int64, int) ([]appevents.Claim, error) {
	return append([]appevents.Claim(nil), l.rows...), nil
}
func (l *ledger) ClaimTx(context.Context, tx.Queryer, int64, int64, int64, string) (*appevents.Claim, error) {
	return l.stored, nil
}
func (l *ledger) InsertClaimTx(_ context.Context, _ tx.Tx, claim appevents.Claim) (appevents.Claim, bool, error) {
	l.inserted = &claim
	l.rows = append(l.rows, claim)
	return claim, true, nil
}
func (l *ledger) UpdateClaimReplyTx(context.Context, tx.Tx, appevents.Claim, json.RawMessage) error {
	return nil
}

type fakeSettler struct{}

func (fakeSettler) SettleGrantTx(context.Context, tx.Tx, identity.ActorContext, grant.Plan, operation.Context, appi5.GrantTxOptions) (appi5.GrantResult, error) {
	return appi5.GrantResult{}, nil
}

type fakeGifts struct {
	lines       []events.RewardLine
	found       bool
	lastIDs     []int64
	streamRolls []int64
}

func (f *fakeGifts) GiftLinesTxAtRevision(_ context.Context, _ tx.Queryer, _ string, giftID int64, stream itemsenergy.UniformSource) ([]events.RewardLine, bool, error) {
	f.lastIDs = append(f.lastIDs, giftID)
	if stream != nil {
		f.streamRolls = append(f.streamRolls, int64(stream.Uniform(1000000)))
	}
	return f.lines, f.found, nil
}

func itemLines() []events.RewardLine {
	return []events.RewardLine{{Kind: events.RewardKindItem, ItemID: 50001001, Amount: 3}}
}

func testChild(activityID int64, claims *ledger, charges fakeCharges, privileges fakePrivileges, gifts *fakeGifts) Child {
	return Child{
		ActivityID: activityID,
		Entitlements: appevents.Entitlements{Claims: claims,
			Grant: appevents.ChoiceGrant{Grants: fakeSettler{}}},
		Claims: claims, Charges: charges, Privileges: privileges, Gifts: gifts,
	}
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

func TestDetailsPerActivity(t *testing.T) {
	start := testAt().Add(-time.Hour)
	actor := identity.PlayerID(5)
	zongziClaimed := &ledger{rows: []appevents.Claim{{Tier: d.ZongziTier(1, 1), Period: appevents.PermanentPeriod(), ClaimedAt: testAt().Add(-time.Minute)}}}
	singleDogClaimed := &ledger{rows: []appevents.Claim{{Tier: 1, Period: appevents.PermanentPeriod(), ClaimedAt: testAt().Add(-time.Minute)}}}
	for _, test := range []struct {
		name       string
		activityID int64
		claims     *ledger
		charges    fakeCharges
		privileges fakePrivileges
		want       map[string]any
	}{
		{name: "1061 fresh", activityID: d.ZongziActivityID, claims: &ledger{},
			want: map[string]any{"day_count": int64(1), "gift_count": int64(1), "award_time": int64(0)}},
		{name: "1061 claimed", activityID: d.ZongziActivityID, claims: zongziClaimed,
			want: map[string]any{"day_count": int64(1), "gift_count": int64(2)}},
		{name: "1081 fresh", activityID: d.SingleDogActivityID, claims: &ledger{},
			want: map[string]any{"is_reward": int64(0)}},
		{name: "1081 claimed", activityID: d.SingleDogActivityID, claims: singleDogClaimed,
			want: map[string]any{"is_reward": int64(1)}},
		{name: "1101", activityID: d.ScholarshipActivityID, claims: &ledger{},
			want: map[string]any{"begin_time": start.Unix()}},
		{name: "1192", activityID: d.WipeRebateActivityID, claims: &ledger{},
			charges: fakeCharges{lifetime: 10000}, privileges: fakePrivileges{monthCard: true},
			want: map[string]any{"base_info": map[string]any{"charge": int64(10000), "has_month_card": int64(1)}}},
	} {
		t.Run(test.name, func(t *testing.T) {
			child := testChild(test.activityID, test.claims, test.charges, test.privileges, &fakeGifts{found: true})
			got, err := child.DetailsTx(context.Background(), fakeQueryer{}, actor, testOccurrence(test.activityID, start), testAt())
			if err != nil {
				t.Fatal(err)
			}
			for key, want := range test.want {
				if key == "base_info" {
					base, ok := got[key].(map[string]any)
					if !ok {
						t.Fatalf("base_info = %#v", got[key])
					}
					for sub, subWant := range want.(map[string]any) {
						if base[sub] != subWant {
							t.Fatalf("base_info[%s] = %#v, want %#v", sub, base[sub], subWant)
						}
					}
					continue
				}
				if got[key] != want {
					t.Fatalf("details[%s] = %#v, want %#v (all %#v)", key, got[key], want, got)
				}
			}
			if test.activityID == d.ZongziActivityID {
				rewarded, ok := got["rewarded_pos"].([]int64)
				if !ok || len(rewarded) != 5 {
					t.Fatalf("rewarded_pos = %#v", got["rewarded_pos"])
				}
			}
		})
	}
}

func TestZongziClaimCarriesRefreshedDetails(t *testing.T) {
	start := testAt().Add(-time.Hour)
	claims := &ledger{}
	gifts := &fakeGifts{lines: itemLines(), found: true}
	child := testChild(d.ZongziActivityID, claims, fakeCharges{}, fakePrivileges{}, gifts)
	occurrence := testOccurrence(d.ZongziActivityID, start)

	result, err := child.ClaimRewardTx(context.Background(), testScopeAt(t, occurrence, testAt()),
		appevents.RewardRequest{ActivityID: d.ZongziActivityID, AwardID: 3, HasAward: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Awards) != 1 {
		t.Fatalf("awards = %#v", result.Awards)
	}
	if result.Counters["zongzi_id"] != int64(3) {
		t.Fatalf("zongzi_id = %#v", result.Counters)
	}
	if !result.WrapAwardBlock {
		t.Fatal("1061 must set WrapAwardBlock")
	}
	info := result.ActivityInfo
	if info["gift_count"] != int64(2) || info["award_time"] != testAt().Unix() || info["day_count"] != int64(1) {
		t.Fatalf("activity_info = %#v", info)
	}
	if rewarded := info["rewarded_pos"].([]int64); rewarded[2] != 1 || rewarded[0] != 0 {
		t.Fatalf("rewarded_pos = %v", rewarded)
	}
	if claims.inserted == nil || claims.inserted.Tier != d.ZongziTier(1, 3) || claims.inserted.Period != appevents.PermanentPeriod() {
		t.Fatalf("inserted = %+v", claims.inserted)
	}
	if len(gifts.lastIDs) == 0 || gifts.lastIDs[len(gifts.lastIDs)-1] != 90001303 {
		t.Fatalf("gift expanded = %v", gifts.lastIDs)
	}

	// The next eat waits 300 seconds after the first.
	_, err = child.ClaimRewardTx(context.Background(), testScopeAt(t, occurrence, testAt().Add(100*time.Second)),
		appevents.RewardRequest{ActivityID: d.ZongziActivityID, AwardID: 1, HasAward: true})
	if !errors.Is(err, appevents.ErrClaimRejected) {
		t.Fatalf("early second eat = %v", err)
	}
	second, err := child.ClaimRewardTx(context.Background(), testScopeAt(t, occurrence, testAt().Add(300*time.Second)),
		appevents.RewardRequest{ActivityID: d.ZongziActivityID, AwardID: 1, HasAward: true})
	if err != nil {
		t.Fatal(err)
	}
	secondInfo := second.ActivityInfo
	if secondInfo["gift_count"] != int64(3) {
		t.Fatalf("second activity_info = %#v", secondInfo)
	}
	if rewarded := secondInfo["rewarded_pos"].([]int64); rewarded[0] != 1 || rewarded[2] != 1 {
		t.Fatalf("second rewarded_pos = %v", rewarded)
	}

	// The next game day starts a fresh five positions and gift row.
	nextDay := start.Add(26 * time.Hour)
	dayTwo, err := child.ClaimRewardTx(context.Background(), testScopeAt(t, occurrence, nextDay),
		appevents.RewardRequest{ActivityID: d.ZongziActivityID, AwardID: 2, HasAward: true})
	if err != nil {
		t.Fatal(err)
	}
	if dayTwo.Counters["zongzi_id"] != int64(7) {
		t.Fatalf("day two zongzi_id = %#v", dayTwo.Counters)
	}

	// Position 5 (gift 90001305, drop group 190013) receives a deterministic
	// UniformSource derived from the operation and tier, so a definite retry
	// rolls the exact same value.
	retryScope := testScopeAt(t, occurrence, testAt())
	giftsA := &fakeGifts{lines: itemLines(), found: true}
	giftsB := &fakeGifts{lines: itemLines(), found: true}
	if _, err := testChild(d.ZongziActivityID, &ledger{}, fakeCharges{}, fakePrivileges{}, giftsA).ClaimRewardTx(
		context.Background(), retryScope, appevents.RewardRequest{ActivityID: d.ZongziActivityID, AwardID: 5, HasAward: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := testChild(d.ZongziActivityID, &ledger{}, fakeCharges{}, fakePrivileges{}, giftsB).ClaimRewardTx(
		context.Background(), retryScope, appevents.RewardRequest{ActivityID: d.ZongziActivityID, AwardID: 5, HasAward: true}); err != nil {
		t.Fatal(err)
	}
	if len(giftsA.streamRolls) != 1 || len(giftsB.streamRolls) != 1 || giftsA.streamRolls[0] != giftsB.streamRolls[0] {
		t.Fatalf("position 5 stream retry mismatch: %v vs %v", giftsA.streamRolls, giftsB.streamRolls)
	}
	if giftsA.lastIDs[len(giftsA.lastIDs)-1] != 90001305 {
		t.Fatalf("position 5 gift = %v, want 90001305", giftsA.lastIDs)
	}
}

func TestZongziClaimGates(t *testing.T) {
	start := testAt().Add(-time.Hour)
	occurrence := testOccurrence(d.ZongziActivityID, start)
	child := testChild(d.ZongziActivityID, &ledger{}, fakeCharges{}, fakePrivileges{}, &fakeGifts{lines: itemLines(), found: true})
	if _, err := child.ClaimRewardTx(context.Background(), testScopeAt(t, occurrence, testAt()),
		appevents.RewardRequest{ActivityID: d.ZongziActivityID, HasAward: false}); !errors.Is(err, appevents.ErrClaimMalformed) {
		t.Fatalf("no award = %v", err)
	}
	for _, position := range []int64{0, 6} {
		if _, err := child.ClaimRewardTx(context.Background(), testScopeAt(t, occurrence, testAt()),
			appevents.RewardRequest{ActivityID: d.ZongziActivityID, AwardID: position, HasAward: true}); !errors.Is(err, appevents.ErrClaimRejected) {
			t.Fatalf("position %d = %v", position, err)
		}
	}
	if _, err := child.ClaimRewardTx(context.Background(), testScopeAt(t, occurrence, testAt()),
		appevents.RewardRequest{ActivityID: d.ZongziActivityID, AwardID: 1, Choice: 1, HasAward: true}); !errors.Is(err, appevents.ErrClaimMalformed) {
		t.Fatalf("choice = %v", err)
	}
}

func TestSingleDogClaimPicksTheWindowGift(t *testing.T) {
	start := time.Unix(d.SingleDogGiftStart-100, 0).UTC()
	claims := &ledger{}
	gifts := &fakeGifts{lines: itemLines(), found: true}
	child := testChild(d.SingleDogActivityID, claims, fakeCharges{}, fakePrivileges{}, gifts)
	occurrence := testOccurrence(d.SingleDogActivityID, start)

	inside := time.Unix(d.SingleDogGiftStart+10, 0).UTC()
	result, err := child.ClaimRewardTx(context.Background(), testScopeAt(t, occurrence, inside),
		appevents.RewardRequest{ActivityID: d.SingleDogActivityID, HasAward: false})
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Awards) != 1 || gifts.lastIDs[len(gifts.lastIDs)-1] != d.SingleDogOnlineGiftID {
		t.Fatalf("online claim awards=%#v gift=%v", result.Awards, gifts.lastIDs)
	}
	if claims.inserted == nil || claims.inserted.Tier != 1 {
		t.Fatalf("inserted = %+v", claims.inserted)
	}

	claims = &ledger{}
	gifts = &fakeGifts{lines: itemLines(), found: true}
	child = testChild(d.SingleDogActivityID, claims, fakeCharges{}, fakePrivileges{}, gifts)
	outside := time.Unix(d.SingleDogGiftStart+d.SingleDogGiftLength+2, 0).UTC()
	if _, err := child.ClaimRewardTx(context.Background(), testScopeAt(t, occurrence, outside),
		appevents.RewardRequest{ActivityID: d.SingleDogActivityID, HasAward: false}); err != nil {
		t.Fatal(err)
	}
	if gifts.lastIDs[len(gifts.lastIDs)-1] != d.SingleDogOfflineGiftID {
		t.Fatalf("offline gift = %v", gifts.lastIDs)
	}
	if _, err := child.ClaimRewardTx(context.Background(), testScopeAt(t, occurrence, start.Add(-time.Second)),
		appevents.RewardRequest{ActivityID: d.SingleDogActivityID, HasAward: false}); !errors.Is(err, appevents.ErrClaimRejected) {
		t.Fatalf("before open = %v", err)
	}
	if _, err := child.ClaimRewardTx(context.Background(), testScopeAt(t, occurrence, outside),
		appevents.RewardRequest{ActivityID: d.SingleDogActivityID, AwardID: 1, HasAward: true}); !errors.Is(err, appevents.ErrClaimMalformed) {
		t.Fatalf("awarded single dog = %v", err)
	}
}

func TestCatalogueGateRequiresEveryGift(t *testing.T) {
	present := testChild(d.ZongziActivityID, &ledger{}, fakeCharges{}, fakePrivileges{}, &fakeGifts{found: true, lines: itemLines()})
	if err := present.CheckCatalogueTx(context.Background(), fakeQueryer{}, d.ZongziActivityID, "revision"); err != nil {
		t.Fatalf("present gifts refused: %v", err)
	}
	missing := testChild(d.ZongziActivityID, &ledger{}, fakeCharges{}, fakePrivileges{}, &fakeGifts{found: false})
	if err := missing.CheckCatalogueTx(context.Background(), fakeQueryer{}, d.ZongziActivityID, "revision"); !errors.Is(err, appevents.ErrCatalogueMissing) {
		t.Fatalf("missing gift error = %v", err)
	}
	singleDog := testChild(d.SingleDogActivityID, &ledger{}, fakeCharges{}, fakePrivileges{}, &fakeGifts{found: true, lines: itemLines()})
	if err := singleDog.CheckCatalogueTx(context.Background(), fakeQueryer{}, d.SingleDogActivityID, "revision"); err != nil {
		t.Fatalf("1081 gifts refused: %v", err)
	}
	if err := present.CheckCatalogueTx(context.Background(), fakeQueryer{}, d.ScholarshipActivityID, "revision"); !errors.Is(err, appevents.ErrCatalogueMissing) {
		t.Fatalf("other activity error = %v", err)
	}
	for _, activityID := range []int64{d.ScholarshipActivityID, d.WipeRebateActivityID} {
		display := testChild(activityID, &ledger{}, fakeCharges{}, fakePrivileges{}, &fakeGifts{})
		if err := display.CheckCatalogueTx(context.Background(), fakeQueryer{}, activityID, "revision"); err != nil {
			t.Fatalf("%d has no module gift and must pass: %v", activityID, err)
		}
	}
}

func TestModuleCapabilities(t *testing.T) {
	for _, activityID := range []int64{d.ZongziActivityID, d.SingleDogActivityID} {
		module := Module(testChild(activityID, &ledger{}, fakeCharges{}, fakePrivileges{}, &fakeGifts{}))
		if module.TransactionalClaims == nil || module.Catalogue == nil {
			t.Fatalf("%d module = %+v", activityID, module)
		}
		if activityID == d.ZongziActivityID && (len(module.RewardCounters) != 1 || module.RewardCounters[0] != "zongzi_id") {
			t.Fatalf("1061 reward counters = %#v", module.RewardCounters)
		}
	}
	for _, activityID := range []int64{d.ScholarshipActivityID, d.WipeRebateActivityID} {
		module := Module(testChild(activityID, &ledger{}, fakeCharges{}, fakePrivileges{}, &fakeGifts{}))
		if module.TransactionalClaims != nil || module.Catalogue != nil {
			t.Fatalf("%d module = %+v", activityID, module)
		}
	}
	if !testChild(d.SingleDogActivityID, &ledger{}, fakeCharges{}, fakePrivileges{}, &fakeGifts{}).AllowsNoAwardClaim() {
		t.Fatal("1081 must allow the no-award request")
	}
	if testChild(d.ZongziActivityID, &ledger{}, fakeCharges{}, fakePrivileges{}, &fakeGifts{}).AllowsNoAwardClaim() {
		t.Fatal("1061 must require award_id")
	}
}

func TestClaimOutsideWindowRefused(t *testing.T) {
	child := testChild(d.ZongziActivityID, &ledger{}, fakeCharges{}, fakePrivileges{}, &fakeGifts{lines: itemLines(), found: true})
	occurrence := testOccurrence(d.ZongziActivityID, testAt().Add(-time.Hour))
	end := testAt().Add(-time.Minute)
	occurrence.EndsAt = &end
	if _, err := child.ClaimRewardTx(context.Background(), testScopeAt(t, occurrence, testAt()),
		appevents.RewardRequest{ActivityID: d.ZongziActivityID, AwardID: 1, HasAward: true}); !errors.Is(err, appevents.ErrClaimRejected) {
		t.Fatalf("ended claim error = %v", err)
	}
}
