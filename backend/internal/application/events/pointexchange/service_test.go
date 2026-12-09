package pointexchange

import (
	"context"
	"errors"
	"testing"
	"time"

	appevents "gxb.local/backend/v2/internal/application/events"
	"gxb.local/backend/v2/internal/application/generation"
	appi5 "gxb.local/backend/v2/internal/application/i5"
	"gxb.local/backend/v2/internal/domain/events"
	d "gxb.local/backend/v2/internal/domain/events/pointexchange"
	"gxb.local/backend/v2/internal/domain/grant"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/domain/objective"
	"gxb.local/backend/v2/internal/foundation/ids"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/tx"
)

type testTx struct{}

func (testTx) QueryRow(context.Context, string, ...any) tx.Row             { return testRow{} }
func (testTx) Exec(context.Context, string, ...any) (tx.CommandTag, error) { return testTag(1), nil }
func (testTx) Commit(context.Context) error                                { return nil }
func (testTx) Rollback(context.Context) error                              { return nil }

type testRow struct{}

func (testRow) Scan(...any) error { return errors.New("unexpected scan") }

type testTag int64

func (tag testTag) RowsAffected() int64 { return int64(tag) }

type fakeClaims struct {
	rows            []appevents.Claim
	loseReservation bool
}

func (f *fakeClaims) ClaimsForPlayerTx(context.Context, tx.Queryer, int64, int64, int) ([]appevents.Claim, error) {
	return append([]appevents.Claim(nil), f.rows...), nil
}

func (f *fakeClaims) InsertClaimTx(_ context.Context, _ tx.Tx, claim appevents.Claim) (appevents.Claim, bool, error) {
	for _, row := range f.rows {
		if row.Tier == claim.Tier && row.Period == claim.Period {
			return row, false, nil
		}
	}
	if f.loseReservation {
		return claim, false, nil
	}
	f.rows = append(f.rows, claim)
	return claim, true, nil
}

type fakeGifts struct{}

func (fakeGifts) GiftTxAtRevision(_ context.Context, _ tx.Queryer, _ string, giftID int64) ([]events.RewardLine, bool, error) {
	return []events.RewardLine{{Kind: events.RewardKindItem, ItemID: 50001013, Amount: 5}}, giftID > 0, nil
}

type fakeFacts struct {
	facts map[string]int64
	wins  int64
}

func (f fakeFacts) SumFactDeltaTx(_ context.Context, _ tx.Queryer, _ identity.PlayerID, kind string, _, _ time.Time) (int64, error) {
	return f.facts[kind], nil
}

func (f fakeFacts) SumFactDeltaByDomainsTx(_ context.Context, _ tx.Queryer, _ identity.PlayerID, kind string, _ []string, _, _ time.Time) (int64, error) {
	if kind == objective.PVPWinKind {
		return f.wins, nil
	}
	return 0, nil
}

func (fakeFacts) MaxFactValueTx(context.Context, tx.Queryer, identity.PlayerID, string, time.Time, time.Time) (int64, error) {
	return 0, nil
}

func (fakeFacts) CountFactsTx(context.Context, tx.Queryer, identity.PlayerID, string, time.Time, time.Time) (int64, error) {
	return 0, nil
}

type fakeGains struct{ energy int64 }

func (f fakeGains) GainWindowTx(context.Context, tx.Queryer, identity.PlayerID, string, time.Time, time.Time) (int64, error) {
	return f.energy, nil
}

func (fakeGains) GainResourcesWindowTx(context.Context, tx.Queryer, identity.PlayerID, []string, time.Time, time.Time) (int64, error) {
	return 0, nil
}

type fakeGrant struct{ calls int }

func (f *fakeGrant) SettleGrantTx(context.Context, tx.Tx, identity.ActorContext, grant.Plan, operation.Context, appi5.GrantTxOptions) (appi5.GrantResult, error) {
	f.calls++
	return appi5.GrantResult{}, nil
}

func actorContext() identity.ActorContext {
	return identity.ActorContext{PlayerID: 100001, LogicalServerID: 1}
}

func scopeAt(t *testing.T, at time.Time, occurrence events.Occurrence) appevents.MutationScope {
	t.Helper()
	var id ids.UUID
	id[15] = 9
	timed, err := generation.NewTimedOperation(operation.Context{ID: id, StartedAt: at}, at)
	if err != nil {
		t.Fatal(err)
	}
	return appevents.MutationScope{
		Tx: testTx{}, Actor: actorContext(), TimedOperation: timed, Occurrence: occurrence,
		Definition: appevents.DefinitionRecord{ActivityID: d.ActivityID, ContentRevision: "content",
			Body: events.Definition{ActivityID: d.ActivityID, Revision: 1, Archetype: events.ArchetypeMinigame}},
		ContentRevision: "content", GrantOperation: operation.Context{ID: id, StartedAt: at},
	}
}

func runningOccurrence(at time.Time) events.Occurrence {
	return events.Occurrence{ID: 55, LogicalServerID: 1, ActivityID: d.ActivityID, StartsAt: at.Add(-time.Hour)}
}

func allFacts() fakeFacts {
	return fakeFacts{
		facts: map[string]int64{
			objective.DailySignInKind:        1,
			"CAMPAIGN_NORMAL_WIN":            2,
			objective.ChampionStageClearKind: 3,
		},
		wins: 3,
	}
}

func newChild(claims *fakeClaims, facts fakeFacts, gains fakeGains) (*Child, *fakeGrant) {
	settler := &fakeGrant{}
	child := &Child{
		Claims: claims, Gifts: fakeGifts{}, Facts: facts, Gains: gains,
		Grant: appevents.ChoiceGrant{Grants: settler},
	}
	return child, settler
}

func TestDetailsReadsTodayAndEarnedPoints(t *testing.T) {
	at := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	claims := &fakeClaims{rows: []appevents.Claim{{Tier: 10003, Period: d.ExchangePeriod(1)}}}
	child, _ := newChild(claims, allFacts(), fakeGains{energy: 1})
	details, err := child.DetailsTx(context.Background(), testTx{}, 100001, runningOccurrence(at), at)
	if err != nil {
		t.Fatal(err)
	}
	if details["day_count"] != int64(1) || details["daily_integral"] != int64(25) {
		t.Fatalf("details = %#v", details)
	}
	if details["integral"] != int64(20) {
		t.Fatalf("integral = %#v", details["integral"])
	}
	if nums := details["mission_nums"].([]int64); nums[0] != 1 || nums[1] != 2 || nums[2] != 3 || nums[3] != 3 || nums[4] != 1 {
		t.Fatalf("mission_nums = %v", nums)
	}
	if nums := details["exchange_nums"].([]int64); nums[2] != 1 || nums[0] != 0 {
		t.Fatalf("exchange_nums = %v", nums)
	}
}

// TestSweepCountsOnceInTheCampaignMission proves a one-run sweep is one clear:
// campaign/sweep.go records CAMPAIGN_SWEEP once and the run's win fact once, so
// summing both would show two clears.
func TestSweepCountsOnceInTheCampaignMission(t *testing.T) {
	at := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	facts := fakeFacts{facts: map[string]int64{"CAMPAIGN_NORMAL_WIN": 1, objective.CampaignSweepKind: 1}}
	child, _ := newChild(&fakeClaims{}, facts, fakeGains{})
	details, err := child.DetailsTx(context.Background(), testTx{}, 100001, runningOccurrence(at), at)
	if err != nil {
		t.Fatal(err)
	}
	if nums := details["mission_nums"].([]int64); nums[1] != 1 {
		t.Fatalf("campaign clears after one sweep = %d, want 1", nums[1])
	}
}

func TestExchangeGrantsGiftAndReservesTheClaim(t *testing.T) {
	at := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	claims := &fakeClaims{}
	child, settler := newChild(claims, allFacts(), fakeGains{})
	result, err := child.ClaimRewardTx(context.Background(), scopeAt(t, at, runningOccurrence(at)),
		appevents.RewardRequest{ActivityID: d.ActivityID, AwardID: 10003, HasAward: true})
	if err != nil {
		t.Fatal(err)
	}
	if settler.calls != 1 {
		t.Fatalf("grant calls = %d", settler.calls)
	}
	if len(result.Awards) != 1 || result.Awards[0]["table_id"] != int64(50001013) {
		t.Fatalf("awards = %#v", result.Awards)
	}
	if len(claims.rows) != 1 || claims.rows[0].Tier != 10003 || claims.rows[0].Period != d.ExchangePeriod(1) {
		t.Fatalf("claims = %+v", claims.rows)
	}
	if claims.rows[0].GrantReceipt == "" {
		t.Fatal("claim has no grant receipt")
	}
}

func TestExchangeRefusals(t *testing.T) {
	at := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	occurrence := runningOccurrence(at)

	poor, _ := newChild(&fakeClaims{}, fakeFacts{facts: map[string]int64{}}, fakeGains{})
	if _, err := poor.ClaimRewardTx(context.Background(), scopeAt(t, at, occurrence),
		appevents.RewardRequest{ActivityID: d.ActivityID, AwardID: 10003, HasAward: true}); !errors.Is(err, appevents.ErrClaimRejected) {
		t.Fatalf("points = %v", err)
	}

	early, _ := newChild(&fakeClaims{}, allFacts(), fakeGains{})
	if _, err := early.ClaimRewardTx(context.Background(), scopeAt(t, at, occurrence),
		appevents.RewardRequest{ActivityID: d.ActivityID, AwardID: 10001, HasAward: true}); !errors.Is(err, appevents.ErrClaimRejected) {
		t.Fatalf("begin day = %v", err)
	}

	limited, _ := newChild(&fakeClaims{rows: []appevents.Claim{{Tier: 10002, Period: d.ExchangePeriod(1)}}}, allFacts(), fakeGains{})
	if _, err := limited.ClaimRewardTx(context.Background(), scopeAt(t, at, occurrence),
		appevents.RewardRequest{ActivityID: d.ActivityID, AwardID: 10002, HasAward: true}); !errors.Is(err, appevents.ErrClaimRejected) {
		t.Fatalf("limit or points = %v", err)
	}

	child, _ := newChild(&fakeClaims{}, allFacts(), fakeGains{})
	if _, err := child.ClaimRewardTx(context.Background(), scopeAt(t, at, occurrence),
		appevents.RewardRequest{ActivityID: d.ActivityID, AwardID: 99999, HasAward: true}); !errors.Is(err, appevents.ErrClaimMalformed) {
		t.Fatalf("unknown row = %v", err)
	}
	if _, err := child.ClaimRewardTx(context.Background(), scopeAt(t, at, occurrence),
		appevents.RewardRequest{ActivityID: d.ActivityID, AwardID: 10003, HasAward: true, ChoiceIDs: []int64{1}}); !errors.Is(err, appevents.ErrClaimMalformed) {
		t.Fatalf("choice ids = %v", err)
	}

	lost := &fakeClaims{loseReservation: true}
	lostChild, _ := newChild(lost, allFacts(), fakeGains{})
	if _, err := lostChild.ClaimRewardTx(context.Background(), scopeAt(t, at, occurrence),
		appevents.RewardRequest{ActivityID: d.ActivityID, AwardID: 10003, HasAward: true}); !errors.Is(err, appevents.ErrClaimRejected) {
		t.Fatalf("lost reservation = %v", err)
	}
}

func TestExchangeLimitCountsEarlierDays(t *testing.T) {
	at := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	occurrence := runningOccurrence(at)
	occurrence.StartsAt = at.Add(-72 * time.Hour)
	child, _ := newChild(&fakeClaims{}, allFacts(), fakeGains{})
	if _, err := child.ClaimRewardTx(context.Background(), scopeAt(t, at, occurrence),
		appevents.RewardRequest{ActivityID: d.ActivityID, AwardID: 10002, HasAward: true}); err != nil {
		t.Fatal(err)
	}
}

func TestCheckCatalogueRequiresEveryGift(t *testing.T) {
	child, _ := newChild(&fakeClaims{}, allFacts(), fakeGains{})
	if err := child.CheckCatalogueTx(context.Background(), testTx{}, d.ActivityID, "revision"); err != nil {
		t.Fatal(err)
	}
	if err := child.CheckCatalogueTx(context.Background(), testTx{}, d.ActivityID, ""); !errors.Is(err, appevents.ErrCatalogueMissing) {
		t.Fatalf("empty revision = %v", err)
	}
}

func TestModuleRegistersAsTransactionalMinigame(t *testing.T) {
	modules, err := appevents.NewModules(Module(Child{}))
	if err != nil {
		t.Fatal(err)
	}
	if _, served := modules.Served(d.ActivityID); !served {
		t.Fatal("module not served")
	}
	if modules.Catalogue(d.ActivityID) == nil || modules.Details(d.ActivityID) == nil {
		t.Fatal("capabilities missing")
	}
}
