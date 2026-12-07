package wavee8d1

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
	d "gxb.local/backend/v2/internal/domain/events/wavee8d1"
	"gxb.local/backend/v2/internal/domain/grant"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/domain/modes"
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
	window   int64
	lifetime int64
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

type fakeLevels struct {
	level int64
	known bool
}

func (f fakeLevels) PlayerLevelTx(context.Context, tx.Queryer, identity.PlayerID) (int64, bool, error) {
	return f.level, f.known, nil
}

type fakeGifts struct {
	lines []events.RewardLine
	found bool
}

func (f fakeGifts) GiftTxAtRevision(context.Context, tx.Queryer, string, int64) ([]events.RewardLine, bool, error) {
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

func testChild(activityID int64, charges fakeCharges, levels fakeLevels, claims fakeClaims, gifts fakeGifts) (Child, *fakeEntitlementStore) {
	store := &fakeEntitlementStore{}
	return Child{
		ActivityID: activityID,
		Entitlements: appevents.Entitlements{Claims: store,
			Grant: appevents.ChoiceGrant{Grants: fakeSettler{}}},
		Claims: claims, Charges: charges, Levels: levels, Gifts: gifts,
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
		charges    fakeCharges
		levels     fakeLevels
		claims     fakeClaims
		want       map[string]any
	}{
		{name: "1002 fresh", activityID: d.DailyRechargeActivityID, charges: fakeCharges{window: 300},
			want: map[string]any{"day_count": int64(1), "charge_count": int64(300), "can_award": int64(1), "is_awarded": int64(0)}},
		{name: "1002 claimed today", activityID: d.DailyRechargeActivityID, charges: fakeCharges{window: 300},
			claims: fakeClaims{rows: []ledgerClaim{{tier: 1, period: appevents.PermanentPeriod()}}},
			want:   map[string]any{"day_count": int64(1), "can_award": int64(0), "is_awarded": int64(1)}},
		{name: "1019", activityID: d.ContractGiveawayActivityID, levels: fakeLevels{level: 15, known: true},
			claims: fakeClaims{rows: []ledgerClaim{{tier: 1, period: appevents.PermanentPeriod()}}},
			want:   map[string]any{"day_count": int64(1), "is_awards": "1|0", "is_awarded": int64(1)}},
		{name: "1047", activityID: d.SakuraRechargeActivityID, charges: fakeCharges{window: 4180},
			claims: fakeClaims{rows: []ledgerClaim{{tier: 2, period: appevents.PermanentPeriod()}}},
			want:   map[string]any{"charge_count": int64(4180), "is_awards": "0|1|0|0|0", "is_awarded": int64(1)}},
		{name: "1093", activityID: d.IndonesianDateActivityID, charges: fakeCharges{window: 1000},
			claims: fakeClaims{rows: []ledgerClaim{{tier: 1, period: appevents.PermanentPeriod()}, {tier: 2, period: appevents.PermanentPeriod()}}},
			want:   map[string]any{"day_count": int64(3), "charge_count": int64(1000), "is_awarded": int64(0)}},
	} {
		t.Run(test.name, func(t *testing.T) {
			child, _ := testChild(test.activityID, test.charges, test.levels, test.claims, fakeGifts{found: true})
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
		name       string
		activityID int64
		start      time.Time
		charges    fakeCharges
		levels     fakeLevels
		claims     fakeClaims
		request    appevents.RewardRequest
		wantErr    bool
		wantAward  int64
	}{
		{name: "1002 below current day threshold", activityID: d.DailyRechargeActivityID, charges: fakeCharges{window: 299},
			request: appevents.RewardRequest{ActivityID: d.DailyRechargeActivityID}, wantErr: true},
		{name: "1002 boundary", activityID: d.DailyRechargeActivityID, charges: fakeCharges{window: 300},
			request: appevents.RewardRequest{ActivityID: d.DailyRechargeActivityID}, wantAward: 50001002},
		{name: "1002 award is malformed", activityID: d.DailyRechargeActivityID, charges: fakeCharges{window: 300},
			request: appevents.RewardRequest{ActivityID: d.DailyRechargeActivityID, AwardID: 1, HasAward: true}, wantErr: true},
		{name: "1019 row one on day one", activityID: d.ContractGiveawayActivityID,
			levels:  fakeLevels{level: 15, known: true},
			request: appevents.RewardRequest{ActivityID: d.ContractGiveawayActivityID, AwardID: 1, HasAward: true}, wantErr: true},
		{name: "1019 row one below level", activityID: d.ContractGiveawayActivityID, start: testAt().Add(-25 * time.Hour),
			levels:  fakeLevels{level: 14, known: true},
			request: appevents.RewardRequest{ActivityID: d.ContractGiveawayActivityID, AwardID: 1, HasAward: true}, wantErr: true},
		{name: "1019 row one", activityID: d.ContractGiveawayActivityID, start: testAt().Add(-25 * time.Hour),
			levels:  fakeLevels{level: 15, known: true},
			request: appevents.RewardRequest{ActivityID: d.ContractGiveawayActivityID, AwardID: 1, HasAward: true}, wantAward: 50001002},
		{name: "1019 row two below lifetime charge", activityID: d.ContractGiveawayActivityID,
			charges: fakeCharges{lifetime: 299}, levels: fakeLevels{level: 1, known: true},
			request: appevents.RewardRequest{ActivityID: d.ContractGiveawayActivityID, AwardID: 2, HasAward: true}, wantErr: true},
		{name: "1019 row two boundary", activityID: d.ContractGiveawayActivityID,
			charges: fakeCharges{lifetime: 300}, levels: fakeLevels{level: 1, known: true},
			request: appevents.RewardRequest{ActivityID: d.ContractGiveawayActivityID, AwardID: 2, HasAward: true}, wantAward: 50001002},
		{name: "1047 below", activityID: d.SakuraRechargeActivityID, charges: fakeCharges{window: 4179},
			request: appevents.RewardRequest{ActivityID: d.SakuraRechargeActivityID, AwardID: 1, HasAward: true}, wantErr: true},
		{name: "1047 boundary", activityID: d.SakuraRechargeActivityID, charges: fakeCharges{window: 4180},
			request: appevents.RewardRequest{ActivityID: d.SakuraRechargeActivityID, AwardID: 1, HasAward: true}, wantAward: 50001002},
		{name: "1093 out of order", activityID: d.IndonesianDateActivityID, charges: fakeCharges{window: 800},
			request: appevents.RewardRequest{ActivityID: d.IndonesianDateActivityID, AwardID: 2, HasAward: true}, wantErr: true},
		{name: "1093 below", activityID: d.IndonesianDateActivityID, charges: fakeCharges{window: 499},
			request: appevents.RewardRequest{ActivityID: d.IndonesianDateActivityID, AwardID: 1, HasAward: true}, wantErr: true},
		{name: "1093 step one", activityID: d.IndonesianDateActivityID, charges: fakeCharges{window: 500},
			request: appevents.RewardRequest{ActivityID: d.IndonesianDateActivityID, AwardID: 1, HasAward: true}, wantAward: 50001002},
		{name: "1093 step two", activityID: d.IndonesianDateActivityID, charges: fakeCharges{window: 800},
			claims:  fakeClaims{rows: []ledgerClaim{{tier: 1, period: appevents.PermanentPeriod()}}},
			request: appevents.RewardRequest{ActivityID: d.IndonesianDateActivityID, AwardID: 2, HasAward: true}, wantAward: 50001002},
	} {
		t.Run(test.name, func(t *testing.T) {
			start := test.start
			if start.IsZero() {
				start = testAt().Add(-time.Hour)
			}
			child, _ := testChild(test.activityID, test.charges, test.levels, test.claims, fakeGifts{lines: itemLines(), found: true})
			result, err := child.ClaimRewardTx(context.Background(), testScope(t, testOccurrence(test.activityID, start)), test.request)
			if test.wantErr {
				if err == nil {
					t.Fatalf("claim succeeded: %#v", result)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if len(result.Awards) != 1 || result.Awards[0]["table_id"] != test.wantAward {
				t.Fatalf("claim awards = %#v", result.Awards)
			}
		})
	}
}

func TestDailyClaimUsesPermanentPeriodPerClampedDay(t *testing.T) {
	// Start at 06:00 GMT+8 so a 72h (3d) occurrence spills 1 hour into game day 4.
	gmt8 := time.FixedZone("GMT+8", 8*3600)
	start := time.Date(2026, 12, 6, 6, 0, 0, 0, gmt8)
	day1At := start.Add(time.Hour)
	child, store := testChild(d.DailyRechargeActivityID, fakeCharges{window: 300}, fakeLevels{}, fakeClaims{}, fakeGifts{lines: itemLines(), found: true})
	if _, err := child.ClaimRewardTx(context.Background(), testScopeAt(t, testOccurrence(d.DailyRechargeActivityID, start), day1At),
		appevents.RewardRequest{ActivityID: d.DailyRechargeActivityID}); err != nil {
		t.Fatal(err)
	}
	if store.inserted == nil || store.inserted.Tier != 1 || store.inserted.Period != appevents.PermanentPeriod() {
		t.Fatalf("day one claim = %+v", store.inserted)
	}

	day3At := start.Add(48 * time.Hour)
	day4Spillover := start.Add(71*time.Hour + 30*time.Minute) // 05:30 GMT+8 on calendar day 4, still inside 72h occurrence
	if modes.Day(day4Spillover) == modes.Day(day3At) {
		t.Fatal("fixture did not cross into fourth game day")
	}
	child, store = testChild(d.DailyRechargeActivityID, fakeCharges{window: 300}, fakeLevels{}, fakeClaims{}, fakeGifts{lines: itemLines(), found: true})
	if _, err := child.ClaimRewardTx(context.Background(), testScopeAt(t, testOccurrence(d.DailyRechargeActivityID, start), day3At),
		appevents.RewardRequest{ActivityID: d.DailyRechargeActivityID}); err != nil {
		t.Fatal(err)
	}
	if store.inserted == nil || store.inserted.Tier != 3 || store.inserted.Period != appevents.PermanentPeriod() {
		t.Fatalf("day three claim = %+v", store.inserted)
	}
	child, store2 := testChild(d.DailyRechargeActivityID, fakeCharges{window: 300}, fakeLevels{}, fakeClaims{}, fakeGifts{lines: itemLines(), found: true})
	if _, err := child.ClaimRewardTx(context.Background(), testScopeAt(t, testOccurrence(d.DailyRechargeActivityID, start), day4Spillover),
		appevents.RewardRequest{ActivityID: d.DailyRechargeActivityID}); err != nil {
		t.Fatal(err)
	}
	if store2.inserted == nil || store2.inserted.Tier != 3 || store2.inserted.Period != appevents.PermanentPeriod() {
		t.Fatalf("day four spillover must map to same row 3 permanent key: %+v", store2.inserted)
	}
}

func TestDateReplyCarriesIsAwarded(t *testing.T) {
	start := testAt().Add(-time.Hour)
	// Step 1 leaves steps 2..6 unclaimed, so is_awarded must stay 0.
	child, _ := testChild(d.IndonesianDateActivityID, fakeCharges{window: 500}, fakeLevels{}, fakeClaims{}, fakeGifts{lines: itemLines(), found: true})
	result, err := child.ClaimRewardTx(context.Background(), testScope(t, testOccurrence(d.IndonesianDateActivityID, start)),
		appevents.RewardRequest{ActivityID: d.IndonesianDateActivityID, AwardID: 1, HasAward: true})
	if err != nil {
		t.Fatal(err)
	}
	if result.Counters["is_awarded"] != int64(0) {
		t.Fatalf("1093 step 1 counters = %#v, want is_awarded=0", result.Counters)
	}
	if result.Counters["day_count"] != int64(2) {
		t.Fatalf("1093 step 1 counters = %#v, want day_count=2", result.Counters)
	}
	// Step 6 with steps 1..5 claimed completes the event, so is_awarded becomes 1.
	prevClaims := fakeClaims{rows: []ledgerClaim{
		{tier: 1, period: appevents.PermanentPeriod()},
		{tier: 2, period: appevents.PermanentPeriod()},
		{tier: 3, period: appevents.PermanentPeriod()},
		{tier: 4, period: appevents.PermanentPeriod()},
		{tier: 5, period: appevents.PermanentPeriod()},
	}}
	childDone, _ := testChild(d.IndonesianDateActivityID, fakeCharges{window: 2500}, fakeLevels{}, prevClaims, fakeGifts{lines: itemLines(), found: true})
	doneResult, err := childDone.ClaimRewardTx(context.Background(), testScope(t, testOccurrence(d.IndonesianDateActivityID, start)),
		appevents.RewardRequest{ActivityID: d.IndonesianDateActivityID, AwardID: 6, HasAward: true})
	if err != nil {
		t.Fatal(err)
	}
	if doneResult.Counters["is_awarded"] != int64(1) {
		t.Fatalf("1093 step 6 counters = %#v, want is_awarded=1", doneResult.Counters)
	}
	if doneResult.Counters["day_count"] != int64(0) {
		t.Fatalf("1093 step 6 counters = %#v, want day_count=0", doneResult.Counters)
	}
	if module := Module(child); len(module.RewardCounters) != 2 || module.RewardCounters[0] != "is_awarded" || module.RewardCounters[1] != "day_count" {
		t.Fatalf("1093 module counters = %#v", module.RewardCounters)
	}
}

func TestDuplicateClaimReturnsStoredAwards(t *testing.T) {
	body, version, err := payload.Encode(map[string]any{"awards": []map[string]any{{"table_id": int64(50001002), "item_num": int64(10)}}})
	if err != nil {
		t.Fatal(err)
	}
	stored := appevents.Claim{Tier: 1, Period: appevents.PermanentPeriod(), Choice: 1, PayloadVersion: version, AwardBody: body}
	child, _ := testChild(d.SakuraRechargeActivityID, fakeCharges{window: 4180}, fakeLevels{}, fakeClaims{}, fakeGifts{found: false})
	child.Entitlements.Claims = &fakeEntitlementStore{stored: &stored}
	result, err := child.ClaimRewardTx(context.Background(), testScope(t, testOccurrence(d.SakuraRechargeActivityID, testAt().Add(-time.Hour))),
		appevents.RewardRequest{ActivityID: d.SakuraRechargeActivityID, AwardID: 1, HasAward: true})
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(result.Awards)
	if err != nil {
		t.Fatal(err)
	}
	want := "[{\"item_num\":10,\"table_id\":50001002}]"
	if string(raw) != want {
		t.Fatalf("duplicate awards = %s", raw)
	}
}

func TestClaimOutsideWindowRefused(t *testing.T) {
	child, _ := testChild(d.SakuraRechargeActivityID, fakeCharges{window: 24900}, fakeLevels{}, fakeClaims{}, fakeGifts{found: true})
	occurrence := testOccurrence(d.SakuraRechargeActivityID, testAt().Add(-time.Hour))
	end := testAt().Add(-time.Minute)
	occurrence.EndsAt = &end
	if _, err := child.ClaimRewardTx(context.Background(), testScope(t, occurrence),
		appevents.RewardRequest{ActivityID: d.SakuraRechargeActivityID, AwardID: 1, HasAward: true}); !errors.Is(err, appevents.ErrClaimRejected) {
		t.Fatalf("ended claim error = %v", err)
	}
}

func TestCatalogueGateRequiresEveryGift(t *testing.T) {
	present, _ := testChild(d.DailyRechargeActivityID, fakeCharges{}, fakeLevels{}, fakeClaims{}, fakeGifts{found: true, lines: itemLines()})
	if err := present.CheckCatalogueTx(context.Background(), fakeQueryer{}, d.DailyRechargeActivityID, "revision"); err != nil {
		t.Fatalf("present gift refused: %v", err)
	}
	missing, _ := testChild(d.DailyRechargeActivityID, fakeCharges{}, fakeLevels{}, fakeClaims{}, fakeGifts{found: false})
	if err := missing.CheckCatalogueTx(context.Background(), fakeQueryer{}, d.DailyRechargeActivityID, "revision"); !errors.Is(err, appevents.ErrCatalogueMissing) {
		t.Fatalf("missing gift error = %v", err)
	}
	if err := present.CheckCatalogueTx(context.Background(), fakeQueryer{}, d.SakuraRechargeActivityID, "revision"); !errors.Is(err, appevents.ErrCatalogueMissing) {
		t.Fatalf("other activity error = %v", err)
	}
}
