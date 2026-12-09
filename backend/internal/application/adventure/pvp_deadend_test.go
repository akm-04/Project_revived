package adventure

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	ca "gxb.local/backend/v2/internal/application/characterasset"
	cb "gxb.local/backend/v2/internal/application/combat"
	d "gxb.local/backend/v2/internal/domain/adventure"
	cd "gxb.local/backend/v2/internal/domain/combat"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/ids"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/tx"
)

type pvpDeadendStore struct {
	deferredAdventureStore
}

func (s *pvpDeadendStore) FinishOccurrenceTx(context.Context, tx.Tx, identity.PlayerID, int64, time.Time, time.Time) (bool, error) {
	return false, nil
}

type pvpDeadendCombat struct {
	coopRosterCombat
	open       *cd.Attempt
	nextID     byte
	permanent  map[ids.UUID]bool
	startedIDs []ids.UUID
	closes     int
}

func (c *pvpDeadendCombat) StartTx(_ context.Context, _ tx.Tx, _ ca.CoherentReadScope, request cb.StartRequest) (cb.Started, error) {
	if c.open != nil {
		return cb.Started{Attempt: *c.open, Replayed: true}, nil
	}
	c.nextID++
	attempt := cd.Attempt{ID: ids.UUID{c.nextID}, Locator: request.Locator, GenerationRef: request.GenerationRef,
		State: cd.Staged, ResolverStatus: cd.ResolverPending}
	c.open = &attempt
	c.startedIDs = append(c.startedIDs, attempt.ID)
	c.permanent[attempt.ID] = c.nextID == 1
	return cb.Started{Attempt: attempt}, nil
}

func (c *pvpDeadendCombat) ResolveForClientBattle(_ context.Context, _ operation.Context, id ids.UUID, _ cb.ClientBattleDecision) (cb.Resolved, error) {
	if c.permanent[id] {
		return cb.Resolved{}, fmt.Errorf("%w: client battle failed", cd.ErrResolverPermanent)
	}
	return cb.Resolved{Attempt: *c.open, Resolution: cd.Resolution{Outcome: cd.Outcome{Star: 0}}}, nil
}

func (c *pvpDeadendCombat) CloseTx(_ context.Context, _ tx.Tx, _ cb.TerminalRequest) (cb.Closed, error) {
	c.closes++
	closed := *c.open
	delete(c.permanent, closed.ID)
	c.open = nil
	return cb.Closed{Attempt: closed}, nil
}

// TestFightClosesPermanentFailureAndStartsFresh proves a 2419 PERMANENT_FAILED
// client battle closes its attempt, so the next tap starts a new attempt
// instead of replaying the dead one.
func TestFightClosesPermanentFailureAndStartsFresh(t *testing.T) {
	at := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	a := identity.ActorContext{PlayerID: 100007, LogicalServerID: 1}
	store := &pvpDeadendStore{deferredAdventureStore{occurrence: testOccurrence(d.EventBattle, at, false)}}
	fake := &pvpDeadendCombat{permanent: map[ids.UUID]bool{}, coopRosterCombat: coopRosterCombat{frozen: []identity.PlayerID{a.PlayerID}}}
	mode := newCoopTestMode(at, startChoiceContent{}, fake, store, &coopMailRecorder{}, &startChoiceRoomStore{},
		&coopBattleObserver{partners: map[identity.PlayerID][]int64{}})
	mode.Functions = startChoiceFunctions{}
	mode.Directory = startChoiceDirectory{}
	mode.Opponents = deferredAdventureOpponents{}
	mode.Heroes = startChoiceRoster{}

	if _, err := mode.Fight(context.Background(), a, FightRequest{Formation: []int64{101}}, startChoiceOperation(t, ids.UUID{10}, at)); !errors.Is(err, cd.ErrResolverPermanent) {
		t.Fatalf("permanent failure not returned: %v", err)
	}
	if fake.closes != 1 || fake.open != nil {
		t.Fatalf("failed attempt not closed: closes=%d open=%v", fake.closes, fake.open)
	}

	response, err := mode.Fight(context.Background(), a, FightRequest{Formation: []int64{101}}, startChoiceOperation(t, ids.UUID{11}, at))
	if err != nil {
		t.Fatalf("next tap dead-ended: %v", err)
	}
	if len(fake.startedIDs) != 2 || fake.startedIDs[0] == fake.startedIDs[1] {
		t.Fatalf("next tap did not start a fresh attempt: %v", fake.startedIDs)
	}
	if response.Body["battle_report"] == nil || response.Body["is_win"] != int64(0) {
		t.Fatalf("fresh fight reply %#v", response.Body)
	}
}
