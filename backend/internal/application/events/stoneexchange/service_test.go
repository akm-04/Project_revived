package stoneexchange

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	appevents "gxb.local/backend/v2/internal/application/events"
	"gxb.local/backend/v2/internal/application/generation"
	appi5 "gxb.local/backend/v2/internal/application/i5"
	"gxb.local/backend/v2/internal/domain/events"
	d "gxb.local/backend/v2/internal/domain/events/stoneexchange"
	"gxb.local/backend/v2/internal/domain/grant"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/domain/summon"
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

type fakeClaims struct{ rows []appevents.Claim }

func (f *fakeClaims) ClaimsForPlayerTx(context.Context, tx.Queryer, int64, int64, int) ([]appevents.Claim, error) {
	return append([]appevents.Claim(nil), f.rows...), nil
}

func (f *fakeClaims) InsertClaimTx(_ context.Context, _ tx.Tx, claim appevents.Claim) (appevents.Claim, bool, error) {
	for _, row := range f.rows {
		if row.Tier == claim.Tier && row.Period == claim.Period {
			return row, false, nil
		}
	}
	f.rows = append(f.rows, claim)
	return claim, true, nil
}

type fakeHeroes struct {
	catalog summon.Catalog
	err     error
}

func (f fakeHeroes) SummonCatalogTx(context.Context, tx.Queryer, string) (summon.Catalog, error) {
	return f.catalog, f.err
}

type fakeExchange struct {
	cost  appi5.MaterialCost
	lines []grant.Line
}

func (f *fakeExchange) PrepareMaterialExchangeGrantTx(_ context.Context, _ tx.Tx, _ identity.ActorContext, request appi5.MaterialExchangeRequest, _ operation.Context) (*appi5.PreparedMaterialExchange, error) {
	f.cost = request.Cost
	f.lines = request.Restoration.Lines
	return &appi5.PreparedMaterialExchange{}, nil
}

func (f *fakeExchange) ApplyMaterialExchangeTx(context.Context, tx.Tx, *appi5.PreparedMaterialExchange) (appi5.MaterialExchangeResult, error) {
	return appi5.MaterialExchangeResult{}, nil
}

func heroCatalog(t *testing.T) summon.Catalog {
	t.Helper()
	path := filepath.Join("..", "..", "..", "..", "internal", "content", "builtin", "generated", "summon_catalog.json")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var catalog summon.Catalog
	if err := json.Unmarshal(raw, &catalog); err != nil {
		t.Fatal(err)
	}
	if err := catalog.Validate(); err != nil {
		t.Fatal(err)
	}
	return catalog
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

func newChild(t *testing.T, claims *fakeClaims) (*Child, *fakeExchange) {
	exchange := &fakeExchange{}
	return &Child{
		Claims: claims, Heroes: fakeHeroes{catalog: heroCatalog(t)},
		Grant: appevents.ChoiceGrant{Exchange: exchange},
	}, exchange
}

func TestDetailsReadsBuyTimes(t *testing.T) {
	at := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	claims := &fakeClaims{rows: []appevents.Claim{
		{Tier: 1, Period: d.BuyPeriod(1)},
		{Tier: 1, Period: d.BuyPeriod(2)},
		{Tier: 1, Period: d.BuyPeriod(3)},
		{Tier: 1, Period: d.BuyPeriod(4)},
		{Tier: 1, Period: d.BuyPeriod(5)},
		{Tier: 3, Period: d.BuyPeriod(1)},
	}}
	child, _ := newChild(t, claims)
	details, err := child.DetailsTx(context.Background(), testTx{}, 100001, runningOccurrence(at), at)
	if err != nil {
		t.Fatal(err)
	}
	buyTimes := details["buy_times"].([]int64)
	if buyTimes[0] != 5 || buyTimes[2] != 1 || buyTimes[1] != 0 {
		t.Fatalf("buy_times = %v", buyTimes)
	}
}

func TestBuyDebitsStonesAndGrantsTickets(t *testing.T) {
	at := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	claims := &fakeClaims{}
	child, exchange := newChild(t, claims)
	raw, err := child.buy(context.Background(), scopeAt(t, at, runningOccurrence(at)), 1, 2)
	if err != nil {
		t.Fatal(err)
	}
	if len(exchange.cost.Stacks) != 1 || exchange.cost.Stacks[0].ItemID != 40001001 || exchange.cost.Stacks[0].Amount != 4 {
		t.Fatalf("cost = %+v", exchange.cost)
	}
	if len(exchange.lines) != 1 || exchange.lines[0].ItemID != d.NormalTicketID || exchange.lines[0].Amount != 2 {
		t.Fatalf("lines = %+v", exchange.lines)
	}
	if len(claims.rows) != 2 || claims.rows[0].Period != d.BuyPeriod(1) || claims.rows[1].Period != d.BuyPeriod(2) {
		t.Fatalf("claims = %+v", claims.rows)
	}
	var reply map[string]any
	if err := json.Unmarshal(raw, &reply); err != nil {
		t.Fatal(err)
	}
	award, ok := reply["awards"].(map[string]any)
	if !ok {
		t.Fatalf("reply = %s", raw)
	}
	if award["table_id"] != float64(d.NormalTicketID) || award["item_num"] != float64(2) {
		t.Fatalf("award = %#v", award)
	}
}

func TestBuyUsesSXTicket(t *testing.T) {
	at := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	child, exchange := newChild(t, &fakeClaims{})
	if _, err := child.buy(context.Background(), scopeAt(t, at, runningOccurrence(at)), 3, 1); err != nil {
		t.Fatal(err)
	}
	if len(exchange.cost.Stacks) != 1 || exchange.cost.Stacks[0].ItemID != 40001003 || exchange.cost.Stacks[0].Amount != 2 {
		t.Fatalf("cost = %+v", exchange.cost)
	}
	if exchange.lines[0].ItemID != d.SXTicketID || exchange.lines[0].Amount != 1 {
		t.Fatalf("lines = %+v", exchange.lines)
	}
}

func TestBuyRefusals(t *testing.T) {
	at := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	occurrence := runningOccurrence(at)
	child, exchange := newChild(t, &fakeClaims{})
	if _, err := child.buy(context.Background(), scopeAt(t, at, occurrence), 9, 1); !errors.Is(err, appevents.ErrClaimMalformed) {
		t.Fatalf("row = %v", err)
	}
	if _, err := child.buy(context.Background(), scopeAt(t, at, occurrence), 1, 21); !errors.Is(err, appevents.ErrClaimRejected) {
		t.Fatalf("amount = %v", err)
	}
	if len(exchange.cost.Stacks) != 0 {
		t.Fatal("refused buy reached the settler")
	}
	spent := make([]appevents.Claim, 20)
	for index := range spent {
		spent[index] = appevents.Claim{Tier: 1, Period: d.BuyPeriod(int64(index + 1))}
	}
	limited, _ := newChild(t, &fakeClaims{rows: spent})
	if _, err := limited.buy(context.Background(), scopeAt(t, at, occurrence), 1, 1); !errors.Is(err, appevents.ErrClaimRejected) {
		t.Fatalf("limit = %v", err)
	}
}

func TestCheckCatalogueResolvesEveryPartner(t *testing.T) {
	child, _ := newChild(t, &fakeClaims{})
	if err := child.CheckCatalogueTx(context.Background(), testTx{}, d.ActivityID, "content"); err != nil {
		t.Fatal(err)
	}
	if err := child.CheckCatalogueTx(context.Background(), testTx{}, d.ActivityID, ""); !errors.Is(err, appevents.ErrCatalogueMissing) {
		t.Fatalf("empty revision = %v", err)
	}
	child.Heroes = fakeHeroes{err: summon.ErrUnavailable}
	if err := child.CheckCatalogueTx(context.Background(), testTx{}, d.ActivityID, "rev-missing"); !errors.Is(err, appevents.ErrCatalogueMissing) {
		t.Fatalf("summon.ErrUnavailable = %v, want %v", err, appevents.ErrCatalogueMissing)
	}
	fault := errors.New("db reset")
	child.Heroes = fakeHeroes{err: fault}
	if err := child.CheckCatalogueTx(context.Background(), testTx{}, d.ActivityID, "rev-fault"); !errors.Is(err, fault) {
		t.Fatalf("unexpected fault = %v, want %v", err, fault)
	}
}

func TestModuleRegistersAsMinigame(t *testing.T) {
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
