//go:build postgres

package playerdisplay_test

import (
	"testing"
	"time"

	"gxb.local/backend/v2/internal/adapters/postgres/contentstore"
	"gxb.local/backend/v2/internal/adapters/postgres/eventstore"
	"gxb.local/backend/v2/internal/adapters/postgres/i4store"
	"gxb.local/backend/v2/internal/adapters/postgres/i5store"
	appevents "gxb.local/backend/v2/internal/application/events"
	appeventszhuge "gxb.local/backend/v2/internal/application/events/zhuge"
	appi5 "gxb.local/backend/v2/internal/application/i5"
	d "gxb.local/backend/v2/internal/domain/events/zhuge"
	"gxb.local/backend/v2/internal/domain/grant"
	"gxb.local/backend/v2/internal/domain/objective"
	"gxb.local/backend/v2/internal/foundation/tx"
)

// TestEventZhugeNotebookReadsSharedFoundationNative writes real gains, spends
// and facts, then proves the 1109 notebook counters are projected by both read
// paths and that the claim succeeds on live ledger progress alone.
func TestEventZhugeNotebookReadsSharedFoundationNative(t *testing.T) {
	p := pool(t)
	revision := installed(t, p)
	service, claims, modules := zhugeNativeDependencies(t, p)
	zhugeNativeOccurrence(t, p, zhugeNativeServer, modules)
	a := bornActorOn(t, p, zhugeNativeServer)
	zhugeNativeLevel(t, p, a)

	if _, err := compositeI5(p).AdminGrant(ctx, authority().Operator, a.PlayerID, "t0064-notebook", d.PolicyID, []grant.Line{
		{Kind: grant.ScalarCurrency, ResourceKey: "mana", Amount: 10000},
		{Kind: grant.ScalarCurrency, ResourceKey: "crystal", Amount: 1000},
		{Kind: grant.Temporal, ResourceKey: "energy", Amount: 1000},
	}, opPinned(revision)); err != nil {
		t.Fatalf("grant: %v", err)
	}

	crystalTx, err := p.Begin(ctx, tx.Options{Isolation: tx.Serializable})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := (appi5.MaterialCostDebiter{Store: i5store.Store{Queryer: p}, Content: contentstore.Store{Queryer: p}}).DebitMaterialCostTx(ctx, crystalTx, a.PlayerID, appi5.MaterialCost{Scalars: []appi5.ScalarMaterialCost{{ResourceKey: "crystal", Amount: 200}}}, opPinned(revision)); err != nil {
		_ = crystalTx.Rollback(ctx)
		t.Fatalf("crystal spend: %v", err)
	}
	if err := crystalTx.Commit(ctx); err != nil {
		t.Fatal(err)
	}

	energyTx, err := p.Begin(ctx, tx.Options{Isolation: tx.Serializable})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := compositeI5(p).DebitTemporalTx(ctx, energyTx, a.PlayerID, "energy", 300, opPinned(revision)); err != nil {
		_ = energyTx.Rollback(ctx)
		t.Fatalf("energy spend: %v", err)
	}
	if err := energyTx.Commit(ctx); err != nil {
		t.Fatal(err)
	}

	facts := appi5.ObjectiveFacts{
		Owner:    compositeI5(p),
		Open:     i5store.Store{Queryer: p},
		Observer: appevents.FactObserver{Servers: i4store.PlayerDirectoryReader{Queryer: p}, Store: eventstore.Store{}},
	}
	factTx, err := p.Begin(ctx, tx.Options{Isolation: tx.Serializable})
	if err != nil {
		t.Fatal(err)
	}
	batch := []objective.Fact{
		{PlayerID: a.PlayerID, SourceDomain: "top-floor", SourceBusinessKey: "t0064-win-1", Kind: objective.PVPWinKind, Delta: 1, Value: 1},
		{PlayerID: a.PlayerID, SourceDomain: "one-on-one", SourceBusinessKey: "t0064-win-2", Kind: objective.PVPWinKind, Delta: 1, Value: 1},
		{PlayerID: a.PlayerID, SourceDomain: "top-floor", SourceBusinessKey: "t0064-win-3", Kind: objective.PVPWinKind, Delta: 1, Value: 1},
	}
	if err := facts.RecordTx(ctx, factTx, op(), batch...); err != nil {
		_ = factTx.Rollback(ctx)
		t.Fatalf("pvp facts: %v", err)
	}
	medal := appevents.PlayerFactRow{
		PlayerID: a.PlayerID, FactKey: "t0064-medal:" + uuid().String(), Kind: objective.DailyQuestMedalKind,
		SourceDomain: "missions", SourceBusinessKey: "t0064-medal", Delta: 120, Value: 120, OccurredAt: time.Now().UTC(),
	}
	if _, err := (eventstore.Store{}).InsertPlayerFactTx(ctx, factTx, medal); err != nil {
		_ = factTx.Rollback(ctx)
		t.Fatalf("medal fact: %v", err)
	}
	if err := factTx.Commit(ctx); err != nil {
		t.Fatal(err)
	}

	fixture := zhugeNativeFixtureFor(t, p, a, service, claims, modules)
	want := map[int]int64{0: 10000, 1: 3, 3: 120, 6: 300, 8: 200}

	details := zhugeDetailsRow(t, fixture, a)
	live := details["base_info"].(map[string]any)["missions"].([]any)
	for index, value := range want {
		if live[index] != value {
			t.Fatalf("229 mission %d = %#v, want %d (all %v)", index+1, live[index], value, live)
		}
	}

	base := requireZhugeReply(t, 2179, fixture.zhuge.Dispatch(ctx, playtestRequest(a, 2179, map[string]any{})))
	legacy := base["missions"].([]any)
	for index, value := range want {
		if legacy[index] != value {
			t.Fatalf("2179 mission %d = %#v, want %d (all %v)", index+1, legacy[index], value, legacy)
		}
	}

	requireZhugeReply(t, 231, fixture.reward.Dispatch(ctx, playtestRequest(a, 231, map[string]any{"activity_id": int64(appeventszhuge.ActivityID)})))
	if got := stackQuantity(t, p, a.PlayerID, d.NotebookItem); got != d.NotebookNum {
		t.Fatalf("notebook item after live claim = %d, want %d", got, d.NotebookNum)
	}
	requireZhugeRefused(t, fixture.reward.Dispatch(ctx, playtestRequest(a, 231, map[string]any{"activity_id": int64(appeventszhuge.ActivityID)})))
}
