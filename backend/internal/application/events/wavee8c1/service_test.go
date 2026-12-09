package wavee8c1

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
	d "gxb.local/backend/v2/internal/domain/events/wavee8c1"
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

type ledgerClaim struct {
	tier   int64
	period string
}

type fakeClaims struct{ rows []ledgerClaim }

func (f fakeClaims) ClaimsForPlayerTx(context.Context, tx.Queryer, int64, int64, int) ([]appevents.Claim, error) {
	out := make([]appevents.Claim, 0, len(f.rows))
	for _, row := range f.rows {
		out = append(out, appevents.Claim{Tier: row.tier, Period: row.period})
	}
	return out, nil
}

type fakeGifts struct {
	lines []events.RewardLine
	found bool
	seen  []int64
}

func (f *fakeGifts) GiftTxAtRevision(_ context.Context, _ tx.Queryer, _ string, giftID int64) ([]events.RewardLine, bool, error) {
	f.seen = append(f.seen, giftID)
	return f.lines, f.found, nil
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

type fakeSettler struct{}

func (fakeSettler) SettleGrantTx(context.Context, tx.Tx, identity.ActorContext, grant.Plan, operation.Context, appi5.GrantTxOptions) (appi5.GrantResult, error) {
	return appi5.GrantResult{}, nil
}

func itemLines() []events.RewardLine {
	return []events.RewardLine{{Kind: events.RewardKindItem, ItemID: 50001002, Amount: 10}}
}

func testChild(activityID int64, claims fakeClaims, gifts *fakeGifts) (Child, *fakeEntitlementStore) {
	store := &fakeEntitlementStore{}
	return Child{
		ActivityID: activityID,
		Entitlements: appevents.Entitlements{Claims: store,
			Grant: appevents.ChoiceGrant{Grants: fakeSettler{}}},
		Claims: claims, Gifts: gifts,
	}, store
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
	for _, test := range []struct {
		name       string
		activityID int64
		claims     fakeClaims
		want       map[string]any
	}{
		{name: "1017 fresh", activityID: d.HalloweenActivityID,
			want: map[string]any{"day_count": int64(1), "can_award": int64(1), "is_awarded": int64(0), "is_awards": "0|0|0"}},
		{name: "1017 claimed today", activityID: d.HalloweenActivityID,
			claims: fakeClaims{rows: []ledgerClaim{{tier: 1, period: appevents.PermanentPeriod()}}},
			want:   map[string]any{"day_count": int64(1), "can_award": int64(0), "is_awarded": int64(1), "is_awards": "1|0|0"}},
		{name: "1041", activityID: d.LanternActivityID,
			want: map[string]any{"days": int64(1)}},
		{name: "1066", activityID: d.AnniversaryCakeActivityID,
			claims: fakeClaims{rows: []ledgerClaim{{tier: 2, period: appevents.PermanentPeriod()}}},
			want:   map[string]any{"day": int64(1)}},
		{name: "1095 claimed", activityID: d.AnniversaryShareActivityID,
			claims: fakeClaims{rows: []ledgerClaim{{tier: 1, period: appevents.PermanentPeriod()}}},
			want:   map[string]any{"is_award": int64(1)}},
	} {
		t.Run(test.name, func(t *testing.T) {
			child, _ := testChild(test.activityID, test.claims, &fakeGifts{found: true})
			got, err := child.DetailsTx(context.Background(), fakeQueryer{}, actor, testOccurrence(test.activityID, start), testAt())
			if err != nil {
				t.Fatal(err)
			}
			for key, want := range test.want {
				if got[key] != want {
					t.Fatalf("%s details[%s] = %#v, want %#v (all %#v)", test.name, key, got[key], want, got)
				}
			}
		})
	}
}

func TestClaimGates(t *testing.T) {
	for _, test := range []struct {
		name     string
		activity int64
		claims   fakeClaims
		request  appevents.RewardRequest
		wantErr  error
		wantGift int64
	}{
		{name: "1017 day one", activity: d.HalloweenActivityID,
			request: appevents.RewardRequest{ActivityID: d.HalloweenActivityID}, wantGift: 90001022},
		{name: "1017 with award id", activity: d.HalloweenActivityID,
			request: appevents.RewardRequest{ActivityID: d.HalloweenActivityID, AwardID: 1, HasAward: true},
			wantErr: appevents.ErrClaimMalformed},
		{name: "1066 day one", activity: d.AnniversaryCakeActivityID,
			request: appevents.RewardRequest{ActivityID: d.AnniversaryCakeActivityID}, wantGift: 90001386},
		{name: "1095 award one", activity: d.AnniversaryShareActivityID,
			request:  appevents.RewardRequest{ActivityID: d.AnniversaryShareActivityID, AwardID: 1, HasAward: true},
			wantGift: 99010001},
		{name: "1095 no award", activity: d.AnniversaryShareActivityID,
			request: appevents.RewardRequest{ActivityID: d.AnniversaryShareActivityID},
			wantErr: appevents.ErrClaimMalformed},
		{name: "1095 unknown award", activity: d.AnniversaryShareActivityID,
			request: appevents.RewardRequest{ActivityID: d.AnniversaryShareActivityID, AwardID: 2, HasAward: true},
			wantErr: appevents.ErrClaimRejected},
	} {
		t.Run(test.name, func(t *testing.T) {
			gifts := &fakeGifts{lines: itemLines(), found: true}
			child, _ := testChild(test.activity, test.claims, gifts)
			result, err := child.ClaimRewardTx(context.Background(),
				testScope(t, testOccurrence(test.activity, testAt().Add(-time.Hour))), test.request)
			if test.wantErr != nil {
				if !errors.Is(err, test.wantErr) {
					t.Fatalf("claim error = %v, want %v (%#v)", err, test.wantErr, result)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if len(result.Awards) != 1 || len(gifts.seen) != 1 || gifts.seen[0] != test.wantGift {
				t.Fatalf("claim awards = %#v, gift reads = %v, want %d", result.Awards, gifts.seen, test.wantGift)
			}
		})
	}
}

func TestCakeClaimReplyCarriesTheRefreshedAwardFlag(t *testing.T) {
	start := testAt().Add(-time.Hour)
	// The second game day, after day one was eaten.
	secondDay := start.Add(16 * time.Hour)
	claims := fakeClaims{rows: []ledgerClaim{
		{tier: 1, period: appevents.PermanentPeriod()},
		{tier: 2, period: appevents.PermanentPeriod()},
	}}
	child, store := testChild(d.AnniversaryCakeActivityID, claims, &fakeGifts{lines: itemLines(), found: true})
	result, err := child.ClaimRewardTx(context.Background(),
		testScopeAt(t, testOccurrence(d.AnniversaryCakeActivityID, start), secondDay),
		appevents.RewardRequest{ActivityID: d.AnniversaryCakeActivityID})
	if err != nil {
		t.Fatal(err)
	}
	if store.inserted == nil || store.inserted.Tier != 2 || store.inserted.Period != appevents.PermanentPeriod() {
		t.Fatalf("1066 day two claim = %+v", store.inserted)
	}
	flags := result.AwardFlags
	if len(flags) != 5 || flags[0] != 1 || flags[1] != 1 || flags[2] != 0 {
		t.Fatalf("1066 award flags = %v", flags)
	}
}

func TestDayClaimUsesPermanentPeriodPerClampedDay(t *testing.T) {
	start := testAt().Add(-time.Hour)
	child, store := testChild(d.HalloweenActivityID, fakeClaims{}, &fakeGifts{lines: itemLines(), found: true})
	if _, err := child.ClaimRewardTx(context.Background(), testScope(t, testOccurrence(d.HalloweenActivityID, start)),
		appevents.RewardRequest{ActivityID: d.HalloweenActivityID}); err != nil {
		t.Fatal(err)
	}
	if store.inserted == nil || store.inserted.Tier != 1 || store.inserted.Period != appevents.PermanentPeriod() {
		t.Fatalf("1017 day one claim = %+v", store.inserted)
	}
	// A 72h occurrence that spills into a fourth game day still claims row 3.
	spill := start.Add(72 * time.Hour)
	child, store = testChild(d.HalloweenActivityID, fakeClaims{}, &fakeGifts{lines: itemLines(), found: true})
	if _, err := child.ClaimRewardTx(context.Background(), testScopeAt(t, testOccurrence(d.HalloweenActivityID, start), spill),
		appevents.RewardRequest{ActivityID: d.HalloweenActivityID}); err != nil {
		t.Fatal(err)
	}
	if store.inserted == nil || store.inserted.Tier != 3 {
		t.Fatalf("1017 clamped claim = %+v", store.inserted)
	}
}

func TestDuplicateClaimReturnsStoredAwards(t *testing.T) {
	body, version, err := payload.Encode(map[string]any{"awards": []map[string]any{{"table_id": int64(99010001), "item_num": int64(2)}}})
	if err != nil {
		t.Fatal(err)
	}
	stored := appevents.Claim{Tier: 1, Period: appevents.PermanentPeriod(), Choice: 1, PayloadVersion: version, AwardBody: body}
	child, _ := testChild(d.AnniversaryShareActivityID, fakeClaims{}, &fakeGifts{found: false})
	child.Entitlements.Claims = &fakeEntitlementStore{stored: &stored}
	result, err := child.ClaimRewardTx(context.Background(),
		testScope(t, testOccurrence(d.AnniversaryShareActivityID, testAt().Add(-time.Hour))),
		appevents.RewardRequest{ActivityID: d.AnniversaryShareActivityID, AwardID: 1, HasAward: true})
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(result.Awards)
	if err != nil {
		t.Fatal(err)
	}
	want := "[{\"item_num\":2,\"table_id\":99010001}]"
	if string(raw) != want {
		t.Fatalf("duplicate awards = %s", raw)
	}
}

func TestClaimOutsideWindowRefused(t *testing.T) {
	child, _ := testChild(d.HalloweenActivityID, fakeClaims{}, &fakeGifts{found: true})
	occurrence := testOccurrence(d.HalloweenActivityID, testAt().Add(-time.Hour))
	end := testAt().Add(-time.Minute)
	occurrence.EndsAt = &end
	if _, err := child.ClaimRewardTx(context.Background(), testScope(t, occurrence),
		appevents.RewardRequest{ActivityID: d.HalloweenActivityID}); !errors.Is(err, appevents.ErrClaimRejected) {
		t.Fatalf("ended claim error = %v", err)
	}
}

func TestDuplicateClaimAfterWindowEndsReturnsStoredAwards(t *testing.T) {
	body, version, err := payload.Encode(map[string]any{"awards": []map[string]any{{"table_id": int64(99010001), "item_num": int64(2)}}})
	if err != nil {
		t.Fatal(err)
	}
	stored := appevents.Claim{Tier: 1, Period: appevents.PermanentPeriod(), Choice: 1, PayloadVersion: version, AwardBody: body}
	child, _ := testChild(d.AnniversaryShareActivityID, fakeClaims{}, &fakeGifts{found: false})
	child.Entitlements.Claims = &fakeEntitlementStore{stored: &stored}
	occurrence := testOccurrence(d.AnniversaryShareActivityID, testAt().Add(-2*time.Hour))
	end := testAt().Add(-time.Minute)
	occurrence.EndsAt = &end
	result, err := child.ClaimRewardTx(context.Background(),
		testScope(t, occurrence),
		appevents.RewardRequest{ActivityID: d.AnniversaryShareActivityID, AwardID: 1, HasAward: true})
	if err != nil {
		t.Fatalf("duplicate claim after window end failed: %v", err)
	}
	raw, err := json.Marshal(result.Awards)
	if err != nil {
		t.Fatal(err)
	}
	want := "[{\"item_num\":2,\"table_id\":99010001}]"
	if string(raw) != want {
		t.Fatalf("duplicate awards after window end = %s", raw)
	}
}

func TestCatalogueGateRequiresEveryGift(t *testing.T) {
	present, _ := testChild(d.AnniversaryCakeActivityID, fakeClaims{}, &fakeGifts{found: true, lines: itemLines()})
	if err := present.CheckCatalogueTx(context.Background(), fakeQueryer{}, d.AnniversaryCakeActivityID, "revision"); err != nil {
		t.Fatalf("present gift refused: %v", err)
	}
	missing, _ := testChild(d.AnniversaryCakeActivityID, fakeClaims{}, &fakeGifts{found: false})
	if err := missing.CheckCatalogueTx(context.Background(), fakeQueryer{}, d.AnniversaryCakeActivityID, "revision"); !errors.Is(err, appevents.ErrCatalogueMissing) {
		t.Fatalf("missing gift error = %v", err)
	}
	if err := present.CheckCatalogueTx(context.Background(), fakeQueryer{}, d.AnniversaryShareActivityID, "revision"); !errors.Is(err, appevents.ErrCatalogueMissing) {
		t.Fatalf("other activity error = %v", err)
	}
	lantern, _ := testChild(d.LanternActivityID, fakeClaims{}, &fakeGifts{found: true})
	if err := lantern.CheckCatalogueTx(context.Background(), fakeQueryer{}, d.LanternActivityID, "revision"); err != nil {
		t.Fatalf("1041 has no gift to check: %v", err)
	}
}

func TestLanternModuleHasNoClaimArm(t *testing.T) {
	lantern, _ := testChild(d.LanternActivityID, fakeClaims{}, &fakeGifts{found: true})
	module := Module(lantern)
	if module.TransactionalClaims != nil || module.Catalogue != nil || module.Minigame == nil || module.Details == nil {
		t.Fatalf("1041 module = %#v", module)
	}
	if lantern.AllowsNoAwardClaim() {
		t.Fatal("1041 must never accept a MID 231 claim")
	}
	claiming, _ := testChild(d.AnniversaryShareActivityID, fakeClaims{}, &fakeGifts{found: true})
	if _, daily := any(claiming).(appevents.TransactionalDailyClaims); !daily {
		t.Fatal("1095 keeps the compiled daily arm but must decline the no-award request")
	}
	if claiming.AllowsNoAwardClaim() {
		t.Fatal("1095 keeps the award-id request and must report no daily arm")
	}
	cake, _ := testChild(d.AnniversaryCakeActivityID, fakeClaims{}, &fakeGifts{found: true})
	if !cake.AllowsNoAwardClaim() {
		t.Fatal("1066 must accept a no-award MID 231 request")
	}
	halloween, _ := testChild(d.HalloweenActivityID, fakeClaims{}, &fakeGifts{found: true})
	if !halloween.AllowsNoAwardClaim() {
		t.Fatal("1017 must accept a no-award MID 231 request")
	}
}
