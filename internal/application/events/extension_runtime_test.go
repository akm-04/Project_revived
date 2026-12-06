package events

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"gxb.local/backend/v2/internal/application/activitydirectory"
	"gxb.local/backend/v2/internal/application/generation"
	appi5 "gxb.local/backend/v2/internal/application/i5"
	"gxb.local/backend/v2/internal/application/playerroot"
	"gxb.local/backend/v2/internal/domain/character"
	domainevents "gxb.local/backend/v2/internal/domain/events"
	"gxb.local/backend/v2/internal/domain/grant"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/clock"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/payload"
	"gxb.local/backend/v2/internal/foundation/policy"
	"gxb.local/backend/v2/internal/foundation/receipt"
	"gxb.local/backend/v2/internal/foundation/tx"
)

// --- registration -----------------------------------------------------------

type extensionChild struct{}

func (extensionChild) SettleMinigameTx(context.Context, tx.Tx, domainevents.Occurrence, time.Time) error {
	return nil
}
func (extensionChild) PurgeMinigameTx(context.Context, tx.Tx, time.Time, int) (int64, error) {
	return 0, nil
}
func (extensionChild) ClaimMilestone(context.Context, identity.ActorContext, int64, int64, int, operation.Context) (ClaimResult, error) {
	return ClaimResult{}, ErrClaimRejected
}

type extensionTransactional struct {
	calls  int
	result ClaimResult
	err    error
}

func (child *extensionTransactional) ClaimMilestone(context.Context, identity.ActorContext, int64, int64, int, operation.Context) (ClaimResult, error) {
	return ClaimResult{}, ErrClaimRejected
}
func (child *extensionTransactional) CheckCatalogueTx(context.Context, tx.Queryer, int64, string) error {
	return nil
}
func (child *extensionTransactional) SettleMinigameTx(context.Context, tx.Tx, domainevents.Occurrence, time.Time) error {
	return nil
}
func (child *extensionTransactional) PurgeMinigameTx(context.Context, tx.Tx, time.Time, int) (int64, error) {
	return 0, nil
}
func (child *extensionTransactional) ClaimRewardTx(context.Context, MutationScope, RewardRequest) (ClaimResult, error) {
	child.calls++
	return child.result, child.err
}

type extensionDaily struct {
	extensionTransactional
	allows bool
}

func (child *extensionDaily) AllowsNoAwardClaim() bool { return child.allows }

type extensionCatalogue struct {
	revisions []string
	err       error
}

func (catalogue *extensionCatalogue) CheckCatalogueTx(_ context.Context, _ tx.Queryer, _ int64, revision string) error {
	catalogue.revisions = append(catalogue.revisions, revision)
	return catalogue.err
}

func extensionModules(t *testing.T, modules ...Module) Modules {
	t.Helper()
	built, err := NewModules(append(CoreModules(), modules...)...)
	if err != nil {
		t.Fatal(err)
	}
	return built
}

func TestExtensionTransactionalModuleRequiresCatalogue(t *testing.T) {
	child := &extensionDaily{allows: true}
	for _, test := range []struct {
		name   string
		module Module
	}{
		{"missing catalogue", Module{ActivityID: 5000, Archetype: domainevents.ArchetypeMinigame, Minigame: child, TransactionalClaims: child}},
		{"missing lifecycle", Module{ActivityID: 5000, Archetype: domainevents.ArchetypeMinigame, Catalogue: &extensionCatalogue{}, TransactionalClaims: child}},
		{"legacy and transactional together", Module{ActivityID: 5000, Archetype: domainevents.ArchetypeMinigame, Minigame: child, Catalogue: &extensionCatalogue{}, Claims: child, TransactionalClaims: child}},
		{"claims on a tiered claim module", Module{ActivityID: 5000, Archetype: domainevents.ArchetypeTieredClaim, Claims: child}},
	} {
		t.Run(test.name, func(t *testing.T) {
			if _, err := NewModules(append(CoreModules(), test.module)...); err == nil {
				t.Fatal("invalid registration accepted")
			}
		})
	}
}

func TestExtensionTypedNilCapabilitiesRefused(t *testing.T) {
	var typedNil *extensionTransactional
	for name, module := range map[string]Module{
		"minigame":      {ActivityID: 5000, Archetype: domainevents.ArchetypeMinigame, Minigame: typedNil},
		"claims":        {ActivityID: 5000, Archetype: domainevents.ArchetypeMinigame, Minigame: extensionChild{}, Claims: typedNil},
		"catalogue":     {ActivityID: 5000, Archetype: domainevents.ArchetypeMinigame, Minigame: extensionChild{}, Catalogue: typedNil},
		"transactional": {ActivityID: 5000, Archetype: domainevents.ArchetypeMinigame, Minigame: extensionChild{}, Catalogue: &extensionCatalogue{}, TransactionalClaims: typedNil},
		"details":       {ActivityID: 5000, Archetype: domainevents.ArchetypeTieredClaim, Details: (*extensionDetails)(nil)},
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := NewModules(append(CoreModules(), module)...); err == nil {
				t.Fatal("a typed nil capability was accepted")
			}
		})
	}
}

type extensionDetails struct{}

func (*extensionDetails) DetailsTx(context.Context, tx.Queryer, identity.PlayerID, domainevents.Occurrence, time.Time) (map[string]any, error) {
	return nil, nil
}

func TestExtensionRewardCounterDeclarations(t *testing.T) {
	for name, counters := range map[string][]string{
		"reserved":         {"lucky_star"},
		"envelope":         {"awards"},
		"refusal envelope": {"error"},
		"duplicate":        {"gift_times", "gift_times"},
		"blank":            {""},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := NewModules(append(CoreModules(), Module{ActivityID: 5000, Archetype: domainevents.ArchetypeTieredClaim, RewardCounters: counters})...)
			if err == nil {
				t.Fatalf("counter declaration %v accepted", counters)
			}
		})
	}
	modules := extensionModules(t, Module{ActivityID: 5000, Archetype: domainevents.ArchetypeTieredClaim, RewardCounters: []string{"gift_times", "award_time"}})
	if len(modules.registeredModule(5000).RewardCounters) != 2 {
		t.Fatal("declared counters were dropped")
	}
}

// TestExtensionCompiledDisabledNoAwardKeeps409 keeps the compiled request
// shape after a module stops serving: the no-award arm is still recognised
// (409), an ordinary module without the capability keeps the parser 400.
func TestExtensionCompiledDisabledNoAwardKeeps409(t *testing.T) {
	child := &extensionDaily{allows: true}
	modules := extensionModules(t, Module{ActivityID: 5000, Archetype: domainevents.ArchetypeMinigame, Minigame: child, Catalogue: &extensionCatalogue{}, TransactionalClaims: child, Disabled: true})
	service := ClaimService{Modules: modules}
	if _, served := modules.Served(5000); served {
		t.Fatal("a disabled module is still served")
	}
	if modules.Details(5000) != nil || modules.Minigame(5000) != nil || modules.Catalogue(5000) != nil {
		t.Fatal("a disabled module still exposes serving capabilities")
	}
	if !service.DailyClaimAvailable(5000) {
		t.Fatal("the compiled no-award shape must stay recognisable when disabled")
	}
	if _, err := service.ClaimDaily(context.Background(), identity.ActorContext{PlayerID: 7, LogicalServerID: 1}, operation.Context{StartedAt: time.Unix(500, 0)}, 5000); !errors.Is(err, ErrClaimRejected) {
		t.Fatalf("disabled no-award claim = %v, want the 409 refusal", err)
	}
	ordinary := ClaimService{Modules: extensionModules(t, Module{ActivityID: 5001, Archetype: domainevents.ArchetypeTieredClaim})}
	if ordinary.DailyClaimAvailable(5001) {
		t.Fatal("an ordinary module must keep the ordinary missing-award 400")
	}
}

// extensionCountingStore records the generic claim seams. Embedding Store
// keeps the fake small: an unguarded call reaches the counting methods and
// fails the zero-call assertion instead of passing silently.
type extensionCountingStore struct {
	Store
	occurrenceCalls int
	lockCalls       int
	definitionCalls int
	insertCalls     int
	updateCalls     int
	existing        *Claim
	occurrence      *domainevents.Occurrence
}

func (store *extensionCountingStore) ClaimOccurrenceTx(context.Context, tx.Queryer, int64, int64, time.Time) (*domainevents.Occurrence, error) {
	store.occurrenceCalls++
	return store.occurrence, nil
}

func (store *extensionCountingStore) LockOccurrenceSharedTx(context.Context, tx.Tx, int64) (*domainevents.Occurrence, error) {
	store.lockCalls++
	return &domainevents.Occurrence{ID: 11, LogicalServerID: 1, ActivityID: 5001, DefinitionRevision: 1, StartsAt: time.Unix(0, 0)}, nil
}

func (store *extensionCountingStore) DefinitionTx(context.Context, tx.Queryer, int64, int64) (*DefinitionRecord, error) {
	store.definitionCalls++
	return &DefinitionRecord{ActivityID: 5001, Revision: 1, ContentRevision: "rev-a", Body: domainevents.Definition{
		ActivityID: 5001, Revision: 1, Archetype: domainevents.ArchetypeTieredClaim,
		Tiers: []domainevents.Tier{{ID: 1, Choices: []domainevents.Choice{{Lines: []domainevents.RewardLine{{Kind: domainevents.RewardKindItem, ItemID: 50001003, Amount: 1}}}}}},
	}}, nil
}

func (store *extensionCountingStore) InsertClaimTx(context.Context, tx.Tx, Claim) (Claim, bool, error) {
	store.insertCalls++
	if store.existing != nil {
		return *store.existing, false, nil
	}
	return Claim{}, true, nil
}

func (store *extensionCountingStore) UpdateClaimReplyTx(context.Context, tx.Tx, Claim, json.RawMessage) error {
	store.updateCalls++
	return nil
}

type extensionReadyLevels struct{}

func (extensionReadyLevels) PlayerLevelTx(context.Context, tx.Queryer, identity.PlayerID) (int64, bool, error) {
	return 99, true, nil
}

type extensionReadyContent struct{}

func (extensionReadyContent) ActiveRevision(context.Context, tx.Queryer) (string, error) {
	return "rev-a", nil
}

type extensionHeroContent struct{}

func (extensionHeroContent) HeroNormalSummonTx(context.Context, tx.Queryer, string, int64) (character.HeroNormalSummonPolicy, error) {
	return character.HeroNormalSummonPolicy{}, nil
}

type extensionHeroOwner struct {
	locks  int
	awards int
	owned  bool
}

func (owner *extensionHeroOwner) LockStoryRosterTx(context.Context, tx.Tx, identity.PlayerID) error {
	owner.locks++
	return nil
}
func (owner *extensionHeroOwner) OwnsOriginTx(context.Context, tx.Tx, identity.PlayerID, int64) (bool, error) {
	return owner.owned, nil
}
func (owner *extensionHeroOwner) AwardStoryPartnerTx(context.Context, tx.Tx, identity.PlayerID, int64, string, operation.Context) (character.Hero, *character.CollectionAdmissionProof, error) {
	owner.awards++
	return character.Hero{}, &character.CollectionAdmissionProof{}, nil
}

type extensionHeroFragments struct{}

func (extensionHeroFragments) HeroFragmentsTx(context.Context, tx.Queryer, string, int64) ([2]int64, error) {
	return [2]int64{50001003, 1}, nil
}

// TestExtensionCompiledDisabledClaimRefusesGenericArms proves the common guard
// runs before both claim arms: a ready generic service refuses a fresh and an
// existing stored-row request with the 409 refusal and touches no seam.
func TestExtensionCompiledDisabledClaimRefusesGenericArms(t *testing.T) {
	modules, err := NewModules(append(CoreModules(), Module{ActivityID: 5001, Archetype: domainevents.ArchetypeTieredClaim, Disabled: true})...)
	if err != nil {
		t.Fatal(err)
	}
	body, version := storedAwardsBody(t, []map[string]any{{"table_id": int64(50001003), "item_num": int64(1)}})
	existing := &Claim{PlayerID: 7, OccurrenceID: 11, Tier: 1, Period: ClaimPeriodPermanent, Choice: 1, AwardBody: body, PayloadVersion: version}
	at := time.Date(2026, 12, 2, 4, 0, 0, 0, time.UTC)
	for name, stored := range map[string]*Claim{"fresh": nil, "existing stored row": existing} {
		t.Run(name, func(t *testing.T) {
			store := &extensionCountingStore{existing: stored, occurrence: &domainevents.Occurrence{
				ID: 11, LogicalServerID: 1, ActivityID: 5001, DefinitionRevision: 1, StartsAt: at.Add(-time.Hour)}}
			fakes := &extensionFakes{roots: []playerroot.Root{{PlayerID: 7, LogicalServerID: 1}}}
			settler := &extensionSettler{}
			service := ClaimService{
				Runner: tx.Runner{DB: &extensionDB{}}, Store: store, Fence: fakes, Players: extensionPlayers{fakes: fakes},
				Levels: extensionReadyLevels{}, Content: extensionReadyContent{}, Modules: modules,
				ChoiceGrant: ChoiceGrant{HeroContent: extensionHeroContent{}, Heroes: &extensionHeroOwner{}, Fragments: extensionHeroFragments{},
					Grants: settler, HeroWire: func(character.Hero) (map[string]any, error) { return nil, nil }},
			}
			if !service.ready() {
				t.Fatal("the fixture must be a ready generic service so the guard, not readiness, refuses")
			}
			op, err := (operation.Factory{Clock: clock.Fixed{T: at}}).New(policy.Set{})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := service.Claim(context.Background(), identity.ActorContext{PlayerID: 7, LogicalServerID: 1}, op, RewardRequest{ActivityID: 5001, AwardID: 1, Choice: 1, HasAward: true}); !errors.Is(err, ErrClaimRejected) {
				t.Fatalf("disabled claim = %v, want the 409 refusal", err)
			}
			if store.occurrenceCalls != 0 || store.lockCalls != 0 || store.definitionCalls != 0 || store.insertCalls != 0 || settler.calls != 0 {
				t.Fatalf("disabled claim touched seams: %+v settler %d", store, settler.calls)
			}
		})
	}
	t.Run("transactional arm is guarded too", func(t *testing.T) {
		child := &extensionTransactional{result: ClaimResult{Awards: []map[string]any{}}}
		transactional, err := NewModules(append(CoreModules(), Module{ActivityID: 5003, Archetype: domainevents.ArchetypeMinigame,
			Minigame: extensionChild{}, Catalogue: &extensionCatalogue{}, TransactionalClaims: child, Disabled: true})...)
		if err != nil {
			t.Fatal(err)
		}
		service := ClaimService{Modules: transactional}
		op, err := (operation.Factory{Clock: clock.Fixed{T: at}}).New(policy.Set{})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := service.Claim(context.Background(), identity.ActorContext{PlayerID: 7, LogicalServerID: 1}, op, RewardRequest{ActivityID: 5003, AwardID: 1, Choice: 1, HasAward: true}); !errors.Is(err, ErrClaimRejected) {
			t.Fatalf("disabled transactional claim = %v, want the 409 refusal", err)
		}
		if child.calls != 0 {
			t.Fatalf("disabled transactional child ran %d times", child.calls)
		}
	})
	t.Run("unregistered id keeps the legacy path", func(t *testing.T) {
		store := &extensionCountingStore{}
		fakes := &extensionFakes{roots: []playerroot.Root{{PlayerID: 7, LogicalServerID: 1}}}
		service := ClaimService{
			Runner: tx.Runner{DB: &extensionDB{}}, Store: store, Fence: fakes, Players: extensionPlayers{fakes: fakes},
			Levels: extensionReadyLevels{}, Content: extensionReadyContent{}, Modules: modules,
			ChoiceGrant: ChoiceGrant{HeroContent: extensionHeroContent{}, Heroes: &extensionHeroOwner{}, Fragments: extensionHeroFragments{},
				Grants: &extensionSettler{}, HeroWire: func(character.Hero) (map[string]any, error) { return nil, nil }},
		}
		op, err := (operation.Factory{Clock: clock.Fixed{T: at}}).New(policy.Set{})
		if err != nil {
			t.Fatal(err)
		}
		store.occurrence = nil
		if _, err := service.Claim(context.Background(), identity.ActorContext{PlayerID: 7, LogicalServerID: 1}, op, RewardRequest{ActivityID: 5099, AwardID: 1, Choice: 1, HasAward: true}); !errors.Is(err, ErrClaimRejected) {
			t.Fatalf("unregistered claim = %v, want the legacy path refusal", err)
		}
		if store.occurrenceCalls != 1 {
			t.Fatalf("unregistered id did not take the legacy path: %+v", store)
		}
	})
}

// TestExtensionCompiledDisabledRefusesReadinessScheduleAndProjection proves a
// disabled registered module is still a compiled owner: deploy, schedule and
// MID 229 refuse it before the unowned DISPLAY fallback, while a genuinely
// unowned DISPLAY id keeps listing.
func TestExtensionCompiledDisabledRefusesReadinessScheduleAndProjection(t *testing.T) {
	modules, err := NewModules(append(CoreModules(),
		Module{ActivityID: 5001, Archetype: domainevents.ArchetypeTieredClaim, Disabled: true},
		Module{ActivityID: 5002, Archetype: domainevents.ArchetypeMinigame, Minigame: extensionChild{}, Disabled: true},
	)...)
	if err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 12, 2, 4, 0, 0, 0, time.UTC)
	tiered := domainevents.Definition{ActivityID: 5001, Revision: 1, Archetype: domainevents.ArchetypeTieredClaim, DefaultDays: 3}
	if _, err := deployCommands(modules).Deploy(context.Background(), stubTx{}, "unit-disabled", tiered, at); err == nil {
		t.Fatal("deploy accepted a disabled module definition")
	} else if refusal := refusalOf(t, err); refusal.Code != CodeDefinitionInvalid {
		t.Fatalf("deploy refusal = %s", refusal.Code)
	}
	for _, archetype := range []domainevents.Archetype{domainevents.ArchetypeTieredClaim, domainevents.ArchetypeRuleModifier, domainevents.ArchetypeExchange} {
		if refusal := definitionArchetypeGate(domainevents.Definition{ActivityID: 5001, Revision: 1, Archetype: archetype}, modules); refusal == nil {
			t.Fatalf("disabled %s definition passed the archetype gate", archetype)
		}
	}
	hooks, err := NewHookRegistry()
	if err != nil {
		t.Fatal(err)
	}
	commands := Commands{Store: readinessStore{record: DefinitionRecord{ActivityID: 5001, Revision: 1, Body: tiered}}, Hooks: hooks, Coverage: syncCoverage{covered: true}, Modules: modules}
	if _, err := commands.scheduleHandler(context.Background(), handlerScope(at), handlerCommand(t, "events.schedule", `{"activity_id":5001,"logical_server_ids":[1],"duration":"1d"}`)); err == nil {
		t.Fatal("schedule accepted a disabled module definition")
	}
	readiness, err := EvaluateReadiness(context.Background(), tiered, modules, hooks, syncCoverage{covered: true})
	if err != nil {
		t.Fatal(err)
	}
	if readiness.Refusal() == nil || readiness.State == ReadinessReady {
		t.Fatalf("disabled readiness = %+v", readiness)
	}
	disabledMinigame := domainevents.Definition{ActivityID: 5002, Revision: 1, Archetype: domainevents.ArchetypeMinigame, DefaultDays: 3}
	minigameReadiness, err := EvaluateReadiness(context.Background(), disabledMinigame, modules, hooks, syncCoverage{covered: true})
	if err != nil {
		t.Fatal(err)
	}
	if minigameReadiness.State != ReadinessMinigameUnbuilt {
		t.Fatalf("disabled MINIGAME readiness = %+v, want the existing owner-gate state", minigameReadiness)
	}

	store := &memoStore{definitions: map[[2]int64]DefinitionRecord{}}
	store.occurrences = []domainevents.Occurrence{
		{ID: 41, LogicalServerID: 7, ActivityID: 5001, DefinitionRevision: 1, StartsAt: at.Add(-time.Hour)},
		{ID: 42, LogicalServerID: 7, ActivityID: 1099, DefinitionRevision: 1, StartsAt: at.Add(-time.Hour)},
	}
	for _, activityID := range []int64{5001, 1099} {
		store.definitions[[2]int64{activityID, 1}] = DefinitionRecord{ActivityID: activityID, Revision: 1,
			Body: domainevents.Definition{ActivityID: activityID, Revision: 1, Archetype: domainevents.ArchetypeDisplay, DefaultDays: 3}}
	}
	project := func(activityID int64) bool {
		provider := ActivityProvider{Store: store, TableID: activityID, Queryer: &memoQueryer{}, Modules: modules}
		_, present, err := provider.Project(context.Background(), activitydirectory.ProjectionContext{Actor: memoActor(t), DecisionAt: at})
		if err != nil {
			t.Fatal(err)
		}
		return present
	}
	if project(5001) {
		t.Fatal("a disabled registered module listed through the DISPLAY fallback")
	}
	if !project(1099) {
		t.Fatal("a genuinely unowned DISPLAY id stopped listing")
	}
}

// --- canonical request identity --------------------------------------------

func TestExtensionReceiptCanonicalObjectOrdering(t *testing.T) {
	first, err := canonicalJSONObject(json.RawMessage(`{"b":{"y":2,"x":1},"a":9223372036854775807}`))
	if err != nil {
		t.Fatal(err)
	}
	second, err := canonicalJSONObject(json.RawMessage(`{"a":9223372036854775807,"b":{"x":1,"y":2}}`))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(first, second) {
		t.Fatalf("reordered keys differ:\\n%s\\n%s", first, second)
	}
	if !bytes.Contains(first, []byte("9223372036854775807")) {
		t.Fatalf("canonical form lost int64 precision: %s", first)
	}
	for _, invalid := range []string{`{"a":1}{"a":2}`, `[1]`, `{"a":1} trailing`, ""} {
		if _, err := canonicalJSONObject(json.RawMessage(invalid)); err == nil {
			t.Fatalf("invalid parameters %q accepted", invalid)
		}
	}
}

// --- mutation runner fakes --------------------------------------------------

type extensionTime struct{ at time.Time }

func (source extensionTime) Now(context.Context) (time.Time, error) { return source.at, nil }

type extensionTag int64

func (tag extensionTag) RowsAffected() int64 { return int64(tag) }

type extensionRow struct{}

func (extensionRow) Scan(...any) error { return nil }

type extensionTx struct {
	db         *extensionDB
	committed  bool
	rolledBack bool
}

func (handle *extensionTx) QueryRow(context.Context, string, ...any) tx.Row { return extensionRow{} }
func (handle *extensionTx) Exec(context.Context, string, ...any) (tx.CommandTag, error) {
	return extensionTag(0), nil
}
func (handle *extensionTx) Commit(context.Context) error {
	handle.committed = true
	return handle.db.commitError
}
func (handle *extensionTx) Rollback(context.Context) error {
	handle.rolledBack = true
	handle.db.effects = handle.db.snapshot
	return nil
}

type extensionDB struct {
	mu          sync.Mutex
	attempts    int
	effects     int
	snapshot    int
	commitError error
	handles     []*extensionTx
}

func (db *extensionDB) Begin(context.Context, tx.Options) (tx.Tx, error) {
	db.mu.Lock()
	defer db.mu.Unlock()
	db.attempts++
	db.snapshot = db.effects
	handle := &extensionTx{db: db}
	db.handles = append(db.handles, handle)
	return handle, nil
}

type extensionFakes struct {
	order               []string
	fenceErr            error
	occurrence          *domainevents.Occurrence
	definition          *DefinitionRecord
	definitionB         *DefinitionRecord
	definitionRevisions []int64
	catalogue           *extensionCatalogue
	receipts            *extensionReceipts
	definitions         int
	roots               []playerroot.Root
}

type extensionReceipts struct {
	mu      sync.Mutex
	byKey   map[string]receipt.Receipt
	findErr error
	putErr  error
}

func newExtensionReceipts() *extensionReceipts {
	return &extensionReceipts{byKey: map[string]receipt.Receipt{}}
}

func receiptKey(id receipt.Identity) string {
	return fmt.Sprintf("%s/%s/%s/%s/%s", id.OwnerKind, id.OwnerKey, id.Domain, id.Operation, id.SemanticKey)
}

func (store *extensionReceipts) FindTx(_ context.Context, _ tx.Queryer, id receipt.Identity) (receipt.Receipt, bool, error) {
	store.mu.Lock()
	defer store.mu.Unlock()
	if store.findErr != nil {
		return receipt.Receipt{}, false, store.findErr
	}
	stored, found := store.byKey[receiptKey(id)]
	return stored, found, nil
}

func (store *extensionReceipts) Find(ctx context.Context, id receipt.Identity) (receipt.Receipt, bool, error) {
	return store.FindTx(ctx, nil, id)
}

func (store *extensionReceipts) PutTx(_ context.Context, _ tx.Tx, record receipt.Receipt) (receipt.PutResult, error) {
	store.mu.Lock()
	defer store.mu.Unlock()
	if store.putErr != nil {
		return receipt.PutResult{}, store.putErr
	}
	if store.byKey == nil {
		store.byKey = map[string]receipt.Receipt{}
	}
	key := receiptKey(record.Identity)
	if existing, found := store.byKey[key]; found {
		return receipt.PutResult{Receipt: existing, Inserted: false}, nil
	}
	store.byKey[key] = record
	return receipt.PutResult{Receipt: record, Inserted: true}, nil
}

func (fakes *extensionFakes) FenceActorTx(context.Context, tx.Tx, identity.ActorContext, time.Time) error {
	fakes.order = append(fakes.order, "fence")
	return fakes.fenceErr
}

type extensionPlayers struct{ fakes *extensionFakes }

func (players extensionPlayers) LockPlayerRootsTx(context.Context, tx.Tx, identity.LogicalServerID, []identity.PlayerID) ([]playerroot.Root, error) {
	players.fakes.order = append(players.fakes.order, "root")
	return players.fakes.roots, nil
}

type extensionEvents struct{ fakes *extensionFakes }

func (source extensionEvents) ClaimOccurrenceTx(context.Context, tx.Queryer, int64, int64, time.Time) (*domainevents.Occurrence, error) {
	source.fakes.order = append(source.fakes.order, "occurrence")
	return source.fakes.occurrence, nil
}
func (source extensionEvents) LockOccurrenceSharedTx(context.Context, tx.Tx, int64) (*domainevents.Occurrence, error) {
	source.fakes.order = append(source.fakes.order, "lock")
	return source.fakes.occurrence, nil
}
func (source extensionEvents) DefinitionTx(_ context.Context, _ tx.Queryer, _ int64, revision int64) (*DefinitionRecord, error) {
	source.fakes.order = append(source.fakes.order, "definition")
	source.fakes.definitions++
	source.fakes.definitionRevisions = append(source.fakes.definitionRevisions, revision)
	if revision == 2 && source.fakes.definitionB != nil {
		return source.fakes.definitionB, nil
	}
	return source.fakes.definition, nil
}

type extensionRunnerFixture struct {
	runner MutationRunner
	db     *extensionDB
	fakes  *extensionFakes
}

func newExtensionRunnerFixture(t *testing.T) extensionRunnerFixture {
	t.Helper()
	at := time.Date(2026, 12, 2, 4, 0, 0, 0, time.UTC)
	occurrence := domainevents.Occurrence{ID: 11, LogicalServerID: 1, ActivityID: 5000, DefinitionRevision: 1, StartsAt: at.Add(-time.Hour)}
	definition := DefinitionRecord{ActivityID: 5000, Revision: 1, ContentRevision: "rev-a", Body: domainevents.Definition{ActivityID: 5000, Revision: 1, Archetype: domainevents.ArchetypeMinigame}}
	catalogue := &extensionCatalogue{}
	modules, err := NewModules(append(CoreModules(), Module{ActivityID: 5000, Archetype: domainevents.ArchetypeMinigame,
		Minigame: extensionChild{}, Catalogue: catalogue, TransactionalClaims: &extensionTransactional{}})...)
	if err != nil {
		t.Fatal(err)
	}
	db := &extensionDB{}
	fakes := &extensionFakes{occurrence: &occurrence, definition: &definition, catalogue: catalogue, receipts: newExtensionReceipts(), roots: []playerroot.Root{{PlayerID: 7, LogicalServerID: 1}}}
	runner := MutationRunner{
		Timed:       generation.TimedRunner{Binder: generation.Binder{Time: extensionTime{at: at}}, Runner: tx.Runner{DB: db}},
		Events:      extensionEvents{fakes: fakes},
		Fence:       fakes,
		Players:     extensionPlayers{fakes: fakes},
		Receipts:    fakes.receipts,
		ReceiptRead: fakes.receipts,
		Modules:     modules,
	}
	return extensionRunnerFixture{runner: runner, db: db, fakes: fakes}
}

func (fixture extensionRunnerFixture) request(parameters string) MutationRequest {
	return MutationRequest{ActivityID: 5000, Action: "claim", Parameters: json.RawMessage(parameters), ResultSchema: claimSnapshotSchema, PolicyVersion: ClaimPolicyVersion}
}

func (fixture extensionRunnerFixture) actor() identity.ActorContext {
	return identity.ActorContext{PlayerID: 7, LogicalServerID: 1, AccountUID: "account"}
}

func (fixture extensionRunnerFixture) op() operation.Context {
	op, err := (operation.Factory{Clock: clock.Fixed{T: time.Date(2026, 12, 2, 3, 0, 0, 0, time.UTC)}}).New(policy.Set{})
	if err != nil {
		panic(err)
	}
	return op
}

// TestExtensionReceiptPrecedesOccurrenceEligibility proves the exact order and
// that a stored receipt answers before any occurrence, definition or content
// read.
func TestExtensionReceiptPrecedesOccurrenceEligibility(t *testing.T) {
	fixture := newExtensionRunnerFixture(t)
	actor, op := fixture.actor(), fixture.op()
	bodyCalls := 0
	body := func(context.Context, MutationScope) (json.RawMessage, error) {
		bodyCalls++
		fixture.fakes.order = append(fixture.fakes.order, "body")
		return json.RawMessage(`{"v":1,"awards":[]}`), nil
	}
	first, err := fixture.runner.Run(context.Background(), actor, op, fixture.request(`{"award_id":1,"choice":1}`), body)
	if err != nil {
		t.Fatal(err)
	}
	if bodyCalls != 1 {
		t.Fatalf("body calls = %d", bodyCalls)
	}
	want := []string{"fence", "root", "occurrence", "lock", "definition", "body"}
	if fmt.Sprint(fixture.fakes.order) != fmt.Sprint(want) {
		t.Fatalf("order = %v, want %v", fixture.fakes.order, want)
	}
	if got := fixture.fakes.catalogue.revisions; len(got) != 1 || got[0] != "rev-a" {
		t.Fatalf("catalogue saw %v, want the definition pin", got)
	}

	fixture.fakes.order = nil
	replay, err := fixture.runner.Run(context.Background(), actor, op, fixture.request(`{"award_id":1,"choice":1}`), body)
	if err != nil {
		t.Fatal(err)
	}
	if bodyCalls != 1 {
		t.Fatalf("replay reran the body (%d calls)", bodyCalls)
	}
	if fixture.fakes.definitions != 1 || fmt.Sprint(fixture.fakes.order) != "[fence root]" {
		t.Fatalf("replay read content: %v (definitions %d)", fixture.fakes.order, fixture.fakes.definitions)
	}
	if !bytes.Equal(first, replay) {
		t.Fatalf("replay = %s, want %s", replay, first)
	}
}

func TestExtensionRequestFingerprintConflict(t *testing.T) {
	fixture := newExtensionRunnerFixture(t)
	actor, op := fixture.actor(), fixture.op()
	body := func(context.Context, MutationScope) (json.RawMessage, error) {
		return json.RawMessage(`{"v":1,"awards":[]}`), nil
	}
	if _, err := fixture.runner.Run(context.Background(), actor, op, fixture.request(`{"award_id":1,"choice":1}`), body); err != nil {
		t.Fatal(err)
	}
	_, err := fixture.runner.Run(context.Background(), actor, op, fixture.request(`{"award_id":1,"choice":2}`), body)
	var conflict *receipt.ConflictError
	if !errors.As(err, &conflict) {
		t.Fatalf("changed request = %v, want a receipt conflict", err)
	}
}

func TestExtensionReceiptSchemaCorruptionFailsClosed(t *testing.T) {
	fixture := newExtensionRunnerFixture(t)
	actor, op := fixture.actor(), fixture.op()
	body := func(context.Context, MutationScope) (json.RawMessage, error) {
		return json.RawMessage(`{"v":1,"awards":[]}`), nil
	}
	if _, err := fixture.runner.Run(context.Background(), actor, op, fixture.request(`{"award_id":1,"choice":1}`), body); err != nil {
		t.Fatal(err)
	}
	other := fixture.request(`{"award_id":1,"choice":1}`)
	other.ResultSchema = "gxb.events.other.v1"
	if _, err := fixture.runner.Run(context.Background(), actor, op, other, body); err == nil {
		t.Fatal("a wrong result schema replayed")
	}
	fixture.fakes.receipts.mu.Lock()
	for key, stored := range fixture.fakes.receipts.byKey {
		stored.ResultPayload = json.RawMessage(`{corrupt`)
		fixture.fakes.receipts.byKey[key] = stored
	}
	fixture.fakes.receipts.mu.Unlock()
	if _, err := fixture.runner.Run(context.Background(), actor, op, fixture.request(`{"award_id":1,"choice":1}`), body); err == nil {
		t.Fatal("corrupt stored bytes were returned")
	}
}

func TestExtensionUnknownCommitUsesStoredReply(t *testing.T) {
	fixture := newExtensionRunnerFixture(t)
	fixture.db.commitError = errors.New("commit transport lost")
	actor, op := fixture.actor(), fixture.op()
	bodyCalls := 0
	body := func(context.Context, MutationScope) (json.RawMessage, error) {
		bodyCalls++
		return json.RawMessage(`{"v":1,"awards":[{"table_id":50001003,"item_num":1}]}`), nil
	}
	out, err := fixture.runner.Run(context.Background(), actor, op, fixture.request(`{"award_id":1,"choice":1}`), body)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(out, []byte("50001003")) {
		t.Fatalf("reconciled reply = %s", out)
	}
	if bodyCalls != 1 || len(fixture.db.handles) != 1 {
		t.Fatalf("body ran %d times over %d attempts", bodyCalls, len(fixture.db.handles))
	}
}

func TestExtensionUnknownCommitMissNeverReapplies(t *testing.T) {
	fixture := newExtensionRunnerFixture(t)
	fixture.db.commitError = errors.New("commit transport lost")
	runner := fixture.runner
	runner.ReceiptRead = missingReader{}
	actor, op := fixture.actor(), fixture.op()
	bodyCalls := 0
	body := func(context.Context, MutationScope) (json.RawMessage, error) {
		bodyCalls++
		return json.RawMessage(`{"v":1,"awards":[]}`), nil
	}
	if _, err := runner.Run(context.Background(), actor, op, fixture.request(`{"award_id":1,"choice":1}`), body); err == nil {
		t.Fatal("a receipt miss after an ambiguous commit was treated as success")
	}
	if bodyCalls != 1 || len(fixture.db.handles) != 1 {
		t.Fatalf("body reapplied: calls %d attempts %d", bodyCalls, len(fixture.db.handles))
	}
}

type missingReader struct{}

func (missingReader) Find(context.Context, receipt.Identity) (receipt.Receipt, bool, error) {
	return receipt.Receipt{}, false, nil
}

type errorReader struct{ err error }

func (reader errorReader) Find(context.Context, receipt.Identity) (receipt.Receipt, bool, error) {
	return receipt.Receipt{}, false, reader.err
}

// TestExtensionResolverErrorKeepsUnknown proves a resolver failure after an
// ambiguous commit stays UNKNOWN: the body is never retried, no provisional
// reply escapes and no compensation runs.
func TestExtensionResolverErrorKeepsUnknown(t *testing.T) {
	fixture := newExtensionRunnerFixture(t)
	fixture.db.commitError = errors.New("commit transport lost")
	resolverErr := errors.New("receipt store unavailable")
	runner := fixture.runner
	runner.ReceiptRead = errorReader{err: resolverErr}
	bodyCalls := 0
	out, err := runner.Run(context.Background(), fixture.actor(), fixture.op(), fixture.request(`{"award_id":1,"choice":1}`), func(context.Context, MutationScope) (json.RawMessage, error) {
		bodyCalls++
		return json.RawMessage(`{"v":1,"awards":[]}`), nil
	})
	var unknown *tx.UnknownCommitError
	if !errors.As(err, &unknown) {
		t.Fatalf("resolver error = %v, want the UNKNOWN-COMMIT error", err)
	}
	if unknown.ResolutionError != resolverErr {
		t.Fatalf("resolver error was lost: %v", err)
	}
	if out != nil {
		t.Fatalf("UNKNOWN returned a provisional reply: %s", out)
	}
	if bodyCalls != 1 || len(fixture.db.handles) != 1 {
		t.Fatalf("body reapplied: calls %d attempts %d", bodyCalls, len(fixture.db.handles))
	}
}

// TestExtensionReplayValidatesCurrentCounterDeclarations proves the decoded
// terminal snapshot (receipt replay) is validated against the module's current
// declarations: removing a declaration refuses the old receipt, and an
// undeclared/reserved stored counter never reaches the adapter.
func TestExtensionReplayValidatesCurrentCounterDeclarations(t *testing.T) {
	fixture := newExtensionRunnerFixture(t)
	child := &extensionTransactional{result: ClaimResult{Awards: []map[string]any{}, Counters: map[string]int64{"gift_times": 3}}}
	catalogue := &extensionCatalogue{}
	declared, err := NewModules(append(CoreModules(), Module{ActivityID: 5000, Archetype: domainevents.ArchetypeMinigame,
		Minigame: extensionChild{}, Catalogue: catalogue, TransactionalClaims: child, RewardCounters: []string{"gift_times"}})...)
	if err != nil {
		t.Fatal(err)
	}
	runner := fixture.runner
	runner.Modules = declared
	service, err := NewClaimService(ClaimService{Modules: declared, Mutations: runner})
	if err != nil {
		t.Fatal(err)
	}
	op := fixture.op()
	first, err := service.Claim(context.Background(), fixture.actor(), op, RewardRequest{ActivityID: 5000, AwardID: 1, Choice: 1, HasAward: true})
	if err != nil {
		t.Fatal(err)
	}
	if first.Counters["gift_times"] != 3 {
		t.Fatalf("declared counter = %v", first.Counters)
	}
	var storedKey string
	var storedBytes json.RawMessage
	for key, stored := range fixture.fakes.receipts.byKey {
		storedKey, storedBytes = key, append(json.RawMessage(nil), stored.ResultPayload...)
	}
	undeclared, err := NewModules(append(CoreModules(), Module{ActivityID: 5000, Archetype: domainevents.ArchetypeMinigame,
		Minigame: extensionChild{}, Catalogue: catalogue, TransactionalClaims: child})...)
	if err != nil {
		t.Fatal(err)
	}
	runner.Modules = undeclared
	service, err = NewClaimService(ClaimService{Modules: undeclared, Mutations: runner})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.Claim(context.Background(), fixture.actor(), op, RewardRequest{ActivityID: 5000, AwardID: 1, Choice: 1, HasAward: true}); err == nil {
		t.Fatal("replay after removing the counter declaration returned success")
	}
	if current := fixture.fakes.receipts.byKey[storedKey]; !bytes.Equal(current.ResultPayload, storedBytes) {
		t.Fatal("a refused replay rewrote the stored receipt")
	}
	fixture.fakes.receipts.byKey[storedKey] = receipt.Receipt{RequestFingerprint: fixture.fakes.receipts.byKey[storedKey].RequestFingerprint,
		ResultSchema: claimSnapshotSchema, ResultPayload: json.RawMessage(`{"v":1,"awards":[],"counters":{"error":1}}`)}
	if _, err := service.Claim(context.Background(), fixture.actor(), op, RewardRequest{ActivityID: 5000, AwardID: 1, Choice: 1, HasAward: true}); err == nil {
		t.Fatal("a stored reserved counter reached the reply")
	}
}

// TestExtensionChoiceGrantRequiresFungibleCapability proves the shared grant
// helper fails closed without an i5 settler, validates mixed lines before any
// hero effect and keeps a newly-acquired hero-only line independent of it.
func TestExtensionChoiceGrantRequiresFungibleCapability(t *testing.T) {
	at := time.Date(2026, 12, 2, 4, 0, 0, 0, time.UTC)
	occurrence := &domainevents.Occurrence{ID: 11, ActivityID: 5000}
	actor := identity.ActorContext{PlayerID: 7, LogicalServerID: 1}
	transaction := &extensionTx{db: &extensionDB{}}
	op := operation.Context{StartedAt: at}
	heroWire := func(character.Hero) (map[string]any, error) { return map[string]any{"table_id": int64(1)}, nil }
	base := ChoiceGrant{HeroContent: extensionHeroContent{}, Heroes: &extensionHeroOwner{}, Fragments: extensionHeroFragments{}, HeroWire: heroWire}
	itemLine := domainevents.RewardLine{Kind: domainevents.RewardKindItem, ItemID: 50001003, Amount: 1}
	heroLine := domainevents.RewardLine{Kind: domainevents.RewardKindHero, ItemID: 50001004}

	t.Run("item line without grants", func(t *testing.T) {
		if _, err := base.GrantLines(context.Background(), transaction, actor, op, occurrence, []domainevents.RewardLine{itemLine}, "rev-a", "key"); !errors.Is(err, ErrUnavailable) {
			t.Fatalf("item line without grants = %v, want ErrUnavailable", err)
		}
	})
	t.Run("mixed lines validate before hero effects", func(t *testing.T) {
		owner := &extensionHeroOwner{}
		grant := base
		grant.Heroes = owner
		if _, err := grant.GrantLines(context.Background(), transaction, actor, op, occurrence, []domainevents.RewardLine{heroLine, itemLine}, "rev-a", "key"); !errors.Is(err, ErrUnavailable) {
			t.Fatalf("mixed lines without grants = %v, want ErrUnavailable", err)
		}
		if owner.locks != 0 || owner.awards != 0 {
			t.Fatalf("mixed lines reached hero effects: locks %d awards %d", owner.locks, owner.awards)
		}
	})
	t.Run("hero-only line needs no fungible grant", func(t *testing.T) {
		owner := &extensionHeroOwner{}
		grant := base
		grant.Heroes = owner
		awards, err := grant.GrantLines(context.Background(), transaction, actor, op, occurrence, []domainevents.RewardLine{heroLine}, "rev-a", "key")
		if err != nil {
			t.Fatal(err)
		}
		if len(awards) != 1 || owner.awards != 1 {
			t.Fatalf("hero-only award = %+v owner awards %d", awards, owner.awards)
		}
	})
	t.Run("owned hero conversion without grants refuses", func(t *testing.T) {
		owner := &extensionHeroOwner{owned: true}
		grant := base
		grant.Heroes = owner
		if _, err := grant.GrantLines(context.Background(), transaction, actor, op, occurrence, []domainevents.RewardLine{heroLine}, "rev-a", "key"); !errors.Is(err, ErrUnavailable) {
			t.Fatalf("owned hero conversion = %v, want ErrUnavailable", err)
		}
	})
}

func TestExtensionAttemptReplyAndDecisionTimeStayStable(t *testing.T) {
	fixture := newExtensionRunnerFixture(t)
	actor, op := fixture.actor(), fixture.op()
	var decisions []time.Time
	var replies []string
	if _, err := fixture.runner.Run(context.Background(), actor, op, fixture.request(`{"award_id":1,"choice":1}`), func(_ context.Context, scope MutationScope) (json.RawMessage, error) {
		decisions = append(decisions, scope.TimedOperation.DecisionAt())
		if len(decisions) == 1 {
			replies = append(replies, "provisional")
			return nil, definiteAbort{}
		}
		replies = append(replies, "terminal")
		return json.RawMessage(`{"v":1,"awards":[]}`), nil
	}); err != nil {
		t.Fatal(err)
	}
	if len(decisions) != 2 || !decisions[0].Equal(decisions[1]) {
		t.Fatalf("decision times = %v", decisions)
	}
	if fmt.Sprint(replies) != "[provisional terminal]" {
		t.Fatalf("attempt replies = %v", replies)
	}
}

type definiteAbort struct{}

func (definiteAbort) Error() string    { return "deadlock" }
func (definiteAbort) SQLState() string { return "40001" }

func TestExtensionPutReceiptCollisionRollsBackSpeculativeEffects(t *testing.T) {
	fixture := newExtensionRunnerFixture(t)
	actor, op := fixture.actor(), fixture.op()
	fixture.db.effects = 5
	body := func(context.Context, MutationScope) (json.RawMessage, error) {
		fixture.db.effects++
		return json.RawMessage(`{"b":1,"a":2}`), nil
	}
	fingerprint, err := mutationFingerprint(actor, fixture.request(`{"award_id":1,"choice":1}`), json.RawMessage(`{"award_id":1,"choice":1}`))
	if err != nil {
		t.Fatal(err)
	}
	stored := receipt.Receipt{RequestFingerprint: fingerprint, ResultSchema: claimSnapshotSchema, ResultPayload: json.RawMessage(`{"a":2,"b":1}`)}
	runner := fixture.runner
	runner.Receipts = collisionReceipts{stored: stored}
	runner.ReceiptRead = collisionReceipts{stored: stored}
	out, err := runner.Run(context.Background(), actor, op, fixture.request(`{"award_id":1,"choice":1}`), body)
	if err != nil {
		t.Fatal(err)
	}
	if fixture.db.effects != 5 {
		t.Fatalf("speculative effect survived the rollback: %d", fixture.db.effects)
	}
	if !bytes.Equal(out, []byte(`{"a":2,"b":1}`)) {
		t.Fatalf("reloaded payload = %s", out)
	}
	if len(fixture.db.handles) != 1 || !fixture.db.handles[0].rolledBack {
		t.Fatal("the collision did not roll back the attempt")
	}
}

type collisionReceipts struct{ stored receipt.Receipt }

func (store collisionReceipts) PutTx(context.Context, tx.Tx, receipt.Receipt) (receipt.PutResult, error) {
	return receipt.PutResult{Receipt: store.stored, Inserted: false}, nil
}
func (store collisionReceipts) FindTx(context.Context, tx.Queryer, receipt.Identity) (receipt.Receipt, bool, error) {
	return receipt.Receipt{}, false, nil
}
func (store collisionReceipts) Find(context.Context, receipt.Identity) (receipt.Receipt, bool, error) {
	return store.stored, true, nil
}

func TestExtensionItemOnlyChildNeedsNoLegacyHeroPorts(t *testing.T) {
	fixture := newExtensionRunnerFixture(t)
	child := &extensionTransactional{result: ClaimResult{Awards: []map[string]any{{"table_id": int64(50001003), "item_num": int64(1)}}}}
	catalogue := &extensionCatalogue{}
	modules, err := NewModules(append(CoreModules(), Module{ActivityID: 5000, Archetype: domainevents.ArchetypeMinigame,
		Minigame: extensionChild{}, Catalogue: catalogue, TransactionalClaims: child})...)
	if err != nil {
		t.Fatal(err)
	}
	service, err := NewClaimService(ClaimService{Modules: modules, Mutations: fixture.runner})
	if err != nil {
		t.Fatal(err)
	}
	// Levels, Content and ChoiceGrant are deliberately nil: the item-only
	// transactional arm must not depend on the legacy hero/level seams.
	result, err := service.Claim(context.Background(), fixture.actor(), fixture.op(), RewardRequest{ActivityID: 5000, AwardID: 1, Choice: 1, HasAward: true})
	if err != nil {
		t.Fatal(err)
	}
	if child.calls != 1 || len(result.Awards) != 1 {
		t.Fatalf("child calls = %d result = %+v", child.calls, result)
	}
}

func TestExtensionCounterReservedUnknownRefusesBeforeCommit(t *testing.T) {
	fixture := newExtensionRunnerFixture(t)
	child := &extensionTransactional{result: ClaimResult{Awards: []map[string]any{}, Counters: map[string]int64{"undeclared": 1}}}
	catalogue := &extensionCatalogue{}
	modules, err := NewModules(append(CoreModules(), Module{ActivityID: 5000, Archetype: domainevents.ArchetypeMinigame,
		Minigame: extensionChild{}, Catalogue: catalogue, TransactionalClaims: child})...)
	if err != nil {
		t.Fatal(err)
	}
	service, err := NewClaimService(ClaimService{Modules: modules, Mutations: fixture.runner})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.Claim(context.Background(), fixture.actor(), fixture.op(), RewardRequest{ActivityID: 5000, AwardID: 1, Choice: 1, HasAward: true}); err == nil {
		t.Fatal("an undeclared counter reached the reply")
	}
	if len(fixture.fakes.receipts.byKey) != 0 {
		t.Fatal("an undeclared counter wrote a receipt")
	}
}

func TestExtensionCounterSnapshotRoundTrip(t *testing.T) {
	zero, big := int64(0), int64(9007199254740993)
	result := ClaimResult{Awards: []map[string]any{{"table_id": int64(50001003), "item_num": int64(2)}},
		BaseInfo:       map[string]any{"big": big, "zero": zero, "label": "kept"},
		SignTimes:      &zero,
		Counters:       map[string]int64{"gift_times": zero, "award_time": big, "zongzi_id": 3},
		ActivityInfo:   map[string]any{"day_count": int64(1)},
		WrapAwardBlock: true}
	raw, err := encodeClaimSnapshot(result)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(raw, []byte("9007199254740993")) || !bytes.Contains(raw, []byte(`"gift_times":0`)) {
		t.Fatalf("snapshot = %s", raw)
	}
	decoded, err := decodeClaimSnapshot(raw)
	if err != nil {
		t.Fatal(err)
	}
	if decoded.Counters["gift_times"] != 0 || decoded.Counters["award_time"] != big || decoded.Counters["zongzi_id"] != 3 {
		t.Fatalf("counters = %v", decoded.Counters)
	}
	if decoded.SignTimes == nil || *decoded.SignTimes != 0 {
		t.Fatal("zero sign_times was lost")
	}
	if fmt.Sprint(decoded.BaseInfo["big"]) != "9007199254740993" || fmt.Sprint(decoded.BaseInfo["zero"]) != "0" || decoded.BaseInfo["label"] != "kept" {
		t.Fatalf("base_info numeric round trip = %#v", decoded.BaseInfo)
	}
	if fmt.Sprint(decoded.ActivityInfo["day_count"]) != "1" || !decoded.WrapAwardBlock {
		t.Fatalf("typed zongzi fields = %#v wrap=%v", decoded.ActivityInfo, decoded.WrapAwardBlock)
	}
	for _, corrupt := range []json.RawMessage{json.RawMessage(`{"v":2,"awards":[]}`), json.RawMessage(`{"v":1,"awards":[],"extra":1}`), json.RawMessage(`{"v":1}`)} {
		if _, err := decodeClaimSnapshot(corrupt); err == nil {
			t.Fatalf("corrupt snapshot %s accepted", corrupt)
		}
	}
}

func TestExtensionReservedRewardCountersIncludeTypedFields(t *testing.T) {
	for _, name := range []string{"award", "activity_info"} {
		if _, err := NewModules(append(CoreModules(), Module{ActivityID: 5000, Archetype: domainevents.ArchetypeTieredClaim, RewardCounters: []string{name}})...); err == nil {
			t.Fatalf("reserved counter %q was accepted", name)
		}
	}
}

// --- entitlements without a database ---------------------------------------

type extensionEntitlementStore struct {
	row      *Claim
	losing   *Claim
	choice   int
	calls    []string
	updated  bool
	inserted bool
}

func (store *extensionEntitlementStore) ClaimTx(context.Context, tx.Queryer, int64, int64, int64, string) (*Claim, error) {
	store.calls = append(store.calls, "read")
	return store.row, nil
}
func (store *extensionEntitlementStore) InsertClaimTx(_ context.Context, _ tx.Tx, claim Claim) (Claim, bool, error) {
	store.calls = append(store.calls, "insert")
	if store.losing != nil {
		return *store.losing, false, nil
	}
	claim.Choice = store.choice
	store.inserted = true
	store.row = &claim
	return claim, true, nil
}
func (store *extensionEntitlementStore) UpdateClaimReplyTx(_ context.Context, _ tx.Tx, claim Claim, body json.RawMessage) error {
	store.calls = append(store.calls, "update")
	claim.AwardBody = body
	store.row = &claim
	store.updated = true
	return nil
}

type extensionSettler struct{ calls int }

func (settler *extensionSettler) SettleGrantTx(context.Context, tx.Tx, identity.ActorContext, grant.Plan, operation.Context, appi5.GrantTxOptions) (appi5.GrantResult, error) {
	settler.calls++
	return appi5.GrantResult{}, nil
}

func extensionEntitlementScope() MutationScope {
	at := time.Date(2026, 12, 2, 4, 0, 0, 0, time.UTC)
	return MutationScope{Tx: &extensionTx{db: &extensionDB{}}, Actor: identity.ActorContext{PlayerID: 7, LogicalServerID: 1},
		Occurrence: domainevents.Occurrence{ID: 11, ActivityID: 5000}, Definition: DefinitionRecord{ActivityID: 5000, Revision: 1, ContentRevision: "rev-a"},
		ContentRevision: "rev-a", GrantOperation: operation.Context{StartedAt: at}}
}

func storedAwardsBody(t *testing.T, awards []map[string]any) (json.RawMessage, int16) {
	t.Helper()
	body, version, err := payload.Encode(claimStoredReply{Awards: awards})
	if err != nil {
		t.Fatal(err)
	}
	return body, version
}

func TestExtensionEntitlementChoiceConflict(t *testing.T) {
	body, version := storedAwardsBody(t, []map[string]any{{"table_id": int64(50001003), "item_num": int64(1)}})
	store := &extensionEntitlementStore{row: &Claim{Choice: 2, AwardBody: body, PayloadVersion: version}}
	service := Entitlements{Claims: store}
	prepared := 0
	_, err := service.ClaimTx(context.Background(), extensionEntitlementScope(), Entitlement{RowID: 1, Period: "permanent", Choice: 1}, func(context.Context, RewardReadScope) ([]domainevents.RewardLine, error) {
		prepared++
		return nil, nil
	})
	if !errors.Is(err, ErrClaimRejected) || prepared != 0 {
		t.Fatalf("conflicting choice = %v prepared %d", err, prepared)
	}
}

func TestExtensionEntitlementLosingInsertHasNoEffects(t *testing.T) {
	body, version := storedAwardsBody(t, []map[string]any{{"table_id": int64(50001004), "item_num": int64(2)}})
	stored := Claim{Choice: 1, AwardBody: body, PayloadVersion: version}
	// The exact read must miss so the reservation race reaches the !won branch;
	// the competing row is what InsertClaimTx returns on the lost insert.
	store := &extensionEntitlementStore{choice: 1, losing: &stored}
	settler := &extensionSettler{}
	service := Entitlements{Claims: store, Grant: ChoiceGrant{Grants: settler}}
	prepared := 0
	result, err := service.ClaimTx(context.Background(), extensionEntitlementScope(), Entitlement{RowID: 1, Period: "permanent", Choice: 1}, func(context.Context, RewardReadScope) ([]domainevents.RewardLine, error) {
		prepared++
		return []domainevents.RewardLine{{Kind: domainevents.RewardKindItem, ItemID: 50001003, Amount: 1}}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if prepared != 0 || settler.calls != 0 || store.updated || !result.Duplicate || len(result.Awards) != 1 {
		t.Fatalf("losing insert ran effects: prepared %d grants %d updated %v result %+v", prepared, settler.calls, store.updated, result)
	}
	if fmt.Sprint(store.calls) != "[read insert]" {
		t.Fatalf("losing insert calls = %v", store.calls)
	}
}

func TestExtensionEntitlementReserveBeforePrepare(t *testing.T) {
	store := &extensionEntitlementStore{choice: 1}
	settler := &extensionSettler{}
	service := Entitlements{Claims: store, Grant: ChoiceGrant{Grants: settler}}
	var readScope *RewardReadScope
	result, err := service.ClaimTx(context.Background(), extensionEntitlementScope(), Entitlement{RowID: 1, Period: "permanent", Choice: 1}, func(_ context.Context, scope RewardReadScope) ([]domainevents.RewardLine, error) {
		store.calls = append(store.calls, "prepare")
		readScope = &scope
		return []domainevents.RewardLine{{Kind: domainevents.RewardKindItem, ItemID: 50001003, Amount: 1}}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if fmt.Sprint(store.calls) != "[read insert prepare update]" {
		t.Fatalf("order = %v", store.calls)
	}
	if settler.calls != 1 || !store.updated || result.Duplicate {
		t.Fatalf("grant = %d updated %v duplicate %v", settler.calls, store.updated, result.Duplicate)
	}
	if readScope == nil || readScope.Query == nil || readScope.ContentRevision != "rev-a" || readScope.Occurrence.ID != 11 {
		t.Fatalf("read scope = %+v", readScope)
	}
	if store.row == nil || store.row.GrantReceipt != "events:v2:11:7:1:9:permanent" {
		t.Fatalf("stored receipt = %+v", store.row)
	}
}

func TestExtensionEntitlementFailureRollsBack(t *testing.T) {
	store := &extensionEntitlementStore{choice: 1}
	service := Entitlements{Claims: store, Grant: ChoiceGrant{Grants: &extensionSettler{}}}
	_, err := service.ClaimTx(context.Background(), extensionEntitlementScope(), Entitlement{RowID: 1, Period: "permanent", Choice: 1}, func(context.Context, RewardReadScope) ([]domainevents.RewardLine, error) {
		return nil, errors.New("eligibility read failed")
	})
	if err == nil || store.updated {
		t.Fatalf("failure = %v updated %v", err, store.updated)
	}
}

func TestExtensionPeriodIdentityAndBounds(t *testing.T) {
	if PermanentPeriod() != ClaimPeriodPermanent {
		t.Fatal("permanent period drifted")
	}
	day1 := time.Date(2026, 12, 2, 3, 0, 0, 0, time.UTC)
	day2 := day1.Add(24 * time.Hour)
	if GameDayPeriod(day1) == GameDayPeriod(day2) {
		t.Fatal("two game days share one period")
	}
	if GameDayPeriod(time.Date(2026, 12, 2, 3, 0, 0, 0, time.UTC)) != GameDayPeriod(time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)) {
		t.Fatal("one game day spans two periods")
	}
	store := &extensionEntitlementStore{choice: 1}
	service := Entitlements{Claims: store, Grant: ChoiceGrant{Grants: &extensionSettler{}}}
	prepare := func(context.Context, RewardReadScope) ([]domainevents.RewardLine, error) {
		return []domainevents.RewardLine{{Kind: domainevents.RewardKindItem, ItemID: 50001003, Amount: 1}}, nil
	}
	for _, invalid := range []struct {
		name  string
		value Entitlement
	}{
		{"row zero", Entitlement{Period: "permanent", Choice: 1}},
		{"choice zero", Entitlement{RowID: 1, Period: "permanent"}},
		{"choice eleven", Entitlement{RowID: 1, Period: "permanent", Choice: 11}},
		{"blank period", Entitlement{RowID: 1, Period: "  ", Choice: 1}},
		{"control period", Entitlement{RowID: 1, Period: "day\x01", Choice: 1}},
		{"too long", Entitlement{RowID: 1, Period: string(bytes.Repeat([]byte("p"), 33)), Choice: 1}},
	} {
		t.Run(invalid.name, func(t *testing.T) {
			store.calls = nil
			if _, err := service.ClaimTx(context.Background(), extensionEntitlementScope(), invalid.value, prepare); err == nil {
				t.Fatal("invalid entitlement accepted")
			}
			if len(store.calls) != 0 {
				t.Fatalf("store was reached for invalid input: %v", store.calls)
			}
		})
	}
	multibyte := "day-" + string(bytes.Repeat([]byte("é"), 28))
	store.calls = nil
	if _, err := service.ClaimTx(context.Background(), extensionEntitlementScope(), Entitlement{RowID: 1, Period: multibyte, Choice: 10}, prepare); err != nil {
		t.Fatalf("32-rune multibyte period refused: %v", err)
	}
}

// TestExtensionPlayerRootMismatchRefuses fails closed when the canonical root
// does not match the actor server, before any occurrence or receipt is used.
func TestExtensionPlayerRootMismatchRefuses(t *testing.T) {
	fixture := newExtensionRunnerFixture(t)
	fixture.fakes.roots = nil
	bodyCalls := 0
	_, err := fixture.runner.Run(context.Background(), fixture.actor(), fixture.op(), fixture.request(`{"award_id":1,"choice":1}`), func(context.Context, MutationScope) (json.RawMessage, error) {
		bodyCalls++
		return json.RawMessage(`{"v":1,"awards":[]}`), nil
	})
	if err == nil || bodyCalls != 0 {
		t.Fatalf("missing player root = %v body calls %d", err, bodyCalls)
	}
	if fmt.Sprint(fixture.fakes.order) != "[fence root]" {
		t.Fatalf("order = %v, want the fence and root only", fixture.fakes.order)
	}
}

// TestExtensionContentPinAbsentEqualConflict proves the three stored-pin
// cases and that the original timed operation is never mutated.
func TestExtensionContentPinAbsentEqualConflict(t *testing.T) {
	op, err := (operation.Factory{Clock: clock.Fixed{T: time.Date(2026, 12, 2, 3, 0, 0, 0, time.UTC)}}).New(policy.Set{})
	if err != nil {
		t.Fatal(err)
	}
	added, err := bindGrantContent(op, "rev-a")
	if err != nil {
		t.Fatal(err)
	}
	pin, bound := added.Policies.Get("content")
	if !bound || pin != "rev-a" {
		t.Fatalf("added pin = %q %v", pin, bound)
	}
	if _, original := op.Policies.Get("content"); original {
		t.Fatal("bindGrantContent mutated the original operation")
	}
	if added.ID != op.ID || !added.StartedAt.Equal(op.StartedAt) || added.EntropySeed != op.EntropySeed {
		t.Fatal("bindGrantContent changed the operation identity or time")
	}
	equal, err := bindGrantContent(added, "rev-a")
	if err != nil {
		t.Fatalf("equal pin: %v", err)
	}
	if value, _ := equal.Policies.Get("content"); value != "rev-a" {
		t.Fatalf("equal pin = %q", value)
	}
	if _, err := bindGrantContent(added, "rev-b"); !errors.Is(err, ErrClaimRejected) {
		t.Fatalf("different pin = %v, want the refusal", err)
	}
}

// TestExtensionPublicationKeepsDefinitionEconomics proves the runner uses the
// stored definition pin, never a newer active revision: the catalogue is asked
// for A even when the fake active content is B, and the receipt records A.
func TestExtensionPublicationKeepsDefinitionEconomics(t *testing.T) {
	fixture := newExtensionRunnerFixture(t)
	// A newer revision B exists in the store; the runner must still read the
	// occurrence's exact revision 1 and validate its pin A, never a latest row.
	fixture.fakes.definitionB = &DefinitionRecord{ActivityID: 5000, Revision: 2, ContentRevision: "rev-b",
		Body: domainevents.Definition{ActivityID: 5000, Revision: 2, Archetype: domainevents.ArchetypeMinigame}}
	body := func(context.Context, MutationScope) (json.RawMessage, error) {
		return json.RawMessage(`{"v":1,"awards":[]}`), nil
	}
	if _, err := fixture.runner.Run(context.Background(), fixture.actor(), fixture.op(), fixture.request(`{"award_id":1,"choice":1}`), body); err != nil {
		t.Fatal(err)
	}
	if got := fixture.fakes.definitionRevisions; len(got) != 1 || got[0] != 1 {
		t.Fatalf("definition revisions read = %v, want the occurrence revision 1 only", got)
	}
	if got := fixture.fakes.catalogue.revisions; len(got) != 1 || got[0] != "rev-a" {
		t.Fatalf("catalogue saw %v, want the definition pin A", got)
	}
	for _, stored := range fixture.fakes.receipts.byKey {
		pin, bound := stored.OperationPolicyRefs.Get("content")
		if !bound || pin != "rev-a" {
			t.Fatalf("receipt pin = %q %v, want A", pin, bound)
		}
	}
}

// TestExtensionReceiptRecordsGrantPolicyRefs proves the terminal receipt keeps
// the content-bound grant operation's actual policy references.
func TestExtensionReceiptRecordsGrantPolicyRefs(t *testing.T) {
	fixture := newExtensionRunnerFixture(t)
	body := func(context.Context, MutationScope) (json.RawMessage, error) {
		return json.RawMessage(`{"v":1,"awards":[]}`), nil
	}
	if _, err := fixture.runner.Run(context.Background(), fixture.actor(), fixture.op(), fixture.request(`{"award_id":1,"choice":1}`), body); err != nil {
		t.Fatal(err)
	}
	if len(fixture.fakes.receipts.byKey) != 1 {
		t.Fatalf("receipts = %d", len(fixture.fakes.receipts.byKey))
	}
	for _, stored := range fixture.fakes.receipts.byKey {
		if stored.PolicyVersion != ClaimPolicyVersion || stored.ResultSchema != claimSnapshotSchema {
			t.Fatalf("receipt policy/schema = %q/%q", stored.PolicyVersion, stored.ResultSchema)
		}
		if refs := stored.OperationPolicyRefs.Refs(); len(refs) != 1 || refs[0].Name != "content" || refs[0].Version != "rev-a" {
			t.Fatalf("receipt refs = %+v", refs)
		}
	}
}
