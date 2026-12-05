//go:build postgres

package playerdisplay_test

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"reflect"
	"strconv"
	"testing"
	"time"

	pg "gxb.local/backend/v2/internal/adapters/postgres"
	"gxb.local/backend/v2/internal/adapters/postgres/contentstore"
	"gxb.local/backend/v2/internal/adapters/postgres/eventstore"
	"gxb.local/backend/v2/internal/adapters/postgres/i4store"
	"gxb.local/backend/v2/internal/adapters/postgres/i5store"
	"gxb.local/backend/v2/internal/adapters/postgres/kernelstore"
	"gxb.local/backend/v2/internal/adapters/postgres/operatorstore"
	"gxb.local/backend/v2/internal/adapters/stockruntime"
	"gxb.local/backend/v2/internal/application/activitydirectory"
	appevents "gxb.local/backend/v2/internal/application/events"
	appeventspetgift "gxb.local/backend/v2/internal/application/events/petgift"
	appgeneration "gxb.local/backend/v2/internal/application/generation"
	appi5 "gxb.local/backend/v2/internal/application/i5"
	"gxb.local/backend/v2/internal/application/operator"
	"gxb.local/backend/v2/internal/domain/grant"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/clock"
	"gxb.local/backend/v2/internal/foundation/eventpetgift"
	"gxb.local/backend/v2/internal/foundation/ids"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/tx"
	"gxb.local/backend/v2/internal/protocol/httpedge"
	"gxb.local/backend/v2/internal/protocol/replyconformance"
)

type petgiftFixture struct {
	modules    appevents.Modules
	child      appeventspetgift.Child
	claims     appevents.ClaimService
	dispatcher stockruntime.ActivityRewardDispatcher
	activity   stockruntime.ActivityDispatcher
}

func petgiftServices(t *testing.T, p *pg.Pool, a identity.ActorContext, mutate func(*appeventspetgift.Child)) petgiftFixture {
	t.Helper()
	content := contentstore.Store{Queryer: p}
	values := i5store.Store{Queryer: p}
	runner := tx.Runner{DB: p}
	child := appeventspetgift.Child{
		Store: eventstore.Store{}, Content: content, Exchange: compositeI5(p),
		Privileges: privilegeProvider(p), Balances: values,
	}
	if mutate != nil {
		mutate(&child)
	}
	modules, err := appevents.NewModules(append(appevents.CoreModules(), appeventspetgift.Module(child))...)
	if err != nil {
		t.Fatal(err)
	}
	timed := appgeneration.TimedRunner{Binder: appgeneration.Binder{Time: pg.AuthoritativeTime{Queryer: p}}, Runner: runner}
	claims, err := appevents.NewClaimService(appevents.ClaimService{
		Runner: runner, Store: eventstore.Store{}, Fence: values, Players: i4store.PlayerRootLocker{},
		Levels: i4store.PlayerDirectoryReader{}, Content: content, Modules: modules,
		Mutations: appevents.MutationRunner{Timed: timed, Events: eventstore.Store{}, Fence: values,
			Players: i4store.PlayerRootLocker{}, Receipts: kernelstore.Store{}, ReceiptRead: kernelstore.Reader{Queryer: p}},
	})
	if err != nil {
		t.Fatal(err)
	}
	registrations := appevents.ActivityRegistrations(eventstore.Store{}, p, nil, modules, []int64{eventpetgift.ActivityID})
	registry, err := activitydirectory.NewRegistry(registrations, nil)
	if err != nil {
		t.Fatal(err)
	}
	runtime := activitydirectory.Runtime{Directory: activitydirectory.Directory{Registry: registry}, Time: pg.AuthoritativeTime{Queryer: p}}
	return petgiftFixture{
		modules: modules, child: child, claims: claims,
		dispatcher: stockruntime.ActivityRewardDispatcher{Authority: playtestAuthority{a}, Service: claims},
		activity:   stockruntime.ActivityDispatcher{Authority: playtestAuthority{a}, Service: runtime, Reads: runner, Levels: i4store.PlayerDirectoryReader{}},
	}
}

func (f petgiftFixture) rewardFor(a identity.ActorContext) stockruntime.ActivityRewardDispatcher {
	dispatcher := f.dispatcher
	dispatcher.Authority = playtestAuthority{a}
	return dispatcher
}

func (f petgiftFixture) activityFor(a identity.ActorContext) stockruntime.ActivityDispatcher {
	dispatcher := f.activity
	dispatcher.Authority = playtestAuthority{a}
	return dispatcher
}

func petgiftOperatorBus(t *testing.T, p *pg.Pool, modules appevents.Modules) operator.Bus {
	t.Helper()
	hooks, err := appevents.NewHookRegistry()
	if err != nil {
		t.Fatal(err)
	}
	commands := appevents.Commands{Store: eventstore.Store{}, Coverage: eventsCoverage{}, Gifts: eventstore.ContentGifts{}, Catalogue: eventstore.ContentCatalogue{}, Hooks: hooks, DisplayUnsafe: appevents.DisplayUnsafeActivities{}, Content: contentstore.Store{Queryer: p}, Modules: modules}
	return operator.Bus{Runner: tx.Runner{DB: p}, Clock: clock.System{}, Store: operatorstore.Store{}, Handlers: commands.Handlers()}
}

func deployPetgiftDefinition(t *testing.T, p *pg.Pool, modules appevents.Modules) {
	t.Helper()
	raw, err := os.ReadFile("../../../internal/content/events/definitions/1057.json")
	if err != nil {
		t.Fatal(err)
	}
	key, _ := ids.NewUUID()
	command, err := operator.NewCommand("events.definition.deploy", operator.Envelope{Principal: "root", Role: operator.RoleRoot, Scope: "global", Reason: "i11a event petgift native", SemanticKey: key.String()}, json.RawMessage(raw))
	if err != nil {
		t.Fatal(err)
	}
	outcome, err := petgiftOperatorBus(t, p, modules).Execute(ctx, command)
	if err != nil || outcome.State != operator.StateApplied {
		t.Fatalf("deploy 1057: %v %s %s", err, outcome.State, outcome.Result)
	}
}

func schedulePetgiftOccurrence(t *testing.T, p *pg.Pool, modules appevents.Modules, server int64, start time.Time) appevents.OccurrenceView {
	t.Helper()
	payload, _ := json.Marshal(map[string]any{"activity_id": eventpetgift.ActivityID, "logical_server_ids": []int64{server}, "duration": "48h", "start": start.UTC().Format(time.RFC3339)})
	key, _ := ids.NewUUID()
	command, err := operator.NewCommand("events.schedule", operator.Envelope{Principal: "root", Role: operator.RoleRoot, Scope: "global", Reason: "i11a event petgift native", SemanticKey: key.String()}, json.RawMessage(payload))
	if err != nil {
		t.Fatal(err)
	}
	outcome, err := petgiftOperatorBus(t, p, modules).Execute(ctx, command)
	if err != nil || outcome.State != operator.StateApplied {
		t.Fatalf("schedule 1057: %v %s %s", err, outcome.State, outcome.Result)
	}
	var result struct {
		Occurrences []appevents.OccurrenceView `json:"occurrences"`
	}
	if err := json.Unmarshal(outcome.Result, &result); err != nil || len(result.Occurrences) != 1 {
		t.Fatalf("schedule result %s: %v", outcome.Result, err)
	}
	return result.Occurrences[0]
}

func petgiftNumber(t *testing.T, value any) int64 {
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
	case string:
		parsed, err := strconv.ParseInt(number, 10, 64)
		if err != nil {
			t.Fatalf("%v is not an integer", value)
		}
		return parsed
	default:
		t.Fatalf("%#v is not a number", value)
		return 0
	}
}

func petgiftDetails(t *testing.T, fixture petgiftFixture, a identity.ActorContext) map[string]any {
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
		if petgiftNumber(t, row["table_id"]) != eventpetgift.ActivityID {
			continue
		}
		details, ok := row["details"].(map[string]any)
		if !ok {
			t.Fatalf("229 details of 1057 = %#v", row["details"])
		}
		return details
	}
	t.Fatalf("229 does not list activity 1057: %#v", response.Body)
	return nil
}

func requirePetgiftBuyNums(t *testing.T, details map[string]any, want []int64) {
	t.Helper()
	got, ok := details["buy_nums"].([]any)
	if !ok {
		t.Fatalf("buy_nums = %#v, want an array", details["buy_nums"])
	}
	counts := make([]int64, len(got))
	for index, cell := range got {
		counts[index] = petgiftNumber(t, cell)
	}
	if !reflect.DeepEqual(counts, want) {
		t.Fatalf("buy_nums = %v, want %v", counts, want)
	}
}

func claimPetgift(t *testing.T, fixture petgiftFixture, a identity.ActorContext, op operation.Context, awardID int64) httpedge.Response {
	t.Helper()
	return fixture.rewardFor(a).Dispatch(ctx, playtestRequestOp(a, 231, map[string]any{"activity_id": int64(eventpetgift.ActivityID), "award_id": awardID}, op))
}

func claimPetgiftChoice(t *testing.T, fixture petgiftFixture, a identity.ActorContext, op operation.Context, awardID, choice int64) httpedge.Response {
	t.Helper()
	return fixture.rewardFor(a).Dispatch(ctx, playtestRequestOp(a, 231, map[string]any{"activity_id": int64(eventpetgift.ActivityID), "award_id": awardID, "sub_award_id": choice}, op))
}

func requirePetgiftClaimOK(t *testing.T, response httpedge.Response) []map[string]any {
	t.Helper()
	if response.HTTPStatus != http.StatusOK {
		t.Fatalf("claim: %d %#v cause=%v", response.HTTPStatus, response.Body, response.Cause)
	}
	replyconformance.Check(t, 231, response.Body)
	awards, ok := response.Body["awards"].([]map[string]any)
	if !ok {
		t.Fatalf("awards = %#v", response.Body["awards"])
	}
	return awards
}

func requirePetgiftRefused(t *testing.T, response httpedge.Response, code int64) {
	t.Helper()
	if response.HTTPStatus != http.StatusConflict || response.Body["error_code"] != code {
		t.Fatalf("want 409/%d, got %d %#v", code, response.HTTPStatus, response.Body)
	}
}

func petgiftStateRows(t *testing.T, p *pg.Pool, player identity.PlayerID) [][]byte {
	t.Helper()
	rows, err := p.Raw().Query(ctx, `SELECT counts FROM event_petgift_state WHERE player_id=$1 ORDER BY occurrence_id`, int64(player))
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

func givePetgiftCrystal(t *testing.T, p *pg.Pool, revision string, a identity.ActorContext, amount int64) {
	t.Helper()
	plan := grant.Plan{PlayerID: a.PlayerID, Source: grant.SourceIdentity{Domain: "operator", Operation: "grant", BusinessKey: "i11a-petgift-native-" + uuid().String(), PolicyVersion: eventpetgift.PolicyID}, Lines: []grant.Line{{Kind: grant.ScalarCurrency, ResourceKey: "crystal", Amount: amount}}}
	if _, err := compositeI5(p).SettleGrant(ctx, a, plan, opPinned(revision)); err != nil {
		t.Fatal("crystal grant", err)
	}
}

func petgiftScalar(t *testing.T, p *pg.Pool, player identity.PlayerID, key string) int64 {
	t.Helper()
	balance, _, err := (i5store.Store{Queryer: p}).ReadScalarTx(ctx, p, player, key)
	if err != nil {
		t.Fatal(err)
	}
	return balance.Amount
}

// petgiftVipContent raises row 1's VIP requirement so the shipped all-zero VIP
// table cannot hide the gate.
type petgiftVipContent struct{ contentstore.Store }

func (c petgiftVipContent) EventPetgiftCatalogTx(ctx context.Context, q tx.Queryer, revision string) (eventpetgift.Catalog, error) {
	catalog, err := c.Store.EventPetgiftCatalogTx(ctx, q, revision)
	if err != nil {
		return eventpetgift.Catalog{}, err
	}
	catalog.Rows[0].VIPReq = 1
	return catalog, nil
}

type petgiftVipPrivileges struct{ level int64 }

func (p petgiftVipPrivileges) SnapshotTx(context.Context, tx.Queryer, identity.PlayerID, time.Time) (appi5.PrivilegeSnapshot, error) {
	return appi5.PrivilegeSnapshot{ProviderRevision: "i11a-petgift-native", VIPLevel: p.level, SkillPointNaturalCap: 10}, nil
}

func TestEventPetGiftNative(t *testing.T) {
	p := pool(t)
	revision := installed(t, p)
	a := bornActorOn(t, p, 2)
	fixture := petgiftServices(t, p, a, nil)
	deployPetgiftDefinition(t, p, fixture.modules)
	occurrence := schedulePetgiftOccurrence(t, p, fixture.modules, int64(a.LogicalServerID), time.Now().UTC().Add(-time.Hour))

	zeros := make([]int64, eventpetgift.Rows)
	requirePetgiftBuyNums(t, petgiftDetails(t, fixture, a), zeros)
	if rows := petgiftStateRows(t, p, a.PlayerID); len(rows) != 0 {
		t.Fatalf("details wrote %d state rows", len(rows))
	}

	givePetgiftCrystal(t, p, revision, a, 100000)
	before := petgiftScalar(t, p, a.PlayerID, "crystal")
	awards := requirePetgiftClaimOK(t, claimPetgift(t, fixture, a, opPinned(revision), 1))
	// Row 1 is three fixed items plus one draw of the pet essence group.
	if len(awards) != 4 {
		t.Fatalf("awards = %#v, want three fixed lines and one draw", awards)
	}
	fixed := []struct {
		item int64
		num  int64
	}{{50001086, 1}, {50001088, 5}, {50001090, 3}}
	for index, want := range fixed {
		if petgiftNumber(t, awards[index]["table_id"]) != want.item || petgiftNumber(t, awards[index]["item_num"]) != want.num || awards[index]["is_partner"] != false || awards[index]["to_stone"] != false {
			t.Fatalf("award %d = %#v", index, awards[index])
		}
	}
	drop := awards[3]
	dropID := petgiftNumber(t, drop["table_id"])
	if dropID != 90001001 && dropID != 90001012 && dropID != 90001008 && dropID != 90001006 {
		t.Fatalf("draw = %#v, not a 9999122 entry", drop)
	}
	if petgiftNumber(t, drop["item_num"]) != 10 {
		t.Fatalf("draw quantity = %#v", drop["item_num"])
	}
	if got := petgiftScalar(t, p, a.PlayerID, "crystal"); got != before-988 {
		t.Fatalf("crystal after row 1 = %d, want %d", got, before-988)
	}
	if got := stackQuantity(t, p, a.PlayerID, 50001086); got != 1 {
		t.Fatalf("50001086 = %d, want 1", got)
	}
	if got := stackQuantity(t, p, a.PlayerID, dropID); got != 10 {
		t.Fatalf("draw item %d = %d, want 10", dropID, got)
	}
	want := make([]int64, eventpetgift.Rows)
	want[0] = 1
	requirePetgiftBuyNums(t, petgiftDetails(t, fixture, a), want)
	rows := petgiftStateRows(t, p, a.PlayerID)
	if len(rows) != 1 {
		t.Fatalf("state rows = %d, want one", len(rows))
	}
	var stored []int64
	if err := json.Unmarshal(rows[0], &stored); err != nil || !reflect.DeepEqual(stored, want) {
		t.Fatalf("stored counts = %s, %v", rows[0], err)
	}

	// The unlimited row 2 draws from the pet gear group on every purchase.
	pinned, err := (contentstore.Store{Queryer: p}).EventPetgiftCatalogTx(ctx, p, revision)
	if err != nil {
		t.Fatal(err)
	}
	gearGroup, found := pinned.GroupOf(eventpetgift.GroupPetGear)
	if !found {
		t.Fatal("pinned catalogue lost the pet gear group")
	}
	inGearGroup := func(itemID int64) bool {
		for _, entry := range gearGroup.Entries {
			if entry.ItemID == itemID {
				return true
			}
		}
		return false
	}
	before = petgiftScalar(t, p, a.PlayerID, "crystal")
	for count := 0; count < 2; count++ {
		awards = requirePetgiftClaimOK(t, claimPetgift(t, fixture, a, opPinned(revision), 2))
		if len(awards) != 4 {
			t.Fatalf("row 2 purchase %d awards = %#v", count, awards)
		}
		gear := petgiftNumber(t, awards[3]["table_id"])
		if !inGearGroup(gear) {
			t.Fatalf("row 2 draw = %d, not a 9999128 entry", gear)
		}
	}
	if got := petgiftScalar(t, p, a.PlayerID, "crystal"); got != before-2*888 {
		t.Fatalf("crystal after two unlimited row 2 purchases = %d, want %d", got, before-2*888)
	}
	want[1] = 2
	requirePetgiftBuyNums(t, petgiftDetails(t, fixture, a), want)

	// Row 4 is a fixed mana gift with no item line.
	beforeMana := petgiftScalar(t, p, a.PlayerID, "mana")
	awards = requirePetgiftClaimOK(t, claimPetgift(t, fixture, a, opPinned(revision), 4))
	if len(awards) != 1 || petgiftNumber(t, awards[0]["table_id"]) != -1 || petgiftNumber(t, awards[0]["item_num"]) != 2880000 || petgiftNumber(t, awards[0]["mana"]) != 2880000 {
		t.Fatalf("row 4 awards = %#v", awards)
	}
	if got := petgiftScalar(t, p, a.PlayerID, "mana"); got != beforeMana+2880000 {
		t.Fatalf("mana = %d, want %d", got, beforeMana+2880000)
	}

	// A replay of one operation freezes the draw and never debits again; the
	// same replay still answers after the occurrence closed (D11).
	replayOp := opPinned(revision)
	before = petgiftScalar(t, p, a.PlayerID, "crystal")
	firstReplay := requirePetgiftClaimOK(t, claimPetgift(t, fixture, a, replayOp, 2))
	secondReplay := requirePetgiftClaimOK(t, claimPetgift(t, fixture, a, replayOp, 2))
	if !reflect.DeepEqual(firstReplay, secondReplay) {
		t.Fatalf("replay changed the draw: %#v vs %#v", firstReplay, secondReplay)
	}
	if got := petgiftScalar(t, p, a.PlayerID, "crystal"); got != before-888 {
		t.Fatalf("a replay debited again: %d, want %d", got, before-888)
	}

	ended := occurrence
	endNowOccurrence(t, p, ended)
	requirePetgiftRefused(t, claimPetgift(t, fixture, a, opPinned(revision), 3), 35028)
	before = petgiftScalar(t, p, a.PlayerID, "crystal")
	requirePetgiftClaimOK(t, claimPetgift(t, fixture, a, replayOp, 2))
	if got := petgiftScalar(t, p, a.PlayerID, "crystal"); got != before {
		t.Fatalf("a closed-occurrence replay debited %d crystal", before-got)
	}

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
	if purged != 1 || len(petgiftStateRows(t, p, a.PlayerID)) != 0 {
		t.Fatalf("purged %d rows, %d left", purged, len(petgiftStateRows(t, p, a.PlayerID)))
	}
}

func TestEventPetGiftLimitsReplayAndMalformed(t *testing.T) {
	p := pool(t)
	revision := installed(t, p)
	a := bornActorOn(t, p, 3)
	fixture := petgiftServices(t, p, a, nil)
	deployPetgiftDefinition(t, p, fixture.modules)
	schedulePetgiftOccurrence(t, p, fixture.modules, int64(a.LogicalServerID), time.Now().UTC().Add(-time.Hour))
	givePetgiftCrystal(t, p, revision, a, 100000)

	// Row 5 has a limit of one: a replay is exact, a new operation refuses.
	purchase := opPinned(revision)
	before := petgiftScalar(t, p, a.PlayerID, "crystal")
	first := requirePetgiftClaimOK(t, claimPetgift(t, fixture, a, purchase, 5))
	again := requirePetgiftClaimOK(t, claimPetgift(t, fixture, a, purchase, 5))
	if !reflect.DeepEqual(first, again) {
		t.Fatalf("replay changed the awards: %#v vs %#v", first, again)
	}
	if got := petgiftScalar(t, p, a.PlayerID, "crystal"); got != before-744 {
		t.Fatalf("replay debited again: %d, want %d", got, before-744)
	}
	requirePetgiftRefused(t, claimPetgift(t, fixture, a, opPinned(revision), 5), 35028)
	// The shipped 1.631 table has no VIP-gated row: an unknown row and a choice
	// the shop cannot express refuse before any debit.
	requirePetgiftRefused(t, claimPetgift(t, fixture, a, opPinned(revision), 19), 35028)
	before = petgiftScalar(t, p, a.PlayerID, "crystal")
	if response := claimPetgiftChoice(t, fixture, a, opPinned(revision), 1, 1); response.HTTPStatus != http.StatusBadRequest {
		t.Fatalf("choice claim = %d %#v", response.HTTPStatus, response.Body)
	}
	if got := petgiftScalar(t, p, a.PlayerID, "crystal"); got != before {
		t.Fatalf("a malformed claim debited %d crystal", before-got)
	}
	// A fresh player holds 1000 crystal: row 13 (5000) is a 409/20005 balance
	// refusal with no state change.
	poor := bornActorOn(t, p, 3)
	requirePetgiftRefused(t, claimPetgift(t, fixture, poor, opPinned(revision), 13), 20005)
	if rows := petgiftStateRows(t, p, poor.PlayerID); len(rows) != 0 {
		t.Fatalf("a refused purchase wrote %d state rows", len(rows))
	}
}

func TestEventPetGiftVipTooLowRefused(t *testing.T) {
	p := pool(t)
	revision := installed(t, p)
	a := bornActorOn(t, p, 1)
	fixture := petgiftServices(t, p, a, func(child *appeventspetgift.Child) {
		child.Content = petgiftVipContent{Store: contentstore.Store{Queryer: p}}
		child.Privileges = petgiftVipPrivileges{level: 0}
	})
	deployPetgiftDefinition(t, p, fixture.modules)
	schedulePetgiftOccurrence(t, p, fixture.modules, int64(a.LogicalServerID), time.Now().UTC().Add(-time.Hour))
	givePetgiftCrystal(t, p, revision, a, 100000)
	before := petgiftScalar(t, p, a.PlayerID, "crystal")
	requirePetgiftRefused(t, claimPetgift(t, fixture, a, opPinned(revision), 1), 35028)
	if got := petgiftScalar(t, p, a.PlayerID, "crystal"); got != before {
		t.Fatalf("a vip refusal debited %d crystal", before-got)
	}
	if rows := petgiftStateRows(t, p, a.PlayerID); len(rows) != 0 {
		t.Fatalf("a vip refusal wrote %d state rows", len(rows))
	}
}
