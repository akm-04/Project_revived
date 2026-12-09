package heroforceread

import (
	"context"
	"strings"
	"testing"
	"time"

	ca "gxb.local/backend/v2/internal/application/characterasset"
	"gxb.local/backend/v2/internal/application/publicstats"
	"gxb.local/backend/v2/internal/domain/character"
	"gxb.local/backend/v2/internal/domain/identity"
	rules "gxb.local/backend/v2/internal/domain/statrules"
	"gxb.local/backend/v2/internal/foundation/tx"
)

type testStats struct{ forces map[int64]float64 }

func (s testStats) HeroTx(_ context.Context, _ ca.CoherentReadScope, ref character.HeroRef, _ publicstats.View) (publicstats.Result, error) {
	return publicstats.Result{Stats: rules.Result{Force: s.forces[ref.PartnerID]}}, nil
}

type testContent struct{ revision string }

func (c testContent) ActiveRevision(context.Context, tx.Queryer) (string, error) {
	return c.revision, nil
}

type testTx struct{}

func (testTx) QueryRow(context.Context, string, ...any) tx.Row             { panic("unused query") }
func (testTx) Exec(context.Context, string, ...any) (tx.CommandTag, error) { panic("unused exec") }
func (testTx) Commit(context.Context) error                                { return nil }
func (testTx) Rollback(context.Context) error                              { return nil }

func TestMaxHeroForceTxReturnsStrongestHero(t *testing.T) {
	revision := strings.Repeat("a", 64)
	at := time.Date(2026, 12, 5, 6, 0, 0, 0, time.UTC)
	reader := Reader{
		Stats:   testStats{forces: map[int64]float64{1: 100.4, 2: 2000.6, 3: 50}},
		Content: testContent{revision: revision},
	}
	got, err := reader.MaxHeroForceTx(context.Background(), testTx{}, identity.PlayerID(7), revision, at, []int64{1, 2, 3})
	if err != nil || got != 2001 {
		t.Fatalf("force = %d, %v", got, err)
	}
	if got, err := reader.MaxHeroForceTx(context.Background(), testTx{}, identity.PlayerID(7), revision, at, nil); err != nil || got != 0 {
		t.Fatalf("empty roster = %d, %v", got, err)
	}
}

func TestMaxHeroForceTxResolvesAnUnpinnedRevision(t *testing.T) {
	revision := strings.Repeat("b", 64)
	at := time.Date(2026, 12, 5, 6, 0, 0, 0, time.UTC)
	reader := Reader{
		Stats:   testStats{forces: map[int64]float64{4: 300}},
		Content: testContent{revision: revision},
	}
	got, err := reader.MaxHeroForceTx(context.Background(), testTx{}, identity.PlayerID(7), "", at, []int64{4})
	if err != nil || got != 300 {
		t.Fatalf("force = %d, %v", got, err)
	}
}
