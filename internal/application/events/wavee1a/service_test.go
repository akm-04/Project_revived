package wavee1a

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
	"gxb.local/backend/v2/internal/domain/grant"
	"gxb.local/backend/v2/internal/domain/identity"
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

type fakeLevels struct {
	level int64
	found bool
}

func (f fakeLevels) PlayerLevelTx(context.Context, tx.Queryer, identity.PlayerID) (int64, bool, error) {
	return f.level, f.found, nil
}

type fakeCharges struct {
	lifetime int64
	window   int64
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
func (f fakeCharges) LifetimeChargeTx(context.Context, tx.Queryer, identity.PlayerID) (int64, bool, error) {
	return f.lifetime, f.lifetime > 0, nil
}

type fakeClaims struct {
	tiers []int64
}

func (f fakeClaims) ClaimsForPlayerTx(context.Context, tx.Queryer, int64, int64, int) ([]appevents.Claim, error) {
	out := make([]appevents.Claim, 0, len(f.tiers))
	for _, tier := range f.tiers {
		out = append(out, appevents.Claim{Tier: tier, Period: appevents.PermanentPeriod()})
	}
	return out, nil
}

type fakeGifts struct {
	lines []events.RewardLine
	found bool
	seen  *int64
}

func (f fakeGifts) GiftTxAtRevision(_ context.Context, _ tx.Queryer, _ string, giftID int64) ([]events.RewardLine, bool, error) {
	if f.seen != nil {
		*f.seen = giftID
	}
	return f.lines, f.found, nil
}

type fakeEntitlementStore struct {
	stored *appevents.Claim
}

func (f *fakeEntitlementStore) ClaimTx(context.Context, tx.Queryer, int64, int64, int64, string) (*appevents.Claim, error) {
	return f.stored, nil
}
func (f *fakeEntitlementStore) InsertClaimTx(_ context.Context, _ tx.Tx, claim appevents.Claim) (appevents.Claim, bool, error) {
	return claim, true, nil
}
func (f *fakeEntitlementStore) UpdateClaimReplyTx(context.Context, tx.Tx, appevents.Claim, json.RawMessage) error {
	return nil
}

type fakeSettler struct{}

func (fakeSettler) SettleGrantTx(context.Context, tx.Tx, identity.ActorContext, grant.Plan, operation.Context, appi5.GrantTxOptions) (appi5.GrantResult, error) {
	return appi5.GrantResult{}, nil
}

func testChild(activityID int64, levels fakeLevels, charges fakeCharges, claims fakeClaims, gifts fakeGifts) Child {
	store := &fakeEntitlementStore{}
	return Child{
		ActivityID: activityID,
		Entitlements: appevents.Entitlements{Claims: store,
			Grant: appevents.ChoiceGrant{Grants: fakeSettler{}}},
		Claims: claims, Charges: charges, Levels: levels, Gifts: gifts,
	}
}

func testAt() time.Time { return time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC) }

func testOccurrence(activityID int64) events.Occurrence {
	start := testAt().Add(-time.Hour)
	return events.Occurrence{ID: 77, LogicalServerID: 1, ActivityID: activityID, StartsAt: start}
}

func testScope(t *testing.T, occurrence events.Occurrence) appevents.MutationScope {
	t.Helper()
	op, err := (operation.Factory{Clock: clock.System{}}).New(policy.Set{})
	if err != nil {
		t.Fatal(err)
	}
	timed, err := generation.NewTimedOperation(op, testAt())
	if err != nil {
		t.Fatal(err)
	}
	return appevents.MutationScope{Tx: fakeTx{}, Actor: identity.ActorContext{PlayerID: 5, LogicalServerID: 1},
		TimedOperation: timed, Occurrence: occurrence, ContentRevision: "revision"}
}

func TestDetailsPerActivity(t *testing.T) {
	actor := identity.PlayerID(5)
	claimed := fakeClaims{tiers: []int64{1}}
	for _, test := range []struct {
		name       string
		activityID int64
		levels     fakeLevels
		charges    fakeCharges
		claims     fakeClaims
		want       map[string]any
	}{
		{name: "1001", activityID: FirstRechargeActivityID, levels: fakeLevels{level: 10, found: true}, charges: fakeCharges{lifetime: 980},
			want: map[string]any{"award_id": int64(90001001), "charge": int64(980), "can_award": int64(1), "is_awarded": int64(0)}},
		{name: "1020", activityID: SevenDayGoalActivityID, levels: fakeLevels{level: 40, found: true},
			want: map[string]any{"end_time": int64(0), "can_award": int64(1), "is_awarded": int64(0)}},
		{name: "1096", activityID: MondayPackActivityID, levels: fakeLevels{level: 10, found: true},
			want: map[string]any{"is_awarded": int64(0)}},
		{name: "1099", activityID: BeginnerAssistActivityID, levels: fakeLevels{level: 1, found: true}, charges: fakeCharges{window: 2400}, claims: claimed,
			want: map[string]any{"charge_count": int64(2400), "award_count": int64(1), "is_awarded": []int64{1, 0, 0}}},
	} {
		t.Run(test.name, func(t *testing.T) {
			child := testChild(test.activityID, test.levels, test.charges, test.claims, fakeGifts{found: true})
			got, err := child.DetailsTx(context.Background(), fakeQueryer{}, actor, testOccurrence(test.activityID), testAt())
			if err != nil {
				t.Fatal(err)
			}
			for key, want := range test.want {
				if !equalDetail(got[key], want) {
					t.Fatalf("%s details[%s] = %#v, want %#v (all %#v)", test.name, key, got[key], want, got)
				}
			}
		})
	}
}

func equalDetail(left, right any) bool {
	switch want := right.(type) {
	case []int64:
		got, ok := left.([]int64)
		if !ok || len(got) != len(want) {
			return false
		}
		for index := range want {
			if got[index] != want[index] {
				return false
			}
		}
		return true
	default:
		return left == right
	}
}

func TestClaimRefusalsAndGiftSelection(t *testing.T) {
	line := []events.RewardLine{{Kind: events.RewardKindItem, ItemID: 50001002, Amount: 10}}
	for _, test := range []struct {
		name       string
		activityID int64
		levels     fakeLevels
		charges    fakeCharges
		request    appevents.RewardRequest
		wantErr    bool
		wantGift   bool
	}{
		{name: "1001 no recharge", activityID: FirstRechargeActivityID, levels: fakeLevels{level: 1, found: true},
			request: appevents.RewardRequest{ActivityID: FirstRechargeActivityID}, wantErr: true},
		{name: "1001 recharged", activityID: FirstRechargeActivityID, levels: fakeLevels{level: 1, found: true},
			charges: fakeCharges{lifetime: 980}, request: appevents.RewardRequest{ActivityID: FirstRechargeActivityID}, wantGift: true},
		{name: "1001 with award", activityID: FirstRechargeActivityID, levels: fakeLevels{level: 1, found: true},
			charges: fakeCharges{lifetime: 980}, request: appevents.RewardRequest{ActivityID: FirstRechargeActivityID, AwardID: 2, HasAward: true}, wantGift: true},
		{name: "1001 unknown award", activityID: FirstRechargeActivityID, levels: fakeLevels{level: 1, found: true},
			charges: fakeCharges{lifetime: 980}, request: appevents.RewardRequest{ActivityID: FirstRechargeActivityID, AwardID: 4, HasAward: true}, wantErr: true},
		{name: "1020 low level", activityID: SevenDayGoalActivityID, levels: fakeLevels{level: 36, found: true},
			request: appevents.RewardRequest{ActivityID: SevenDayGoalActivityID}, wantErr: true},
		{name: "1020 level 40", activityID: SevenDayGoalActivityID, levels: fakeLevels{level: 40, found: true},
			request: appevents.RewardRequest{ActivityID: SevenDayGoalActivityID}, wantGift: true},
		{name: "1096 below level 10", activityID: MondayPackActivityID, levels: fakeLevels{level: 9, found: true},
			request: appevents.RewardRequest{ActivityID: MondayPackActivityID}, wantErr: true},
		{name: "1096 level 10", activityID: MondayPackActivityID, levels: fakeLevels{level: 10, found: true},
			request: appevents.RewardRequest{ActivityID: MondayPackActivityID}, wantGift: true},
		{name: "1099 below gear", activityID: BeginnerAssistActivityID, levels: fakeLevels{level: 1, found: true},
			charges: fakeCharges{window: 2399}, request: appevents.RewardRequest{ActivityID: BeginnerAssistActivityID, AwardID: 2, HasAward: true}, wantErr: true},
		{name: "1099 tier two", activityID: BeginnerAssistActivityID, levels: fakeLevels{level: 1, found: true},
			charges: fakeCharges{window: 2400}, request: appevents.RewardRequest{ActivityID: BeginnerAssistActivityID, AwardID: 2, HasAward: true}, wantGift: true},
		{name: "1099 no award", activityID: BeginnerAssistActivityID, levels: fakeLevels{level: 1, found: true},
			request: appevents.RewardRequest{ActivityID: BeginnerAssistActivityID}, wantErr: true},
		{name: "1099 unknown tier", activityID: BeginnerAssistActivityID, levels: fakeLevels{level: 1, found: true},
			request: appevents.RewardRequest{ActivityID: BeginnerAssistActivityID, AwardID: 4, HasAward: true}, wantErr: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			child := testChild(test.activityID, test.levels, test.charges, fakeClaims{}, fakeGifts{lines: line, found: true})
			occurrence := testOccurrence(test.activityID)
			result, err := child.ClaimRewardTx(context.Background(), testScope(t, occurrence), test.request)
			if test.wantErr {
				if err == nil {
					t.Fatalf("claim succeeded: %#v", result)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if !test.wantGift || len(result.Awards) != 1 || result.Awards[0]["table_id"] != int64(50001002) {
				t.Fatalf("claim awards = %#v", result.Awards)
			}
		})
	}
}

func TestFirstRechargeAwardSelectsItsGift(t *testing.T) {
	line := []events.RewardLine{{Kind: events.RewardKindItem, ItemID: 50001002, Amount: 10}}
	for _, test := range []struct {
		name    string
		request appevents.RewardRequest
		want    int64
	}{
		{name: "legacy no award", request: appevents.RewardRequest{ActivityID: FirstRechargeActivityID}, want: firstRechargeGiftID},
		{name: "award two", request: appevents.RewardRequest{ActivityID: FirstRechargeActivityID, AwardID: 2, HasAward: true}, want: 90001737},
	} {
		t.Run(test.name, func(t *testing.T) {
			seen := int64(0)
			child := testChild(FirstRechargeActivityID, fakeLevels{level: 1, found: true}, fakeCharges{lifetime: 980}, fakeClaims{}, fakeGifts{lines: line, found: true, seen: &seen})
			if _, err := child.ClaimRewardTx(context.Background(), testScope(t, testOccurrence(FirstRechargeActivityID)), test.request); err != nil {
				t.Fatal(err)
			}
			if seen != test.want {
				t.Fatalf("gift = %d, want %d", seen, test.want)
			}
		})
	}
}

func TestSevenDayGoalClaimWaitsForTheEnd(t *testing.T) {
	line := []events.RewardLine{{Kind: events.RewardKindItem, ItemID: 50001002, Amount: 10}}
	child := testChild(SevenDayGoalActivityID, fakeLevels{level: 40, found: true}, fakeCharges{}, fakeClaims{}, fakeGifts{lines: line, found: true})
	occurrence := testOccurrence(SevenDayGoalActivityID)
	end := testAt().Add(time.Hour)
	occurrence.EndsAt = &end
	if _, err := child.ClaimRewardTx(context.Background(), testScope(t, occurrence), appevents.RewardRequest{ActivityID: SevenDayGoalActivityID}); !errors.Is(err, appevents.ErrClaimRejected) {
		t.Fatalf("1020 claim before end = %v, want refused", err)
	}
}

func TestCatalogueGateRequiresEveryGift(t *testing.T) {
	present := testChild(MondayPackActivityID, fakeLevels{}, fakeCharges{}, fakeClaims{}, fakeGifts{found: true, lines: []events.RewardLine{{Kind: events.RewardKindItem, ItemID: 50001002, Amount: 10}}})
	if err := present.CheckCatalogueTx(context.Background(), fakeQueryer{}, MondayPackActivityID, "revision"); err != nil {
		t.Fatalf("present gift refused: %v", err)
	}
	missing := testChild(MondayPackActivityID, fakeLevels{}, fakeCharges{}, fakeClaims{}, fakeGifts{found: false})
	if err := missing.CheckCatalogueTx(context.Background(), fakeQueryer{}, MondayPackActivityID, "revision"); !errors.Is(err, appevents.ErrCatalogueMissing) {
		t.Fatalf("missing gift error = %v", err)
	}
	if err := present.CheckCatalogueTx(context.Background(), fakeQueryer{}, FirstRechargeActivityID, "revision"); !errors.Is(err, appevents.ErrCatalogueMissing) {
		t.Fatalf("other activity error = %v", err)
	}
}

func TestNoAwardRulePerActivity(t *testing.T) {
	for activityID, want := range map[int64]bool{
		FirstRechargeActivityID: true, SevenDayGoalActivityID: true, MondayPackActivityID: true, BeginnerAssistActivityID: false,
	} {
		child := Child{ActivityID: activityID}
		if got := child.AllowsNoAwardClaim(); got != want {
			t.Fatalf("AllowsNoAwardClaim(%d) = %v, want %v", activityID, got, want)
		}
	}
}
