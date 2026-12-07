package wavee9c

import (
	"context"
	"testing"
	"time"

	appevents "gxb.local/backend/v2/internal/application/events"
	"gxb.local/backend/v2/internal/domain/events"
	d "gxb.local/backend/v2/internal/domain/events/wavee9c"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/tx"
)

type fakeQueryer struct{}

func (fakeQueryer) QueryRow(context.Context, string, ...any) tx.Row { return nil }

type fakeClaims struct {
	draws     map[int64]int64
	freeDraws map[int64]int64
	exchanges map[int64]int64
	today     map[int64]int64
}

func (f fakeClaims) ClaimCountsByAwardTx(context.Context, tx.Queryer, int64, int64) (map[int64]int64, error) {
	return f.draws, nil
}

func (f fakeClaims) ClaimCountsByAwardPrefixTx(_ context.Context, _ tx.Queryer, _, _ int64, periodPrefix string) (map[int64]int64, error) {
	switch periodPrefix {
	case d.GameDayPeriodPrefix:
		return f.freeDraws, nil
	case d.DrawPeriodPrefix:
		return f.draws, nil
	case d.ExchangePeriodPrefix:
		return f.exchanges, nil
	}
	return f.today, nil
}

func (f fakeClaims) ClaimsForPlayerTx(context.Context, tx.Queryer, int64, int64, int) ([]appevents.Claim, error) {
	return nil, nil
}

// TestPoolDetailsCountersCrossTheClaimPage proves the pool counters use the
// unbounded per-family counts: 1200 paid draws and one exchange row stay exact
// even though the claim page stops at 1000 rows.
func TestPoolDetailsCountersCrossTheClaimPage(t *testing.T) {
	at := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	child := &Child{ActivityID: d.ConsumePoolActivityID, Claims: fakeClaims{
		draws:     map[int64]int64{1: 1200},
		exchanges: map[int64]int64{11: 1},
	}}
	occurrence := events.Occurrence{ID: 5, ActivityID: d.ConsumePoolActivityID, StartsAt: at.Add(-time.Hour)}
	details, err := child.DetailsTx(context.Background(), fakeQueryer{}, identity.PlayerID(7), occurrence, at)
	if err != nil {
		t.Fatal(err)
	}
	base, ok := details["base_info"].(map[string]any)
	if !ok {
		t.Fatalf("details = %#v", details)
	}
	// 1200 draws * 10 points - exchange row 11's 100 points.
	if got := base["point"]; got != int64(11900) {
		t.Fatalf("point = %v", got)
	}
	if got := base["free_times"]; got != int64(1) {
		t.Fatalf("free_times = %v", got)
	}
	bought, ok := base["buy_limit"].([]int64)
	if !ok || len(bought) != d.ExchangeRowCount() || bought[10] != 1 {
		t.Fatalf("buy_limit = %#v", base["buy_limit"])
	}
}

func TestPoolDetailsFreeDrawUsesTheGameDayClaim(t *testing.T) {
	at := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	child := &Child{ActivityID: d.ConsumePoolActivityID, Claims: fakeClaims{
		freeDraws: map[int64]int64{1: 3},
		today:     map[int64]int64{1: 1},
	}}
	occurrence := events.Occurrence{ID: 5, ActivityID: d.ConsumePoolActivityID, StartsAt: at.Add(-72 * time.Hour)}
	details, err := child.DetailsTx(context.Background(), fakeQueryer{}, identity.PlayerID(7), occurrence, at)
	if err != nil {
		t.Fatal(err)
	}
	base := details["base_info"].(map[string]any)
	if base["free_times"] != int64(0) || base["point"] != int64(30) {
		t.Fatalf("base_info = %#v", base)
	}
}

func TestClaimTotalCountsEveryAward(t *testing.T) {
	if got := claimTotal(map[int64]int64{1: 1200, 2: 3}); got != 1203 {
		t.Fatalf("claim total = %d", got)
	}
	if got := claimTotal(nil); got != 0 {
		t.Fatalf("empty claim total = %d", got)
	}
}
