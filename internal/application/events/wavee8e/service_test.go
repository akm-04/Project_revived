package wavee8e

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	appevents "gxb.local/backend/v2/internal/application/events"
	appgeneration "gxb.local/backend/v2/internal/application/generation"
	appi5 "gxb.local/backend/v2/internal/application/i5"
	"gxb.local/backend/v2/internal/domain/character"
	"gxb.local/backend/v2/internal/domain/events"
	d "gxb.local/backend/v2/internal/domain/events/wavee8e"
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

type fakeHeroes struct {
	heroes       []character.Hero
	serverOwners int64
}

func (f fakeHeroes) ListHeroesTx(context.Context, tx.Queryer, identity.PlayerID) ([]character.Hero, error) {
	return f.heroes, nil
}

func (f fakeHeroes) CountOriginOwnersOnServerTx(context.Context, tx.Queryer, int64, int64) (int64, error) {
	return f.serverOwners, nil
}

type fakeClaims struct {
	rows        []appevents.Claim
	stored      *appevents.Claim
	inserted    *appevents.Claim
	serverCount int64
}

func (f *fakeClaims) ClaimsForPlayerTx(context.Context, tx.Queryer, int64, int64, int) ([]appevents.Claim, error) {
	return f.rows, nil
}
func (f *fakeClaims) ClaimTx(context.Context, tx.Queryer, int64, int64, int64, string) (*appevents.Claim, error) {
	return f.stored, nil
}
func (f *fakeClaims) InsertClaimTx(_ context.Context, _ tx.Tx, claim appevents.Claim) (appevents.Claim, bool, error) {
	f.inserted = &claim
	f.stored = &claim
	f.rows = append(f.rows, claim)
	return claim, true, nil
}
func (f *fakeClaims) CountOccurrenceTierPlayersTx(context.Context, tx.Queryer, int64, string, []int64) (int64, error) {
	return f.serverCount, nil
}
func (f *fakeClaims) UpdateClaimReplyTx(_ context.Context, _ tx.Tx, claim appevents.Claim, body json.RawMessage) error {
	claim.AwardBody = body
	f.stored = &claim
	for index := range f.rows {
		if f.rows[index].Tier == claim.Tier {
			f.rows[index] = claim
			return nil
		}
	}
	f.rows = append(f.rows, claim)
	return nil
}

type fakeGifts struct {
	lines []events.RewardLine
	found bool
}

func (f fakeGifts) GiftTxAtRevision(context.Context, tx.Queryer, string, int64) ([]events.RewardLine, bool, error) {
	return f.lines, f.found, nil
}

type fakeSettler struct{}

func (fakeSettler) SettleGrantTx(context.Context, tx.Tx, identity.ActorContext, grant.Plan, operation.Context, appi5.GrantTxOptions) (appi5.GrantResult, error) {
	return appi5.GrantResult{}, nil
}

func itemLines() []events.RewardLine {
	return []events.RewardLine{{Kind: events.RewardKindItem, ItemID: 50001002, Amount: 10}}
}

func testChild(activityID int64, claims *fakeClaims, heroes fakeHeroes) Child {
	return Child{
		ActivityID: activityID,
		Claims:     claims,
		Heroes:     heroes,
		Gifts:      fakeGifts{lines: itemLines(), found: true},
		Entitlements: appevents.Entitlements{
			Claims: claims, Grant: appevents.ChoiceGrant{Grants: fakeSettler{}},
		},
	}
}

func testScope(t *testing.T, activityID int64) appevents.MutationScope {
	t.Helper()
	op, err := (operation.Factory{Clock: clock.System{}}).New(policy.Set{})
	if err != nil {
		t.Fatal(err)
	}
	at := time.Now().UTC()
	timed, err := appgeneration.NewTimedOperation(op, at)
	if err != nil {
		t.Fatal(err)
	}
	end := at.Add(time.Hour)
	return appevents.MutationScope{
		Tx:              fakeTx{},
		Actor:           identity.ActorContext{PlayerID: 7, LogicalServerID: 1},
		TimedOperation:  timed,
		Occurrence:      events.Occurrence{ID: 9, ActivityID: activityID, StartsAt: at.Add(-time.Hour), EndsAt: &end, ClaimUntil: &end},
		ContentRevision: "revision",
	}
}

func TestDetailsProjectFactsAndClaims(t *testing.T) {
	claims := &fakeClaims{rows: []appevents.Claim{{Tier: 1, Period: appevents.PermanentPeriod()}}}
	child := testChild(d.TrainingActivityID, claims, fakeHeroes{heroes: []character.Hero{
		// The instance id differs from the client table id: ownership must match
		// OriginTableID, not the awakening-dependent PartnerID.
		{PartnerID: 9000001, OriginTableID: d.TrainingPartnerID, Star: 4, Level: 80, Color: 12},
	}})
	scope := testScope(t, d.TrainingActivityID)
	details, err := child.DetailsTx(context.Background(), fakeQueryer{}, scope.Actor.PlayerID, scope.Occurrence, scope.TimedOperation.DecisionAt())
	if err != nil {
		t.Fatal(err)
	}
	list := details["mission_list"].([]map[string]any)
	if list[0]["count"] != int64(0) || list[0]["is_complete"] != int64(0) || list[1]["is_complete"] != int64(0) {
		t.Fatalf("1140 unscoped battle rows = %#v", list[:2])
	}
	if list[2]["count"] != int64(4) || list[2]["is_complete"] != int64(1) {
		t.Fatalf("1140 star row = %#v", list[2])
	}
	awards := details["base_info"].(map[string]any)["is_awards"].([]int64)
	if awards[0] != 1 {
		t.Fatalf("1140 is_awards = %#v", awards)
	}

	cv := testChild(d.CvWarmupActivityID, &fakeClaims{rows: []appevents.Claim{{Tier: d.ShareRowID, Period: appevents.PermanentPeriod()}}}, fakeHeroes{})
	cvDetails, err := cv.DetailsTx(context.Background(), fakeQueryer{}, scope.Actor.PlayerID, events.Occurrence{ID: 10, ActivityID: d.CvWarmupActivityID, StartsAt: scope.Occurrence.StartsAt}, scope.TimedOperation.DecisionAt())
	if err != nil {
		t.Fatal(err)
	}
	if cvDetails["base_info"].(map[string]any)["is_awarded"] != int64(1) {
		t.Fatalf("1164 base_info = %#v", cvDetails["base_info"])
	}
}

func TestSkinWarmupDetailsReadTheServerWideCount(t *testing.T) {
	child := testChild(d.SkinWarmup2ActivityID, &fakeClaims{serverCount: 7}, fakeHeroes{})
	scope := testScope(t, d.SkinWarmup2ActivityID)
	details, err := child.DetailsTx(context.Background(), fakeQueryer{}, scope.Actor.PlayerID, scope.Occurrence, scope.TimedOperation.DecisionAt())
	if err != nil {
		t.Fatal(err)
	}
	if details["server_count"] != int64(7) {
		t.Fatalf("server_count = %#v", details["server_count"])
	}
}

func TestClaimRefusesWrongRequestShapes(t *testing.T) {
	child := testChild(d.TrainingActivityID, &fakeClaims{}, fakeHeroes{})
	scope := testScope(t, d.TrainingActivityID)
	if _, err := child.ClaimRewardTx(context.Background(), scope, appevents.RewardRequest{ActivityID: d.TrainingActivityID}); !errors.Is(err, appevents.ErrClaimMalformed) {
		t.Fatalf("1140 no award = %v", err)
	}
	if _, err := child.ClaimRewardTx(context.Background(), scope, appevents.RewardRequest{ActivityID: d.TrainingActivityID, AwardID: 1, HasAward: true, Choice: 2}); !errors.Is(err, appevents.ErrClaimMalformed) {
		t.Fatalf("1140 choice = %v", err)
	}
	cv := testChild(d.CvWarmupActivityID, &fakeClaims{}, fakeHeroes{})
	if _, err := cv.ClaimRewardTx(context.Background(), scope, appevents.RewardRequest{ActivityID: d.CvWarmupActivityID, AwardID: 1, HasAward: true}); !errors.Is(err, appevents.ErrClaimMalformed) {
		t.Fatalf("1164 award = %v", err)
	}
}

func TestClaimIncompleteMissionRefuses(t *testing.T) {
	child := testChild(d.TrainingActivityID, &fakeClaims{}, fakeHeroes{})
	scope := testScope(t, d.TrainingActivityID)
	if _, err := child.ClaimRewardTx(context.Background(), scope, appevents.RewardRequest{ActivityID: d.TrainingActivityID, AwardID: 1, HasAward: true}); !errors.Is(err, appevents.ErrClaimRejected) {
		t.Fatalf("incomplete mission = %v", err)
	}
}

func TestClaimCompleteMissionGrantsGift(t *testing.T) {
	child := testChild(d.TrainingActivityID, &fakeClaims{}, fakeHeroes{heroes: []character.Hero{
		{PartnerID: 9000001, OriginTableID: d.TrainingPartnerID, Star: 5, Level: 1, Color: 1},
	}})
	scope := testScope(t, d.TrainingActivityID)
	result, err := child.ClaimRewardTx(context.Background(), scope, appevents.RewardRequest{ActivityID: d.TrainingActivityID, AwardID: 4, HasAward: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Awards) != 1 || result.BaseInfo == nil {
		t.Fatalf("claim result = %#v", result)
	}
	if awards := result.BaseInfo["is_awards"].([]int64); awards[3] != 1 {
		t.Fatalf("claim base_info = %#v", result.BaseInfo)
	}
	// A fresh operation hitting the stored entitlement returns the stored
	// awards and the refreshed projection instead of a refusal.
	duplicate, err := child.ClaimRewardTx(context.Background(), scope, appevents.RewardRequest{ActivityID: d.TrainingActivityID, AwardID: 4, HasAward: true})
	if err != nil {
		t.Fatalf("fresh duplicate = %v", err)
	}
	if len(duplicate.Awards) != 1 || duplicate.BaseInfo == nil {
		t.Fatalf("fresh duplicate result = %#v", duplicate)
	}
}

func TestShareClaimInsertsOnePermanentRow(t *testing.T) {
	claims := &fakeClaims{}
	child := testChild(d.CvWarmupActivityID, claims, fakeHeroes{})
	scope := testScope(t, d.CvWarmupActivityID)
	first, err := child.ClaimRewardTx(context.Background(), scope, appevents.RewardRequest{ActivityID: d.CvWarmupActivityID})
	if err != nil {
		t.Fatal(err)
	}
	if claims.inserted == nil || claims.inserted.Tier != d.ShareRowID || claims.inserted.Period != appevents.PermanentPeriod() {
		t.Fatalf("inserted = %#v", claims.inserted)
	}
	if len(first.Awards) != 0 || first.BaseInfo["is_awarded"] != int64(1) {
		t.Fatalf("first share reply = %#v", first)
	}
	replay, err := child.ClaimRewardTx(context.Background(), scope, appevents.RewardRequest{ActivityID: d.CvWarmupActivityID})
	if err != nil {
		t.Fatal(err)
	}
	if len(replay.Awards) != 0 || replay.BaseInfo["is_awarded"] != int64(1) {
		t.Fatalf("replayed share reply = %#v", replay)
	}
}

func TestModuleNoAwardAndCatalogue(t *testing.T) {
	cv := testChild(d.CvWarmupActivityID, &fakeClaims{}, fakeHeroes{})
	if !cv.AllowsNoAwardClaim() {
		t.Fatal("1164 must accept the no-award request")
	}
	if testChild(d.TrainingActivityID, &fakeClaims{}, fakeHeroes{}).AllowsNoAwardClaim() {
		t.Fatal("1140 must require award_id")
	}
	module := Module(cv)
	if module.ActivityID != d.CvWarmupActivityID || module.Details == nil || module.Minigame == nil ||
		module.TransactionalClaims == nil || module.Catalogue == nil {
		t.Fatalf("module = %#v", module)
	}
	if err := cv.CheckCatalogueTx(context.Background(), fakeQueryer{}, d.CvWarmupActivityID, "revision"); err != nil {
		t.Fatalf("1164 catalogue = %v", err)
	}
	missing := testChild(d.TrainingActivityID, &fakeClaims{}, fakeHeroes{})
	missing.Gifts = fakeGifts{found: false}
	if err := missing.CheckCatalogueTx(context.Background(), fakeQueryer{}, d.TrainingActivityID, "revision"); !errors.Is(err, appevents.ErrCatalogueMissing) {
		t.Fatalf("missing gift catalogue = %v", err)
	}
}

func TestTrainingServerCountReadsPartnerOwnersOnServer(t *testing.T) {
	claims := &fakeClaims{}
	child := testChild(d.TrainingActivityID, claims, fakeHeroes{serverOwners: 200, heroes: []character.Hero{
		{PartnerID: 9000001, OriginTableID: d.TrainingPartnerID, Star: 1, Level: 1, Color: 1},
	}})
	scope := testScope(t, d.TrainingActivityID)
	details, err := child.DetailsTx(context.Background(), fakeQueryer{}, scope.Actor.PlayerID, scope.Occurrence, scope.TimedOperation.DecisionAt())
	if err != nil {
		t.Fatal(err)
	}
	list := details["mission_list"].([]map[string]any)
	for index := 4; index < 8; index++ {
		if list[index]["count"] != int64(200) {
			t.Fatalf("1140 server row %d count = %#v", index+1, list[index])
		}
	}
	if list[4]["is_complete"] != int64(1) || list[6]["is_complete"] != int64(1) || list[7]["is_complete"] != int64(0) {
		t.Fatalf("1140 server row completion = %#v", list[4:8])
	}
}
