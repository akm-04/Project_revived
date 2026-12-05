package smallmonthcard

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
	d "gxb.local/backend/v2/internal/domain/events/smallmonthcard"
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
	rows      []appevents.Claim
	loseWater bool
}

func (f *fakeLedger) ClaimsForPlayerTx(context.Context, tx.Queryer, int64, int64, int) ([]appevents.Claim, error) {
	return append([]appevents.Claim(nil), f.rows...), nil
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
		if row.Tier == claim.Tier && row.Period == claim.Period {
			return row, false, nil
		}
	}
	if claim.Tier == d.WaterTier && f.loseWater {
		return claim, false, nil
	}
	f.rows = append(f.rows, claim)
	return claim, true, nil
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

type fakeGrants struct {
	plans []grant.Plan
}

func (f *fakeGrants) SettleGrantTx(_ context.Context, _ tx.Tx, _ identity.ActorContext, plan grant.Plan, _ operation.Context, _ appi5.GrantTxOptions) (appi5.GrantResult, error) {
	f.plans = append(f.plans, plan)
	return appi5.GrantResult{}, nil
}

func newChild(ledger *fakeLedger) (*Child, *fakeGrants) {
	grants := &fakeGrants{}
	return &Child{
		Claims:       ledger,
		Entitlements: appevents.Entitlements{Claims: ledger, Grant: appevents.ChoiceGrant{Grants: grants}},
	}, grants
}

func actorContext() identity.ActorContext {
	return identity.ActorContext{PlayerID: 100001, LogicalServerID: 1}
}

func scopeAt(t *testing.T, at time.Time) appevents.MutationScope {
	t.Helper()
	var id ids.UUID
	id[15] = 9
	timed, err := generation.NewTimedOperation(operation.Context{ID: id, StartedAt: at}, at)
	if err != nil {
		t.Fatal(err)
	}
	occurrence := events.Occurrence{ID: 55, LogicalServerID: 1, ActivityID: d.ActivityID, StartsAt: at.Add(-time.Hour)}
	return appevents.MutationScope{
		Tx: testTx{}, Actor: actorContext(), TimedOperation: timed, Occurrence: occurrence,
		Definition: appevents.DefinitionRecord{ActivityID: d.ActivityID, ContentRevision: "content",
			Body: events.Definition{ActivityID: d.ActivityID, Revision: 1, Archetype: events.ArchetypeMinigame}},
		ContentRevision: "content", GrantOperation: operation.Context{ID: id, StartedAt: at},
	}
}

func day(offset int) time.Time {
	return time.Date(2026, 12, 1+offset, 12, 0, 0, 0, time.UTC)
}

type waterDetails struct {
	Step      int64 `json:"step"`
	GrowDay   int64 `json:"grow_day"`
	DayCount  int64 `json:"day_count"`
	IsLogin   int64 `json:"is_login"`
	IsAwarded int64 `json:"is_awarded"`
}

func decodeWater(t *testing.T, raw []byte) waterDetails {
	t.Helper()
	var details waterDetails
	if err := json.Unmarshal(raw, &details); err != nil {
		t.Fatal(err)
	}
	return details
}

func TestWaterAdvancesOneDay(t *testing.T) {
	ledger := &fakeLedger{}
	child, _ := newChild(ledger)
	raw, err := child.water(context.Background(), scopeAt(t, day(0)))
	if err != nil {
		t.Fatal(err)
	}
	details := decodeWater(t, raw)
	if details.GrowDay != 1 || details.IsLogin != 1 || details.Step != 1 {
		t.Fatalf("details = %+v", details)
	}
	if len(ledger.rows) != 1 || ledger.rows[0].Tier != d.WaterTier || ledger.rows[0].Period != d.DayPeriod(day(0)) {
		t.Fatalf("rows = %+v", ledger.rows)
	}
	if _, err := child.water(context.Background(), scopeAt(t, day(0))); !errors.Is(err, appevents.ErrClaimRejected) {
		t.Fatalf("same-day water = %v", err)
	}
	if _, err := child.water(context.Background(), scopeAt(t, day(1))); err != nil {
		t.Fatalf("next-day water = %v", err)
	}
}

func TestWaterRipensAfterSevenDaysAndRefusesEighth(t *testing.T) {
	ledger := &fakeLedger{}
	child, _ := newChild(ledger)
	var last []byte
	for offset := 0; offset < int(d.GrowDays); offset++ {
		raw, err := child.water(context.Background(), scopeAt(t, day(offset)))
		if err != nil {
			t.Fatalf("water %d: %v", offset, err)
		}
		if offset < int(d.GrowDays)-1 {
			if details := decodeWater(t, raw); details.Step != 1 {
				t.Fatalf("step after %d = %d", offset, details.Step)
			}
		}
		last = raw
	}
	details := decodeWater(t, last)
	if details.Step != 2 || details.GrowDay != d.GrowDays {
		t.Fatalf("ripe details = %+v", details)
	}
	if _, err := child.water(context.Background(), scopeAt(t, day(6))); !errors.Is(err, appevents.ErrClaimRejected) {
		t.Fatalf("same-day water after ripe = %v", err)
	}
	if _, err := child.water(context.Background(), scopeAt(t, day(7))); !errors.Is(err, appevents.ErrClaimRejected) {
		t.Fatalf("water after ripe = %v", err)
	}
}

func TestWaterRefusesLostReservation(t *testing.T) {
	ledger := &fakeLedger{loseWater: true}
	child, _ := newChild(ledger)
	if _, err := child.water(context.Background(), scopeAt(t, day(0))); !errors.Is(err, appevents.ErrClaimRejected) {
		t.Fatalf("lost reservation = %v", err)
	}
}

func ripeLedger(claims int64) *fakeLedger {
	ledger := &fakeLedger{}
	for offset := 0; offset < int(d.GrowDays); offset++ {
		ledger.rows = append(ledger.rows, appevents.Claim{Tier: d.WaterTier, Period: d.DayPeriod(day(offset))})
	}
	for offset := 0; offset < int(claims); offset++ {
		ledger.rows = append(ledger.rows, appevents.Claim{Tier: d.ClaimTier, Period: d.DayPeriod(day(int(d.GrowDays) + offset))})
	}
	return ledger
}

func TestDailyClaimGrantsSixtyCrystal(t *testing.T) {
	ledger := ripeLedger(0)
	child, grants := newChild(ledger)
	at := day(int(d.GrowDays))
	result, err := child.ClaimRewardTx(context.Background(), scopeAt(t, at),
		appevents.RewardRequest{ActivityID: d.ActivityID})
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Awards) != 1 || result.Awards[0]["crystal"] != int64(60) {
		t.Fatalf("awards = %#v", result.Awards)
	}
	if len(grants.plans) != 1 || len(grants.plans[0].Lines) != 1 ||
		grants.plans[0].Lines[0].ResourceKey != "crystal" || grants.plans[0].Lines[0].Amount != 60 {
		t.Fatalf("plans = %+v", grants.plans)
	}
	if result.BaseInfo["step"] != int64(2) || result.BaseInfo["day_count"] != int64(1) ||
		result.BaseInfo["is_awarded"] != int64(1) {
		t.Fatalf("base_info = %#v", result.BaseInfo)
	}
}

func TestDailyClaimRefusals(t *testing.T) {
	request := appevents.RewardRequest{ActivityID: d.ActivityID}
	growing, _ := newChild(&fakeLedger{rows: []appevents.Claim{{Tier: d.WaterTier, Period: d.DayPeriod(day(0))}}})
	if _, err := growing.ClaimRewardTx(context.Background(), scopeAt(t, day(1)), request); !errors.Is(err, appevents.ErrClaimRejected) {
		t.Fatalf("unripe = %v", err)
	}

	done, _ := newChild(ripeLedger(d.ClaimDays))
	if _, err := done.ClaimRewardTx(context.Background(), scopeAt(t, day(int(d.GrowDays)+int(d.ClaimDays))), request); !errors.Is(err, appevents.ErrClaimRejected) {
		t.Fatalf("exhausted = %v", err)
	}

	today, _ := newChild(ripeLedger(1))
	if _, err := today.ClaimRewardTx(context.Background(), scopeAt(t, day(int(d.GrowDays))), request); !errors.Is(err, appevents.ErrClaimRejected) {
		t.Fatalf("same day = %v", err)
	}

	withAward, _ := newChild(ripeLedger(0))
	if _, err := withAward.ClaimRewardTx(context.Background(), scopeAt(t, day(int(d.GrowDays))),
		appevents.RewardRequest{ActivityID: d.ActivityID, AwardID: 1, HasAward: true}); !errors.Is(err, appevents.ErrClaimMalformed) {
		t.Fatalf("award shape = %v", err)
	}
}

func TestModuleRegistersAsTransactionalMinigame(t *testing.T) {
	modules, err := appevents.NewModules(Module(&Child{}))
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
