package wavee8g2

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	appevents "gxb.local/backend/v2/internal/application/events"
	"gxb.local/backend/v2/internal/application/generation"
	appi5 "gxb.local/backend/v2/internal/application/i5"
	"gxb.local/backend/v2/internal/domain/character"
	"gxb.local/backend/v2/internal/domain/events"
	d "gxb.local/backend/v2/internal/domain/events/wavee8g2"
	"gxb.local/backend/v2/internal/domain/grant"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/domain/objective"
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

type fakeClaims struct{ rows []appevents.Claim }

func (f fakeClaims) ClaimsForPlayerTx(context.Context, tx.Queryer, int64, int64, int) ([]appevents.Claim, error) {
	return f.rows, nil
}

type fakeFacts struct {
	voyages  int64
	pvpWins  int64
	enchants int64
	champion int64
	intimacy int64
}

func (f fakeFacts) SumFactDeltaTx(_ context.Context, _ tx.Queryer, _ identity.PlayerID, kind string, _, _ time.Time) (int64, error) {
	switch kind {
	case objective.VoyageFinishedKind:
		return f.voyages, nil
	case "EQUIPMENT_ENCHANTED":
		return f.enchants, nil
	case objective.ChampionStageClearKind:
		return f.champion, nil
	case objective.IntimacyImprovedKind:
		return f.intimacy, nil
	default:
		return 0, nil
	}
}

func (f fakeFacts) SumFactDeltaByDomainsTx(context.Context, tx.Queryer, identity.PlayerID, string, []string, time.Time, time.Time) (int64, error) {
	return f.pvpWins, nil
}

func (fakeFacts) MaxFactValueTx(context.Context, tx.Queryer, identity.PlayerID, string, time.Time, time.Time) (int64, error) {
	return 0, nil
}

func (fakeFacts) CountFactsTx(context.Context, tx.Queryer, identity.PlayerID, string, time.Time, time.Time) (int64, error) {
	return 0, nil
}

type fakeSpends struct {
	stamina int64
	skill   int64
	crystal int64
}

func (f fakeSpends) SpendWindowTx(_ context.Context, _ tx.Queryer, _ identity.PlayerID, resource string, _, _ time.Time) (int64, error) {
	switch resource {
	case appevents.TemporalSpendResource("energy"):
		return f.stamina, nil
	case appevents.TemporalSpendResource("skill_point"):
		return f.skill, nil
	case appevents.ScalarSpendResource("crystal"):
		return f.crystal, nil
	default:
		return 0, nil
	}
}

type fakeGains struct{ scrolls int64 }

func (f fakeGains) GainWindowTx(context.Context, tx.Queryer, identity.PlayerID, string, time.Time, time.Time) (int64, error) {
	return 0, nil
}

func (f fakeGains) GainResourcesWindowTx(context.Context, tx.Queryer, identity.PlayerID, []string, time.Time, time.Time) (int64, error) {
	return f.scrolls, nil
}

type fakeContent struct{}

func (fakeContent) ActiveRevision(context.Context, tx.Queryer) (string, error) {
	return "revision", nil
}
func (fakeContent) HeroPieceMappingsTx(context.Context, tx.Queryer, string) ([]character.HeroPieceMapping, error) {
	return []character.HeroPieceMapping{{ItemID: 50001011}}, nil
}

type fakeGifts struct {
	found bool
	lines []events.RewardLine
}

func (f fakeGifts) GiftTxAtRevision(context.Context, tx.Queryer, string, int64) ([]events.RewardLine, bool, error) {
	return f.lines, f.found, nil
}

type fakeRewards struct{}

func (fakeRewards) CheckRewardsTxAtRevision(_ context.Context, _ tx.Queryer, revision string, _ []events.RewardLine) error {
	if revision == "" {
		return appevents.ErrCatalogueMissing
	}
	return nil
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

func testChild(claims fakeClaims, facts fakeFacts, spends fakeSpends, gains fakeGains, gifts fakeGifts) Child {
	return Child{
		ActivityID: d.ActivityID, Claims: claims, Facts: facts, Spends: spends, Gains: gains,
		Content: fakeContent{}, Gifts: gifts, Rewards: fakeRewards{},
		Entitlements: appevents.Entitlements{Claims: &fakeEntitlementStore{}, Grant: appevents.ChoiceGrant{Grants: fakeSettler{}}},
	}
}

func itemLines() []events.RewardLine {
	return []events.RewardLine{{Kind: events.RewardKindItem, ItemID: 50001011, Amount: 10}}
}

func testAt() time.Time { return time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC) }

func testOccurrence(start time.Time) events.Occurrence {
	return events.Occurrence{ID: 77, LogicalServerID: 1, ActivityID: d.ActivityID, StartsAt: start}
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

func TestDetailsComputesAllNineProducers(t *testing.T) {
	start := testAt().Add(-time.Hour)
	child := testChild(
		fakeClaims{rows: []appevents.Claim{{Tier: 1, Period: appevents.PermanentPeriod()}}},
		fakeFacts{voyages: 2, pvpWins: 7, enchants: 20, champion: 10, intimacy: 2},
		fakeSpends{stamina: 900, skill: 30, crystal: 4500},
		fakeGains{scrolls: 300},
		fakeGifts{found: true},
	)
	details, err := child.DetailsTx(context.Background(), fakeQueryer{}, 5, testOccurrence(start), testAt())
	if err != nil {
		t.Fatal(err)
	}
	base := details["base_info"].(map[string]any)
	if base["cur_mission"] != int64(2) {
		t.Fatalf("cur_mission = %#v", base["cur_mission"])
	}
	list := details["mission_list"].([]map[string]any)
	want := map[int]int64{0: 100, 1: 2, 2: 3, 3: 500, 4: 30, 5: 300, 6: 20, 7: 80, 8: 10, 9: 1,
		10: 500, 11: 2, 12: 1000, 13: 700, 14: 20, 15: 120, 16: 2500, 17: 20, 18: 200, 19: 30,
		20: 7, 21: 900, 22: 300, 23: 4500}
	for index, count := range want {
		if list[index]["count"] != count {
			t.Fatalf("mission %d count = %#v, want %d", index+1, list[index]["count"], count)
		}
	}
}

func TestClaimRefusals(t *testing.T) {
	start := testAt().Add(-time.Hour)
	occurrence := testOccurrence(start)
	child := testChild(fakeClaims{}, fakeFacts{}, fakeSpends{stamina: 99}, fakeGains{}, fakeGifts{found: true, lines: itemLines()})
	ended := occurrence
	endedAt := testAt().Add(-time.Minute)
	ended.EndsAt = &endedAt
	for _, test := range []struct {
		name       string
		occurrence events.Occurrence
		request    appevents.RewardRequest
		want       error
	}{
		{name: "no award", occurrence: occurrence,
			request: appevents.RewardRequest{ActivityID: d.ActivityID}, want: appevents.ErrClaimMalformed},
		{name: "unknown mission", occurrence: occurrence,
			request: appevents.RewardRequest{ActivityID: d.ActivityID, AwardID: 25, HasAward: true}, want: appevents.ErrClaimRejected},
		{name: "choice on normal mission", occurrence: occurrence,
			request: appevents.RewardRequest{ActivityID: d.ActivityID, AwardID: 1, Choice: 1, HasAward: true}, want: appevents.ErrClaimMalformed},
		{name: "final mission without skin", occurrence: occurrence,
			request: appevents.RewardRequest{ActivityID: d.ActivityID, AwardID: 24, HasAward: true}, want: appevents.ErrClaimMalformed},
		{name: "out of order", occurrence: occurrence,
			request: appevents.RewardRequest{ActivityID: d.ActivityID, AwardID: 2, HasAward: true}, want: appevents.ErrClaimRejected},
		{name: "incomplete", occurrence: occurrence,
			request: appevents.RewardRequest{ActivityID: d.ActivityID, AwardID: 1, HasAward: true}, want: appevents.ErrClaimRejected},
		{name: "ended", occurrence: ended,
			request: appevents.RewardRequest{ActivityID: d.ActivityID, AwardID: 1, HasAward: true}, want: appevents.ErrClaimRejected},
	} {
		t.Run(test.name, func(t *testing.T) {
			_, err := child.ClaimRewardTx(context.Background(), testScope(t, test.occurrence), test.request)
			if !errors.Is(err, test.want) {
				t.Fatalf("err = %v, want %v", err, test.want)
			}
		})
	}
}

func TestClaimAcceptsCompleteCurrentMission(t *testing.T) {
	occurrence := testOccurrence(testAt().Add(-time.Hour))
	child := testChild(fakeClaims{}, fakeFacts{}, fakeSpends{stamina: 100}, fakeGains{}, fakeGifts{found: true, lines: itemLines()})
	result, err := child.ClaimRewardTx(context.Background(), testScope(t, occurrence),
		appevents.RewardRequest{ActivityID: d.ActivityID, AwardID: 1, HasAward: true})
	if err != nil {
		t.Fatal(err)
	}
	if result.BaseInfo == nil {
		t.Fatal("a fresh claim must answer base_info.cur_mission")
	}
}
