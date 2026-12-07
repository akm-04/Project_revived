package monthcard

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
	d "gxb.local/backend/v2/internal/domain/events/monthcard"
	"gxb.local/backend/v2/internal/domain/grant"
	"gxb.local/backend/v2/internal/domain/identity"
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

type fakeLedger struct {
	rows []appevents.Claim
}

func (f *fakeLedger) ClaimsForPlayerTx(_ context.Context, _ tx.Queryer, playerID, occurrenceID int64, _ int) ([]appevents.Claim, error) {
	out := make([]appevents.Claim, 0, len(f.rows))
	for _, row := range f.rows {
		if row.PlayerID == playerID && row.OccurrenceID == occurrenceID {
			out = append(out, row)
		}
	}
	return out, nil
}

func (f *fakeLedger) ClaimTx(_ context.Context, _ tx.Queryer, playerID, occurrenceID, tier int64, period string) (*appevents.Claim, error) {
	for index := range f.rows {
		row := f.rows[index]
		if row.PlayerID == playerID && row.OccurrenceID == occurrenceID && row.Tier == tier && row.Period == period {
			return &f.rows[index], nil
		}
	}
	return nil, nil
}

func (f *fakeLedger) InsertClaimTx(_ context.Context, _ tx.Tx, claim appevents.Claim) (appevents.Claim, bool, error) {
	for _, row := range f.rows {
		if row.PlayerID == claim.PlayerID && row.OccurrenceID == claim.OccurrenceID &&
			row.Tier == claim.Tier && row.Period == claim.Period {
			return row, false, nil
		}
	}
	f.rows = append(f.rows, claim)
	return claim, true, nil
}

func (f *fakeLedger) PeriodClaimOutsideOccurrenceTx(_ context.Context, _ tx.Queryer, playerID, occurrenceID, tier int64, period string) (bool, error) {
	for _, row := range f.rows {
		if row.PlayerID == playerID && row.OccurrenceID != occurrenceID && row.Tier == tier && row.Period == period {
			return true, nil
		}
	}
	return false, nil
}

func (f *fakeLedger) UpdateClaimReplyTx(_ context.Context, _ tx.Tx, claim appevents.Claim, body json.RawMessage) error {
	for index := range f.rows {
		if f.rows[index].Tier == claim.Tier && f.rows[index].Period == claim.Period {
			f.rows[index].AwardBody = body
			f.rows[index].PayloadVersion = claim.PayloadVersion
		}
	}
	return nil
}

type fakeGifts struct{}

func (fakeGifts) GiftTxAtRevision(_ context.Context, _ tx.Queryer, _ string, giftID int64) ([]events.RewardLine, bool, error) {
	return []events.RewardLine{{Kind: events.RewardKindItem, ItemID: 50001015, Amount: 10}}, giftID == d.GiftID, nil
}

type fakeGrants struct {
	plans []grant.Plan
}

func (f *fakeGrants) SettleGrantTx(_ context.Context, _ tx.Tx, _ identity.ActorContext, plan grant.Plan, _ operation.Context, _ appi5.GrantTxOptions) (appi5.GrantResult, error) {
	f.plans = append(f.plans, plan)
	return appi5.GrantResult{}, nil
}

type fakePrivileges struct {
	active bool
	err    error
}

func (f fakePrivileges) SnapshotTx(context.Context, tx.Queryer, identity.PlayerID, time.Time) (appi5.PrivilegeSnapshot, error) {
	if f.err != nil {
		return appi5.PrivilegeSnapshot{}, f.err
	}
	return appi5.PrivilegeSnapshot{MonthCardActive: f.active}, nil
}

func newChild(ledger *fakeLedger) (Child, *fakeGrants) {
	grants := &fakeGrants{}
	return Child{Claims: ledger, Gifts: fakeGifts{}, Privileges: fakePrivileges{active: true},
		Entitlements: appevents.Entitlements{Claims: ledger, Grant: appevents.ChoiceGrant{Grants: grants}}}, grants
}

func assetTime() time.Time {
	return time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
}

func occurrenceAt(at time.Time) events.Occurrence {
	return events.Occurrence{ID: 55, LogicalServerID: 1, ActivityID: d.ActivityID, StartsAt: at.Add(-time.Hour)}
}

func scopeAt(t *testing.T, at time.Time) appevents.MutationScope {
	t.Helper()
	return scopeFor(t, at, occurrenceAt(at))
}

func scopeFor(t *testing.T, at time.Time, occurrence events.Occurrence) appevents.MutationScope {
	t.Helper()
	var id ids.UUID
	id[15] = 9
	timed, err := generation.NewTimedOperation(operation.Context{ID: id, StartedAt: at}, at)
	if err != nil {
		t.Fatal(err)
	}
	return appevents.MutationScope{
		Tx: testTx{}, Actor: identity.ActorContext{PlayerID: 100001, LogicalServerID: 1}, TimedOperation: timed,
		Occurrence: occurrence,
		Definition: appevents.DefinitionRecord{ActivityID: d.ActivityID, ContentRevision: "content",
			Body: events.Definition{ActivityID: d.ActivityID, Revision: 1, Archetype: events.ArchetypeMinigame}},
		ContentRevision: "content", GrantOperation: operation.Context{ID: id, StartedAt: at},
	}
}

func TestDetailsReadTheCurrentWindow(t *testing.T) {
	at := assetTime()
	ledger := &fakeLedger{}
	child, _ := newChild(ledger)
	details, err := child.DetailsTx(context.Background(), testTx{}, 100001, occurrenceAt(at), at)
	if err != nil {
		t.Fatal(err)
	}
	if details["is_awarded"] != int64(0) || details["created_time"] != d.WindowStart(at).Unix() {
		t.Fatalf("details = %#v", details)
	}
	occurrence := occurrenceAt(at)
	ledger.rows = []appevents.Claim{{PlayerID: 100001, OccurrenceID: occurrence.ID, Tier: 1, Period: d.WindowPeriod(at)}}
	details, err = child.DetailsTx(context.Background(), testTx{}, 100001, occurrence, at)
	if err != nil {
		t.Fatal(err)
	}
	if details["is_awarded"] != int64(1) {
		t.Fatalf("claimed details = %#v", details)
	}
}

func TestClaimGrantsTheGiftOncePerWindow(t *testing.T) {
	at := assetTime()
	ledger := &fakeLedger{}
	child, grants := newChild(ledger)
	result, err := child.ClaimRewardTx(context.Background(), scopeAt(t, at), appevents.RewardRequest{ActivityID: d.ActivityID})
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Awards) != 1 || result.Awards[0]["table_id"] != int64(50001015) || result.Awards[0]["item_num"] != int64(10) {
		t.Fatalf("awards = %#v", result.Awards)
	}
	if len(grants.plans) != 1 || grants.plans[0].Lines[0].ItemID != 50001015 {
		t.Fatalf("plans = %+v", grants.plans)
	}
	if len(ledger.rows) != 1 || ledger.rows[0].Period != d.WindowPeriod(at) {
		t.Fatalf("rows = %+v", ledger.rows)
	}
	again, err := child.ClaimRewardTx(context.Background(), scopeAt(t, at), appevents.RewardRequest{ActivityID: d.ActivityID})
	if err != nil {
		t.Fatal(err)
	}
	if len(again.Awards) != 1 || len(grants.plans) != 1 {
		t.Fatalf("duplicate granted again: %#v %d", again.Awards, len(grants.plans))
	}
}

func TestClaimRefusesAcrossAdjacentOccurrencesInOneWindow(t *testing.T) {
	at := assetTime()
	ledger := &fakeLedger{}
	child, grants := newChild(ledger)
	first := occurrenceAt(at)
	if _, err := child.ClaimRewardTx(context.Background(), scopeFor(t, at, first), appevents.RewardRequest{ActivityID: d.ActivityID}); err != nil {
		t.Fatal(err)
	}
	second := first
	second.ID = 56
	if _, err := child.ClaimRewardTx(context.Background(), scopeFor(t, at, second), appevents.RewardRequest{ActivityID: d.ActivityID}); !errors.Is(err, appevents.ErrClaimRejected) {
		t.Fatalf("second occurrence err = %v", err)
	}
	if len(ledger.rows) != 1 || len(grants.plans) != 1 {
		t.Fatalf("second occurrence granted again: rows=%d plans=%d", len(ledger.rows), len(grants.plans))
	}
	details, err := child.DetailsTx(context.Background(), testTx{}, 100001, second, at)
	if err != nil {
		t.Fatal(err)
	}
	if details["is_awarded"] != int64(1) {
		t.Fatalf("second occurrence details = %#v", details)
	}
}

func TestClaimRefusesWithoutActiveMonthCard(t *testing.T) {
	at := assetTime()
	ledger := &fakeLedger{}
	child, grants := newChild(ledger)
	child.Privileges = fakePrivileges{active: false}
	if _, err := child.ClaimRewardTx(context.Background(), scopeAt(t, at), appevents.RewardRequest{ActivityID: d.ActivityID}); !errors.Is(err, appevents.ErrClaimRejected) {
		t.Fatalf("inactive card err = %v", err)
	}
	if len(ledger.rows) != 0 || len(grants.plans) != 0 {
		t.Fatalf("inactive card mutated state: rows=%d plans=%d", len(ledger.rows), len(grants.plans))
	}
}

func TestClaimRejectsAwardShape(t *testing.T) {
	at := assetTime()
	child, _ := newChild(&fakeLedger{})
	if _, err := child.ClaimRewardTx(context.Background(), scopeAt(t, at),
		appevents.RewardRequest{ActivityID: d.ActivityID, AwardID: 1, HasAward: true}); !errors.Is(err, appevents.ErrClaimMalformed) {
		t.Fatalf("award shape = %v", err)
	}
	if err := child.CheckCatalogueTx(context.Background(), testTx{}, d.ActivityID, "content"); err != nil {
		t.Fatalf("catalogue = %v", err)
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
