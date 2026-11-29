package events

import (
	"context"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"gxb.local/backend/v2/internal/application/activitydirectory"
	eventscontent "gxb.local/backend/v2/internal/content/events"
	"gxb.local/backend/v2/internal/domain/events"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/ids"
	"gxb.local/backend/v2/internal/foundation/tx"
)

// TestActivityRegistrationsCoverEveryPassedID keeps one provider per client
// activity id, in the order the composition root supplies (LQ-20).
func TestActivityRegistrationsCoverEveryPassedID(t *testing.T) {
	ids := []int64{1008, 1032, 1071}
	registrations := ActivityRegistrations(nil, nil, nil, coreModules(t), ids)
	if len(registrations) != len(ids) {
		t.Fatalf("registrations = %d, want %d", len(registrations), len(ids))
	}
	for index, registration := range registrations {
		id := strconv.FormatInt(ids[index], 10)
		if registration.TableID != ids[index] || registration.Name != "events-"+id ||
			registration.RuntimeCapability != "activity.events."+id {
			t.Fatalf("registration %d = %+v", index, registration)
		}
		if registration.Provider == nil {
			t.Fatalf("registration %d has no provider", index)
		}
	}
}

// TestActivityListReadsOccurrencesOnce proves one MID 229 list reads the
// server's active occurrences once for all 233 registered providers, with and
// without a running DISPLAY occurrence (login path).
func TestActivityListReadsOccurrencesOnce(t *testing.T) {
	ids := eventRegistrationIDs(t)
	store := &memoStore{definitions: map[[2]int64]DefinitionRecord{}}
	queryer := &memoQueryer{}
	registry, err := activitydirectory.NewRegistry(ActivityRegistrations(store, queryer, nil, coreModules(t), ids), nil)
	if err != nil {
		t.Fatal(err)
	}
	directory := activitydirectory.Directory{Registry: registry}
	actor := memoActor(t)
	base := time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)

	rows, err := directory.ListAt(context.Background(), actor, base, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 0 {
		t.Fatalf("no occurrence listed %d rows", len(rows))
	}
	if calls := store.calls.Load(); calls != 1 {
		t.Fatalf("no-occurrence list ran %d occurrence queries, want 1", calls)
	}

	first, second := ids[0], ids[1]
	start, end := base.Add(-time.Hour), base.Add(time.Hour)
	store.occurrences = []events.Occurrence{
		{ID: 11, LogicalServerID: 7, ActivityID: first, DefinitionRevision: 1, StartsAt: start, EndsAt: &end},
		{ID: 12, LogicalServerID: 7, ActivityID: second, DefinitionRevision: 1, StartsAt: start, EndsAt: &end},
	}
	for _, activityID := range []int64{first, second} {
		store.definitions[[2]int64{activityID, 1}] = DefinitionRecord{
			ActivityID: activityID, Revision: 1,
			Body: events.Definition{ActivityID: activityID, Revision: 1, Archetype: events.ArchetypeDisplay, DefaultDays: 3},
		}
	}

	rows, err = directory.ListAt(context.Background(), actor, base.Add(time.Minute), nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 2 {
		t.Fatalf("two running DISPLAY occurrences listed %d rows", len(rows))
	}
	listed := map[int64]bool{}
	for _, row := range rows {
		listed[row.TableID] = true
	}
	if !listed[first] || !listed[second] {
		t.Fatalf("listed table ids = %v, want %d and %d", listed, first, second)
	}
	if calls := store.calls.Load(); calls != 2 {
		t.Fatalf("two lists ran %d total occurrence queries, want 2 (one per list)", calls)
	}
}

// TestActivityListMemoIsConcurrencySafe runs one list per key in parallel; each
// key reads once and the shared memo survives -race.
func TestActivityListMemoIsConcurrencySafe(t *testing.T) {
	ids := eventRegistrationIDs(t)
	store := &memoStore{definitions: map[[2]int64]DefinitionRecord{}}
	registry, err := activitydirectory.NewRegistry(ActivityRegistrations(store, &memoQueryer{}, nil, coreModules(t), ids), nil)
	if err != nil {
		t.Fatal(err)
	}
	directory := activitydirectory.Directory{Registry: registry}
	actor := memoActor(t)
	base := time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)

	const requests = 4
	var wait sync.WaitGroup
	errors := make(chan error, requests)
	for index := range requests {
		wait.Add(1)
		go func(index int) {
			defer wait.Done()
			if _, err := directory.ListAt(context.Background(), actor, base.Add(time.Duration(index)*time.Minute), nil); err != nil {
				errors <- err
			}
		}(index)
	}
	wait.Wait()
	close(errors)
	for err := range errors {
		t.Fatal(err)
	}
	if calls := store.calls.Load(); calls != requests {
		t.Fatalf("parallel lists ran %d occurrence queries, want %d", calls, requests)
	}
}

// eventRegistrationIDs is the events owner's share of the composition root's
// activity registrations: every client id but the worldboss-owned 1026.
func eventRegistrationIDs(t *testing.T) []int64 {
	t.Helper()
	ids, err := eventscontent.ActivityIDs()
	if err != nil {
		t.Fatal(err)
	}
	out := make([]int64, 0, len(ids))
	for _, activityID := range ids {
		if activityID == 1026 {
			continue
		}
		out = append(out, activityID)
	}
	if len(out) != 233 {
		t.Fatalf("events registrations = %d ids, want 233", len(out))
	}
	return out
}

func memoActor(t *testing.T) identity.ActorContext {
	t.Helper()
	makeUUID := func(b byte) ids.UUID {
		var uuid ids.UUID
		uuid[15] = b
		return uuid
	}
	accountID, err := identity.AccountIDFrom(makeUUID(20))
	if err != nil {
		t.Fatal(err)
	}
	sessionID, err := identity.SessionIDFrom(makeUUID(21))
	if err != nil {
		t.Fatal(err)
	}
	contextID, err := identity.ContextIDFrom(makeUUID(22))
	if err != nil {
		t.Fatal(err)
	}
	return identity.ActorContext{
		AccountID: accountID, AccountUID: "memo-uid", SessionID: sessionID, ContextID: contextID,
		LogicalServerID: 7, PlayerID: 900700, ContextGeneration: 1, SessionLivenessVersion: 1, ContextLivenessVersion: 1,
	}
}

type memoStore struct {
	Store
	occurrences []events.Occurrence
	definitions map[[2]int64]DefinitionRecord
	calls       atomic.Int64
}

func (s *memoStore) ActiveOccurrencesTx(context.Context, tx.Queryer, int64, time.Time) ([]events.Occurrence, error) {
	s.calls.Add(1)
	return s.occurrences, nil
}

func (s *memoStore) DefinitionTx(_ context.Context, _ tx.Queryer, activityID, revision int64) (*DefinitionRecord, error) {
	record, found := s.definitions[[2]int64{activityID, revision}]
	if !found {
		return nil, nil
	}
	return &record, nil
}

func (s *memoStore) ClaimsForPlayerTx(context.Context, tx.Queryer, int64, int64, int) ([]Claim, error) {
	return nil, nil
}

// displayUnsafeForTest builds the shipped display-unsafe catalogue in the form
// composition injects, so the projection tests exercise the real list.
func displayUnsafeForTest(t *testing.T) DisplayUnsafeActivities {
	t.Helper()
	catalogue, err := eventscontent.DisplayUnsafeActivityMap()
	if err != nil {
		t.Fatal(err)
	}
	return DisplayUnsafeActivities(catalogue)
}

// TestActivityProjectSkipsStoredUnsafeDisplay is A-227: a DISPLAY occurrence
// stored before the deploy guard must not reach MID 229, while a safe DISPLAY
// keeps listing.
func TestActivityProjectSkipsStoredUnsafeDisplay(t *testing.T) {
	base := time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)
	end := base.Add(time.Hour)
	store := &memoStore{
		definitions: map[[2]int64]DefinitionRecord{},
		occurrences: []events.Occurrence{
			{ID: 21, LogicalServerID: 7, ActivityID: 1109, DefinitionRevision: 1, StartsAt: base.Add(-time.Hour), EndsAt: &end},
			{ID: 22, LogicalServerID: 7, ActivityID: 1032, DefinitionRevision: 1, StartsAt: base.Add(-time.Hour), EndsAt: &end},
		},
	}
	for _, activityID := range []int64{1109, 1032} {
		store.definitions[[2]int64{activityID, 1}] = DefinitionRecord{
			ActivityID: activityID, Revision: 1,
			Body: events.Definition{ActivityID: activityID, Revision: 1, Archetype: events.ArchetypeDisplay, DefaultDays: 3},
		}
	}
	if projectActivity(t, store, displayUnsafeForTest(t), 1109, base) {
		t.Fatal("a stored unsafe DISPLAY occurrence must not reach MID 229")
	}
	if !projectActivity(t, store, nil, 1032, base) {
		t.Fatal("a safe DISPLAY occurrence must keep listing while running")
	}
}

// TestActivityProjectSkipsEndedDisplayInClaimWindow is A-228: a DISPLAY row
// past its end leaves the list even when its claim window still selects it.
func TestActivityProjectSkipsEndedDisplayInClaimWindow(t *testing.T) {
	base := time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)
	end := base.Add(time.Hour)
	claimUntil := end.Add(time.Hour)
	store := &memoStore{
		definitions: map[[2]int64]DefinitionRecord{},
		occurrences: []events.Occurrence{
			{ID: 23, LogicalServerID: 7, ActivityID: 1032, DefinitionRevision: 1, StartsAt: base.Add(-time.Hour), EndsAt: &end, ClaimUntil: &claimUntil},
		},
	}
	store.definitions[[2]int64{1032, 1}] = DefinitionRecord{
		ActivityID: 1032, Revision: 1,
		Body: events.Definition{ActivityID: 1032, Revision: 1, Archetype: events.ArchetypeDisplay, DefaultDays: 3},
	}
	if !projectActivity(t, store, nil, 1032, base) {
		t.Fatal("a DISPLAY occurrence before its end must stay listed")
	}
	if projectActivity(t, store, nil, 1032, end) {
		t.Fatal("a DISPLAY occurrence at its end is in CLAIM_WINDOW and must not be listed")
	}
	if projectActivity(t, store, nil, 1032, claimUntil.Add(-time.Second)) {
		t.Fatal("a DISPLAY occurrence inside its claim window must not be listed")
	}
}

// TestActivityProjectKeepsTieredClaimInClaimWindow keeps the served archetypes
// untouched: 1071 still lists through its claim period.
func TestActivityProjectKeepsTieredClaimInClaimWindow(t *testing.T) {
	base := time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)
	end := base.Add(-time.Minute)
	claimUntil := base.Add(time.Hour)
	store := &memoStore{
		definitions: map[[2]int64]DefinitionRecord{},
		occurrences: []events.Occurrence{
			{ID: 24, LogicalServerID: 7, ActivityID: 1071, DefinitionRevision: 1, StartsAt: base.Add(-time.Hour), EndsAt: &end, ClaimUntil: &claimUntil},
		},
	}
	store.definitions[[2]int64{1071, 1}] = DefinitionRecord{
		ActivityID: 1071, Revision: 1,
		Body: events.Definition{ActivityID: 1071, Revision: 1, Archetype: events.ArchetypeTieredClaim, DefaultDays: 3},
	}
	if !projectActivity(t, store, displayUnsafeForTest(t), 1071, base) {
		t.Fatal("a TIERED_CLAIM occurrence must keep listing in its claim window")
	}
}

func projectActivity(t *testing.T, store *memoStore, displayUnsafe DisplayUnsafeActivities, activityID int64, at time.Time) bool {
	t.Helper()
	provider := ActivityProvider{Store: store, TableID: activityID, Queryer: &memoQueryer{}, DisplayUnsafe: displayUnsafe, Modules: coreModules(t)}
	_, present, err := provider.Project(context.Background(), activitydirectory.ProjectionContext{Actor: memoActor(t), DecisionAt: at})
	if err != nil {
		t.Fatal(err)
	}
	return present
}

type memoQueryer struct{}

func (*memoQueryer) QueryRow(context.Context, string, ...any) tx.Row { return nil }

// awardFlags positions come from the definition's tier ids, so a sparse gap
// stays a placeholder and an id above 100 is not dropped.
func TestAwardFlagsUsesDefinitionTierIDs(t *testing.T) {
	sparse := events.Definition{Tiers: []events.Tier{{ID: 2}, {ID: 5}}}
	if got := awardFlags(sparse, []Claim{{Tier: 5}}); got != "0|0|0|0|1" {
		t.Fatalf("sparse flags = %q", got)
	}
	if got := awardFlags(sparse, []Claim{{Tier: 3}}); got != "0|0|0|0|0" {
		t.Fatalf("a claim outside the definition must not set a slot: %q", got)
	}
	high := events.Definition{Tiers: []events.Tier{{ID: 101}}}
	got := strings.Split(awardFlags(high, []Claim{{Tier: 101}}), "|")
	if len(got) != 101 || got[100] != "1" {
		t.Fatalf("tier 101 flags = %d entries, last %q", len(got), got[len(got)-1])
	}
}
