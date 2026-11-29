//go:build postgres

package playerdisplay_test

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"reflect"
	"testing"
	"time"

	pg "gxb.local/backend/v2/internal/adapters/postgres"
	"gxb.local/backend/v2/internal/adapters/postgres/characterbirth"
	"gxb.local/backend/v2/internal/adapters/postgres/characterstore"
	"gxb.local/backend/v2/internal/adapters/postgres/contentstore"
	"gxb.local/backend/v2/internal/adapters/postgres/eventstore"
	"gxb.local/backend/v2/internal/adapters/postgres/i4store"
	"gxb.local/backend/v2/internal/adapters/postgres/i5store"
	"gxb.local/backend/v2/internal/adapters/postgres/kernelstore"
	"gxb.local/backend/v2/internal/adapters/postgres/operatorstore"
	"gxb.local/backend/v2/internal/adapters/stockruntime"
	"gxb.local/backend/v2/internal/application/activitydirectory"
	apphero "gxb.local/backend/v2/internal/application/characterhero"
	appevents "gxb.local/backend/v2/internal/application/events"
	appeventsskinconsume "gxb.local/backend/v2/internal/application/events/skinconsume"
	appi5 "gxb.local/backend/v2/internal/application/i5"
	"gxb.local/backend/v2/internal/application/operator"
	"gxb.local/backend/v2/internal/domain/grant"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/clock"
	eventskinconsume "gxb.local/backend/v2/internal/foundation/eventskinconsume"
	"gxb.local/backend/v2/internal/foundation/ids"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/tx"
	heroproj "gxb.local/backend/v2/internal/projection/hero"
	"gxb.local/backend/v2/internal/protocol/httpedge"
	"gxb.local/backend/v2/internal/protocol/replyconformance"
)

type skinconsumeFixture struct {
	modules    appevents.Modules
	child      appeventsskinconsume.Child
	claims     appevents.ClaimService
	dispatcher stockruntime.ActivityRewardDispatcher
	activity   stockruntime.ActivityDispatcher
}

func skinconsumeServices(t *testing.T, p *pg.Pool, a identity.ActorContext) skinconsumeFixture {
	t.Helper()
	return skinconsumeServicesWith(t, p, a, nil)
}

func skinconsumeServicesWith(t *testing.T, p *pg.Pool, a identity.ActorContext, mutate func(*appeventsskinconsume.Child)) skinconsumeFixture {
	t.Helper()
	content := contentstore.Store{Queryer: p}
	values := i5store.Store{Queryer: p}
	runner := tx.Runner{DB: p}
	i5svc := compositeI5(p)
	heroDB := characterstore.Store{Queryer: p}
	heroSvc := apphero.Service{AcquisitionStore: heroDB, Acquisition: content,
		CollectionAdmission: apphero.CatalogCollectionAdmission{Content: content},
		FreshFacets:         characterbirth.FreshHeroFacets(), Content: content, Progression: content,
		ProgressionStore: heroDB, Economy: appi5.HeroProgressionDebiter{Store: values, Content: content}}
	child := appeventsskinconsume.Child{
		Runner: runner, Store: eventstore.Store{}, Events: eventstore.Store{}, Content: content,
		Fence: values, Players: i4store.PlayerRootLocker{},
		Costs: appi5.MaterialCostDebiter{Store: values, Content: content}, Grants: i5svc,
		Privileges: privilegeProvider(p), Balances: values,
		Receipts: kernelstore.Store{}, ReceiptRead: kernelstore.Reader{Queryer: p},
	}
	if mutate != nil {
		mutate(&child)
	}
	modules, err := appevents.NewModules(append(appevents.CoreModules(), appeventsskinconsume.Module(child))...)
	if err != nil {
		t.Fatal(err)
	}
	choiceGrant := appevents.ChoiceGrant{HeroContent: content, Heroes: heroSvc, Fragments: content, Grants: i5svc, HeroWire: heroproj.StockAwardHero}
	claims := appevents.ClaimService{
		Runner: runner, Store: eventstore.Store{}, Fence: values, Players: i4store.PlayerRootLocker{},
		Levels: i4store.PlayerDirectoryReader{}, Content: content,
		Minigames: map[int64]appevents.MinigameClaim{eventskinconsume.ActivityID: child},
		Modules:   modules, ChoiceGrant: choiceGrant,
	}
	registrations := appevents.ActivityRegistrations(eventstore.Store{}, p, nil, modules, []int64{eventskinconsume.ActivityID})
	registry, err := activitydirectory.NewRegistry(registrations, nil)
	if err != nil {
		t.Fatal(err)
	}
	runtime := activitydirectory.Runtime{Directory: activitydirectory.Directory{Registry: registry}, Time: pg.AuthoritativeTime{Queryer: p}}
	return skinconsumeFixture{
		modules: modules, child: child, claims: claims,
		dispatcher: stockruntime.ActivityRewardDispatcher{Authority: playtestAuthority{a}, Service: claims},
		activity:   stockruntime.ActivityDispatcher{Authority: playtestAuthority{a}, Service: runtime, Reads: runner, Levels: i4store.PlayerDirectoryReader{}},
	}
}

func (f skinconsumeFixture) rewardFor(a identity.ActorContext) stockruntime.ActivityRewardDispatcher {
	dispatcher := f.dispatcher
	dispatcher.Authority = playtestAuthority{a}
	return dispatcher
}

func (f skinconsumeFixture) activityFor(a identity.ActorContext) stockruntime.ActivityDispatcher {
	dispatcher := f.activity
	dispatcher.Authority = playtestAuthority{a}
	return dispatcher
}

func skinconsumeOperatorBus(t *testing.T, p *pg.Pool, modules appevents.Modules) operator.Bus {
	t.Helper()
	hooks, err := appevents.NewHookRegistry()
	if err != nil {
		t.Fatal(err)
	}
	commands := appevents.Commands{Store: eventstore.Store{}, Coverage: eventsCoverage{}, Gifts: eventstore.ContentGifts{}, Catalogue: eventstore.ContentCatalogue{}, Hooks: hooks, DisplayUnsafe: appevents.DisplayUnsafeActivities{}, Modules: modules}
	return operator.Bus{Runner: tx.Runner{DB: p}, Clock: clock.System{}, Store: operatorstore.Store{}, Handlers: commands.Handlers()}
}

func deploySkinconsumeDefinition(t *testing.T, p *pg.Pool, modules appevents.Modules) {
	t.Helper()
	raw, err := os.ReadFile("../../../internal/content/events/definitions/1149.json")
	if err != nil {
		t.Fatal(err)
	}
	key, _ := ids.NewUUID()
	command, err := operator.NewCommand("events.definition.deploy", operator.Envelope{Principal: "root", Role: operator.RoleRoot, Scope: "global", Reason: "i11a event skinconsume native", SemanticKey: key.String()}, json.RawMessage(raw))
	if err != nil {
		t.Fatal(err)
	}
	outcome, err := skinconsumeOperatorBus(t, p, modules).Execute(ctx, command)
	if err != nil || outcome.State != operator.StateApplied {
		t.Fatalf("deploy 1149: %v %s %s", err, outcome.State, outcome.Result)
	}
}

func scheduleSkinconsumeOccurrence(t *testing.T, p *pg.Pool, modules appevents.Modules, server int64, start time.Time) appevents.OccurrenceView {
	t.Helper()
	payload, _ := json.Marshal(map[string]any{"activity_id": eventskinconsume.ActivityID, "logical_server_ids": []int64{server}, "duration": "48h", "start": start.UTC().Format(time.RFC3339)})
	key, _ := ids.NewUUID()
	command, err := operator.NewCommand("events.schedule", operator.Envelope{Principal: "root", Role: operator.RoleRoot, Scope: "global", Reason: "i11a event skinconsume native", SemanticKey: key.String()}, json.RawMessage(payload))
	if err != nil {
		t.Fatal(err)
	}
	outcome, err := skinconsumeOperatorBus(t, p, modules).Execute(ctx, command)
	if err != nil || outcome.State != operator.StateApplied {
		t.Fatalf("schedule 1149: %v %s %s", err, outcome.State, outcome.Result)
	}
	var result struct {
		Occurrences []appevents.OccurrenceView `json:"occurrences"`
	}
	if err := json.Unmarshal(outcome.Result, &result); err != nil || len(result.Occurrences) != 1 {
		t.Fatalf("schedule result %s: %v", outcome.Result, err)
	}
	return result.Occurrences[0]
}

func skinconsumeNumber(t *testing.T, value any) int64 {
	t.Helper()
	switch number := value.(type) {
	case int64:
		return number
	case float64:
		return int64(number)
	case json.Number:
		parsed, err := number.Int64()
		if err != nil {
			t.Fatalf("%v is not an integer", value)
		}
		return parsed
	default:
		t.Fatalf("%#v is not a number", value)
		return 0
	}
}

func skinconsumeDetails(t *testing.T, fixture skinconsumeFixture, a identity.ActorContext) map[string]any {
	t.Helper()
	response := fixture.activityFor(a).Dispatch(ctx, playtestRequest(a, 229, map[string]any{}))
	if response.HTTPStatus != http.StatusOK {
		t.Fatalf("229: %d %#v cause=%v", response.HTTPStatus, response.Body, response.Cause)
	}
	replyconformance.Check(t, 229, response.Body)
	rows, ok := response.Body["list"].([]any)
	if !ok {
		t.Fatalf("229 list = %#v", response.Body)
	}
	for _, raw := range rows {
		row := raw.(map[string]any)
		if skinconsumeNumber(t, row["table_id"]) != eventskinconsume.ActivityID {
			continue
		}
		details, ok := row["details"].(map[string]any)
		if !ok {
			t.Fatalf("229 details of 1149 = %#v", row["details"])
		}
		return details
	}
	t.Fatalf("229 does not list activity 1149: %#v", response.Body)
	return nil
}

func requireSkinconsumeFlags(t *testing.T, details map[string]any, want []int64) {
	t.Helper()
	got, ok := details["award_str"].([]any)
	if !ok {
		t.Fatalf("award_str = %#v, want an array", details["award_str"])
	}
	cells := make([]int64, len(got))
	for index, cell := range got {
		cells[index] = skinconsumeNumber(t, cell)
	}
	if !reflect.DeepEqual(cells, want) {
		t.Fatalf("award_str = %v, want %v", cells, want)
	}
}

func claimSkinconsume(t *testing.T, fixture skinconsumeFixture, a identity.ActorContext, op operation.Context, awardID int64) httpedge.Response {
	t.Helper()
	return fixture.rewardFor(a).Dispatch(ctx, playtestRequestOp(a, 3106, map[string]any{"activity_id": int64(eventskinconsume.ActivityID), "award_id": awardID}, op))
}

func requireSkinconsumeClaimOK(t *testing.T, response httpedge.Response) {
	t.Helper()
	if response.HTTPStatus != http.StatusOK {
		t.Fatalf("claim: %d %#v cause=%v", response.HTTPStatus, response.Body, response.Cause)
	}
	replyconformance.Check(t, 3106, response.Body)
}

func requireSkinconsumeRefused(t *testing.T, response httpedge.Response, code int64) {
	t.Helper()
	if response.HTTPStatus != http.StatusConflict || response.Body["error_code"] != code {
		t.Fatalf("want 409/%d, got %d %#v", code, response.HTTPStatus, response.Body)
	}
}

func skinconsumeStateRows(t *testing.T, p *pg.Pool, player identity.PlayerID) [][]byte {
	t.Helper()
	rows, err := p.Raw().Query(ctx, `SELECT payload FROM player_event_skinconsume_state WHERE player_id=$1 ORDER BY occurrence_id`, int64(player))
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out [][]byte
	for rows.Next() {
		var body []byte
		if err := rows.Scan(&body); err != nil {
			t.Fatal(err)
		}
		out = append(out, body)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

func giveSkinconsumeCrystal(t *testing.T, p *pg.Pool, revision string, a identity.ActorContext, amount int64) {
	t.Helper()
	plan := grant.Plan{PlayerID: a.PlayerID, Source: grant.SourceIdentity{Domain: "operator", Operation: "grant", BusinessKey: "i11a-skinconsume-native-" + uuid().String(), PolicyVersion: eventskinconsume.PolicyID}, Lines: []grant.Line{{Kind: grant.ScalarCurrency, ResourceKey: "crystal", Amount: amount}}}
	if _, err := compositeI5(p).SettleGrant(ctx, a, plan, opPinned(revision)); err != nil {
		t.Fatal("crystal grant", err)
	}
}

func skinconsumeCrystal(t *testing.T, p *pg.Pool, player identity.PlayerID) int64 {
	t.Helper()
	balance, _, err := (i5store.Store{Queryer: p}).ReadScalarTx(ctx, p, player, "crystal")
	if err != nil {
		t.Fatal(err)
	}
	return balance.Amount
}

func TestEventSkinconsumeDetailsAndPurchase(t *testing.T) {
	p := pool(t)
	revision := installed(t, p)
	a := bornActorOn(t, p, 2)
	fixture := skinconsumeServices(t, p, a)
	deploySkinconsumeDefinition(t, p, fixture.modules)
	occurrence := scheduleSkinconsumeOccurrence(t, p, fixture.modules, int64(a.LogicalServerID), time.Now().UTC().Add(-time.Hour))

	// A player who never bought anything reads three zero cells and writes no row.
	requireSkinconsumeFlags(t, skinconsumeDetails(t, fixture, a), []int64{0, 0, 0})
	if rows := skinconsumeStateRows(t, p, a.PlayerID); len(rows) != 0 {
		t.Fatalf("details wrote %d state rows", len(rows))
	}

	giveSkinconsumeCrystal(t, p, revision, a, 100000)
	before := skinconsumeCrystal(t, p, a.PlayerID)
	first := claimSkinconsume(t, fixture, a, opPinned(revision), 1)
	requireSkinconsumeClaimOK(t, first)
	awards, ok := first.Body["awards"].([]map[string]any)
	if !ok || len(awards) != 2 {
		t.Fatalf("awards = %#v, want the two gift lines of row 1", first.Body["awards"])
	}
	if awards[0]["table_id"] != int64(50005195) || awards[0]["item_num"] != int64(1) || awards[0]["is_partner"] != false || awards[0]["to_stone"] != false {
		t.Fatalf("first award = %#v, want the handleRewards shape", awards[0])
	}
	if got := skinconsumeCrystal(t, p, a.PlayerID); got != before-9388 {
		t.Fatalf("crystal after row 1 = %d, want %d", got, before-9388)
	}
	if got := stackQuantity(t, p, a.PlayerID, 50005195); got != 1 {
		t.Fatalf("50005195 = %d, want 1", got)
	}
	if got := stackQuantity(t, p, a.PlayerID, 50009443); got != 1 {
		t.Fatalf("50009443 = %d, want 1", got)
	}
	requireSkinconsumeFlags(t, skinconsumeDetails(t, fixture, a), []int64{1, 0, 0})
	rows := skinconsumeStateRows(t, p, a.PlayerID)
	if len(rows) != 1 {
		t.Fatalf("state rows = %d, want one", len(rows))
	}
	var stored struct {
		Flags []int64 `json:"flags"`
	}
	if err := json.Unmarshal(rows[0], &stored); err != nil || !reflect.DeepEqual(stored.Flags, []int64{1, 0, 0}) {
		t.Fatalf("stored flags = %s, %v", rows[0], err)
	}

	// A closed occurrence refuses a new purchase but still resolves the replay
	// of the operation that already succeeded (D11).
	ended := occurrence
	endNowOccurrence(t, p, ended)
	requireSkinconsumeRefused(t, claimSkinconsume(t, fixture, a, opPinned(revision), 3), 35028)

	// Purge removes the purchase rows 15 days after settlement.
	exec(t, p, `UPDATE event_occurrences SET settled_at=clock_timestamp()-interval '20 days' WHERE id=$1`, occurrence.ID)
	cutoff := time.Now().UTC().Add(-15 * 24 * time.Hour)
	op := opPinned(revision)
	var purged int64
	if _, err := (tx.Runner{DB: p}).Run(ctx, op, appevents.ClaimProfile(), tx.Options{Isolation: tx.Serializable}, appevents.ClaimRetry(), nil, func(txCtx context.Context, scope tx.Scope) error {
		var purgeErr error
		purged, purgeErr = fixture.child.PurgeMinigameTx(txCtx, scope.Tx, cutoff, 100)
		return purgeErr
	}); err != nil {
		t.Fatal("purge", err)
	}
	if purged != 1 || len(skinconsumeStateRows(t, p, a.PlayerID)) != 0 {
		t.Fatalf("purged %d rows, %d left", purged, len(skinconsumeStateRows(t, p, a.PlayerID)))
	}
}

func TestEventSkinconsumeRefusalsAndReplay(t *testing.T) {
	p := pool(t)
	revision := installed(t, p)
	a := bornActorOn(t, p, 3)
	fixture := skinconsumeServices(t, p, a)
	deploySkinconsumeDefinition(t, p, fixture.modules)
	scheduleSkinconsumeOccurrence(t, p, fixture.modules, int64(a.LogicalServerID), time.Now().UTC().Add(-time.Hour))
	giveSkinconsumeCrystal(t, p, revision, a, 100000)

	purchase := opPinned(revision)
	before := skinconsumeCrystal(t, p, a.PlayerID)
	requireSkinconsumeClaimOK(t, claimSkinconsume(t, fixture, a, purchase, 1))
	requireSkinconsumeClaimOK(t, claimSkinconsume(t, fixture, a, purchase, 1))
	if got := skinconsumeCrystal(t, p, a.PlayerID); got != before-9388 {
		t.Fatalf("a replay debited again: %d, want %d", got, before-9388)
	}
	if got := stackQuantity(t, p, a.PlayerID, 50005195); got != 1 {
		t.Fatalf("a replay granted again: 50005195 = %d", got)
	}
	requireSkinconsumeRefused(t, claimSkinconsume(t, fixture, a, opPinned(revision), 1), 35028)
	requireSkinconsumeRefused(t, claimSkinconsume(t, fixture, a, opPinned(revision), 2), 35028)
	requireSkinconsumeRefused(t, claimSkinconsume(t, fixture, a, opPinned(revision), 9), 35028)
	requireSkinconsumeClaimOK(t, claimSkinconsume(t, fixture, a, opPinned(revision), 3))
	requireSkinconsumeFlags(t, skinconsumeDetails(t, fixture, a), []int64{1, 0, 1})
	requireSkinconsumeRefused(t, claimSkinconsume(t, fixture, a, opPinned(revision), 2), 35028)

	// The fresh player has 1000 crystal: row 1 (9388) is a 409/20005 balance
	// refusal with no state change.
	poor := bornActorOn(t, p, 3)
	requireSkinconsumeRefused(t, claimSkinconsume(t, fixture, poor, opPinned(revision), 1), 20005)
	if rows := skinconsumeStateRows(t, p, poor.PlayerID); len(rows) != 0 {
		t.Fatalf("a refused purchase wrote %d state rows", len(rows))
	}

	// The bundle bought first blocks both single sides.
	bundle := bornActorOn(t, p, 3)
	giveSkinconsumeCrystal(t, p, revision, bundle, 100000)
	requireSkinconsumeClaimOK(t, claimSkinconsume(t, fixture, bundle, opPinned(revision), 2))
	requireSkinconsumeRefused(t, claimSkinconsume(t, fixture, bundle, opPinned(revision), 1), 35028)
	requireSkinconsumeRefused(t, claimSkinconsume(t, fixture, bundle, opPinned(revision), 3), 35028)
}

// skinconsumeVipContent raises every pinned row's vip_limit to 1: the shipped
// 1.631 table has no VIP-gated row, so the VIP refusal is proved through the
// content port rather than a server constant.
type skinconsumeVipContent struct {
	contentstore.Store
}

func (c skinconsumeVipContent) EventSkinconsumeCatalogTx(ctx context.Context, q tx.Queryer, revision string) (eventskinconsume.Catalog, error) {
	catalog, err := c.Store.EventSkinconsumeCatalogTx(ctx, q, revision)
	if err != nil {
		return eventskinconsume.Catalog{}, err
	}
	for index := range catalog.Rows {
		catalog.Rows[index].VIPLimit = 1
	}
	return catalog, nil
}

type skinconsumeVipPrivileges struct {
	level int64
}

func (p skinconsumeVipPrivileges) SnapshotTx(context.Context, tx.Queryer, identity.PlayerID, time.Time) (appi5.PrivilegeSnapshot, error) {
	return appi5.PrivilegeSnapshot{ProviderRevision: "i11a-skinconsume-native", VIPLevel: p.level, SkillPointNaturalCap: 10}, nil
}

func TestEventSkinconsumeVipTooLowRefused(t *testing.T) {
	p := pool(t)
	revision := installed(t, p)
	a := bornActorOn(t, p, 1)
	fixture := skinconsumeServicesWith(t, p, a, func(child *appeventsskinconsume.Child) {
		child.Content = skinconsumeVipContent{Store: contentstore.Store{Queryer: p}}
		child.Privileges = skinconsumeVipPrivileges{level: 0}
	})
	deploySkinconsumeDefinition(t, p, fixture.modules)
	scheduleSkinconsumeOccurrence(t, p, fixture.modules, int64(a.LogicalServerID), time.Now().UTC().Add(-time.Hour))
	giveSkinconsumeCrystal(t, p, revision, a, 100000)
	before := skinconsumeCrystal(t, p, a.PlayerID)
	requireSkinconsumeRefused(t, claimSkinconsume(t, fixture, a, opPinned(revision), 1), 35028)
	if got := skinconsumeCrystal(t, p, a.PlayerID); got != before {
		t.Fatalf("a vip refusal debited %d crystal", before-got)
	}
	if rows := skinconsumeStateRows(t, p, a.PlayerID); len(rows) != 0 {
		t.Fatalf("a vip refusal wrote %d state rows", len(rows))
	}
}

func TestEventSkinconsumeModuleDropped(t *testing.T) {
	p := pool(t)
	installed(t, p)
	a := bornActorOn(t, p, 4)
	fixture := skinconsumeServices(t, p, a)
	deploySkinconsumeDefinition(t, p, fixture.modules)
	scheduleSkinconsumeOccurrence(t, p, fixture.modules, int64(a.LogicalServerID), time.Now().UTC().Add(-time.Hour))

	bare, err := appevents.NewModules(appevents.CoreModules()...)
	if err != nil {
		t.Fatal(err)
	}
	stripped := skinconsumeFixture{modules: bare, claims: fixture.claims}
	stripped.claims.Modules = bare
	registrations := appevents.ActivityRegistrations(eventstore.Store{}, p, nil, bare, []int64{eventskinconsume.ActivityID})
	registry, err := activitydirectory.NewRegistry(registrations, nil)
	if err != nil {
		t.Fatal(err)
	}
	runtime := activitydirectory.Runtime{Directory: activitydirectory.Directory{Registry: registry}, Time: pg.AuthoritativeTime{Queryer: p}}
	stripped.activity = stockruntime.ActivityDispatcher{Authority: playtestAuthority{a}, Service: runtime, Reads: tx.Runner{DB: p}, Levels: i4store.PlayerDirectoryReader{}}
	stripped.dispatcher = stockruntime.ActivityRewardDispatcher{Authority: playtestAuthority{a}, Service: stripped.claims}

	response := stripped.activityFor(a).Dispatch(ctx, playtestRequest(a, 229, map[string]any{}))
	if response.HTTPStatus != http.StatusOK {
		t.Fatalf("229: %d %#v", response.HTTPStatus, response.Body)
	}
	if rows, ok := response.Body["list"].([]any); !ok || len(rows) != 0 {
		t.Fatalf("229 without the module listed %#v", response.Body["list"])
	}
	requireSkinconsumeRefused(t, claimSkinconsume(t, stripped, a, opPinned(installed(t, p)), 1), 35028)
}
