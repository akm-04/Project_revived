package wavee11g

import (
	"context"
	"testing"
	"time"

	appevents "gxb.local/backend/v2/internal/application/events"
	"gxb.local/backend/v2/internal/domain/events"
	d "gxb.local/backend/v2/internal/domain/events/wavee11g"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/tx"
)

type stockTx struct{}

func (stockTx) QueryRow(context.Context, string, ...any) tx.Row { return nil }
func (stockTx) Exec(context.Context, string, ...any) (tx.CommandTag, error) {
	return nil, nil
}
func (stockTx) Commit(context.Context) error   { return nil }
func (stockTx) Rollback(context.Context) error { return nil }

type stockFacts struct {
	ledger map[string]int64
	facts  map[string]appevents.PlayerFactRow
}

func (f *stockFacts) SumFactDeltaTx(_ context.Context, _ tx.Queryer, _ identity.PlayerID, kind string, _, _ time.Time) (int64, error) {
	return f.ledger[kind], nil
}

func (f *stockFacts) InsertPlayerFactTx(_ context.Context, _ tx.Tx, row appevents.PlayerFactRow) (bool, error) {
	if _, found := f.facts[row.FactKey]; found {
		return false, nil
	}
	f.facts[row.FactKey] = row
	return true, nil
}

type stockCharges struct{ charge int64 }

func (c stockCharges) PlayerChargeTiersTx(context.Context, tx.Queryer, identity.PlayerID, time.Time, time.Time) (map[int64]int64, error) {
	if c.charge <= 0 {
		return map[int64]int64{}, nil
	}
	return map[int64]int64{c.charge: 1}, nil
}

type stockTimedCharge struct {
	charge int64
	at     time.Time
}

func (c stockTimedCharge) PlayerChargeTiersTx(_ context.Context, _ tx.Queryer, _ identity.PlayerID, _, to time.Time) (map[int64]int64, error) {
	if !to.After(c.at) || c.charge <= 0 {
		return map[int64]int64{}, nil
	}
	return map[int64]int64{c.charge: 1}, nil
}

type stockOccurrences struct{ occurrence *events.Occurrence }

func (o stockOccurrences) ActiveOccurrenceTx(context.Context, tx.Queryer, int64, int64, time.Time) (*events.Occurrence, error) {
	return o.occurrence, nil
}

func TestStockAddsTheRechargeDecomposition(t *testing.T) {
	at := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	occurrence := events.Occurrence{ID: 7, ActivityID: d.ActivityRedEnvelopeID, LogicalServerID: 1}
	facts := &stockFacts{ledger: map[string]int64{}, facts: map[string]appevents.PlayerFactRow{}}
	child := &Child{ActivityID: d.ActivityRedEnvelopeID, Facts: facts, Charges: stockCharges{charge: 10000}}
	if stock, err := child.stock(context.Background(), nil, 55, occurrence, 5, at); err != nil || stock != 1 {
		t.Fatalf("tier 5 stock = %d %v, want 1", stock, err)
	}
	if stock, err := child.stock(context.Background(), nil, 55, occurrence, 1, at); err != nil || stock != 1 {
		t.Fatalf("tier 1 stock = %d %v, want 1", stock, err)
	}
	facts.ledger[d.StockKind(d.ActivityRedEnvelopeID, 5)] = -1
	if stock, err := child.stock(context.Background(), nil, 55, occurrence, 5, at); err != nil || stock != 0 {
		t.Fatalf("spent tier 5 stock = %d %v, want 0", stock, err)
	}
	child.Charges = nil
	if stock, err := child.stock(context.Background(), nil, 55, occurrence, 5, at); err != nil || stock != 0 {
		t.Fatalf("legacy ledger stock = %d %v, want 0", stock, err)
	}
}

func TestStockIgnoresChargeAfterTheOccurrenceEnded(t *testing.T) {
	at := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	ended := at.Add(-time.Minute)
	occurrence := events.Occurrence{ID: 7, ActivityID: d.ActivityRedEnvelopeID, LogicalServerID: 1, StartsAt: at.Add(-time.Hour), EndsAt: &ended}
	facts := &stockFacts{ledger: map[string]int64{}, facts: map[string]appevents.PlayerFactRow{}}
	child := &Child{ActivityID: d.ActivityRedEnvelopeID, Facts: facts, Charges: stockTimedCharge{charge: 6000, at: at.Add(-30 * time.Second)}}
	if stock, err := child.stock(context.Background(), nil, 55, occurrence, 5, at); err != nil || stock != 0 {
		t.Fatalf("tier 5 stock after the end = %d %v, want 0", stock, err)
	}
}

func TestDailyEmitterIsOncePerGameDay(t *testing.T) {
	at := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	facts := &stockFacts{ledger: map[string]int64{}, facts: map[string]appevents.PlayerFactRow{}}
	occurrences := stockOccurrences{occurrence: &events.Occurrence{ID: 7, ActivityID: d.ActivityRedEnvelopeID, LogicalServerID: 1}}
	child := &Child{ActivityID: d.ActivityRedEnvelopeID, Facts: facts, Occurrences: occurrences}
	actor := identity.ActorContext{PlayerID: 55, LogicalServerID: 1}
	for pass := 0; pass < 2; pass++ {
		if err := (DailyEmitter{Red: child}).DailyActivityPacketTx(context.Background(), stockTx{}, actor, at); err != nil {
			t.Fatalf("daily emitter pass %d: %v", pass, err)
		}
	}
	if len(facts.facts) != 1 {
		t.Fatalf("daily facts = %d, want 1", len(facts.facts))
	}
	for _, row := range facts.facts {
		if row.Kind != d.StockKind(d.ActivityRedEnvelopeID, DailyPacketTier) || row.Delta != 1 {
			t.Fatalf("daily fact = %#v", row)
		}
	}
}
