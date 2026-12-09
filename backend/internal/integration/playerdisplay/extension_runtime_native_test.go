//go:build postgres

package playerdisplay_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"reflect"
	"strconv"
	"sync"
	"testing"
	"time"

	"gxb.local/backend/v2/internal/adapters/postgres"
	"gxb.local/backend/v2/internal/adapters/postgres/characterbirth"
	"gxb.local/backend/v2/internal/adapters/postgres/characterstore"
	"gxb.local/backend/v2/internal/adapters/postgres/contentstore"
	"gxb.local/backend/v2/internal/adapters/postgres/eventstore"
	"gxb.local/backend/v2/internal/adapters/postgres/i4store"
	"gxb.local/backend/v2/internal/adapters/postgres/i5store"
	"gxb.local/backend/v2/internal/adapters/postgres/kernelstore"
	"gxb.local/backend/v2/internal/adapters/postgres/operatorstore"
	"gxb.local/backend/v2/internal/adapters/stockruntime"
	apphero "gxb.local/backend/v2/internal/application/characterhero"
	appevents "gxb.local/backend/v2/internal/application/events"
	"gxb.local/backend/v2/internal/application/events/lvbu"
	"gxb.local/backend/v2/internal/application/events/recharge"
	"gxb.local/backend/v2/internal/application/events/skinconsume"
	"gxb.local/backend/v2/internal/application/events/zhuge"
	appgeneration "gxb.local/backend/v2/internal/application/generation"
	appi5 "gxb.local/backend/v2/internal/application/i5"
	"gxb.local/backend/v2/internal/application/operator"
	domainevents "gxb.local/backend/v2/internal/domain/events"
	"gxb.local/backend/v2/internal/foundation/clock"
	eventrecharge "gxb.local/backend/v2/internal/foundation/eventrecharge"
	eventskinconsume "gxb.local/backend/v2/internal/foundation/eventskinconsume"
	"gxb.local/backend/v2/internal/foundation/ids"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/policy"
	"gxb.local/backend/v2/internal/foundation/receipt"
	"gxb.local/backend/v2/internal/foundation/tx"
	"gxb.local/backend/v2/internal/projection/hero"
	"gxb.local/backend/v2/internal/protocol/replyconformance"
)

const extensionActivityID = int64(1210)

// extensionCatalogue is the isolated test module's pinned-catalogue capability.
// It accepts any existing revision until a test simulates a content switch.
type extensionCatalogue struct{ refused bool }

func (catalogue *extensionCatalogue) CheckCatalogueTx(_ context.Context, _ tx.Queryer, _ int64, _ string) error {
	if catalogue.refused {
		return appevents.ErrCatalogueMissing
	}
	return nil
}

// extensionModule is an isolated test-only event module. It owns no live event:
// it exercises the production MutationRunner, Entitlements, eventstore and i5.
type extensionModule struct {
	entitlements  appevents.Entitlements
	catalogue     *extensionCatalogue
	lines         []domainevents.RewardLine
	cost          *appi5.MaterialCost
	activity      int64
	rows          int64
	permanent     bool
	failPrepare   bool
	allowsNoAward bool
	reservedSeen  bool
	prepares      int
	mu            sync.Mutex
}

func (module *extensionModule) SettleMinigameTx(context.Context, tx.Tx, domainevents.Occurrence, time.Time) error {
	return nil
}

func (module *extensionModule) PurgeMinigameTx(context.Context, tx.Tx, time.Time, int) (int64, error) {
	return 0, nil
}

func (module *extensionModule) ClaimRewardTx(ctx context.Context, scope appevents.MutationScope, request appevents.RewardRequest) (appevents.ClaimResult, error) {
	if request.ActivityID != module.activityID() {
		return appevents.ClaimResult{}, appevents.ErrClaimRejected
	}
	if !request.HasAward {
		if !module.allowsNoAward {
			return appevents.ClaimResult{}, appevents.ErrClaimRejected
		}
		return appevents.ClaimResult{Awards: []map[string]any{}}, nil
	}
	if request.AwardID < 1 || (module.rows > 0 && request.AwardID > module.rows) {
		return appevents.ClaimResult{}, appevents.ErrClaimMalformed
	}
	if !scope.Occurrence.Active(scope.TimedOperation.DecisionAt()) {
		return appevents.ClaimResult{}, appevents.ErrClaimRejected
	}
	period := appevents.GameDayPeriod(scope.TimedOperation.DecisionAt())
	if module.permanent {
		period = appevents.PermanentPeriod()
	}
	entitlement := appevents.Entitlement{RowID: request.AwardID, Period: period, Choice: request.Choice}
	module.mu.Lock()
	module.prepares = 0
	module.mu.Unlock()
	prepare := func(ctx context.Context, read appevents.RewardReadScope) ([]domainevents.RewardLine, error) {
		module.mu.Lock()
		module.prepares++
		module.mu.Unlock()
		if module.failPrepare {
			return nil, errors.New("extension test: eligibility read failed")
		}
		var existing int
		if err := read.Query.QueryRow(ctx, `SELECT COUNT(*) FROM player_event_claims WHERE player_id=$1 AND occurrence_id=$2 AND tier=$3`,
			int64(read.Actor.PlayerID), read.Occurrence.ID, entitlement.RowID).Scan(&existing); err != nil {
			return nil, err
		}
		module.mu.Lock()
		module.reservedSeen = existing == 1
		module.mu.Unlock()
		return module.lines, nil
	}
	var result appevents.EntitlementResult
	var err error
	if module.cost != nil {
		result, err = module.entitlements.ClaimPurchaseTx(ctx, scope, entitlement, *module.cost, prepare)
	} else {
		result, err = module.entitlements.ClaimTx(ctx, scope, entitlement, prepare)
	}
	if err != nil {
		return appevents.ClaimResult{}, err
	}
	// The refreshed projection reads the current claim count in this
	// transaction, so a fresh duplicate sees the present state while the first
	// operation's receipt keeps its frozen reply.
	var claims int64
	if err := scope.Tx.QueryRow(ctx, `SELECT COUNT(*) FROM player_event_claims WHERE player_id=$1 AND occurrence_id=$2`,
		int64(scope.Actor.PlayerID), scope.Occurrence.ID).Scan(&claims); err != nil {
		return appevents.ClaimResult{}, err
	}
	return appevents.ClaimResult{Awards: result.Awards, Counters: map[string]int64{
		"gift_times": claims, "award_time": 0, "large_total": 9007199254740993,
	}}, nil
}

func (module *extensionModule) activityID() int64 { return module.activity }

func (module *extensionModule) AllowsNoAwardClaim() bool { return module.allowsNoAward }

func extensionReset(t *testing.T, p *postgres.Pool, activityID int64) {
	t.Helper()
	for _, statement := range []string{
		`DELETE FROM player_event_claims WHERE occurrence_id IN (SELECT id FROM event_occurrences WHERE activity_id=$1)`,
		`DELETE FROM event_occurrences WHERE activity_id=$1`,
		`DELETE FROM event_definition_sync_conflicts WHERE activity_id=$1`,
		`DELETE FROM event_definitions WHERE activity_id=$1`,
	} {
		exec(t, p, statement, activityID)
	}
}

func extensionBus(t *testing.T, p *postgres.Pool, modules appevents.Modules) operator.Bus {
	t.Helper()
	hooks, err := appevents.NewHookRegistry()
	if err != nil {
		t.Fatal(err)
	}
	commands := appevents.Commands{Store: eventstore.Store{}, Coverage: eventsCoverage{}, Gifts: eventstore.ContentGifts{},
		Catalogue: eventstore.ContentCatalogue{}, Hooks: hooks, DisplayUnsafe: appevents.DisplayUnsafeActivities{},
		Content: contentstore.Store{Queryer: p}, Modules: modules}
	return operator.Bus{Runner: tx.Runner{DB: p}, Clock: clock.System{}, Store: operatorstore.Store{}, Handlers: commands.Handlers()}
}

func extensionDeployAndSchedule(t *testing.T, p *postgres.Pool, activityID int64, modules appevents.Modules) {
	t.Helper()
	definition := json.RawMessage(`{"activity_id":` + strconv.FormatInt(activityID, 10) + `,"revision":1,"archetype":"MINIGAME","client_requirements":{},"default_days":-1}`)
	key, err := ids.NewUUID()
	if err != nil {
		t.Fatal(err)
	}
	command, err := operator.NewCommand("events.definition.deploy", operator.Envelope{Principal: "root", Role: operator.RoleRoot, Scope: "global", Reason: "T0021 extension native", SemanticKey: key.String()}, definition)
	if err != nil {
		t.Fatal(err)
	}
	outcome, err := extensionBus(t, p, modules).Execute(ctx, command)
	if err != nil || outcome.State != operator.StateApplied {
		t.Fatalf("deploy %d: %v %s %s", activityID, err, outcome.State, outcome.Result)
	}
	payload, _ := json.Marshal(map[string]any{"activity_id": activityID, "logical_server_ids": []int64{1}, "duration": "permanent", "start": time.Now().UTC().Add(-time.Hour).Format(time.RFC3339)})
	key, _ = ids.NewUUID()
	command, err = operator.NewCommand("events.schedule", operator.Envelope{Principal: "root", Role: operator.RoleRoot, Scope: "global", Reason: "T0021 extension native", SemanticKey: key.String()}, payload)
	if err != nil {
		t.Fatal(err)
	}
	outcome, err = extensionBus(t, p, modules).Execute(ctx, command)
	if err != nil || outcome.State != operator.StateApplied {
		t.Fatalf("schedule %d: %v %s %s", activityID, err, outcome.State, outcome.Result)
	}
}

func extensionModules(t *testing.T, module *extensionModule) appevents.Modules {
	t.Helper()
	built, err := appevents.NewModules(append(appevents.CoreModules(), appevents.Module{
		ActivityID: module.activityID(), Archetype: domainevents.ArchetypeMinigame,
		Minigame: module, Catalogue: module.catalogue, TransactionalClaims: module,
		RewardCounters: []string{"gift_times", "award_time", "large_total"},
	})...)
	if err != nil {
		t.Fatal(err)
	}
	return built
}

func extensionClaims(t *testing.T, p *postgres.Pool, modules appevents.Modules) appevents.ClaimService {
	t.Helper()
	content := contentstore.Store{Queryer: p}
	values := i5store.Store{Queryer: p}
	runner := tx.Runner{DB: p}
	receipts := kernelstore.Store{}
	privileges := privilegeProvider(p)
	i5svc := appi5.Service{Runner: runner, Store: values, Content: content, Privileges: privileges,
		Functions: appi5.PetStarterFunctionAnnouncements{}, Directory: i4store.DirectoryLevelProjection{},
		Backpack: values, Receipts: receipts, ReceiptRead: kernelstore.Reader{Queryer: p},
		RedeemSecret: []byte("i11a-events-claim-fixture-key-000000000")}
	heroDB := characterstore.Store{Queryer: p}
	heroSvc := apphero.Service{AcquisitionStore: heroDB, Acquisition: content,
		CollectionAdmission: apphero.CatalogCollectionAdmission{Content: content},
		FreshFacets:         characterbirth.FreshHeroFacets(), Content: content, Progression: content,
		ProgressionStore: heroDB, Economy: appi5.HeroProgressionDebiter{Store: values, Content: content}}
	choiceGrant := appevents.ChoiceGrant{HeroContent: content, Heroes: heroSvc, Fragments: content, Grants: i5svc, HeroWire: hero.StockAwardHero, Exchange: i5svc}
	timed := appgeneration.TimedRunner{Binder: appgeneration.Binder{Time: postgres.AuthoritativeTime{Queryer: p}}, Runner: runner}
	service, err := appevents.NewClaimService(appevents.ClaimService{
		Runner: runner, Store: eventstore.Store{}, Fence: values, Players: i4store.PlayerRootLocker{},
		Levels: i4store.PlayerDirectoryReader{}, Content: content, Modules: modules,
		Mutations: appevents.MutationRunner{Timed: timed, Events: eventstore.Store{}, Fence: values,
			Players: i4store.PlayerRootLocker{}, Receipts: receipts, ReceiptRead: kernelstore.Reader{Queryer: p}},
		ChoiceGrant: choiceGrant,
	})
	if err != nil {
		t.Fatal(err)
	}
	return service
}

func extensionEntitlements(p *postgres.Pool) appevents.Entitlements {
	content := contentstore.Store{Queryer: p}
	values := i5store.Store{Queryer: p}
	runner := tx.Runner{DB: p}
	receipts := kernelstore.Store{}
	privileges := privilegeProvider(p)
	i5svc := appi5.Service{Runner: runner, Store: values, Content: content, Privileges: privileges,
		Functions: appi5.PetStarterFunctionAnnouncements{}, Directory: i4store.DirectoryLevelProjection{},
		Backpack: values, Receipts: receipts, ReceiptRead: kernelstore.Reader{Queryer: p},
		RedeemSecret: []byte("i11a-events-claim-fixture-key-000000000")}
	heroDB := characterstore.Store{Queryer: p}
	heroSvc := apphero.Service{AcquisitionStore: heroDB, Acquisition: content,
		CollectionAdmission: apphero.CatalogCollectionAdmission{Content: content},
		FreshFacets:         characterbirth.FreshHeroFacets(), Content: content, Progression: content,
		ProgressionStore: heroDB, Economy: appi5.HeroProgressionDebiter{Store: values, Content: content}}
	return appevents.Entitlements{Claims: eventstore.Store{}, Grant: appevents.ChoiceGrant{HeroContent: content, Heroes: heroSvc, Fragments: content, Grants: i5svc, HeroWire: hero.StockAwardHero, Exchange: i5svc}}
}

func extensionOperation(t *testing.T) operation.Context {
	t.Helper()
	op, err := (operation.Factory{Clock: clock.System{}}).New(policy.Set{})
	if err != nil {
		t.Fatal(err)
	}
	return op
}

func extensionItemLine() []domainevents.RewardLine {
	return []domainevents.RewardLine{
		{Kind: domainevents.RewardKindItem, ItemID: 50001003, Amount: 2},
		{Kind: domainevents.RewardKindCurrency, ResourceKey: "mana", Amount: 20000},
	}
}

// TestExtensionDuplicateProjectionVersusExactReplay proves the production
// Module -> ClaimService -> MutationRunner -> Entitlements -> eventstore/i5
// path: one grant, a frozen exact replay, a fresh complete duplicate projection,
// the definition pin in the receipt and replay after a content switch.
func TestExtensionDuplicateProjectionVersusExactReplay(t *testing.T) {
	p := pool(t)
	installed(t, p)
	extensionReset(t, p, extensionActivityID)
	a := bornActor(t, p)
	module := &extensionModule{entitlements: extensionEntitlements(p), catalogue: &extensionCatalogue{}, lines: extensionItemLine(), activity: extensionActivityID, permanent: true}
	modules := extensionModules(t, module)
	extensionDeployAndSchedule(t, p, extensionActivityID, modules)
	service := extensionClaims(t, p, modules)

	firstOp := extensionOperation(t)
	first, err := service.Claim(ctx, a, firstOp, appevents.RewardRequest{ActivityID: extensionActivityID, AwardID: 1, Choice: 1, HasAward: true})
	if err != nil {
		t.Fatalf("first claim: %v", err)
	}
	if first.Counters["gift_times"] != 1 || first.Counters["award_time"] != 0 || first.Counters["large_total"] != 9007199254740993 || len(first.Awards) != 2 {
		t.Fatalf("first result = %+v", first)
	}
	if module.prepares != 1 || !module.reservedSeen {
		t.Fatalf("prepare ran %d times, reservation visible before prepare %v", module.prepares, module.reservedSeen)
	}
	firstRaw, err := json.Marshal(first)
	if err != nil {
		t.Fatal(err)
	}
	if stack := stackQuantity(t, p, a.PlayerID, 50001003); stack != 2 {
		t.Fatalf("stack = %d after one grant", stack)
	}

	replay, err := service.Claim(ctx, a, firstOp, appevents.RewardRequest{ActivityID: extensionActivityID, AwardID: 1, Choice: 1, HasAward: true})
	if err != nil {
		t.Fatalf("exact replay: %v", err)
	}
	replayRaw, _ := json.Marshal(replay)
	if !bytes.Equal(firstRaw, replayRaw) {
		t.Fatalf("exact replay changed the reply: %s vs %s", firstRaw, replayRaw)
	}
	// json.Marshal(ClaimResult) omits Counters (json:"-"); compare the frozen
	// map explicitly, including the zero and large int64 values.
	if !reflect.DeepEqual(first.Counters, replay.Counters) {
		t.Fatalf("exact replay counters = %v, want the frozen %v", replay.Counters, first.Counters)
	}
	if module.prepares != 1 {
		t.Fatalf("exact replay ran the prepare callback")
	}
	if stack := stackQuantity(t, p, a.PlayerID, 50001003); stack != 2 {
		t.Fatalf("exact replay granted again: stack = %d", stack)
	}

	second, err := service.Claim(ctx, a, extensionOperation(t), appevents.RewardRequest{ActivityID: extensionActivityID, AwardID: 2, Choice: 1, HasAward: true})
	if err != nil {
		t.Fatalf("second row claim: %v", err)
	}
	if second.Counters["gift_times"] != 2 || second.Counters["award_time"] != 0 || second.Counters["large_total"] != 9007199254740993 {
		t.Fatalf("second row counters = %v, want the current count 2", second.Counters)
	}
	if stack := stackQuantity(t, p, a.PlayerID, 50001003); stack != 4 {
		t.Fatalf("second row grant: stack = %d, want 4", stack)
	}
	frozen, err := service.Claim(ctx, a, firstOp, appevents.RewardRequest{ActivityID: extensionActivityID, AwardID: 1, Choice: 1, HasAward: true})
	if err != nil {
		t.Fatalf("exact replay after later state change: %v", err)
	}
	if !reflect.DeepEqual(first.Counters, frozen.Counters) {
		t.Fatalf("exact replay after later state change = %v, want the frozen %v", frozen.Counters, first.Counters)
	}

	duplicate, err := service.Claim(ctx, a, extensionOperation(t), appevents.RewardRequest{ActivityID: extensionActivityID, AwardID: 1, Choice: 1, HasAward: true})
	if err != nil {
		t.Fatalf("fresh duplicate claim: %v", err)
	}
	if duplicate.Counters["gift_times"] != 2 || duplicate.Counters["award_time"] != 0 || duplicate.Counters["large_total"] != 9007199254740993 {
		t.Fatalf("fresh duplicate projection counters = %v, want the current count 2", duplicate.Counters)
	}
	if reflect.DeepEqual(first.Counters, duplicate.Counters) {
		t.Fatal("fresh duplicate projection was frozen like an exact replay")
	}
	if len(duplicate.Awards) != 2 {
		t.Fatalf("fresh duplicate lost its stored awards: %+v", duplicate.Awards)
	}
	if stack := stackQuantity(t, p, a.PlayerID, 50001003); stack != 4 {
		t.Fatalf("fresh duplicate granted again: stack = %d", stack)
	}

	stored, found, err := (kernelstore.Reader{Queryer: p}).Find(ctx, receipt.Identity{OwnerKind: "player", OwnerKey: strconv.FormatInt(int64(a.PlayerID), 10), Domain: "events", Operation: "claim", SemanticKey: firstOp.ID.String()})
	if err != nil || !found || stored.ID.IsZero() {
		t.Fatalf("receipt lookup = %+v found %v %v", stored, found, err)
	}
	pin, bound := stored.OperationPolicyRefs.Get("content")
	if !bound || pin == "" {
		t.Fatalf("receipt policy refs = %+v, want the definition pin", stored.OperationPolicyRefs)
	}
	definition, err := (eventstore.Store{}).DefinitionTx(ctx, p, extensionActivityID, 1)
	if err != nil || definition == nil || definition.ContentRevision != pin {
		t.Fatalf("receipt pin = %q definition pin = %+v %v", pin, definition, err)
	}

	module.catalogue.refused = true
	afterSwitch, err := service.Claim(ctx, a, firstOp, appevents.RewardRequest{ActivityID: extensionActivityID, AwardID: 1, Choice: 1, HasAward: true})
	if err != nil {
		t.Fatalf("post-switch exact replay: %v", err)
	}
	afterSwitchRaw, _ := json.Marshal(afterSwitch)
	if !bytes.Equal(firstRaw, afterSwitchRaw) || !reflect.DeepEqual(first.Counters, afterSwitch.Counters) {
		t.Fatalf("post-switch replay refreshed the reply or counters")
	}
	if _, err := service.Claim(ctx, a, extensionOperation(t), appevents.RewardRequest{ActivityID: extensionActivityID, AwardID: 1, Choice: 1, HasAward: true}); !errors.Is(err, appevents.ErrClaimRejected) {
		t.Fatalf("fresh claim under a switched catalogue = %v, want the typed refusal", err)
	}

	module.catalogue.refused = false
	exec(t, p, "UPDATE event_occurrences SET ends_at=now()-interval '2 minutes', claim_until=now()-interval '1 minute' WHERE activity_id=$1", extensionActivityID)
	postEnd, err := service.Claim(ctx, a, firstOp, appevents.RewardRequest{ActivityID: extensionActivityID, AwardID: 1, Choice: 1, HasAward: true})
	if err != nil {
		t.Fatalf("post-end exact replay: %v", err)
	}
	postEndRaw, _ := json.Marshal(postEnd)
	if !bytes.Equal(firstRaw, postEndRaw) || !reflect.DeepEqual(first.Counters, postEnd.Counters) {
		t.Fatalf("post-end replay refreshed the reply or counters")
	}
	if _, err := service.Claim(ctx, a, extensionOperation(t), appevents.RewardRequest{ActivityID: extensionActivityID, AwardID: 3, Choice: 1, HasAward: true}); !errors.Is(err, appevents.ErrClaimRejected) {
		t.Fatalf("fresh claim after the occurrence ended = %v, want the typed refusal", err)
	}
}

// TestExtensionClaimRuntimeNatives proves the wire path and the acquired-hero
// duplicate conversion through the same production entitlement service.
func TestExtensionClaimRuntimeNatives(t *testing.T) {
	p := pool(t)
	installed(t, p)
	deployRookieGift(t, p)
	rookie, err := (eventstore.Store{}).DefinitionTx(ctx, p, 1071, 1)
	if err != nil || rookie == nil {
		t.Fatalf("1071 definition: %+v %v", rookie, err)
	}
	var heroLines []domainevents.RewardLine
	for _, line := range rookie.Body.Tiers[1].Choices[0].Lines {
		if line.Kind == domainevents.RewardKindHero {
			heroLines = []domainevents.RewardLine{line}
			break
		}
	}
	if len(heroLines) != 1 {
		t.Fatalf("1071 hero line = %+v", heroLines)
	}

	const itemActivity = int64(1211)
	extensionReset(t, p, itemActivity)
	player := bornActor(t, p)
	module := &extensionModule{entitlements: extensionEntitlements(p), catalogue: &extensionCatalogue{}, lines: extensionItemLine(), activity: itemActivity, permanent: true}
	modules := extensionModules(t, module)
	extensionDeployAndSchedule(t, p, itemActivity, modules)
	service := extensionClaims(t, p, modules)
	dispatcher := stockruntime.ActivityRewardDispatcher{Authority: playtestAuthority{player}, Service: service}
	response := dispatcher.Dispatch(ctx, playtestRequest(player, 231, map[string]any{"activity_id": itemActivity, "award_id": int64(1), "sub_award_id": int64(1)}))
	if response.HTTPStatus != http.StatusOK {
		t.Fatalf("wire claim = %d %#v", response.HTTPStatus, response.Body)
	}
	if response.Body["gift_times"] != int64(1) {
		t.Fatalf("wire counters = %#v", response.Body)
	}
	replyconformance.Check(t, 231, response.Body)

	const heroActivity = int64(1212)
	extensionReset(t, p, heroActivity)
	heroPlayer := bornActor(t, p)
	heroModule := &extensionModule{entitlements: extensionEntitlements(p), catalogue: &extensionCatalogue{}, lines: heroLines, activity: heroActivity, permanent: true}
	heroModules := extensionModules(t, heroModule)
	extensionDeployAndSchedule(t, p, heroActivity, heroModules)
	heroService := extensionClaims(t, p, heroModules)
	first, err := heroService.Claim(ctx, heroPlayer, extensionOperation(t), appevents.RewardRequest{ActivityID: heroActivity, AwardID: 1, Choice: 1, HasAward: true})
	if err != nil {
		t.Fatalf("hero claim: %v", err)
	}
	if len(first.Awards) != 1 || first.Awards[0]["to_stone"] == true {
		t.Fatalf("hero award = %+v", first.Awards)
	}
	duplicate, err := heroService.Claim(ctx, heroPlayer, extensionOperation(t), appevents.RewardRequest{ActivityID: heroActivity, AwardID: 2, Choice: 1, HasAward: true})
	if err != nil {
		t.Fatalf("duplicate hero claim: %v", err)
	}
	if len(duplicate.Awards) != 1 || duplicate.Awards[0]["to_stone"] != true {
		t.Fatalf("duplicate hero award = %+v", duplicate.Awards)
	}
	stoneID, stoneOK := extensionAwardInt64(duplicate.Awards[0]["table_id"])
	stoneAmount, amountOK := extensionAwardInt64(duplicate.Awards[0]["item_num"])
	if !stoneOK || !amountOK || stoneID == 0 || stoneAmount == 0 {
		t.Fatalf("duplicate hero stone = %+v", duplicate.Awards[0])
	}
	if stack := stackQuantity(t, p, heroPlayer.PlayerID, stoneID); stack != stoneAmount {
		t.Fatalf("duplicate hero stone stack = %d, want %d", stack, stoneAmount)
	}

	const choiceActivity = int64(1213)
	extensionReset(t, p, choiceActivity)
	choicePlayer := bornActor(t, p)
	choiceModule := &extensionModule{entitlements: extensionEntitlements(p), catalogue: &extensionCatalogue{}, lines: extensionItemLine(), activity: choiceActivity, permanent: true}
	choiceModules := extensionModules(t, choiceModule)
	extensionDeployAndSchedule(t, p, choiceActivity, choiceModules)
	choiceService := extensionClaims(t, p, choiceModules)
	if _, err := choiceService.Claim(ctx, choicePlayer, extensionOperation(t), appevents.RewardRequest{ActivityID: choiceActivity, AwardID: 3, Choice: 10, HasAward: true}); err != nil {
		t.Fatalf("choice 10 claim: %v", err)
	}
	if _, err := choiceService.Claim(ctx, choicePlayer, extensionOperation(t), appevents.RewardRequest{ActivityID: choiceActivity, AwardID: 4, Choice: 11, HasAward: true}); !errors.Is(err, appevents.ErrClaimMalformed) {
		t.Fatalf("choice 11 = %v, want the malformed request refusal", err)
	}
}

// TestExtensionEntitlementReserveBeforePrepare proves the claim row exists
// before the read-only preparation runs in the same transaction.
func TestExtensionEntitlementReserveBeforePrepare(t *testing.T) {
	p := pool(t)
	installed(t, p)
	const activityID = int64(1214)
	extensionReset(t, p, activityID)
	player := bornActor(t, p)
	module := &extensionModule{entitlements: extensionEntitlements(p), catalogue: &extensionCatalogue{}, lines: extensionItemLine(), activity: activityID, permanent: true}
	modules := extensionModules(t, module)
	extensionDeployAndSchedule(t, p, activityID, modules)
	service := extensionClaims(t, p, modules)
	if _, err := service.Claim(ctx, player, extensionOperation(t), appevents.RewardRequest{ActivityID: activityID, AwardID: 1, Choice: 1, HasAward: true}); err != nil {
		t.Fatalf("claim: %v", err)
	}
	if !module.reservedSeen || module.prepares != 1 {
		t.Fatalf("reservation visible before prepare = %v, prepare calls = %d", module.reservedSeen, module.prepares)
	}
}

// TestExtensionEntitlementFailureRollsBack proves a preparation failure rolls
// back the reservation and grants in the caller's transaction.
func TestExtensionEntitlementFailureRollsBack(t *testing.T) {
	p := pool(t)
	installed(t, p)
	const activityID = int64(1215)
	extensionReset(t, p, activityID)
	player := bornActor(t, p)
	module := &extensionModule{entitlements: extensionEntitlements(p), catalogue: &extensionCatalogue{}, lines: extensionItemLine(), activity: activityID, permanent: true, failPrepare: true}
	modules := extensionModules(t, module)
	extensionDeployAndSchedule(t, p, activityID, modules)
	service := extensionClaims(t, p, modules)
	if _, err := service.Claim(ctx, player, extensionOperation(t), appevents.RewardRequest{ActivityID: activityID, AwardID: 1, Choice: 1, HasAward: true}); err == nil {
		t.Fatal("a failed preparation returned success")
	}
	var claims int
	if err := p.Raw().QueryRow(ctx, `SELECT COUNT(*) FROM player_event_claims WHERE player_id=$1`, int64(player.PlayerID)).Scan(&claims); err != nil {
		t.Fatal(err)
	}
	if claims != 0 {
		t.Fatalf("the failed claim left %d rows", claims)
	}
	if stack := stackQuantity(t, p, player.PlayerID, 50001003); stack != 0 {
		t.Fatalf("the failed claim granted %d items", stack)
	}
}

// TestExtensionDisabledNoAwardKeeps409 proves a disabled compiled no-award
// module still answers the recognisable wire shape with the 409 refusal.
func TestExtensionDisabledNoAwardKeeps409(t *testing.T) {
	p := pool(t)
	installed(t, p)
	const activityID = int64(1216)
	extensionReset(t, p, activityID)
	player := bornActor(t, p)
	module := &extensionModule{entitlements: extensionEntitlements(p), catalogue: &extensionCatalogue{}, lines: extensionItemLine(), activity: activityID, permanent: true, allowsNoAward: true}
	modules, err := appevents.NewModules(append(appevents.CoreModules(), appevents.Module{
		ActivityID: activityID, Archetype: domainevents.ArchetypeMinigame, Minigame: module,
		Catalogue: module.catalogue, TransactionalClaims: module, Disabled: true,
	})...)
	if err != nil {
		t.Fatal(err)
	}
	service := extensionClaims(t, p, modules)
	dispatcher := stockruntime.ActivityRewardDispatcher{Authority: playtestAuthority{player}, Service: service}
	response := dispatcher.Dispatch(ctx, playtestRequest(player, 231, map[string]any{"activity_id": activityID}))
	if response.HTTPStatus != http.StatusConflict {
		t.Fatalf("disabled no-award = %d %#v, want 409", response.HTTPStatus, response.Body)
	}
}

// TestExtensionNoAwardWireCompliant proves a successful transactional
// no-award claim answers the stock 231 success shape and passes conformance.
func TestExtensionNoAwardWireCompliant(t *testing.T) {
	p := pool(t)
	installed(t, p)
	const activityID = int64(1217)
	extensionReset(t, p, activityID)
	player := bornActor(t, p)
	module := &extensionModule{entitlements: extensionEntitlements(p), catalogue: &extensionCatalogue{}, lines: extensionItemLine(), activity: activityID, permanent: true, allowsNoAward: true}
	modules := extensionModules(t, module)
	extensionDeployAndSchedule(t, p, activityID, modules)
	service := extensionClaims(t, p, modules)
	dispatcher := stockruntime.ActivityRewardDispatcher{Authority: playtestAuthority{player}, Service: service}
	response := dispatcher.Dispatch(ctx, playtestRequest(player, 231, map[string]any{"activity_id": activityID}))
	if response.HTTPStatus != http.StatusOK {
		t.Fatalf("no-award claim = %d %#v", response.HTTPStatus, response.Body)
	}
	if awards, ok := response.Body["awards"].([]map[string]any); !ok || len(awards) != 0 {
		t.Fatalf("no-award awards = %#v", response.Body["awards"])
	}
	replyconformance.Check(t, 231, response.Body)
}

// TestExtensionConcurrentSameOperationClaimsOnce proves two real concurrent
// same-operation claims settle once: one grant, one claim row, one receipt and
// a stable reply. Depending on the serializable snapshot, one side may retry;
// the test proves the outcome, not which internal branch ran.
func TestExtensionConcurrentSameOperationClaimsOnce(t *testing.T) {
	p := pool(t)
	installed(t, p)
	const activityID = int64(1218)
	extensionReset(t, p, activityID)
	player := bornActor(t, p)
	module := &extensionModule{entitlements: extensionEntitlements(p), catalogue: &extensionCatalogue{}, lines: extensionItemLine(), activity: activityID, permanent: true}
	modules := extensionModules(t, module)
	extensionDeployAndSchedule(t, p, activityID, modules)
	service := extensionClaims(t, p, modules)
	op := extensionOperation(t)
	type outcome struct {
		result appevents.ClaimResult
		err    error
	}
	results := make(chan outcome, 2)
	for index := 0; index < 2; index++ {
		go func() {
			result, err := service.Claim(ctx, player, op, appevents.RewardRequest{ActivityID: activityID, AwardID: 1, Choice: 1, HasAward: true})
			results <- outcome{result: result, err: err}
		}()
	}
	first, second := <-results, <-results
	if first.err != nil || second.err != nil {
		t.Fatalf("concurrent claims = %v / %v", first.err, second.err)
	}
	if !reflect.DeepEqual(first.result, second.result) {
		t.Fatalf("concurrent replies differ: %+v vs %+v", first.result, second.result)
	}
	if stack := stackQuantity(t, p, player.PlayerID, 50001003); stack != 2 {
		t.Fatalf("concurrent claims granted %d, want one grant of 2", stack)
	}
	var claims, receipts int
	if err := p.Raw().QueryRow(ctx, `SELECT COUNT(*) FROM player_event_claims WHERE player_id=$1`, int64(player.PlayerID)).Scan(&claims); err != nil {
		t.Fatal(err)
	}
	if claims != 1 {
		t.Fatalf("concurrent claims left %d claim rows, want 1", claims)
	}
	if err := p.Raw().QueryRow(ctx, `SELECT COUNT(*) FROM gxb_operation_receipts WHERE owner_kind='player' AND owner_key=$1 AND domain='events' AND operation='claim' AND semantic_key=$2`, strconv.FormatInt(int64(player.PlayerID), 10), op.ID.String()).Scan(&receipts); err != nil {
		t.Fatal(err)
	}
	if receipts != 1 {
		t.Fatalf("concurrent claims left %d receipts, want 1", receipts)
	}
}

// TestExtensionClaimArityAndChoiceZero proves the family row-arity refusal and
// the zero-choice refusal happen before a claim row or grant exists.
func TestExtensionClaimArityAndChoiceZero(t *testing.T) {
	p := pool(t)
	installed(t, p)
	const activityID = int64(1219)
	extensionReset(t, p, activityID)
	player := bornActor(t, p)
	module := &extensionModule{entitlements: extensionEntitlements(p), catalogue: &extensionCatalogue{}, lines: extensionItemLine(), activity: activityID, rows: 1, permanent: true}
	modules := extensionModules(t, module)
	extensionDeployAndSchedule(t, p, activityID, modules)
	service := extensionClaims(t, p, modules)
	if _, err := service.Claim(ctx, player, extensionOperation(t), appevents.RewardRequest{ActivityID: activityID, AwardID: 2, Choice: 1, HasAward: true}); !errors.Is(err, appevents.ErrClaimMalformed) {
		t.Fatalf("row arity = %v, want the malformed refusal", err)
	}
	if _, err := service.Claim(ctx, player, extensionOperation(t), appevents.RewardRequest{ActivityID: activityID, AwardID: 1, Choice: 0, HasAward: true}); !errors.Is(err, appevents.ErrClaimMalformed) {
		t.Fatalf("choice zero = %v, want the malformed refusal", err)
	}
	var claims int
	if err := p.Raw().QueryRow(ctx, `SELECT COUNT(*) FROM player_event_claims WHERE player_id=$1`, int64(player.PlayerID)).Scan(&claims); err != nil {
		t.Fatal(err)
	}
	if claims != 0 {
		t.Fatalf("refused arity/choice left %d claim rows", claims)
	}
}

// extensionAwardInt64 reads a decoded award number (the claim snapshot decodes
// numbers as json.Number) without assuming one concrete representation.
func extensionAwardInt64(value any) (int64, bool) {
	switch typed := value.(type) {
	case int64:
		return typed, true
	case json.Number:
		parsed, err := typed.Int64()
		return parsed, err == nil
	case float64:
		return int64(typed), true
	default:
		return 0, false
	}
}

// TestExtensionDerivedLegacyClaimMap builds the production module list with the
// real child constructors and proves the derived legacy claim map, so the
// native fixtures no longer rely on a handwritten Minigames map.
func TestExtensionDerivedLegacyClaimMap(t *testing.T) {
	modules, err := appevents.NewModules(append(appevents.CoreModules(),
		lvbu.Module(eventstore.Store{}, contentstore.Store{}, nil, &lvbu.Service{}),
		recharge.Module(recharge.Child{ActivityID: eventrecharge.MizhuActivityID}),
		recharge.Module(recharge.Child{ActivityID: eventrecharge.GoddessActivityID}),
		skinconsume.Module(skinconsume.Child{}),
		zhuge.Module(eventstore.Store{}, contentstore.Store{}, zhuge.Service{}),
	)...)
	if err != nil {
		t.Fatalf("production modules: %v", err)
	}
	service, err := appevents.NewClaimService(appevents.ClaimService{Modules: modules})
	if err != nil {
		t.Fatalf("derived claim service: %v", err)
	}
	want := map[int64]bool{1083: true, eventrecharge.MizhuActivityID: true, eventrecharge.GoddessActivityID: true, eventskinconsume.ActivityID: true, zhuge.ActivityID: true}
	if len(service.Minigames) != len(want) {
		t.Fatalf("derived claims = %d, want %d", len(service.Minigames), len(want))
	}
	for activityID := range want {
		if service.Minigames[activityID] == nil {
			t.Fatalf("activity %d has no derived legacy claim handler", activityID)
		}
	}
}
