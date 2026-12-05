package wavee2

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

type fakeSpends struct {
	amount   int64
	resource string
	calls    int
}

func (f *fakeSpends) SpendWindowTx(_ context.Context, _ tx.Queryer, _ identity.PlayerID, resource string, _, _ time.Time) (int64, error) {
	f.calls++
	f.resource = resource
	return f.amount, nil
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
}

func (f fakeGifts) GiftTxAtRevision(context.Context, tx.Queryer, string, int64) ([]events.RewardLine, bool, error) {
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

func testChild(activityID int64, charges fakeCharges, spends *fakeSpends, claims fakeClaims, gifts fakeGifts) Child {
	store := &fakeEntitlementStore{}
	return Child{
		ActivityID: activityID,
		Entitlements: appevents.Entitlements{Claims: store,
			Grant: appevents.ChoiceGrant{Grants: fakeSettler{}}},
		Claims: claims, Charges: charges, Spends: spends, Gifts: gifts,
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
	for _, test := range []struct {
		name       string
		activityID int64
		charges    fakeCharges
		spends     *fakeSpends
		want       map[string]any
	}{
		{name: "1022", activityID: Recharge1022ActivityID, charges: fakeCharges{window: 6980},
			want: map[string]any{"charge_count": int64(6980), "is_awards": "0|0|0|0|0", "is_awarded": int64(0)}},
		{name: "1035", activityID: CumulativeActivityID, charges: fakeCharges{lifetime: 1200},
			want: map[string]any{"charge": int64(1200), "is_awarded": int64(0), "award_id": int64(1)}},
		{name: "1023", activityID: Spend1023ActivityID, spends: &fakeSpends{amount: 2000},
			want: map[string]any{"consume_count": int64(2000), "is_awards": "0|0|0|0|0", "is_awarded": int64(0)}},
		{name: "1224", activityID: SpendItem1224ActivityID, spends: &fakeSpends{amount: 50},
			want: map[string]any{"consume_count": int64(50), "is_awards": "0|0|0|0|0|0|0", "is_awarded": int64(0)}},
	} {
		t.Run(test.name, func(t *testing.T) {
			child := testChild(test.activityID, test.charges, test.spends, fakeClaims{}, fakeGifts{found: true})
			got, err := child.DetailsTx(context.Background(), fakeQueryer{}, actor, testOccurrence(test.activityID), testAt())
			if err != nil {
				t.Fatal(err)
			}
			for key, want := range test.want {
				if got[key] != want {
					t.Fatalf("%s details[%s] = %#v, want %#v (all %#v)", test.name, key, got[key], want, got)
				}
			}
			if test.spends != nil {
				want := "scalar:crystal"
				if test.activityID == SpendItem1224ActivityID {
					want = "item:50001317"
				}
				if test.spends.resource != want {
					t.Fatalf("%s spend resource = %q, want %q", test.name, test.spends.resource, want)
				}
			}
		})
	}
}

func TestClaimRefusalsAndGiftSelection(t *testing.T) {
	line := []events.RewardLine{{Kind: events.RewardKindItem, ItemID: 50001002, Amount: 10}}
	for _, test := range []struct {
		name       string
		activityID int64
		charges    fakeCharges
		spends     *fakeSpends
		request    appevents.RewardRequest
		wantErr    bool
		wantGift   bool
	}{
		{name: "1022 no charge", activityID: Recharge1022ActivityID, charges: fakeCharges{},
			request: appevents.RewardRequest{ActivityID: Recharge1022ActivityID, AwardID: 1, HasAward: true}, wantErr: true},
		{name: "1022 tier one", activityID: Recharge1022ActivityID, charges: fakeCharges{window: 6980},
			request: appevents.RewardRequest{ActivityID: Recharge1022ActivityID, AwardID: 1, HasAward: true}, wantGift: true},
		{name: "1022 boundary below", activityID: Recharge1022ActivityID, charges: fakeCharges{window: 6979},
			request: appevents.RewardRequest{ActivityID: Recharge1022ActivityID, AwardID: 1, HasAward: true}, wantErr: true},
		{name: "1022 unknown tier", activityID: Recharge1022ActivityID, charges: fakeCharges{window: 27900},
			request: appevents.RewardRequest{ActivityID: Recharge1022ActivityID, AwardID: 6, HasAward: true}, wantErr: true},
		{name: "1022 no award", activityID: Recharge1022ActivityID, charges: fakeCharges{window: 27900},
			request: appevents.RewardRequest{ActivityID: Recharge1022ActivityID}, wantErr: true},
		{name: "1022 choice", activityID: Recharge1022ActivityID, charges: fakeCharges{window: 27900},
			request: appevents.RewardRequest{ActivityID: Recharge1022ActivityID, AwardID: 1, HasAward: true, Choice: 1}, wantErr: true},
		{name: "1035 lifetime boundary", activityID: CumulativeActivityID, charges: fakeCharges{lifetime: 980},
			request: appevents.RewardRequest{ActivityID: CumulativeActivityID, AwardID: 1, HasAward: true}, wantGift: true},
		{name: "1035 below", activityID: CumulativeActivityID, charges: fakeCharges{lifetime: 979},
			request: appevents.RewardRequest{ActivityID: CumulativeActivityID, AwardID: 1, HasAward: true}, wantErr: true},
		{name: "1224 item boundary", activityID: SpendItem1224ActivityID, spends: &fakeSpends{amount: 10},
			request: appevents.RewardRequest{ActivityID: SpendItem1224ActivityID, AwardID: 1, HasAward: true}, wantGift: true},
		{name: "1224 below", activityID: SpendItem1224ActivityID, spends: &fakeSpends{amount: 9},
			request: appevents.RewardRequest{ActivityID: SpendItem1224ActivityID, AwardID: 1, HasAward: true}, wantErr: true},
		{name: "1074 diamond", activityID: Spend1074ActivityID, spends: &fakeSpends{amount: 30000},
			request: appevents.RewardRequest{ActivityID: Spend1074ActivityID, AwardID: 7, HasAward: true}, wantGift: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			child := testChild(test.activityID, test.charges, test.spends, fakeClaims{}, fakeGifts{lines: line, found: true})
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

func TestClaimOutsideWindowRefused(t *testing.T) {
	child := testChild(Recharge1022ActivityID, fakeCharges{window: 27900}, nil, fakeClaims{}, fakeGifts{found: true})
	occurrence := testOccurrence(Recharge1022ActivityID)
	end := testAt().Add(-time.Minute)
	occurrence.EndsAt = &end
	if _, err := child.ClaimRewardTx(context.Background(), testScope(t, occurrence),
		appevents.RewardRequest{ActivityID: Recharge1022ActivityID, AwardID: 1, HasAward: true}); !errors.Is(err, appevents.ErrClaimRejected) {
		t.Fatalf("ended claim error = %v", err)
	}
}

func TestCatalogueGateRequiresEveryGift(t *testing.T) {
	present := testChild(Recharge1022ActivityID, fakeCharges{}, nil, fakeClaims{}, fakeGifts{found: true, lines: []events.RewardLine{{Kind: events.RewardKindItem, ItemID: 50001002, Amount: 10}}})
	if err := present.CheckCatalogueTx(context.Background(), fakeQueryer{}, Recharge1022ActivityID, "revision"); err != nil {
		t.Fatalf("present gift refused: %v", err)
	}
	missing := testChild(Recharge1022ActivityID, fakeCharges{}, nil, fakeClaims{}, fakeGifts{found: false})
	if err := missing.CheckCatalogueTx(context.Background(), fakeQueryer{}, Recharge1022ActivityID, "revision"); !errors.Is(err, appevents.ErrCatalogueMissing) {
		t.Fatalf("missing gift error = %v", err)
	}
	if err := present.CheckCatalogueTx(context.Background(), fakeQueryer{}, Spend1023ActivityID, "revision"); !errors.Is(err, appevents.ErrCatalogueMissing) {
		t.Fatalf("other activity error = %v", err)
	}
}

func TestDuplicateClaimReturnsStoredAwards(t *testing.T) {
	body, version, err := payload.Encode(map[string]any{"awards": []map[string]any{{"table_id": int64(50001002), "item_num": int64(10)}}})
	if err != nil {
		t.Fatal(err)
	}
	stored := appevents.Claim{Tier: 1, Period: appevents.PermanentPeriod(), Choice: 1, PayloadVersion: version, AwardBody: body}
	child := Child{
		ActivityID: Recharge1022ActivityID,
		Entitlements: appevents.Entitlements{Claims: &fakeEntitlementStore{stored: &stored},
			Grant: appevents.ChoiceGrant{Grants: fakeSettler{}}},
		Claims: fakeClaims{tiers: []int64{1}}, Charges: fakeCharges{window: 6980},
		Gifts: fakeGifts{found: false},
	}
	result, err := child.ClaimRewardTx(context.Background(), testScope(t, testOccurrence(Recharge1022ActivityID)),
		appevents.RewardRequest{ActivityID: Recharge1022ActivityID, AwardID: 1, HasAward: true})
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(result.Awards)
	if err != nil {
		t.Fatal(err)
	}
	if string(raw) != `[{"item_num":10,"table_id":50001002}]` {
		t.Fatalf("duplicate awards = %s", raw)
	}
}
