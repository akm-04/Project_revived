//go:build postgres

package playerdisplay_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"reflect"
	"testing"
	"time"

	pg "gxb.local/backend/v2/internal/adapters/postgres"
	"gxb.local/backend/v2/internal/adapters/postgres/campaignstore"
	"gxb.local/backend/v2/internal/adapters/postgres/characterbirth"
	"gxb.local/backend/v2/internal/adapters/postgres/characterstore"
	"gxb.local/backend/v2/internal/adapters/postgres/commerceprivilegestore"
	"gxb.local/backend/v2/internal/adapters/postgres/contentstore"
	"gxb.local/backend/v2/internal/adapters/postgres/eventstore"
	"gxb.local/backend/v2/internal/adapters/postgres/i4store"
	"gxb.local/backend/v2/internal/adapters/postgres/i5store"
	"gxb.local/backend/v2/internal/adapters/postgres/kernelstore"
	"gxb.local/backend/v2/internal/adapters/stockruntime"
	"gxb.local/backend/v2/internal/application/activitydirectory"
	apphero "gxb.local/backend/v2/internal/application/characterhero"
	"gxb.local/backend/v2/internal/application/commerceprivilege"
	appevents "gxb.local/backend/v2/internal/application/events"
	appeventsiappacks "gxb.local/backend/v2/internal/application/events/iappacks"
	appeventswavee8d2 "gxb.local/backend/v2/internal/application/events/wavee8d2"
	appeventswavee8i1b "gxb.local/backend/v2/internal/application/events/wavee8i1b"
	appgen "gxb.local/backend/v2/internal/application/generation"
	appi5 "gxb.local/backend/v2/internal/application/i5"
	"gxb.local/backend/v2/internal/application/operator"
	d "gxb.local/backend/v2/internal/domain/events/wavee8i1b"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/ids"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/tx"
	heroproj "gxb.local/backend/v2/internal/projection/hero"
	"gxb.local/backend/v2/internal/protocol/httpedge"
)

var waveE8I1BAllIDs = []int64{
	d.KatySouvenirActivityID, d.LilySouvenirActivityID, d.ChenshouTravelActivityID,
	d.VipRecallActivityID, d.VipFreeGiftActivityID,
}

type waveE8I1BFixture struct {
	modules  appevents.Modules
	activity stockruntime.ActivityDispatcher
	reward   stockruntime.ActivityRewardDispatcher
	charge   commerceprivilege.Charge
}

func waveE8I1BServices(t *testing.T, p *pg.Pool) waveE8I1BFixture {
	t.Helper()
	content := contentstore.Store{Queryer: p}
	values := i5store.Store{Queryer: p}
	runner := tx.Runner{DB: p}
	receipts := kernelstore.Store{}
	i5svc := compositeI5(p)
	heroDB := characterstore.Store{Queryer: p}
	heroSvc := apphero.Service{AcquisitionStore: heroDB, Acquisition: content,
		CollectionAdmission: apphero.CatalogCollectionAdmission{Content: content},
		FreshFacets:         characterbirth.FreshHeroFacets(), Content: content, Progression: content,
		ProgressionStore: heroDB, Economy: appi5.HeroProgressionDebiter{Store: values, Content: content}}
	choiceGrant := appevents.ChoiceGrant{HeroContent: content, Heroes: heroSvc, Fragments: content, Grants: i5svc,
		HeroWire: heroproj.StockAwardHero, Exchange: i5svc}
	privileges := commerceprivilege.Provider{Store: commerceprivilegestore.Store{}, Content: content}

	child := func(activityID int64) *appeventswavee8i1b.Child {
		return &appeventswavee8i1b.Child{
			ActivityID: activityID, Claims: eventstore.Store{}, Gifts: eventstore.ContentGifts{},
			Purchases: commerceprivilegestore.Store{}, Campaigns: campaignstore.TutorialMilestones{},
			Privileges: privileges, Profiles: i4store.PlayerDirectoryReader{}, Scalars: values,
			Occurrences:  eventstore.Store{},
			Entitlements: appevents.Entitlements{Claims: eventstore.Store{}, Grant: choiceGrant},
		}
	}
	modules, err := appevents.NewModules(
		appeventswavee8i1b.Module(child(d.KatySouvenirActivityID)),
		appeventswavee8i1b.Module(child(d.LilySouvenirActivityID)),
		appeventswavee8i1b.Module(child(d.ChenshouTravelActivityID)),
		appeventswavee8i1b.Module(child(d.VipRecallActivityID)),
		appeventswavee8i1b.Module(child(d.VipFreeGiftActivityID)),
	)
	if err != nil {
		t.Fatal(err)
	}
	mutations := appevents.MutationRunner{
		Timed:  appgen.TimedRunner{Binder: appgen.Binder{Time: pg.AuthoritativeTime{Queryer: p}}, Runner: runner},
		Events: eventstore.Store{}, Fence: values, Players: i4store.PlayerRootLocker{},
		Receipts: receipts, ReceiptRead: kernelstore.Reader{Queryer: p}, Modules: modules,
	}
	claims, err := appevents.NewClaimService(appevents.ClaimService{
		Runner: runner, Store: eventstore.Store{}, Fence: values, Players: i4store.PlayerRootLocker{},
		Levels: i4store.PlayerDirectoryReader{}, Content: content,
		Modules: modules, Mutations: mutations, ChoiceGrant: choiceGrant,
	})
	if err != nil {
		t.Fatal(err)
	}
	registrations := appevents.ActivityRegistrations(eventstore.Store{}, p, nil, modules, waveE8I1BAllIDs)
	registry, err := activitydirectory.NewRegistry(registrations, nil)
	if err != nil {
		t.Fatal(err)
	}
	runtime := activitydirectory.Runtime{Directory: activitydirectory.Directory{Registry: registry}, Time: pg.AuthoritativeTime{Queryer: p}}
	packResolver := appeventswavee8i1b.Resolver{
		Occurrences: eventstore.Store{}, Claims: eventstore.Store{},
		Purchases: commerceprivilegestore.Store{}, Gifts: eventstore.ContentGifts{},
	}
	router := appeventswavee8d2.Router{
		Resolvers: []appeventswavee8d2.PackResolver{packResolver},
		Fallback: appeventsiappacks.Resolver{Occurrences: eventstore.Store{}, Charges: commerceprivilegestore.Store{}, Claims: eventstore.Store{},
			Gifts: eventstore.ContentGifts{}, Grant: choiceGrant},
	}
	charge := commerceprivilege.Charge{
		Timed:       appgen.TimedRunner{Binder: appgen.Binder{Time: pg.AuthoritativeTime{Queryer: p}}, Runner: runner},
		Fresh:       p,
		Fence:       values,
		Facts:       appi5.ObjectiveFacts{Owner: i5svc, Open: values},
		Store:       commerceprivilegestore.Store{},
		Content:     content,
		EventPacks:  router,
		Grants:      i5svc,
		Effects:     appi5.PrivilegeTransitionOwner{Store: values, Content: content},
		Directory:   i4store.DirectoryLevelProjection{},
		Receipts:    receipts,
		ReceiptRead: kernelstore.Reader{Queryer: p},
	}
	return waveE8I1BFixture{
		modules:  modules,
		activity: stockruntime.ActivityDispatcher{Service: runtime, Reads: runner, Levels: i4store.PlayerDirectoryReader{}},
		reward:   stockruntime.ActivityRewardDispatcher{Service: claims},
		charge:   charge,
	}
}

func (f waveE8I1BFixture) forActor(a identity.ActorContext) waveE8I1BFixture {
	f.activity.Authority = playtestAuthority{a}
	f.reward.Authority = playtestAuthority{a}
	return f
}

func waveE8I1BDeploy(t *testing.T, p *pg.Pool, modules appevents.Modules, activityID int64, duration string, server identity.LogicalServerID, start time.Time) {
	t.Helper()
	raw, err := os.ReadFile("../../../internal/content/events/definitions/" + waveE8I1BFileName(activityID))
	if err != nil {
		t.Fatalf("read %d definition: %v", activityID, err)
	}
	key, _ := ids.NewUUID()
	command, err := operator.NewCommand("events.definition.deploy",
		operator.Envelope{Principal: "root", Role: operator.RoleRoot, Scope: "global", Reason: "wave e8i1b native", SemanticKey: key.String()},
		json.RawMessage(raw))
	if err != nil {
		t.Fatal(err)
	}
	outcome, err := extensionBus(t, p, modules).Execute(ctx, command)
	if err != nil || outcome.State != operator.StateApplied {
		t.Fatalf("deploy %d: %v %s %s", activityID, err, outcome.State, outcome.Result)
	}
	payload, _ := json.Marshal(map[string]any{
		"activity_id": activityID, "logical_server_ids": []int64{int64(server)}, "duration": duration,
		"start": start.UTC().Format(time.RFC3339),
	})
	key, _ = ids.NewUUID()
	command, err = operator.NewCommand("events.schedule",
		operator.Envelope{Principal: "root", Role: operator.RoleRoot, Scope: "global", Reason: "wave e8i1b native", SemanticKey: key.String()},
		json.RawMessage(payload))
	if err != nil {
		t.Fatal(err)
	}
	outcome, err = extensionBus(t, p, modules).Execute(ctx, command)
	if err != nil || outcome.State != operator.StateApplied {
		t.Fatalf("schedule %d: %v %s %s", activityID, err, outcome.State, outcome.Result)
	}
}

func waveE8I1BFileName(activityID int64) string {
	return map[int64]string{
		d.KatySouvenirActivityID:   "1174.json",
		d.LilySouvenirActivityID:   "1181.json",
		d.ChenshouTravelActivityID: "1234.json",
		d.VipRecallActivityID:      "1159.json",
		d.VipFreeGiftActivityID:    "1195.json",
	}[activityID]
}

func waveE8I1BCrystal(t *testing.T, p *pg.Pool, player identity.PlayerID) int64 {
	t.Helper()
	var amount int64
	if err := p.Raw().QueryRow(ctx, `SELECT COALESCE((SELECT amount FROM player_currency_balances WHERE player_id=$1 AND resource_key='crystal'),0)`, int64(player)).Scan(&amount); err != nil {
		t.Fatalf("crystal balance: %v", err)
	}
	return amount
}

func waveE8I1BScalar(t *testing.T, p *pg.Pool, player identity.PlayerID, key string) int64 {
	t.Helper()
	var amount int64
	if err := p.Raw().QueryRow(ctx, `SELECT COALESCE((SELECT amount FROM player_currency_balances WHERE player_id=$1 AND resource_key=$2),0)`, int64(player), key).Scan(&amount); err != nil {
		t.Fatalf("%s balance: %v", key, err)
	}
	return amount
}

func waveE8I1BQualifyingCharge(t *testing.T, p *pg.Pool, player identity.PlayerID) int64 {
	t.Helper()
	var charge int64
	if err := p.Raw().QueryRow(ctx, `SELECT COALESCE((SELECT qualifying_charge FROM commerce_privilege_roots WHERE player_id=$1),0)`, int64(player)).Scan(&charge); err != nil {
		t.Fatalf("qualifying charge: %v", err)
	}
	return charge
}

func waveE8I1BFlag(t *testing.T, details map[string]any, key string, index int) int64 {
	t.Helper()
	rows, _ := details[key].([]any)
	if index < 0 || index >= len(rows) {
		t.Fatalf("%s has no row %d: %#v", key, index, details[key])
	}
	return waveE8BNumber(t, rows[index])
}

// TestEventWaveE8I1BNative deploys and schedules the five Wave E8I1B activities
// through the operator commands production uses. It buys both souvenir
// calendars and the Chenshou board on the commerce tap, claims every row the
// client can claim, binds the VIP recall level, buys its paid pack, claims the
// two reachable VIP welfare rows, and proves the exact-receipt replay before
// and after the occurrence ends.
func TestEventWaveE8I1BNative(t *testing.T) {
	p := pool(t)
	rev := installed(t, p)
	for _, activityID := range waveE8I1BAllIDs {
		extensionReset(t, p, activityID)
	}
	// A dedicated server isolates "This Server total purchased": the purchase
	// counter is lifetime, so a reused server would carry another run's packs.
	const server = identity.LogicalServerID(7001)
	exec(t, p, `INSERT INTO logical_servers(logical_server_id,name,directory_visible,existing_login_allowed,new_character_allowed,next_player_id,max_player_id,created_at)VALUES($1,'e8i1b-native',true,true,true,$2,$3,clock_timestamp()) ON CONFLICT(logical_server_id) DO NOTHING`,
		int64(server), int64(server)*100000+25001, int64(server)*100000+99999)
	exec(t, p, `DELETE FROM commerce_charge_purchases WHERE player_id>$1 AND player_id<$2`, int64(server)*100000, (int64(server)+1)*100000)
	a := bornActorOn(t, p, server)
	exec(t, p, `INSERT INTO campaign_players(player_id,normal_bonus_id,super_bonus_id,pending_generation,last_generation,state_version,updated_at)VALUES($1,0,0,'','',1,clock_timestamp()) ON CONFLICT(player_id) DO NOTHING`, int64(a.PlayerID))
	exec(t, p, `INSERT INTO campaign_nodes(player_id,campaign_id,star,win_day,wins,reset_day,resets,partner_drop,first_clear_day)VALUES($1,100018,3,0,1,0,0,false,1) ON CONFLICT(player_id,campaign_id) DO UPDATE SET star=3,first_clear_day=1`, int64(a.PlayerID))
	exec(t, p, `INSERT INTO commerce_privilege_roots(player_id,logical_server_id,qualifying_charge,vip_level,monthly_state,content_revision,policy_version,origin_class,issuer,reason,state_version,created_at,updated_at)VALUES($1,$2,1500,4,'QUALIFIED_ABSENT',$3,'C4A_MANUAL_PRIVILEGE_SNAPSHOT_V1','MANUAL_PRESERVATION','e8i1b-native','e8i1b-native vip',1,clock_timestamp(),clock_timestamp())`, int64(a.PlayerID), int64(a.LogicalServerID), rev)

	f := waveE8I1BServices(t, p).forActor(a)
	for _, activityID := range waveE8I1BAllIDs {
		duration := "30d"
		if activityID == d.VipRecallActivityID {
			duration = "permanent"
		}
		waveE8I1BDeploy(t, p, f.modules, activityID, duration, a.LogicalServerID, time.Now().UTC().Add(-time.Hour))
	}

	detailsOf := func(activityID int64) map[string]any {
		t.Helper()
		body := waveE1BReply(t, f.activity.Dispatch(ctx, playtestRequestOp(a, 234, map[string]any{"activity_id": activityID}, op())))
		details, _ := body["details"].(map[string]any)
		if details == nil {
			t.Fatalf("MID 234(%d) missing details: %#v", activityID, body)
		}
		return details
	}
	claim := func(activityID int64, params map[string]any, at operation.Context) httpedge.Response {
		return f.reward.Dispatch(ctx, playtestRequestOp(a, 231, params, at))
	}

	// 1174: the calendar is locked until its pack is bought, day one is the
	// only reached row, and one row is claimed once.
	details := detailsOf(d.KatySouvenirActivityID)
	if waveE8BNumber(t, details["is_buy"]) != 0 || waveE8BNumber(t, details["day_count"]) != 1 {
		t.Fatalf("1174 before buy = %#v", details)
	}
	if resp := claim(d.KatySouvenirActivityID, map[string]any{"activity_id": d.KatySouvenirActivityID, "award_id": 1}, op()); resp.HTTPStatus == http.StatusOK {
		t.Fatalf("1174 claim before buy should be refused: %#v", resp.Body)
	}
	if _, err := f.charge.Tap(ctx, a, commerceprivilege.TapRequest{ChargeID: 80008801, IntentID: "e8i1b-1174-buy"}, opPinned(rev)); err != nil {
		t.Fatalf("tap 80008801: %v", err)
	}
	details = detailsOf(d.KatySouvenirActivityID)
	if waveE8BNumber(t, details["is_buy"]) != 1 {
		t.Fatalf("1174 after buy = %#v", details)
	}
	if resp := claim(d.KatySouvenirActivityID, map[string]any{"activity_id": d.KatySouvenirActivityID, "award_id": 2}, op()); resp.HTTPStatus == http.StatusOK {
		t.Fatalf("1174 unreached day should be refused: %#v", resp.Body)
	}
	beforeItem := waveE8AStackQuantity(t, p, a.PlayerID, 50001016)
	firstOp := op()
	first := claim(d.KatySouvenirActivityID, map[string]any{"activity_id": d.KatySouvenirActivityID, "award_id": 1}, firstOp)
	firstBody := waveE1BReply(t, first)
	if _, amount := waveE8AAwardItem(t, waveE8AAwards(t, firstBody["awards"]), 50001016); amount != 2 {
		t.Fatalf("1174 day 1 awards = %#v", firstBody["awards"])
	}
	if got := waveE8AStackQuantity(t, p, a.PlayerID, 50001016); got != beforeItem+2 {
		t.Fatalf("1174 day 1 stack = %d, want %d", got, beforeItem+2)
	}
	if got := waveE8I1BFlag(t, detailsOf(d.KatySouvenirActivityID), "is_awarded", 0); got != 1 {
		t.Fatalf("1174 day 1 claimed flag = %d", got)
	}
	// A repeat of the same row is the stored entitlement, so it answers the
	// frozen awards and grants nothing again.
	stackBeforeRepeat := waveE8AStackQuantity(t, p, a.PlayerID, 50001016)
	if resp := claim(d.KatySouvenirActivityID, map[string]any{"activity_id": d.KatySouvenirActivityID, "award_id": 1}, op()); resp.HTTPStatus != http.StatusOK {
		t.Fatalf("1174 day 1 replay status=%d body=%#v", resp.HTTPStatus, resp.Body)
	}
	if got := waveE8AStackQuantity(t, p, a.PlayerID, 50001016); got != stackBeforeRepeat {
		t.Fatalf("1174 day 1 replay granted again: %d want %d", got, stackBeforeRepeat)
	}

	// 1181: the second calendar buys and claims its day one.
	if _, err := f.charge.Tap(ctx, a, commerceprivilege.TapRequest{ChargeID: 80008802, IntentID: "e8i1b-1181-buy"}, opPinned(rev)); err != nil {
		t.Fatalf("tap 80008802: %v", err)
	}
	if got := waveE8BNumber(t, detailsOf(d.LilySouvenirActivityID)["is_buy"]); got != 1 {
		t.Fatalf("1181 is_buy = %d", got)
	}
	beforeItem = waveE8AStackQuantity(t, p, a.PlayerID, 50001016)
	reply := waveE1BReply(t, claim(d.LilySouvenirActivityID, map[string]any{"activity_id": d.LilySouvenirActivityID, "award_id": 1}, op()))
	if _, amount := waveE8AAwardItem(t, waveE8AAwards(t, reply["awards"]), 50001016); amount != 2 {
		t.Fatalf("1181 day 1 awards = %#v", reply["awards"])
	}
	if got := waveE8AStackQuantity(t, p, a.PlayerID, 50001016); got != beforeItem+2 {
		t.Fatalf("1181 day 1 stack = %d, want %d", got, beforeItem+2)
	}

	// 1234: one bought board unlocks the cleared chapter row; the all-player
	// row needs the server purchase count the pack counter now carries.
	details = detailsOf(d.ChenshouTravelActivityID)
	if waveE8BNumber(t, details["is_buy"]) != 0 || waveE8BNumber(t, details["whole_charge_count"]) != 0 {
		t.Fatalf("1234 before buy = %#v", details)
	}
	if waveE8I1BFlag(t, details, "self_achieved", 0) != 1 || waveE8I1BFlag(t, details, "self_awarded", 0) != 0 {
		t.Fatalf("1234 initial rows = %#v", details)
	}
	if resp := claim(d.ChenshouTravelActivityID, map[string]any{"activity_id": d.ChenshouTravelActivityID, "award_id": 1, "sub_award_id": 1}, op()); resp.HTTPStatus == http.StatusOK {
		t.Fatalf("1234 personal claim before buy should be refused: %#v", resp.Body)
	}
	if _, err := f.charge.Tap(ctx, a, commerceprivilege.TapRequest{ChargeID: 80008803, IntentID: "e8i1b-1234-buy"}, opPinned(rev)); err != nil {
		t.Fatalf("tap 80008803: %v", err)
	}
	if got := waveE8BNumber(t, detailsOf(d.ChenshouTravelActivityID)["is_buy"]); got != 1 {
		t.Fatalf("1234 is_buy = %d", got)
	}
	beforeItem = waveE8AStackQuantity(t, p, a.PlayerID, 50002001)
	reply = waveE1BReply(t, claim(d.ChenshouTravelActivityID, map[string]any{"activity_id": d.ChenshouTravelActivityID, "award_id": 1, "sub_award_id": 1}, op()))
	if _, amount := waveE8AAwardItem(t, waveE8AAwards(t, reply["awards"]), 50002001); amount != 1 {
		t.Fatalf("1234 personal awards = %#v", reply["awards"])
	}
	if got := waveE8AStackQuantity(t, p, a.PlayerID, 50002001); got != beforeItem+1 {
		t.Fatalf("1234 personal stack = %d, want %d", got, beforeItem+1)
	}
	stackBeforeRepeat = waveE8AStackQuantity(t, p, a.PlayerID, 50002001)
	if resp := claim(d.ChenshouTravelActivityID, map[string]any{"activity_id": d.ChenshouTravelActivityID, "award_id": 1, "sub_award_id": 1}, op()); resp.HTTPStatus != http.StatusOK {
		t.Fatalf("1234 personal replay status=%d body=%#v", resp.HTTPStatus, resp.Body)
	}
	if got := waveE8AStackQuantity(t, p, a.PlayerID, 50002001); got != stackBeforeRepeat {
		t.Fatalf("1234 personal replay granted again: %d want %d", got, stackBeforeRepeat)
	}
	if resp := claim(d.ChenshouTravelActivityID, map[string]any{"activity_id": d.ChenshouTravelActivityID, "award_id": 1, "sub_award_id": 2}, op()); resp.HTTPStatus == http.StatusOK {
		t.Fatalf("1234 whole row at count 1 should be refused: %#v", resp.Body)
	}
	// The server total counts this occurrence's buyers, so four more players
	// buy the zero-diamond pack through the production tap.
	for index := 0; index < 4; index++ {
		buyer := bornActorOn(t, p, a.LogicalServerID)
		if _, err := f.charge.Tap(ctx, buyer, commerceprivilege.TapRequest{ChargeID: 80008803, IntentID: fmt.Sprintf("e8i1b-1234-buyer-%d", index)}, opPinned(rev)); err != nil {
			t.Fatalf("tap 80008803 buyer %d: %v", index, err)
		}
	}
	if got := waveE8BNumber(t, detailsOf(d.ChenshouTravelActivityID)["whole_charge_count"]); got != 5 {
		t.Fatalf("1234 whole_charge_count = %d", got)
	}
	beforeItem = waveE8AStackQuantity(t, p, a.PlayerID, 50002001)
	reply = waveE1BReply(t, claim(d.ChenshouTravelActivityID, map[string]any{"activity_id": d.ChenshouTravelActivityID, "award_id": 1, "sub_award_id": 2}, op()))
	if _, amount := waveE8AAwardItem(t, waveE8AAwards(t, reply["awards"]), 50002001); amount != 1 {
		t.Fatalf("1234 whole awards = %#v", reply["awards"])
	}
	if got := waveE8AStackQuantity(t, p, a.PlayerID, 50002001); got != beforeItem+1 {
		t.Fatalf("1234 whole stack = %d, want %d", got, beforeItem+1)
	}
	if got := waveE8I1BFlag(t, detailsOf(d.ChenshouTravelActivityID), "whole_awarded", 0); got != 1 {
		t.Fatalf("1234 whole claimed flag = %d", got)
	}
	// 1234's purchase state is occurrence-scoped, not the lifetime product
	// counter: a rerun starts un-bought with a zero server total.
	var travelStart time.Time
	if err := p.Raw().QueryRow(ctx, `SELECT starts_at FROM event_occurrences WHERE activity_id=$1 AND logical_server_id=$2 ORDER BY id LIMIT 1`, d.ChenshouTravelActivityID, int64(a.LogicalServerID)).Scan(&travelStart); err != nil {
		t.Fatalf("1234 first occurrence start: %v", err)
	}
	exec(t, p, `UPDATE event_occurrences SET ends_at=$1, claim_until=$1 WHERE activity_id=$2 AND logical_server_id=$3`, travelStart.Add(time.Second), d.ChenshouTravelActivityID, int64(a.LogicalServerID))
	waveE8I1BDeploy(t, p, f.modules, d.ChenshouTravelActivityID, "30d", a.LogicalServerID, travelStart.Add(time.Minute))
	details = detailsOf(d.ChenshouTravelActivityID)
	if waveE8BNumber(t, details["is_buy"]) != 0 || waveE8BNumber(t, details["whole_charge_count"]) != 0 {
		t.Fatalf("1234 rerun starts dirty = %#v", details)
	}
	if _, err := f.charge.Tap(ctx, a, commerceprivilege.TapRequest{ChargeID: 80008803, IntentID: "e8i1b-1234-rerun-buy"}, opPinned(rev)); err != nil {
		t.Fatalf("tap 80008803 on the rerun: %v", err)
	}
	details = detailsOf(d.ChenshouTravelActivityID)
	if waveE8BNumber(t, details["is_buy"]) != 1 || waveE8BNumber(t, details["whole_charge_count"]) != 1 {
		t.Fatalf("1234 rerun purchase = %#v", details)
	}

	// 1159: the free binding claims the reached VIP level without an award id,
	// then the bound level's own packed gift buys once.
	details = detailsOf(d.VipRecallActivityID)
	base, _ := details["base_info"].(map[string]any)
	if base == nil || waveE8BNumber(t, base["is_vip_award"]) != 0 || waveE8BNumber(t, base["is_charge_award"]) != 0 {
		t.Fatalf("1159 before claim = %#v", details)
	}
	beforeCrystal := waveE8I1BCrystal(t, p, a.PlayerID)
	reply = waveE1BReply(t, claim(d.VipRecallActivityID, map[string]any{"activity_id": d.VipRecallActivityID}, op()))
	replyBase, _ := reply["base_info"].(map[string]any)
	if replyBase == nil || waveE8BNumber(t, replyBase["is_vip_award"]) != 1 || waveE8BNumber(t, replyBase["bind_vip"]) != 4 {
		t.Fatalf("1159 free reply = %#v", reply)
	}
	if got := waveE8I1BCrystal(t, p, a.PlayerID); got != beforeCrystal+150 {
		t.Fatalf("1159 free crystal = %d, want %d", got, beforeCrystal+150)
	}
	bindingCrystal := waveE8I1BCrystal(t, p, a.PlayerID)
	if resp := claim(d.VipRecallActivityID, map[string]any{"activity_id": d.VipRecallActivityID}, op()); resp.HTTPStatus != http.StatusOK {
		t.Fatalf("1159 binding replay status=%d body=%#v", resp.HTTPStatus, resp.Body)
	}
	if got := waveE8I1BCrystal(t, p, a.PlayerID); got != bindingCrystal {
		t.Fatalf("1159 binding replay granted again: %d want %d", got, bindingCrystal)
	}
	if _, err := f.charge.Tap(ctx, a, commerceprivilege.TapRequest{ChargeID: 80007005, IntentID: "e8i1b-1159-wrong"}, opPinned(rev)); err == nil {
		t.Fatal("1159 pack of an unbound level should be refused")
	}
	beforeCrystal = waveE8I1BCrystal(t, p, a.PlayerID)
	beforeCharge := waveE8I1BQualifyingCharge(t, p, a.PlayerID)
	recallRow, found := d.RecallRowOfLevel(4)
	if !found {
		t.Fatal("1159 bound level has no recall row")
	}
	if _, err := f.charge.Tap(ctx, a, commerceprivilege.TapRequest{ChargeID: 80007004, IntentID: "e8i1b-1159-buy"}, opPinned(rev)); err != nil {
		t.Fatalf("tap 80007004: %v", err)
	}
	if got := waveE8I1BCrystal(t, p, a.PlayerID); got != beforeCrystal+recallRow.Diamond {
		t.Fatalf("1159 paid crystal = %d, want %d", got, beforeCrystal+recallRow.Diamond)
	}
	if got := waveE8I1BQualifyingCharge(t, p, a.PlayerID); got != beforeCharge+recallRow.Diamond {
		t.Fatalf("1159 paid qualifying charge = %d, want %d", got, beforeCharge+recallRow.Diamond)
	}
	details = detailsOf(d.VipRecallActivityID)
	base, _ = details["base_info"].(map[string]any)
	if base == nil || waveE8BNumber(t, base["is_charge_award"]) != 1 || waveE8BNumber(t, base["bind_vip"]) != 4 {
		t.Fatalf("1159 after buy = %#v", details)
	}
	vipInfo, _ := details["max_vip_info"].(map[string]any)
	if vipInfo == nil || waveE8BNumber(t, vipInfo["charge"]) != 0 {
		t.Fatalf("1159 max_vip_info = %#v", details["max_vip_info"])
	}
	if _, err := f.charge.Tap(ctx, a, commerceprivilege.TapRequest{ChargeID: 80007004, IntentID: "e8i1b-1159-again"}, opPinned(rev)); err == nil {
		t.Fatal("1159 second buy of the same bound pack should be refused")
	}

	// 1195: the welfare rows unlock by VIP level, one claim each.
	details = detailsOf(d.VipFreeGiftActivityID)
	for index := 0; index < len(d.VipFreeGiftRows()); index++ {
		if got := waveE8I1BFlag(t, details, "is_awarded", index); got != 0 {
			t.Fatalf("1195 row %d claimed before any claim", index+1)
		}
	}
	if resp := claim(d.VipFreeGiftActivityID, map[string]any{"activity_id": d.VipFreeGiftActivityID, "award_id": 3}, op()); resp.HTTPStatus == http.StatusOK {
		t.Fatalf("1195 VIP7 row at VIP4 should be refused: %#v", resp.Body)
	}
	beforeItem = waveE8AStackQuantity(t, p, a.PlayerID, 50001855)
	reply = waveE1BReply(t, claim(d.VipFreeGiftActivityID, map[string]any{"activity_id": d.VipFreeGiftActivityID, "award_id": 1}, op()))
	if _, amount := waveE8AAwardItem(t, waveE8AAwards(t, reply["awards"]), 50001855); amount != 1 {
		t.Fatalf("1195 row 1 awards = %#v", reply["awards"])
	}
	if got := waveE8AStackQuantity(t, p, a.PlayerID, 50001855); got != beforeItem+1 {
		t.Fatalf("1195 row 1 stack = %d, want %d", got, beforeItem+1)
	}
	welfareStack := waveE8AStackQuantity(t, p, a.PlayerID, 50001855)
	if resp := claim(d.VipFreeGiftActivityID, map[string]any{"activity_id": d.VipFreeGiftActivityID, "award_id": 1}, op()); resp.HTTPStatus != http.StatusOK {
		t.Fatalf("1195 row 1 replay status=%d body=%#v", resp.HTTPStatus, resp.Body)
	}
	if got := waveE8AStackQuantity(t, p, a.PlayerID, 50001855); got != welfareStack {
		t.Fatalf("1195 row 1 replay granted again: %d want %d", got, welfareStack)
	}
	reply = waveE1BReply(t, claim(d.VipFreeGiftActivityID, map[string]any{"activity_id": d.VipFreeGiftActivityID, "award_id": 2}, op()))
	if _, amount := waveE8AAwardItem(t, waveE8AAwards(t, reply["awards"]), 50006009); amount != 1 {
		t.Fatalf("1195 row 2 awards = %#v", reply["awards"])
	}
	details = detailsOf(d.VipFreeGiftActivityID)
	if waveE8I1BFlag(t, details, "is_awarded", 0) != 1 || waveE8I1BFlag(t, details, "is_awarded", 1) != 1 || waveE8I1BFlag(t, details, "is_awarded", 2) != 0 {
		t.Fatalf("1195 claimed flags = %#v", details["is_awarded"])
	}
	// Row 4 (VIP 9, gift 99002166) carries five skin fragments beside its
	// stacks, so the clear must credit the scalar once with the claim.
	exec(t, p, `UPDATE commerce_privilege_roots SET qualifying_charge=20000, vip_level=9, state_version=state_version+1, updated_at=clock_timestamp() WHERE player_id=$1`, int64(a.PlayerID))
	fragmentsBefore := waveE8I1BScalar(t, p, a.PlayerID, "skin_fragment")
	reply = waveE1BReply(t, claim(d.VipFreeGiftActivityID, map[string]any{"activity_id": d.VipFreeGiftActivityID, "award_id": 4}, op()))
	if _, amount := waveE8AAwardItem(t, waveE8AAwards(t, reply["awards"]), 50006011); amount != 1 {
		t.Fatalf("1195 row 4 awards = %#v", reply["awards"])
	}
	if got := waveE8I1BScalar(t, p, a.PlayerID, "skin_fragment"); got != fragmentsBefore+5 {
		t.Fatalf("1195 row 4 skin_fragment = %d, want %d", got, fragmentsBefore+5)
	}
	if resp := claim(d.VipFreeGiftActivityID, map[string]any{"activity_id": d.VipFreeGiftActivityID, "award_id": 4}, op()); resp.HTTPStatus != http.StatusOK {
		t.Fatalf("1195 row 4 replay status=%d body=%#v", resp.HTTPStatus, resp.Body)
	}
	if got := waveE8I1BScalar(t, p, a.PlayerID, "skin_fragment"); got != fragmentsBefore+5 {
		t.Fatalf("1195 row 4 replay granted fragments again: %d want %d", got, fragmentsBefore+5)
	}

	// End 1174 and prove the exact operation still replays its frozen reply,
	// then a fresh claim of the same row replays the stored entitlement without
	// running the lifecycle gate or granting again.
	ended := time.Now().UTC().Add(-time.Minute)
	exec(t, p, `UPDATE event_occurrences SET ends_at=$1, claim_until=$1 WHERE activity_id=$2 AND logical_server_id=$3`, ended, d.KatySouvenirActivityID, int64(a.LogicalServerID))
	stackBeforeReplay := waveE8AStackQuantity(t, p, a.PlayerID, 50001016)
	replay := claim(d.KatySouvenirActivityID, map[string]any{"activity_id": d.KatySouvenirActivityID, "award_id": 1}, firstOp)
	if replay.HTTPStatus != http.StatusOK || !reflect.DeepEqual(replay.Body, firstBody) {
		t.Fatalf("1174 post-end receipt replay status=%d body=%#v first=%#v", replay.HTTPStatus, replay.Body, firstBody)
	}
	postEnd := claim(d.KatySouvenirActivityID, map[string]any{"activity_id": d.KatySouvenirActivityID, "award_id": 1}, op())
	if postEnd.HTTPStatus != http.StatusOK {
		t.Fatalf("1174 post-end entitlement replay status=%d body=%#v", postEnd.HTTPStatus, postEnd.Body)
	}
	if got := waveE8AStackQuantity(t, p, a.PlayerID, 50001016); got != stackBeforeReplay {
		t.Fatalf("1174 post-end replay granted again: %d want %d", got, stackBeforeReplay)
	}
}
