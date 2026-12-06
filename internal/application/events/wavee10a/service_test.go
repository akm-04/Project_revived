package wavee10a

import (
	"context"
	"testing"
	"time"

	appevents "gxb.local/backend/v2/internal/application/events"
	"gxb.local/backend/v2/internal/domain/events"
	d "gxb.local/backend/v2/internal/domain/events/wavee10a"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/tx"
)

type spendWindowEvent struct {
	at     time.Time
	amount int64
}

type spendWindowFake struct {
	events []spendWindowEvent
}

func (f spendWindowFake) SpendWindowTx(_ context.Context, _ tx.Queryer, _ identity.PlayerID, resource string, from, to time.Time) (int64, error) {
	if resource != appevents.ScalarSpendResource("crystal") {
		return 0, nil
	}
	var total int64
	for _, event := range f.events {
		if !event.at.Before(from) && event.at.Before(to) {
			total += event.amount
		}
	}
	return total, nil
}

// TestAliceBox2PointsResetAtFiveGMT8 proves 1227 reads only the current game
// day: a Day 1 crystal spend earns points on Day 1 and none after the 05:00
// GMT+8 boundary, even though the occurrence is still running.
func TestAliceBox2PointsResetAtFiveGMT8(t *testing.T) {
	gmt8 := time.FixedZone("GMT+8", 8*3600)
	occurrence := events.Occurrence{
		ID: 1, ActivityID: d.AliceBox2ActivityID,
		StartsAt: time.Date(2026, 12, 1, 4, 0, 0, 0, gmt8),
	}
	dayOne := time.Date(2026, 12, 1, 12, 0, 0, 0, gmt8)
	dayTwo := time.Date(2026, 12, 2, 6, 0, 0, 0, gmt8)
	child := Child{ActivityID: d.AliceBox2ActivityID, Spends: spendWindowFake{events: []spendWindowEvent{
		{at: time.Date(2026, 12, 1, 9, 0, 0, 0, gmt8), amount: 10000},
	}}}

	dayOnePoints, err := child.aliceBox2Points(context.Background(), nil, identity.PlayerID(7), occurrence, dayOne, nil)
	if err != nil {
		t.Fatal(err)
	}
	if dayOnePoints != 1000 {
		t.Fatalf("day one points = %d, want 1000", dayOnePoints)
	}

	dayTwoPoints, err := child.aliceBox2Points(context.Background(), nil, identity.PlayerID(7), occurrence, dayTwo, nil)
	if err != nil {
		t.Fatal(err)
	}
	if dayTwoPoints != 0 {
		t.Fatalf("day two points = %d, want 0 after the 05:00 GMT+8 reset", dayTwoPoints)
	}
}
