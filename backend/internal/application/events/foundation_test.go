package events

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"testing"
	"time"

	appi5 "gxb.local/backend/v2/internal/application/i5"
	"gxb.local/backend/v2/internal/domain/character"
	domainevents "gxb.local/backend/v2/internal/domain/events"
	"gxb.local/backend/v2/internal/domain/grant"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/payload"
	"gxb.local/backend/v2/internal/foundation/tx"
)

type catalogueCall struct {
	activityID int64
	revision   string
}

type foundationCatalogueChild struct {
	calls []catalogueCall
	err   error
}

func (foundationCatalogueChild) SettleMinigameTx(context.Context, tx.Tx, domainevents.Occurrence, time.Time) error {
	return nil
}

func (foundationCatalogueChild) PurgeMinigameTx(context.Context, tx.Tx, time.Time, int) (int64, error) {
	return 0, nil
}

func (child *foundationCatalogueChild) CheckCatalogueTx(_ context.Context, _ tx.Queryer, activityID int64, revision string) error {
	child.calls = append(child.calls, catalogueCall{activityID: activityID, revision: revision})
	return child.err
}

func foundationModules(t *testing.T, activityID int64, child MinigameChild) Modules {
	t.Helper()
	modules, err := NewModules(append(CoreModules(), Module{ActivityID: activityID, Archetype: domainevents.ArchetypeMinigame, Minigame: child})...)
	if err != nil {
		t.Fatal(err)
	}
	return modules
}

func foundationHooks(t *testing.T) HookRegistry {
	t.Helper()
	hooks, err := NewHookRegistry()
	if err != nil {
		t.Fatal(err)
	}
	return hooks
}

func foundationDefinition(activityID, revision int64) domainevents.Definition {
	return domainevents.Definition{ActivityID: activityID, Revision: revision, Archetype: domainevents.ArchetypeMinigame, DefaultDays: 3}
}

func TestEvaluateDefinitionReadinessCatalogueGate(t *testing.T) {
	fault := errors.New("catalogue provider timed out")
	tests := []struct {
		name    string
		record  DefinitionRecord
		modules func(t *testing.T, child *foundationCatalogueChild) Modules
		child   *foundationCatalogueChild
		query   tx.Queryer
		want    string
		wantErr error
		calls   int
	}{
		{
			name:   "module without the capability keeps READY",
			record: DefinitionRecord{ActivityID: 1099, Revision: 1, Body: domainevents.Definition{ActivityID: 1099, Revision: 1, Archetype: domainevents.ArchetypeDisplay}},
			modules: func(t *testing.T, _ *foundationCatalogueChild) Modules {
				return coreModules(t)
			},
			child: &foundationCatalogueChild{},
			query: stubTx{},
			want:  ReadinessReady,
		},
		{
			name:   "capability with an absent pin fails closed",
			record: DefinitionRecord{ActivityID: 1003, Revision: 1, Body: foundationDefinition(1003, 1)},
			modules: func(t *testing.T, child *foundationCatalogueChild) Modules {
				return foundationModules(t, 1003, child)
			},
			child: &foundationCatalogueChild{},
			query: stubTx{},
			want:  ReadinessBackendContentMissing,
		},
		{
			name:   "capability reports a missing catalogue",
			record: DefinitionRecord{ActivityID: 1003, Revision: 1, Body: foundationDefinition(1003, 1), ContentRevision: "rev-1"},
			modules: func(t *testing.T, child *foundationCatalogueChild) Modules {
				return foundationModules(t, 1003, child)
			},
			child: &foundationCatalogueChild{err: ErrCatalogueMissing},
			query: stubTx{},
			want:  ReadinessBackendContentMissing,
			calls: 1,
		},
		{
			name:   "capability passes the pinned revision",
			record: DefinitionRecord{ActivityID: 1003, Revision: 2, Body: foundationDefinition(1003, 2), ContentRevision: "rev-2"},
			modules: func(t *testing.T, child *foundationCatalogueChild) Modules {
				return foundationModules(t, 1003, child)
			},
			child: &foundationCatalogueChild{},
			query: stubTx{},
			want:  ReadinessReady,
			calls: 1,
		},
		{
			name:   "capability infrastructure fault propagates",
			record: DefinitionRecord{ActivityID: 1003, Revision: 1, Body: foundationDefinition(1003, 1), ContentRevision: "rev-1"},
			modules: func(t *testing.T, child *foundationCatalogueChild) Modules {
				return foundationModules(t, 1003, child)
			},
			child:   &foundationCatalogueChild{err: fault},
			query:   stubTx{},
			wantErr: fault,
			calls:   1,
		},
		{
			name:   "an old gate keeps precedence",
			record: DefinitionRecord{ActivityID: 1003, Revision: 1, Body: foundationDefinition(1003, 1), ContentRevision: "rev-1"},
			modules: func(t *testing.T, _ *foundationCatalogueChild) Modules {
				return coreModules(t)
			},
			child: &foundationCatalogueChild{},
			query: stubTx{},
			want:  ReadinessMinigameUnbuilt,
		},
		{
			name:   "a pinned capability without a queryer is unavailable",
			record: DefinitionRecord{ActivityID: 1003, Revision: 1, Body: foundationDefinition(1003, 1), ContentRevision: "rev-1"},
			modules: func(t *testing.T, child *foundationCatalogueChild) Modules {
				return foundationModules(t, 1003, child)
			},
			child:   &foundationCatalogueChild{},
			wantErr: ErrUnavailable,
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			modules := test.modules(t, test.child)
			readiness, err := evaluateDefinitionReadiness(context.Background(), test.query, test.record, modules, foundationHooks(t), syncCoverage{covered: true})
			if test.wantErr != nil {
				if !errors.Is(err, test.wantErr) {
					t.Fatalf("err = %v, want %v", err, test.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if readiness.State != test.want {
				t.Fatalf("state = %s, want %s", readiness.State, test.want)
			}
			if test.want == ReadinessBackendContentMissing && (readiness.Refusal() == nil || readiness.Refusal().Code != CodeDefinitionInvalid) {
				t.Fatalf("missing catalogue must refuse %s, got %+v", CodeDefinitionInvalid, readiness.Refusal())
			}
			if len(test.child.calls) != test.calls {
				t.Fatalf("catalogue calls = %+v, want %d", test.child.calls, test.calls)
			}
			if test.calls == 1 && (test.child.calls[0].activityID != test.record.ActivityID || test.child.calls[0].revision != test.record.ContentRevision) {
				t.Fatalf("catalogue call = %+v, want activity %d revision %s", test.child.calls[0], test.record.ActivityID, test.record.ContentRevision)
			}
		})
	}
}

type countingContent struct {
	revision string
	err      error
	calls    int
}

func (content *countingContent) ActiveRevision(context.Context, tx.Queryer) (string, error) {
	content.calls++
	return content.revision, content.err
}

func deployCommandsWith(modules Modules, store Store, content ContentRevision) Commands {
	return Commands{Store: store, Gifts: syncGifts{}, Catalogue: syncCatalogue{}, DisplayUnsafe: DisplayUnsafeActivities{}, Modules: modules, Content: content}
}

func revisionedMinigameDefinition(activityID, revision int64) domainevents.Definition {
	raw := `{"activity_id":` + strconv.FormatInt(activityID, 10) + `,"revision":` + strconv.FormatInt(revision, 10) + `,"archetype":"MINIGAME","client_requirements":{},"default_days":3}`
	definition, err := domainevents.ParseDefinition([]byte(raw))
	if err != nil {
		panic(err)
	}
	return definition
}

func TestDeployPinsNewCatalogueRevisionOnly(t *testing.T) {
	child := &foundationCatalogueChild{}
	modules := foundationModules(t, 1003, child)
	store := newSyncMemoryStore()
	content := &countingContent{revision: "rev-1"}
	commands := deployCommandsWith(modules, store, content)
	at := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)

	first, err := commands.Deploy(context.Background(), stubTx{}, "deploy-1003-1", revisionedMinigameDefinition(1003, 1), at)
	if err != nil || !first.Created {
		t.Fatalf("first deploy = %+v %v", first, err)
	}
	if content.calls != 1 {
		t.Fatalf("active revision samples = %d, want 1", content.calls)
	}
	stored := store.definitions[syncStoreKey(1003, 1)]
	if stored.ContentRevision != "rev-1" {
		t.Fatalf("stored pin = %q, want rev-1", stored.ContentRevision)
	}

	replay, err := commands.Deploy(context.Background(), stubTx{}, "deploy-1003-1b", revisionedMinigameDefinition(1003, 1), at.Add(time.Hour))
	if err != nil || replay.Created {
		t.Fatalf("same-body replay = %+v %v", replay, err)
	}
	if content.calls != 1 {
		t.Fatalf("a replay sampled active content: calls = %d", content.calls)
	}

	content.revision = "rev-2"
	unchanged, err := commands.Deploy(context.Background(), stubTx{}, "deploy-1003-1c", revisionedMinigameDefinition(1003, 1), at.Add(2*time.Hour))
	if err != nil || unchanged.Created {
		t.Fatalf("same revision after publish = %+v %v", unchanged, err)
	}
	if content.calls != 1 {
		t.Fatalf("a content publication rebound a stored definition: calls = %d", content.calls)
	}
	if store.definitions[syncStoreKey(1003, 1)].ContentRevision != "rev-1" {
		t.Fatal("the stored pin was rebound")
	}

	next, err := commands.Deploy(context.Background(), stubTx{}, "deploy-1003-2", revisionedMinigameDefinition(1003, 2), at.Add(3*time.Hour))
	if err != nil || !next.Created {
		t.Fatalf("new revision = %+v %v", next, err)
	}
	if store.definitions[syncStoreKey(1003, 2)].ContentRevision != "rev-2" {
		t.Fatalf("new revision pin = %q, want rev-2", store.definitions[syncStoreKey(1003, 2)].ContentRevision)
	}
	if content.calls != 2 {
		t.Fatalf("new revision samples = %d, want 2", content.calls)
	}
}

type foundationRaceStore struct {
	*syncMemoryStore
	winner     DefinitionRecord
	prechecked bool
}

func (store *foundationRaceStore) DefinitionTx(_ context.Context, _ tx.Queryer, activityID, revision int64) (*DefinitionRecord, error) {
	if !store.prechecked {
		store.prechecked = true
		return nil, nil
	}
	record := store.winner
	return &record, nil
}

func (store *foundationRaceStore) InsertDefinitionTx(context.Context, tx.Tx, DefinitionRecord, string, time.Time) error {
	return ErrRevisionExists
}

func TestDeployDuplicateRaceKeepsTheWinningPin(t *testing.T) {
	child := &foundationCatalogueChild{}
	modules := foundationModules(t, 1003, child)
	body, err := revisionedMinigameDefinition(1003, 1).Body()
	if err != nil {
		t.Fatal(err)
	}
	digest := sha256.Sum256(body)
	store := &foundationRaceStore{
		syncMemoryStore: newSyncMemoryStore(),
		winner:          DefinitionRecord{ActivityID: 1003, Revision: 1, Body: revisionedMinigameDefinition(1003, 1), SHA256: hex.EncodeToString(digest[:]), ContentRevision: "winner-revision"},
	}
	commands := deployCommandsWith(modules, store, &countingContent{revision: "loser-revision"})
	result, err := commands.Deploy(context.Background(), stubTx{}, "deploy-race", revisionedMinigameDefinition(1003, 1), time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	if result.Created {
		t.Fatalf("a racing duplicate reported Created: %+v", result)
	}
	if store.winner.ContentRevision != "winner-revision" {
		t.Fatalf("the winning pin was overwritten: %q", store.winner.ContentRevision)
	}
}

func TestDeployRefusesAnAbsentPinnedCatalogue(t *testing.T) {
	child := &foundationCatalogueChild{err: ErrCatalogueMissing}
	modules := foundationModules(t, 1003, child)
	store := newSyncMemoryStore()
	commands := deployCommandsWith(modules, store, &countingContent{revision: "rev-1"})
	_, err := commands.Deploy(context.Background(), stubTx{}, "deploy-no-catalogue", revisionedMinigameDefinition(1003, 1), time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC))
	if refusal := refusalOf(t, err); refusal.Code != CodeDefinitionInvalid {
		t.Fatalf("code = %s, want %s", refusal.Code, CodeDefinitionInvalid)
	}
	if len(store.definitions) != 0 {
		t.Fatal("an unpinnable definition was stored")
	}
}

type foundationCycleStore struct {
	Store
	record   DefinitionRecord
	inserted bool
}

func (store *foundationCycleStore) LatestDefinitionTx(context.Context, tx.Queryer, int64) (*DefinitionRecord, error) {
	record := store.record
	return &record, nil
}

func (store *foundationCycleStore) InsertCycleOccurrenceTx(context.Context, tx.Tx, domainevents.Occurrence, time.Time) (bool, error) {
	store.inserted = true
	return true, nil
}

func TestCycleSkipsADefinitionWithoutItsPinnedCatalogue(t *testing.T) {
	child := &foundationCatalogueChild{}
	store := &foundationCycleStore{record: DefinitionRecord{ActivityID: 1003, Revision: 1, Body: foundationDefinition(1003, 1)}}
	jobs := Jobs{Store: store, Modules: foundationModules(t, 1003, child), Hooks: foundationHooks(t), Coverage: syncCoverage{covered: true}}
	at := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
	slot := domainevents.Slot{ActivityID: 1003, StartsAt: at, EndsAt: at.Add(time.Hour)}
	if err := jobs.materialiseSlot(context.Background(), stubTx{}, 1, slot, Settings{}, at); err != nil {
		t.Fatal(err)
	}
	if store.inserted {
		t.Fatal("the cycle materialised a definition without its pinned catalogue")
	}
}

type foundationJoinStore struct {
	Store
	definition *DefinitionRecord
	requested  [2]int64
	seeded     bool
	inserted   bool
	overlaps   bool
	overlapEnd *time.Time
	occurrence *domainevents.Occurrence
}

func (store *foundationJoinStore) DefinitionTx(_ context.Context, _ tx.Queryer, activityID, revision int64) (*DefinitionRecord, error) {
	store.requested = [2]int64{activityID, revision}
	return store.definition, nil
}

func (store *foundationJoinStore) EnsureSettingsTx(context.Context, tx.Tx, int64, time.Time) (Settings, error) {
	store.seeded = true
	return Settings{}, nil
}

func (store *foundationJoinStore) OverlapsTx(_ context.Context, _ tx.Queryer, _ int64, _ int64, _ time.Time, end *time.Time, _ int64) (bool, error) {
	store.overlapEnd = end
	return store.overlaps, nil
}

func (store *foundationJoinStore) InsertGroupOccurrenceTx(_ context.Context, _ tx.Tx, occurrence domainevents.Occurrence, _ string, _ time.Time) (int64, bool, error) {
	store.inserted = true
	store.occurrence = &occurrence
	return 1, true, nil
}

func TestGlobalJoinReadsTheExactDefinitionAndSkipsNonReady(t *testing.T) {
	child := &foundationCatalogueChild{}
	store := &foundationJoinStore{definition: &DefinitionRecord{ActivityID: 1003, Revision: 4, Body: foundationDefinition(1003, 4)}}
	jobs := Jobs{Store: store, Modules: foundationModules(t, 1003, child), Hooks: foundationHooks(t), Coverage: syncCoverage{covered: true}}
	at := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
	end := at.Add(time.Hour)
	group := GlobalGroup{GlobalGroup: domainevents.GlobalGroup{ID: 8, ActivityID: 1003, DefinitionRevision: 4, StartsAt: at, EndsAt: &end, CreatedByCommand: "group"}}
	if err := jobs.joinServer(context.Background(), stubTx{}, group, 2, at); err != nil {
		t.Fatal(err)
	}
	if store.requested != [2]int64{1003, 4} {
		t.Fatalf("join read definition %v, want [1003 4]", store.requested)
	}
	if store.seeded || store.inserted {
		t.Fatalf("a non-ready group wrote (settings %v, insert %v)", store.seeded, store.inserted)
	}
}

func TestGlobalJoinInsertsAReadyExactDefinition(t *testing.T) {
	store := &foundationJoinStore{definition: &DefinitionRecord{ActivityID: 1099, Revision: 7, Body: domainevents.Definition{ActivityID: 1099, Revision: 7, Archetype: domainevents.ArchetypeDisplay}}}
	jobs := Jobs{Store: store, Modules: coreModules(t), Hooks: foundationHooks(t), Coverage: syncCoverage{covered: true}}
	at := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
	end := at.Add(time.Hour)
	group := GlobalGroup{GlobalGroup: domainevents.GlobalGroup{ID: 8, ActivityID: 1099, DefinitionRevision: 7, StartsAt: at, EndsAt: &end, CreatedByCommand: "group"}}
	if err := jobs.joinServer(context.Background(), stubTx{}, group, 2, at); err != nil {
		t.Fatal(err)
	}
	if !store.inserted || store.requested != [2]int64{1099, 7} {
		t.Fatalf("ready join requested %v inserted %v", store.requested, store.inserted)
	}
}

// TestGlobalJoinChecksTheClaimWindowNotTheBareEnd is A7: OverlapsTx must see
// the occurrence's claim window, so a claim-window overlap skips the server
// instead of failing the whole group transaction on insert.
func TestGlobalJoinChecksTheClaimWindowNotTheBareEnd(t *testing.T) {
	definition := domainevents.Definition{ActivityID: 1003, Revision: 4, Archetype: domainevents.ArchetypeTieredClaim, ClaimWindowHours: 6}
	store := &foundationJoinStore{definition: &DefinitionRecord{ActivityID: 1003, Revision: 4, Body: definition}}
	jobs := Jobs{Store: store, Modules: coreModules(t), Hooks: foundationHooks(t), Coverage: syncCoverage{covered: true}}
	at := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
	end := at.Add(time.Hour)
	group := GlobalGroup{GlobalGroup: domainevents.GlobalGroup{ID: 8, ActivityID: 1003, DefinitionRevision: 4, StartsAt: at, EndsAt: &end, CreatedByCommand: "group"}}
	if err := jobs.joinServer(context.Background(), stubTx{}, group, 2, at); err != nil {
		t.Fatal(err)
	}
	claimUntil := end.Add(6 * time.Hour)
	if store.overlapEnd == nil || !store.overlapEnd.Equal(claimUntil) {
		t.Fatalf("overlap end = %v, want the claim window %v", store.overlapEnd, claimUntil)
	}
	if store.occurrence == nil || store.occurrence.ClaimUntil == nil || !store.occurrence.ClaimUntil.Equal(claimUntil) {
		t.Fatalf("occurrence = %+v, want ClaimUntil %v", store.occurrence, claimUntil)
	}
}

func TestGlobalJoinSkipsAServerWhoseClaimWindowOverlaps(t *testing.T) {
	definition := domainevents.Definition{ActivityID: 1003, Revision: 4, Archetype: domainevents.ArchetypeTieredClaim, ClaimWindowHours: 6}
	store := &foundationJoinStore{definition: &DefinitionRecord{ActivityID: 1003, Revision: 4, Body: definition}, overlaps: true}
	jobs := Jobs{Store: store, Modules: coreModules(t), Hooks: foundationHooks(t), Coverage: syncCoverage{covered: true}}
	at := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
	end := at.Add(time.Hour)
	group := GlobalGroup{GlobalGroup: domainevents.GlobalGroup{ID: 8, ActivityID: 1003, DefinitionRevision: 4, StartsAt: at, EndsAt: &end, CreatedByCommand: "group"}}
	if err := jobs.joinServer(context.Background(), stubTx{}, group, 2, at); err != nil {
		t.Fatal(err)
	}
	if store.inserted {
		t.Fatal("a claim-window overlap still inserted the group occurrence")
	}
}

func TestScheduleAndListRefuseAMissingCataloguePin(t *testing.T) {
	at := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
	child := &foundationCatalogueChild{}
	store := readinessStore{record: DefinitionRecord{ActivityID: 1003, Revision: 1, Body: foundationDefinition(1003, 1)}}
	commands := syncCommands(store, newSyncMemoryAudit(), foundationHooks(t), syncCoverage{covered: true})
	commands.Modules = foundationModules(t, 1003, child)

	if _, err := commands.scheduleHandler(context.Background(), handlerScope(at), handlerCommand(t, "events.schedule", `{"activity_id":1003,"logical_server_ids":[1],"duration":"1d"}`)); err == nil {
		t.Fatal("a definition without its pinned catalogue must not schedule")
	} else if refusal := refusalOf(t, err); refusal.Code != CodeDefinitionInvalid {
		t.Fatalf("schedule refusal = %s", refusal.Code)
	}
	listed, err := commands.definitionListHandler(context.Background(), handlerScope(at), handlerCommand(t, "events.definition.list", `{}`))
	if err != nil {
		t.Fatal(err)
	}
	result, ok := listed.(definitionListResult)
	if !ok || len(result.Definitions) != 1 || result.Definitions[0].Readiness != ReadinessBackendContentMissing {
		t.Fatalf("list result = %+v", listed)
	}
	if len(child.calls) != 0 {
		t.Fatalf("an absent pin must fail before probing the catalogue, calls = %+v", child.calls)
	}

	pinned := readinessStore{record: DefinitionRecord{ActivityID: 1003, Revision: 1, Body: foundationDefinition(1003, 1), ContentRevision: "rev-1"}}
	checked := syncCommands(pinned, newSyncMemoryAudit(), foundationHooks(t), syncCoverage{covered: true})
	checked.Modules = foundationModules(t, 1003, child)
	child.calls = nil
	child.err = ErrCatalogueMissing
	defer func() { child.err = nil }()
	if _, err := checked.scheduleHandler(context.Background(), handlerScope(at), handlerCommand(t, "events.schedule", `{"activity_id":1003,"logical_server_ids":[1],"duration":"1d"}`)); err == nil {
		t.Fatal("a pinned definition whose catalogue is absent must not schedule")
	} else if refusal := refusalOf(t, err); refusal.Code != CodeDefinitionInvalid {
		t.Fatalf("pinned schedule refusal = %s", refusal.Code)
	}
	listedPinned, err := checked.definitionListHandler(context.Background(), handlerScope(at), handlerCommand(t, "events.definition.list", `{}`))
	if err != nil {
		t.Fatal(err)
	}
	pinnedResult, ok := listedPinned.(definitionListResult)
	if !ok || len(pinnedResult.Definitions) != 1 || pinnedResult.Definitions[0].Readiness != ReadinessBackendContentMissing {
		t.Fatalf("pinned list result = %+v", listedPinned)
	}
	if len(child.calls) != 2 {
		t.Fatalf("schedule and list must both probe the pinned catalogue, calls = %+v", child.calls)
	}
}

type foundationSettler struct {
	plans []grant.Plan
	err   error
}

func (setter *foundationSettler) SettleGrantTx(_ context.Context, _ tx.Tx, _ identity.ActorContext, plan grant.Plan, _ operation.Context, _ appi5.GrantTxOptions) (appi5.GrantResult, error) {
	setter.plans = append(setter.plans, plan)
	return appi5.GrantResult{}, setter.err
}

func grantLinesFixture(setter *foundationSettler) ChoiceGrant {
	return ChoiceGrant{Grants: setter, HeroContent: foundationHeroContent{}, Heroes: foundationHeroOwner{}, Fragments: foundationFragments{}, HeroWire: foundationHeroWire}
}

type foundationHeroContent struct {
	policy character.HeroNormalSummonPolicy
	err    error
}

func (content foundationHeroContent) HeroNormalSummonTx(context.Context, tx.Queryer, string, int64) (character.HeroNormalSummonPolicy, error) {
	return content.policy, content.err
}

type foundationHeroOwner struct {
	owned     bool
	duplicate bool
	origin    int64
	err       error
}

func (owner foundationHeroOwner) LockStoryRosterTx(context.Context, tx.Tx, identity.PlayerID) error {
	return nil
}

func (owner foundationHeroOwner) OwnsOriginTx(context.Context, tx.Tx, identity.PlayerID, int64) (bool, error) {
	return owner.owned, owner.err
}

func (owner foundationHeroOwner) AwardStoryPartnerTx(context.Context, tx.Tx, identity.PlayerID, int64, string, operation.Context) (character.Hero, *character.CollectionAdmissionProof, error) {
	if owner.duplicate {
		return character.Hero{TableID: 4001, OriginTableID: owner.origin}, nil, owner.err
	}
	return character.Hero{TableID: 4001}, &character.CollectionAdmissionProof{}, owner.err
}

type foundationFragments struct {
	stone [2]int64
	err   error
}

func (fragments foundationFragments) HeroFragmentsTx(context.Context, tx.Queryer, string, int64) ([2]int64, error) {
	return fragments.stone, fragments.err
}

func foundationHeroWire(hero character.Hero) (map[string]any, error) {
	return map[string]any{"table_id": hero.TableID}, nil
}

func TestChoiceGrantLinesKeepsTheSuppliedBusinessKey(t *testing.T) {
	at := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
	setter := &foundationSettler{}
	granting := grantLinesFixture(setter)
	actor := identity.ActorContext{PlayerID: 7}
	occurrence := &domainevents.Occurrence{ID: 9}
	stack := []domainevents.RewardLine{{Kind: domainevents.RewardKindItem, ItemID: 50001003, Amount: 2}}
	operations := operation.Context{StartedAt: at}

	for _, key := range []string{"event:9:7:1:day1", "event:9:7:1:day2"} {
		if _, err := granting.GrantLines(context.Background(), stubTx{}, actor, operations, occurrence, stack, "rev-1", key); err != nil {
			t.Fatal(err)
		}
	}
	if len(setter.plans) != 2 || setter.plans[0].Source.BusinessKey != "event:9:7:1:day1" || setter.plans[1].Source.BusinessKey != "event:9:7:1:day2" {
		t.Fatalf("stack-only keys = %+v", setter.plans)
	}
	if setter.plans[0].Lines[0].Kind != grant.StackItem {
		t.Fatalf("stack line = %+v", setter.plans[0].Lines[0])
	}

	money := []domainevents.RewardLine{{Kind: domainevents.RewardKindCurrency, ResourceKey: "mana", Amount: 30}}
	setter.plans = nil
	for _, key := range []string{"event:9:7:1:day1", "event:9:7:1:day2"} {
		if _, err := granting.GrantLines(context.Background(), stubTx{}, actor, operations, occurrence, money, "rev-1", key); err != nil {
			t.Fatal(err)
		}
	}
	if len(setter.plans) != 2 || setter.plans[0].Source.BusinessKey == setter.plans[1].Source.BusinessKey {
		t.Fatalf("mana-only day keys collided: %+v", setter.plans)
	}
	if setter.plans[0].Lines[0].Kind != grant.ScalarCurrency || setter.plans[0].Lines[0].ResourceKey != "mana" {
		t.Fatalf("currency line = %+v", setter.plans[0].Lines[0])
	}
}

func TestChoiceGrantKeepsTheOldSettlementIdentity(t *testing.T) {
	setter := &foundationSettler{}
	granting := grantLinesFixture(setter)
	tier := domainevents.Tier{ID: 3, Choices: []domainevents.Choice{{Lines: []domainevents.RewardLine{{Kind: domainevents.RewardKindItem, ItemID: 50001003, Amount: 1}}}}}
	actor := identity.ActorContext{PlayerID: 7}
	if _, err := granting.Grant(context.Background(), stubTx{}, actor, operation.Context{}, &domainevents.Occurrence{ID: 9}, tier, 1, "rev-1"); err != nil {
		t.Fatal(err)
	}
	if len(setter.plans) != 1 || setter.plans[0].Source.BusinessKey != "event:9:7:3" {
		t.Fatalf("old key = %+v", setter.plans)
	}
}

func TestChoiceGrantLinesValidatesBoundaries(t *testing.T) {
	granting := grantLinesFixture(&foundationSettler{})
	actor := identity.ActorContext{PlayerID: 7}
	occurrence := &domainevents.Occurrence{ID: 9}
	stack := []domainevents.RewardLine{{Kind: domainevents.RewardKindItem, ItemID: 1, Amount: 1}}
	cases := []struct {
		name    string
		tx      tx.Tx
		actor   identity.ActorContext
		occ     *domainevents.Occurrence
		lines   []domainevents.RewardLine
		key     string
		wantErr error
	}{
		{"nil transaction", nil, actor, occurrence, stack, "key", ErrUnavailable},
		{"nil occurrence", stubTx{}, actor, nil, stack, "key", ErrUnavailable},
		{"zero player", stubTx{}, identity.ActorContext{}, occurrence, stack, "key", ErrUnavailable},
		{"empty key", stubTx{}, actor, occurrence, stack, "", ErrUnavailable},
		{"empty lines", stubTx{}, actor, occurrence, nil, "key", ErrClaimRejected},
		{"unknown kind", stubTx{}, actor, occurrence, []domainevents.RewardLine{{Kind: "gold", Amount: 1}}, "key", ErrClaimRejected},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			if _, err := granting.GrantLines(context.Background(), test.tx, test.actor, operation.Context{}, test.occ, test.lines, "rev-1", test.key); !errors.Is(err, test.wantErr) {
				t.Fatalf("err = %v, want %v", err, test.wantErr)
			}
		})
	}
}

func TestChoiceGrantLinesPropagatesGrantFailure(t *testing.T) {
	fault := errors.New("grant owner refused")
	granting := grantLinesFixture(&foundationSettler{err: fault})
	_, err := granting.GrantLines(context.Background(), stubTx{}, identity.ActorContext{PlayerID: 7}, operation.Context{}, &domainevents.Occurrence{ID: 9}, []domainevents.RewardLine{{Kind: domainevents.RewardKindItem, ItemID: 1, Amount: 1}}, "rev-1", "key")
	if !errors.Is(err, fault) {
		t.Fatalf("err = %v, want %v", err, fault)
	}
}

func TestChoiceGrantLinesKeepsHeroAndDuplicateOrder(t *testing.T) {
	setter := &foundationSettler{}
	granting := grantLinesFixture(setter)
	granting.HeroContent = foundationHeroContent{policy: character.HeroNormalSummonPolicy{Template: character.HeroAcquisitionTemplate{OriginTableID: 7001}}}
	actor := identity.ActorContext{PlayerID: 7}
	occurrence := &domainevents.Occurrence{ID: 9}
	lines := []domainevents.RewardLine{
		{Kind: domainevents.RewardKindCurrency, ResourceKey: "mana", Amount: 5},
		{Kind: domainevents.RewardKindHero, ItemID: 4001, Amount: 1},
		{Kind: domainevents.RewardKindItem, ItemID: 50001003, Amount: 2},
	}

	granting.Heroes = foundationHeroOwner{owned: false}
	awards, err := granting.GrantLines(context.Background(), stubTx{}, actor, operation.Context{}, occurrence, lines, "rev-1", "key-new")
	if err != nil {
		t.Fatal(err)
	}
	if len(awards) != 3 || awards[1]["is_partner"] != true || awards[1]["to_stone"] != false || awards[1]["item_num"] != int64(1) {
		t.Fatalf("new hero award = %+v", awards)
	}

	setter.plans = nil
	granting.Heroes = foundationHeroOwner{owned: true}
	granting.Fragments = foundationFragments{stone: [2]int64{9001, 5}}
	awards, err = granting.GrantLines(context.Background(), stubTx{}, actor, operation.Context{}, occurrence, lines, "rev-1", "key-stone")
	if err != nil {
		t.Fatal(err)
	}
	if awards[1]["table_id"] != int64(9001) || awards[1]["item_num"] != int64(5) || awards[1]["to_stone"] != true {
		t.Fatalf("duplicate hero award = %+v", awards[1])
	}
	if len(setter.plans) != 1 {
		t.Fatalf("fungible plans = %+v", setter.plans)
	}
	if len(setter.plans[0].Lines) != 3 || setter.plans[0].Lines[1].ItemID != 9001 {
		t.Fatalf("duplicate conversion line = %+v", setter.plans[0].Lines)
	}
}

func TestGenericDefinitionStillRefusesAFourthChoice(t *testing.T) {
	choice := `{"lines":[{"kind":"item","item_id":50001003,"amount":1}]}`
	definition := func(choices int) []byte {
		return []byte(`{"activity_id":1098,"revision":1,"archetype":"TIERED_CLAIM","client_requirements":{},"default_days":-1,"tiers":[{"id":1,"requirement":{"kind":"player_level","value":1},"choices":[` +
			strings.Repeat(choice+",", choices-1) + choice + `]}]}`)
	}
	if _, err := domainevents.ParseDefinition(definition(3)); err != nil {
		t.Fatalf("three generic choices must stay valid: %v", err)
	}
	if _, err := domainevents.ParseDefinition(definition(4)); err == nil {
		t.Fatal("a fourth generic choice must stay invalid")
	}
}

func TestStoredClaimReplyExcludesTransportCounters(t *testing.T) {
	zero, lucky := int64(0), int64(4)
	result := ClaimResult{Awards: []map[string]any{{"table_id": int64(50001003), "item_num": int64(1)}}, SignTimes: &zero, LuckyStar: &lucky}
	body, version, err := payload.Encode(claimStoredReply{Awards: result.Awards})
	if err != nil {
		t.Fatal(err)
	}
	var stored map[string]json.RawMessage
	if err := json.Unmarshal(body, &stored); err != nil {
		t.Fatal(err)
	}
	if _, present := stored["sign_times"]; present {
		t.Fatalf("stored claim body carries sign_times: %s", body)
	}
	if _, present := stored["lucky_star"]; present {
		t.Fatalf("stored claim body carries lucky_star: %s", body)
	}
	if len(stored) != 1 {
		t.Fatalf("stored claim keys = %v", stored)
	}
	var out ClaimResult
	if err := payload.Decode("player_event_claims", version, []byte(`{"awards":[{"table_id":50001003,"item_num":1}]}`), &out); err != nil {
		t.Fatal(err)
	}
	if out.SignTimes != nil || out.LuckyStar != nil {
		t.Fatalf("strict stored decode populated transport counters: %+v", out)
	}
}
