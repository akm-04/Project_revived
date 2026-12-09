package rechargeboard

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"testing"
	"time"

	appevents "gxb.local/backend/v2/internal/application/events"
	"gxb.local/backend/v2/internal/application/generation"
	"gxb.local/backend/v2/internal/content/builtin"
	"gxb.local/backend/v2/internal/domain/events"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/clock"
	"gxb.local/backend/v2/internal/foundation/eventrechargeboard"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/policy"
	"gxb.local/backend/v2/internal/foundation/tx"
)

type fakeQueryer struct{}

func (fakeQueryer) QueryRow(context.Context, string, ...any) tx.Row { return nil }

// fakeTx embeds the interface so it satisfies tx.Tx without a live database;
// the fakes below never call through it.
type fakeTx struct{ tx.Tx }

type fakeContent struct {
	catalog  eventrechargeboard.Catalog
	err      error
	revision string
	calls    int
}

func (content *fakeContent) EventRechargeboardCatalogTx(_ context.Context, _ tx.Queryer, revision string) (eventrechargeboard.Catalog, error) {
	content.calls++
	content.revision = revision
	return content.catalog, content.err
}

type fakeClaimStore struct {
	stored map[string]appevents.Claim
	calls  int
	insert appevents.Claim
	won    bool
}

func claimKey(tier int64, period string) string { return fmt.Sprintf("%d|%s", tier, period) }

func (store *fakeClaimStore) ClaimTx(_ context.Context, _ tx.Queryer, _, _, tier int64, period string) (*appevents.Claim, error) {
	store.calls++
	if stored, found := store.stored[claimKey(tier, period)]; found {
		return &stored, nil
	}
	return nil, nil
}

func (store *fakeClaimStore) InsertClaimTx(context.Context, tx.Tx, appevents.Claim) (appevents.Claim, bool, error) {
	return store.insert, store.won, nil
}

func (store *fakeClaimStore) UpdateClaimReplyTx(context.Context, tx.Tx, appevents.Claim, json.RawMessage) error {
	return nil
}

type fakeCharges struct{ amount int64 }

func (charges fakeCharges) PlayerChargeTx(context.Context, tx.Queryer, identity.PlayerID, time.Time, time.Time) (int64, error) {
	return charges.amount, nil
}
func (fakeCharges) ServerChargeTx(context.Context, tx.Queryer, identity.LogicalServerID, time.Time, time.Time) (int64, error) {
	return 0, nil
}
func (fakeCharges) PlayerChargedTx(context.Context, tx.Queryer, identity.PlayerID, time.Time, time.Time) (bool, error) {
	return false, nil
}
func (fakeCharges) LifetimeChargeTx(context.Context, tx.Queryer, identity.PlayerID) (int64, bool, error) {
	return 0, false, nil
}

type fakeLevels struct {
	level int64
	found bool
}

func (levels fakeLevels) PlayerLevelTx(context.Context, tx.Queryer, identity.PlayerID) (int64, bool, error) {
	return levels.level, levels.found, nil
}

func catalog(t *testing.T) eventrechargeboard.Catalog {
	t.Helper()
	loaded, err := builtin.Load()
	if err != nil {
		t.Fatal(err)
	}
	return loaded.EventRechargeboard.Catalog
}

func fixtureChild(t *testing.T, activityID int64, charges int64, levels fakeLevels, store *fakeClaimStore) (Child, *fakeContent, events.Occurrence, time.Time) {
	t.Helper()
	content := &fakeContent{catalog: catalog(t)}
	child := Child{ActivityID: activityID, Content: content, Charges: fakeCharges{amount: charges}, Levels: levels,
		Entitlements: appevents.Entitlements{Claims: store}}
	start := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	occurrence := events.Occurrence{ID: 9, ActivityID: activityID, StartsAt: start}
	return child, content, occurrence, start.Add(time.Hour)
}

func TestExactDetailsTxReadsOnePeriodPerRow(t *testing.T) {
	store := &fakeClaimStore{stored: map[string]appevents.Claim{"8|permanent": {Choice: 1}}}
	child, content, occurrence, at := fixtureChild(t, eventrechargeboard.PetDayActivityID, 300, fakeLevels{level: 10, found: true}, store)
	details, err := child.ExactDetailsTx(context.Background(), fakeQueryer{}, identity.PlayerID(7), occurrence,
		appevents.DefinitionRecord{ContentRevision: "rev-a"}, at)
	if err != nil {
		t.Fatal(err)
	}
	if content.revision != "rev-a" || details["award_ids"] != "1|2|8" {
		t.Fatalf("details = %#v revision %q", details, content.revision)
	}
	if details["charge_count"] != int64(300) || details["can_award"] != "1|0|0" || details["is_awarded"] != "0|0|1" {
		t.Fatalf("details = %#v", details)
	}
	board, _ := content.catalog.Board(eventrechargeboard.PetDayActivityID)
	if store.calls != len(board.Rows) {
		t.Fatalf("claim reads = %d, want one per row (%d)", store.calls, len(board.Rows))
	}
}

// TestExactDetailsTxIgnoresThousandsOfHistoricalPeriods proves the daily read
// never walks the claim history: 1200 stored periods change no result and no
// read count. The shipped MaxClaimsLimit is 1000, so a history scan would have
// truncated the board.
func TestExactDetailsTxIgnoresThousandsOfHistoricalPeriods(t *testing.T) {
	stored := map[string]appevents.Claim{}
	for index := 0; index < 1200; index++ {
		period := fmt.Sprintf("old:%d", index)
		stored[claimKey(1, period)] = appevents.Claim{Choice: 1}
	}
	store := &fakeClaimStore{stored: stored}
	child, _, occurrence, at := fixtureChild(t, eventrechargeboard.NewDayChargeActivityID, 300, fakeLevels{level: 10, found: true}, store)
	details, err := child.ExactDetailsTx(context.Background(), fakeQueryer{}, identity.PlayerID(7), occurrence,
		appevents.DefinitionRecord{ContentRevision: "rev-a"}, at)
	if err != nil {
		t.Fatal(err)
	}
	if details["is_awards"] != "0|0|0|0|0|0" {
		t.Fatalf("details = %#v", details)
	}
	if store.calls != 6 {
		t.Fatalf("claim reads = %d, want six row probes", store.calls)
	}
}

func TestCheckCatalogueTx(t *testing.T) {
	child, content, _, _ := fixtureChild(t, eventrechargeboard.PetDayActivityID, 0, fakeLevels{}, &fakeClaimStore{})
	if err := child.CheckCatalogueTx(context.Background(), fakeQueryer{}, eventrechargeboard.PetDayActivityID, "rev-a"); err != nil {
		t.Fatalf("a pinned board refused: %v", err)
	}
	if err := child.CheckCatalogueTx(context.Background(), fakeQueryer{}, 1072, "rev-a"); !errors.Is(err, appevents.ErrCatalogueMissing) {
		t.Fatalf("another activity err = %v", err)
	}
	content.err = eventrechargeboard.ErrUnavailable
	if err := child.CheckCatalogueTx(context.Background(), fakeQueryer{}, eventrechargeboard.PetDayActivityID, "rev-a"); !errors.Is(err, appevents.ErrCatalogueMissing) {
		t.Fatalf("an absent catalogue err = %v", err)
	}
	fault := errors.New("catalogue read fault")
	content.err = fault
	if err := child.CheckCatalogueTx(context.Background(), fakeQueryer{}, eventrechargeboard.PetDayActivityID, "rev-a"); !errors.Is(err, fault) {
		t.Fatalf("an infrastructure fault err = %v", err)
	}
}

func TestModuleRegistersTheThreeBoards(t *testing.T) {
	store := &fakeClaimStore{}
	children := make([]appevents.Module, 0, 3)
	for _, activityID := range []int64{eventrechargeboard.PetDayActivityID, eventrechargeboard.NewDayChargeActivityID, eventrechargeboard.NewChargeActivityID} {
		child, _, _, _ := fixtureChild(t, activityID, 0, fakeLevels{}, store)
		children = append(children, Module(child))
	}
	if _, err := appevents.NewModules(append(appevents.CoreModules(), children...)...); err != nil {
		t.Fatalf("module registration: %v", err)
	}
}

func TestClaimRewardTxRefusesAFreshOffDayClaim(t *testing.T) {
	store := &fakeClaimStore{won: true, insert: appevents.Claim{Choice: 1}}
	child, _, occurrence, at := fixtureChild(t, eventrechargeboard.PetDayActivityID, 1000, fakeLevels{level: 10, found: true}, store)
	// Move the occurrence start back two game days so the decision instant is
	// day 3 while row 2 is a day-2 row.
	occurrence.StartsAt = at.Add(-48 * time.Hour)
	scope := appevents.MutationScope{Tx: fakeTx{}, Actor: identity.ActorContext{PlayerID: 7, LogicalServerID: 1},
		Occurrence: occurrence, ContentRevision: "rev-a"}
	scope.TimedOperation = timedOperation(t, at)
	_, err := child.ClaimRewardTx(context.Background(), scope, appevents.RewardRequest{ActivityID: eventrechargeboard.PetDayActivityID, AwardID: 1, Choice: 1, HasAward: true})
	if !errors.Is(err, appevents.ErrClaimRejected) {
		t.Fatalf("off-day claim err = %v, want a permanent refusal", err)
	}
}

func TestClaimRewardTxDuplicateReturnsStoredAwardsAndProjection(t *testing.T) {
	body, version, err := encodeStoredAwards([]map[string]any{{"table_id": int64(50001002), "item_num": int64(10)}})
	if err != nil {
		t.Fatal(err)
	}
	store := &fakeClaimStore{stored: map[string]appevents.Claim{
		claimKey(1, "permanent"): {Tier: 1, Period: "permanent", Choice: 1, AwardBody: body, PayloadVersion: version},
	}}
	child, _, occurrence, at := fixtureChild(t, eventrechargeboard.PetDayActivityID, 300, fakeLevels{level: 10, found: true}, store)
	scope := appevents.MutationScope{Tx: fakeTx{}, Actor: identity.ActorContext{PlayerID: 7, LogicalServerID: 1},
		Occurrence: occurrence, ContentRevision: "rev-a"}
	scope.TimedOperation = timedOperation(t, at)
	result, err := child.ClaimRewardTx(context.Background(), scope, appevents.RewardRequest{ActivityID: eventrechargeboard.PetDayActivityID, AwardID: 1, Choice: 1, HasAward: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Awards) != 1 || result.Awards[0]["item_num"] != float64(10) {
		t.Fatalf("duplicate awards = %#v", result.Awards)
	}
	if result.BaseInfo == nil || result.BaseInfo["is_awarded"] != "1|0|0" {
		t.Fatalf("duplicate projection = %#v", result.BaseInfo)
	}
}

func encodeStoredAwards(awards []map[string]any) (json.RawMessage, int16, error) {
	raw, err := json.Marshal(struct {
		Awards []map[string]any `json:"awards"`
	}{Awards: awards})
	return raw, 1, err
}

func timedOperation(t *testing.T, at time.Time) generation.TimedOperation {
	t.Helper()
	op, err := (operation.Factory{Clock: clock.System{}}).New(policy.Set{})
	if err != nil {
		t.Fatal(err)
	}
	timed, err := generation.NewTimedOperation(op, at)
	if err != nil {
		t.Fatal(err)
	}
	return timed
}
