package wavee8a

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
	"gxb.local/backend/v2/internal/domain/events/sevenlogin"
	d "gxb.local/backend/v2/internal/domain/events/wavee8a"
	"gxb.local/backend/v2/internal/domain/grant"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/ids"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/tx"
)

type fakeQueryer struct{ tx.Tx }

type stateStore struct {
	state sevenlogin.State
	found bool
}

func (s *stateStore) ReadSevenLoginStateTx(context.Context, tx.Queryer, identity.PlayerID, int64) (sevenlogin.State, bool, error) {
	return s.state, s.found, nil
}
func (s *stateStore) PurgeSevenLoginSettledTx(context.Context, tx.Tx, time.Time, int) (int64, error) {
	return 0, nil
}

type claimList struct{ claims []appevents.Claim }

func (c *claimList) ClaimsForPlayerTx(context.Context, tx.Queryer, int64, int64, int) ([]appevents.Claim, error) {
	return c.claims, nil
}

type giftRows struct{ missing int64 }

func (g *giftRows) GiftTxAtRevision(_ context.Context, _ tx.Queryer, _ string, giftID int64) ([]events.RewardLine, bool, error) {
	if giftID == g.missing {
		return nil, false, nil
	}
	return []events.RewardLine{{Kind: events.RewardKindItem, ItemID: 50001015, Amount: 1}}, true, nil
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
func (l *claimLedger) ClaimsForPlayerTx(_ context.Context, _ tx.Queryer, playerID, occurrenceID int64, _ int) ([]appevents.Claim, error) {
	out := make([]appevents.Claim, 0, len(l.rows))
	for _, claim := range l.rows {
		if claim.PlayerID == playerID && claim.OccurrenceID == occurrenceID {
			out = append(out, claim)
		}
	}
	return out, nil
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
	child   *Child
	store   *stateStore
	ledger  *claimLedger
	settler *countingSettler
	scope   appevents.MutationScope
}

func newFixture(t *testing.T, activityID int64, state sevenlogin.State, found bool) *fixture {
	t.Helper()
	store := &stateStore{state: state, found: found}
	ledger := newLedger()
	settler := &countingSettler{}
	child := &Child{
		ActivityID: activityID, Store: store, Claims: ledger, Gifts: &giftRows{},
		Entitlements: appevents.Entitlements{Claims: ledger, Grant: appevents.ChoiceGrant{Grants: settler}},
	}
	timed, err := generation.NewTimedOperation(operation.Context{ID: mustID(t), StartedAt: time.Now().UTC()}, time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	occurrence := events.Occurrence{ID: 9, ActivityID: activityID, StartsAt: time.Now().UTC().Add(-time.Hour)}
	return &fixture{child: child, store: store, ledger: ledger, settler: settler,
		scope: appevents.MutationScope{Tx: fakeQueryer{}, TimedOperation: timed, Occurrence: occurrence,
			Actor: identity.ActorContext{PlayerID: 7, LogicalServerID: 1}, ContentRevision: "rev"}}
}

func (f *fixture) claim(request appevents.RewardRequest) (appevents.ClaimResult, error) {
	return f.child.ClaimRewardTx(context.Background(), f.scope, request)
}

func (f *fixture) claims() []appevents.Claim {
	out := make([]appevents.Claim, 0, len(f.ledger.rows))
	for _, claim := range f.ledger.rows {
		out = append(out, claim)
	}
	return out
}

func TestDetailsProjectEveryLoginGiftWindow(t *testing.T) {
	occurrence := events.Occurrence{ID: 9, ActivityID: d.SpringLoginActivityID, StartsAt: time.Now().UTC()}
	for _, activityID := range []int64{d.SpringLoginActivityID, d.PeaceLoginActivityID, d.SakuraLoginActivityID} {
		occurrence.ActivityID = activityID
		child := &Child{
			ActivityID: activityID,
			Store:      &stateStore{state: sevenlogin.State{LoginDays: 1, LastLoginDay: 100}, found: true},
			Claims:     &claimList{},
		}
		details, err := child.DetailsTx(context.Background(), fakeQueryer{}, 7, occurrence, time.Now().UTC())
		if err != nil {
			t.Fatalf("%d details: %v", activityID, err)
		}
		if details["can_award"] != int64(1) || details["is_awarded"] != int64(0) {
			t.Fatalf("%d day1 details = %#v", activityID, details)
		}
	}
}

func TestSpringClaimNeedsTheNextGiftIdAndDoesNotGrantTwice(t *testing.T) {
	f := newFixture(t, d.SpringLoginActivityID, sevenlogin.State{LoginDays: 1, LastLoginDay: 100}, true)
	if _, err := f.claim(appevents.RewardRequest{ActivityID: d.SpringLoginActivityID, AwardID: 90006002, HasAward: true}); !errors.Is(err, appevents.ErrClaimRejected) {
		t.Fatalf("wrong day gift err = %v", err)
	}
	if _, err := f.claim(appevents.RewardRequest{ActivityID: d.SpringLoginActivityID, AwardID: 123, HasAward: true}); !errors.Is(err, appevents.ErrClaimMalformed) {
		t.Fatalf("unknown gift err = %v", err)
	}
	if _, err := f.claim(appevents.RewardRequest{ActivityID: d.SpringLoginActivityID}); !errors.Is(err, appevents.ErrClaimMalformed) {
		t.Fatalf("missing award id err = %v", err)
	}
	result, err := f.claim(appevents.RewardRequest{ActivityID: d.SpringLoginActivityID, AwardID: 90006001, HasAward: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Awards) != 1 || len(f.claims()) != 1 || f.settler.calls != 1 {
		t.Fatalf("first spring claim awards=%#v claims=%d grants=%d", result.Awards, len(f.claims()), f.settler.calls)
	}
	if _, err := f.claim(appevents.RewardRequest{ActivityID: d.SpringLoginActivityID, AwardID: 90006001, HasAward: true}); !errors.Is(err, appevents.ErrClaimRejected) {
		t.Fatalf("replay err = %v", err)
	}
	if len(f.claims()) != 1 || f.settler.calls != 1 {
		t.Fatalf("replay granted again: claims=%d grants=%d", len(f.claims()), f.settler.calls)
	}
	f.store.state = sevenlogin.State{LoginDays: 2, LastLoginDay: 101}
	if _, err := f.claim(appevents.RewardRequest{ActivityID: d.SpringLoginActivityID, AwardID: 90006002, HasAward: true}); err != nil {
		t.Fatalf("day2 claim: %v", err)
	}
	if len(f.claims()) != 2 || f.settler.calls != 2 {
		t.Fatalf("day2 claims=%d grants=%d", len(f.claims()), f.settler.calls)
	}
}

func TestPeaceClaimUpdatesPipeFlagsUntilTheTableIsComplete(t *testing.T) {
	f := newFixture(t, d.PeaceLoginActivityID, sevenlogin.State{LoginDays: 1, LastLoginDay: 100}, true)
	if _, err := f.claim(appevents.RewardRequest{ActivityID: d.PeaceLoginActivityID}); err != nil {
		t.Fatalf("day1 claim: %v", err)
	}
	details := mustDetails(t, f, d.PeaceLoginActivityID)
	if details["day_count"] != int64(1) || details["is_awards"] != "1|0|0" || details["is_awarded"] != int64(1) || details["can_award"] != int64(0) {
		t.Fatalf("peace after day1 = %#v", details)
	}
	f.store.state = sevenlogin.State{LoginDays: 2, LastLoginDay: 101}
	if _, err := f.claim(appevents.RewardRequest{ActivityID: d.PeaceLoginActivityID}); err != nil {
		t.Fatalf("day2 claim: %v", err)
	}
	details = mustDetails(t, f, d.PeaceLoginActivityID)
	if details["is_awards"] != "1|1|0" || details["can_award"] != int64(0) || details["is_awarded"] != int64(1) {
		t.Fatalf("peace after day2 = %#v", details)
	}
	f.store.state = sevenlogin.State{LoginDays: 3, LastLoginDay: 102}
	if _, err := f.claim(appevents.RewardRequest{ActivityID: d.PeaceLoginActivityID}); err != nil {
		t.Fatalf("day3 claim: %v", err)
	}
	details = mustDetails(t, f, d.PeaceLoginActivityID)
	if details["is_awards"] != "1|1|1" || details["is_awarded"] != int64(1) || details["can_award"] != int64(0) {
		t.Fatalf("peace complete = %#v", details)
	}
	if _, err := f.claim(appevents.RewardRequest{ActivityID: d.PeaceLoginActivityID}); !errors.Is(err, appevents.ErrClaimRejected) {
		t.Fatalf("completed table err = %v", err)
	}
	if len(f.claims()) != 3 || f.settler.calls != 3 {
		t.Fatalf("completed claims=%d grants=%d", len(f.claims()), f.settler.calls)
	}
}

func TestSakuraClaimUpdatesAwardCountAndFlags(t *testing.T) {
	f := newFixture(t, d.SakuraLoginActivityID, sevenlogin.State{LoginDays: 2, LastLoginDay: 101}, true)
	for range 2 {
		if _, err := f.claim(appevents.RewardRequest{ActivityID: d.SakuraLoginActivityID}); err != nil {
			t.Fatalf("sakura claim: %v", err)
		}
	}
	details := mustDetails(t, f, d.SakuraLoginActivityID)
	if details["day_count"] != int64(2) || details["award_count"] != int64(2) ||
		details["is_awards"] != "1|1|0|0|0|0|0" || details["is_awarded"] != int64(1) || details["can_award"] != int64(0) {
		t.Fatalf("sakura details = %#v", details)
	}
	if _, err := f.claim(appevents.RewardRequest{ActivityID: d.SakuraLoginActivityID}); !errors.Is(err, appevents.ErrClaimRejected) {
		t.Fatalf("uncounted day err = %v", err)
	}
}

func mustDetails(t *testing.T, f *fixture, activityID int64) map[string]any {
	t.Helper()
	occurrence := f.scope.Occurrence
	details, err := f.child.ExactDetailsTx(context.Background(), fakeQueryer{}, 7, occurrence, appevents.DefinitionRecord{}, time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	return details
}

func TestCatalogueRequiresEveryGift(t *testing.T) {
	child := &Child{ActivityID: d.SakuraLoginActivityID, Gifts: &giftRows{missing: 90006017}}
	if err := child.CheckCatalogueTx(context.Background(), fakeQueryer{}, d.SakuraLoginActivityID, "rev"); !errors.Is(err, appevents.ErrCatalogueMissing) {
		t.Fatalf("catalogue err = %v", err)
	}
	child.Gifts = &giftRows{}
	if err := child.CheckCatalogueTx(context.Background(), fakeQueryer{}, d.SakuraLoginActivityID, "rev"); err != nil {
		t.Fatal(err)
	}
}

func TestModulesRegister(t *testing.T) {
	var modules []appevents.Module
	for _, activityID := range ActivityIDs() {
		modules = append(modules, Module(&Child{ActivityID: activityID}))
	}
	if _, err := appevents.NewModules(modules...); err != nil {
		t.Fatal(err)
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
