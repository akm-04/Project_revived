//go:build postgres

package playerdisplay_test

import (
	"bytes"
	"encoding/json"
	"net/http"
	"testing"
	"time"

	pg "gxb.local/backend/v2/internal/adapters/postgres"
	"gxb.local/backend/v2/internal/adapters/postgres/commerceprivilegestore"
	"gxb.local/backend/v2/internal/adapters/postgres/contentstore"
	"gxb.local/backend/v2/internal/adapters/postgres/eventstore"
	"gxb.local/backend/v2/internal/adapters/postgres/i4store"
	"gxb.local/backend/v2/internal/adapters/postgres/i5store"
	"gxb.local/backend/v2/internal/adapters/postgres/kernelstore"
	"gxb.local/backend/v2/internal/adapters/stockruntime"
	"gxb.local/backend/v2/internal/application/activitydirectory"
	appevents "gxb.local/backend/v2/internal/application/events"
	appwavee10c "gxb.local/backend/v2/internal/application/events/wavee10c"
	appgen "gxb.local/backend/v2/internal/application/generation"
	appi5 "gxb.local/backend/v2/internal/application/i5"
	d "gxb.local/backend/v2/internal/domain/events/wavee10c"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/tx"
	"gxb.local/backend/v2/internal/protocol/httpedge"
	"gxb.local/backend/v2/internal/protocol/replyconformance"
)

var (
	waveE10CActivityIDs = []int64{d.Activity1106ID, d.Activity1206ID, d.Activity1137ID}
	waveE10CMIDs        = map[int64]uint16{
		d.Activity1106ID: stockruntime.Activity1106AwardMID,
		d.Activity1206ID: stockruntime.Activity1206AwardMID,
		d.Activity1137ID: stockruntime.ActivityAliceBoxMID,
	}
)

type waveE10CFixture struct {
	modules  appevents.Modules
	activity stockruntime.ActivityDispatcher
	dispatch map[int64]stockruntime.WaveE10CDispatcher
}

func waveE10CServices(t *testing.T, p *pg.Pool) waveE10CFixture {
	t.Helper()
	content := contentstore.Store{Queryer: p}
	child := func(activityID int64) *appwavee10c.Child {
		return &appwavee10c.Child{
			ActivityID: activityID, Claims: eventstore.Store{}, Gifts: eventstore.ContentGifts{},
			Charges: commerceprivilegestore.Store{}, Privileges: privilegeProvider(p),
			Costs:        appi5.MaterialCostDebiter{Store: i5store.Store{Queryer: p}, Content: content},
			Entitlements: extensionEntitlements(p),
		}
	}
	children := make([]*appwavee10c.Child, 0, len(waveE10CActivityIDs))
	modulesInput := make([]appevents.Module, 0, len(waveE10CActivityIDs))
	for _, activityID := range waveE10CActivityIDs {
		service := child(activityID)
		children = append(children, service)
		modulesInput = append(modulesInput, appwavee10c.Module(service))
	}
	modules, err := appevents.NewModules(modulesInput...)
	if err != nil {
		t.Fatal(err)
	}
	mutations := appevents.MutationRunner{
		Timed:  appgen.TimedRunner{Binder: appgen.Binder{Time: pg.AuthoritativeTime{Queryer: p}}, Runner: tx.Runner{DB: p}},
		Events: eventstore.Store{}, Fence: i5store.Store{Queryer: p}, Players: i4store.PlayerRootLocker{},
		Receipts: kernelstore.Store{}, ReceiptRead: kernelstore.Reader{Queryer: p}, Modules: modules,
	}
	for _, service := range children {
		service.Mutations = &mutations
	}
	registrations := appevents.ActivityRegistrations(eventstore.Store{}, p, nil, modules, waveE10CActivityIDs)
	registry, err := activitydirectory.NewRegistry(registrations, nil)
	if err != nil {
		t.Fatal(err)
	}
	runtime := activitydirectory.Runtime{Directory: activitydirectory.Directory{Registry: registry}, Time: pg.AuthoritativeTime{Queryer: p}}
	fixture := waveE10CFixture{
		modules:  modules,
		activity: stockruntime.ActivityDispatcher{Service: runtime, Reads: tx.Runner{DB: p}, Levels: i4store.PlayerDirectoryReader{}},
		dispatch: make(map[int64]stockruntime.WaveE10CDispatcher, len(children)),
	}
	for _, service := range children {
		fixture.dispatch[service.ActivityID] = stockruntime.WaveE10CDispatcher{Service: service}
	}
	return fixture
}

func (f waveE10CFixture) forActor(a identity.ActorContext) waveE10CFixture {
	f.activity.Authority = playtestAuthority{a}
	for activityID, dispatcher := range f.dispatch {
		dispatcher.Authority = playtestAuthority{a}
		f.dispatch[activityID] = dispatcher
	}
	return f
}

func (f waveE10CFixture) award(t *testing.T, a identity.ActorContext, activityID, awardID int64, at operation.Context) httpedge.Response {
	t.Helper()
	mid, known := waveE10CMIDs[activityID]
	if !known {
		t.Fatalf("activity %d has no dedicated MID", activityID)
	}
	return f.dispatch[activityID].Dispatch(ctx, playtestRequestOp(a, mid, map[string]any{"activity_id": activityID, "award_id": awardID}, at))
}

func waveE10CDetails(t *testing.T, f waveE10CFixture, a identity.ActorContext, activityID int64) map[string]any {
	t.Helper()
	body := waveE1BReply(t, f.activity.Dispatch(ctx, playtestRequestOp(a, 234, map[string]any{"activity_id": activityID}, op())))
	if violations := (replyconformance.Checker{}).Check(234, body); len(violations) != 0 {
		t.Fatalf("MID 234 reply conformance for %d: %v", activityID, violations)
	}
	details, ok := body["details"].(map[string]any)
	if !ok {
		t.Fatalf("MID 234 details for %d = %#v", activityID, body["details"])
	}
	return details
}

// waveE10CNumber accepts the integer forms a projection or a JSON reply can
// carry: int64 from an in-process map, json.Number from the activity runtime's
// decoder, and float64 from the mutation body.
func waveE10CNumber(t *testing.T, value any) int64 {
	t.Helper()
	switch number := value.(type) {
	case int64:
		return number
	case json.Number:
		parsed, err := number.Int64()
		if err != nil {
			t.Fatalf("reply number = %#v: %v", value, err)
		}
		return parsed
	case float64:
		return int64(number)
	default:
		t.Fatalf("reply number = %#v", value)
		return 0
	}
}

func waveE10CFlags(t *testing.T, value any) []int64 {
	t.Helper()
	switch flags := value.(type) {
	case []int64:
		return flags
	case []any:
		out := make([]int64, 0, len(flags))
		for _, flag := range flags {
			out = append(out, waveE10CNumber(t, flag))
		}
		return out
	default:
		t.Fatalf("flags = %#v", value)
		return nil
	}
}

// TestEventWaveE10CNative deploys and schedules 1106, 1206 and 1137 through the
// same operator commands production uses, then drives the dedicated MIDs 3104,
// 3108 and 2548: the VIP gates, the priced chest draw with its crystal or
// ticket debit and magic card, the Alice Box recharge points and daily limits,
// and an exact replay of each mutation.
func TestEventWaveE10CNative(t *testing.T) {
	p := pool(t)
	revision := installed(t, p)
	for _, activityID := range waveE10CActivityIDs {
		extensionReset(t, p, activityID)
	}
	a := bornActor(t, p)
	f := waveE10CServices(t, p).forActor(a)
	start := time.Now().UTC().Add(-time.Hour)
	waveE8D1DeployAndSchedule(t, p, f.modules, d.Activity1106ID, "7d", start)
	waveE8D1DeployAndSchedule(t, p, f.modules, d.Activity1206ID, "7d", start)
	waveE8D1DeployAndSchedule(t, p, f.modules, d.Activity1137ID, "1d", start)

	// Neither Zhanghe window reads details, and Alice Box starts empty.
	for _, activityID := range []int64{d.Activity1106ID, d.Activity1206ID} {
		if details := waveE10CDetails(t, f, a, activityID); len(details) != 0 {
			t.Fatalf("activity %d details = %#v, want empty", activityID, details)
		}
	}
	aliceBase, ok := waveE10CDetails(t, f, a, d.Activity1137ID)["base_info"].(map[string]any)
	if !ok || waveE10CNumber(t, aliceBase["charge_count"]) != 0 {
		t.Fatalf("1137 details = %#v", aliceBase)
	}
	if flags := waveE10CFlags(t, aliceBase["is_awarded"]); len(flags) != 3 || flags[0] != 0 || flags[1] != 0 || flags[2] != 0 {
		t.Fatalf("1137 is_awarded = %v", flags)
	}

	// A VIP0 player cannot open the VIP9 or VIP5 chest.
	if response := f.award(t, a, d.Activity1106ID, 1, op()); response.HTTPStatus != http.StatusConflict {
		t.Fatalf("1106 VIP9 gate = %d %#v, want 409", response.HTTPStatus, response.Body)
	}

	// Seed VIP9 and enough crystal, then draw the open Golden Chest (no magic
	// card): one hero award, multiple 0, and the 1055 crystal price debited.
	exec(t, p, "INSERT INTO commerce_privilege_roots(player_id,logical_server_id,qualifying_charge,vip_level,monthly_state,content_revision,policy_version,origin_class,issuer,reason,state_version,created_at,updated_at)VALUES($1,$2,20000,9,'QUALIFIED_ABSENT',$3,'C4A_MANUAL_PRIVILEGE_SNAPSHOT_V1','MANUAL_PRESERVATION','e10c-native','e10c vip',1,$4,$4) ON CONFLICT(player_id) DO UPDATE SET vip_level=9,logical_server_id=excluded.logical_server_id,content_revision=excluded.content_revision,state_version=commerce_privilege_roots.state_version+1,created_at=excluded.created_at,updated_at=excluded.updated_at", int64(a.PlayerID), int64(a.LogicalServerID), revision, start)
	exec(t, p, "INSERT INTO player_currency_balances(player_id,resource_key,amount,state_version,updated_at)VALUES($1,'crystal',6000,1,clock_timestamp()) ON CONFLICT(player_id,resource_key) DO UPDATE SET amount=6000,state_version=player_currency_balances.state_version+1,updated_at=clock_timestamp()", int64(a.PlayerID))
	goldenOp := op()
	golden := f.award(t, a, d.Activity1106ID, 3, goldenOp)
	replyconformance.Check(t, stockruntime.Activity1106AwardMID, waveE1BReply(t, golden))
	goldenRaw, err := json.Marshal(golden.Body)
	if err != nil {
		t.Fatal(err)
	}
	if waveE1BNumber(t, golden.Body["multiple"]) != 0 {
		t.Fatalf("1106 multiple = %#v, want 0", golden.Body["multiple"])
	}
	goldenAwards := waveE8AAwards(t, golden.Body["awards"])
	if len(goldenAwards) != 1 || waveE1BNumber(t, goldenAwards[0]["table_id"]) <= 0 {
		t.Fatalf("1106 golden awards = %#v", golden.Body["awards"])
	}
	if got := crystalBalance(t, p, a); got != 6000-1055 {
		t.Fatalf("1106 crystal = %d, want 4945", got)
	}
	replay := f.award(t, a, d.Activity1106ID, 3, goldenOp)
	replayRaw, _ := json.Marshal(replay.Body)
	if replay.HTTPStatus != http.StatusOK || !bytes.Equal(goldenRaw, replayRaw) {
		t.Fatalf("1106 exact replay = %d %#v", replay.HTTPStatus, replay.Body)
	}

	// The Diamond Chest shows a magic card; a nonzero card pays two scrolls per
	// card point of the same hero on top of the hero award.
	diamond := f.award(t, a, d.Activity1106ID, 1, op())
	replyconformance.Check(t, stockruntime.Activity1106AwardMID, waveE1BReply(t, diamond))
	diamondAwards := waveE8AAwards(t, diamond.Body["awards"])
	card := waveE1BNumber(t, diamond.Body["multiple"])
	if card < 0 || card > 5 {
		t.Fatalf("1106 card = %d", card)
	}
	if card == 0 && len(diamondAwards) != 1 {
		t.Fatalf("1106 card-zero awards = %#v", diamond.Body["awards"])
	}
	if card > 0 {
		if len(diamondAwards) != 2 {
			t.Fatalf("1106 card awards = %#v", diamond.Body["awards"])
		}
		heroID := waveE1BNumber(t, diamondAwards[0]["table_id"])
		if _, amount := waveE8AAwardItem(t, diamondAwards, heroID+30000000); amount != 2*card {
			t.Fatalf("1106 scrolls = %d, want %d", amount, 2*card)
		}
	}
	if got := crystalBalance(t, p, a); got != 4945-2355 {
		t.Fatalf("1106 diamond crystal = %d, want 2590", got)
	}

	// 1206 spends Game Tickets: five in the bag buy one 3-ticket Golden Chest
	// and nothing more.
	exec(t, p, "INSERT INTO player_item_stacks(player_id,item_id,quantity,state_version,acquired_at,updated_at)VALUES($1,$2,5,1,clock_timestamp(),clock_timestamp()) ON CONFLICT(player_id,item_id) DO UPDATE SET quantity=5,state_version=player_item_stacks.state_version+1,updated_at=clock_timestamp()", int64(a.PlayerID), d.TicketItemID)
	ticket := f.award(t, a, d.Activity1206ID, 3, op())
	replyconformance.Check(t, stockruntime.Activity1206AwardMID, waveE1BReply(t, ticket))
	if got := waveE8AStackQuantity(t, p, a.PlayerID, d.TicketItemID); got != 2 {
		t.Fatalf("1206 tickets = %d, want 2", got)
	}
	if response := f.award(t, a, d.Activity1206ID, 3, op()); response.HTTPStatus != http.StatusConflict {
		t.Fatalf("1206 second Golden Chest = %d %#v, want 409", response.HTTPStatus, response.Body)
	}

	// 1137: one charged diamond is one point. Tier 1 costs 2588 points and
	// records one redemption; the daily limit then refuses another tier 1 and
	// the remaining 412 points cannot pay tier 3.
	exec(t, p, "INSERT INTO commerce_charge_events(event_id,player_id,logical_server_id,charge_id,qualifying_diamonds,at,operation_id)VALUES(gen_random_uuid(),$1,$2,80001002,3000,$3,gen_random_uuid())", int64(a.PlayerID), int64(a.LogicalServerID), time.Now().UTC())
	beforeBase, _ := waveE10CDetails(t, f, a, d.Activity1137ID)["base_info"].(map[string]any)
	if points := waveE10CNumber(t, beforeBase["charge_count"]); points < 2588 {
		t.Fatalf("1137 points before claim = %d", points)
	}
	boxOp := op()
	box := f.award(t, a, d.Activity1137ID, 1, boxOp)
	replyconformance.Check(t, stockruntime.ActivityAliceBoxMID, waveE1BReply(t, box))
	if awards := waveE8AAwards(t, box.Body["awards"]); len(awards) == 0 {
		t.Fatalf("1137 awards = %#v", box.Body["awards"])
	}
	boxBase, ok := box.Body["base_info"].(map[string]any)
	if !ok || waveE1BNumber(t, boxBase["charge_count"]) != 3000-2588 {
		t.Fatalf("1137 base_info = %#v", box.Body["base_info"])
	}
	if flags := waveE10CFlags(t, boxBase["is_awarded"]); len(flags) != 3 || flags[0] != 1 || flags[1] != 0 || flags[2] != 0 {
		t.Fatalf("1137 is_awarded = %v", flags)
	}
	if response := f.award(t, a, d.Activity1137ID, 1, op()); response.HTTPStatus != http.StatusConflict {
		t.Fatalf("1137 second tier 1 = %d %#v, want 409", response.HTTPStatus, response.Body)
	}
	if response := f.award(t, a, d.Activity1137ID, 3, op()); response.HTTPStatus != http.StatusConflict {
		t.Fatalf("1137 tier 3 without points = %d %#v, want 409", response.HTTPStatus, response.Body)
	}
	replayBox := f.award(t, a, d.Activity1137ID, 1, boxOp)
	boxRaw, _ := json.Marshal(box.Body)
	replayBoxRaw, _ := json.Marshal(replayBox.Body)
	if replayBox.HTTPStatus != http.StatusOK || !bytes.Equal(boxRaw, replayBoxRaw) {
		t.Fatalf("1137 exact replay = %d %#v", replayBox.HTTPStatus, replayBox.Body)
	}
}
