package workplace

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/domain/player"
	d "gxb.local/backend/v2/internal/domain/workplace"
	"gxb.local/backend/v2/internal/foundation/ids"
	"gxb.local/backend/v2/internal/foundation/tx"
)

var refusalAt = time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)

func refusalActor() identity.ActorContext {
	return identity.ActorContext{PlayerID: 7, LogicalServerID: 1}
}

func refusalCatalog() d.Catalog {
	catalog, _ := startChoiceContent{}.WorkplaceCatalogTx(context.Background(), nil, startChoiceRevision)
	return catalog
}

// catalogContent serves one fixed workplace catalogue through the same ports
// the production mode reads.
type catalogContent struct {
	startChoiceContent
	catalog d.Catalog
}

func (c catalogContent) WorkplaceCatalogTx(context.Context, tx.Queryer, string) (d.Catalog, error) {
	return c.catalog, nil
}

type closedFunctionGate struct {
	startChoiceFunctions
	eligibleAt time.Time
}

func (g closedFunctionGate) ReadFunctionEligibilityTx(context.Context, tx.Queryer, identity.PlayerID, int64) (player.FunctionEligibility, bool, error) {
	return player.FunctionEligibility{EligibleAt: g.eligibleAt}, true, nil
}

type lenderOfferedRental struct {
	startChoiceRental
	partner int64
}

func (r lenderOfferedRental) HeroOfferedTx(_ context.Context, _ tx.Queryer, _ identity.PlayerID, partner int64) (bool, error) {
	return partner == r.partner, nil
}

// swappedClaimStore answers the claim's first read and its locking read from
// different states, the shape a concurrent dispatch leaves behind.
type swappedClaimStore struct {
	read   d.State
	locked d.State
}

func (s *swappedClaimStore) ReadTx(context.Context, tx.Queryer, identity.PlayerID) (d.State, bool, error) {
	return s.read, true, nil
}

func (s *swappedClaimStore) LockTx(context.Context, tx.Tx, identity.PlayerID, time.Time) (d.State, error) {
	return s.locked, nil
}

func (s *swappedClaimStore) SaveTx(context.Context, tx.Tx, identity.PlayerID, d.State, time.Time) error {
	return nil
}

func assertRefused(t *testing.T, err error, mentions ...string) {
	t.Helper()
	if !errors.Is(err, d.ErrRefused) {
		t.Fatalf("refusal lost its sentinel: %v", err)
	}
	for _, want := range mentions {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("refusal %q does not name %q", err, want)
		}
	}
}

func TestDispatchRefusalNamesTheFailedCheck(t *testing.T) {
	request := Dispatch{Team: 1, Job: 10, Partners: []int64{101}, SP: 0}
	t.Run("slot occupied by another team", func(t *testing.T) {
		store := &startChoiceStore{state: d.State{Slots: map[int64]*d.Occurrence{
			1: {Team: 1, Job: 10, Start: refusalAt.Unix(), Quote: d.Quote{Seconds: 60}, Fingerprint: "other"},
		}}}
		mode := startChoiceMode(refusalAt, store, &startChoiceCombat{})
		_, err := mode.Dispatch(context.Background(), refusalActor(), request, startChoiceOperation(t, ids.UUID{1}, refusalAt))
		assertRefused(t, err, "slot 1", "different team")
	})
	t.Run("job above the player level", func(t *testing.T) {
		catalog := refusalCatalog()
		catalog.Jobs = append(catalog.Jobs, d.Job{ID: 20, Product: 1, RequireType: 1, Require: 200})
		mode := startChoiceMode(refusalAt, &startChoiceStore{}, &startChoiceCombat{})
		mode.Content = catalogContent{catalog: catalog}
		_, err := mode.Dispatch(context.Background(), refusalActor(), Dispatch{Team: 1, Job: 20, Partners: []int64{101}}, startChoiceOperation(t, ids.UUID{1}, refusalAt))
		assertRefused(t, err, "job 20", "level 200", "level 100")
	})
	t.Run("partner outside the crew catalogue", func(t *testing.T) {
		mode := startChoiceMode(refusalAt, &startChoiceStore{}, &startChoiceCombat{})
		_, err := mode.Dispatch(context.Background(), refusalActor(), Dispatch{Team: 1, Job: 10, Partners: []int64{999}}, startChoiceOperation(t, ids.UUID{1}, refusalAt))
		assertRefused(t, err, "partner 999", "crew catalogue")
	})
	t.Run("partner assigned to another location", func(t *testing.T) {
		catalog := refusalCatalog()
		catalog.Crew = append(catalog.Crew, d.Crew{BaseID: 202, Location: 1})
		catalog.Locations = append(catalog.Locations, d.Location{ID: 2, Jobs: []int64{10}, MaxMembers: 10, BaseTime: 60})
		mode := startChoiceMode(refusalAt, &startChoiceStore{}, &startChoiceCombat{})
		mode.Content = catalogContent{catalog: catalog}
		_, err := mode.Dispatch(context.Background(), refusalActor(), Dispatch{Team: 2, Job: 10, Partners: []int64{202}}, startChoiceOperation(t, ids.UUID{1}, refusalAt))
		assertRefused(t, err, "partner 202", "location 1", "team 2")
	})
	t.Run("partner busy in another slot", func(t *testing.T) {
		store := &startChoiceStore{state: d.State{Slots: map[int64]*d.Occurrence{
			2: {Team: 2, Job: 10, Start: refusalAt.Unix(), Quote: d.Quote{Seconds: 60}, Workers: []d.Worker{{PartnerID: 101}}},
		}}}
		mode := startChoiceMode(refusalAt, store, &startChoiceCombat{})
		_, err := mode.Dispatch(context.Background(), refusalActor(), request, startChoiceOperation(t, ids.UUID{1}, refusalAt))
		assertRefused(t, err, "partner 101", "busy in slot 2")
	})
	t.Run("function gate not open", func(t *testing.T) {
		mode := startChoiceMode(refusalAt, &startChoiceStore{}, &startChoiceCombat{})
		mode.Functions = closedFunctionGate{eligibleAt: refusalAt.Add(time.Hour)}
		_, err := mode.Dispatch(context.Background(), refusalActor(), request, startChoiceOperation(t, ids.UUID{1}, refusalAt))
		assertRefused(t, err, "function 9")
	})
	t.Run("partner offered for guild rental", func(t *testing.T) {
		mode := startChoiceMode(refusalAt, &startChoiceStore{}, &startChoiceCombat{})
		mode.Rental = lenderOfferedRental{partner: 101}
		_, err := mode.Dispatch(context.Background(), refusalActor(), request, startChoiceOperation(t, ids.UUID{1}, refusalAt))
		assertRefused(t, err, "partner 101", "guild rental")
	})
}

func TestClaimRefusalNamesTheFailedCheck(t *testing.T) {
	t.Run("job not due", func(t *testing.T) {
		store := &startChoiceStore{state: d.State{Slots: map[int64]*d.Occurrence{
			1: {ID: "job-a", Team: 1, Job: 10, Start: refusalAt.Unix(), Quote: d.Quote{Seconds: 600}},
		}}}
		mode := startChoiceMode(refusalAt, store, &startChoiceCombat{})
		_, err := mode.Claim(context.Background(), refusalActor(), 1, startChoiceOperation(t, ids.UUID{1}, refusalAt))
		assertRefused(t, err, "slot 1", "not ready before")
	})
	t.Run("empty slot", func(t *testing.T) {
		mode := startChoiceMode(refusalAt, &startChoiceStore{}, &startChoiceCombat{})
		_, err := mode.Claim(context.Background(), refusalActor(), 1, startChoiceOperation(t, ids.UUID{1}, refusalAt))
		assertRefused(t, err, "slot 1", "no job to claim")
	})
	t.Run("slot replaced while claiming", func(t *testing.T) {
		mode := startChoiceMode(refusalAt, &startChoiceStore{}, &startChoiceCombat{})
		mode.Store = &swappedClaimStore{
			read:   d.State{Slots: map[int64]*d.Occurrence{1: {ID: "job-a", Team: 1, Job: 10, Start: refusalAt.Unix() - 3600, Quote: d.Quote{Seconds: 10}}}},
			locked: d.State{Slots: map[int64]*d.Occurrence{1: {ID: "job-b", Team: 1, Job: 10, Start: refusalAt.Unix() - 3600, Quote: d.Quote{Seconds: 10}}}},
		}
		_, err := mode.Claim(context.Background(), refusalActor(), 1, startChoiceOperation(t, ids.UUID{1}, refusalAt))
		assertRefused(t, err, "slot 1", "replaced")
	})
}
