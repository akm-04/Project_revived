//go:build postgres

package playerdisplay_test

import (
	"encoding/json"
	"fmt"
	"net/http"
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
	appeventswavee8g2 "gxb.local/backend/v2/internal/application/events/wavee8g2"
	appgen "gxb.local/backend/v2/internal/application/generation"
	appi5 "gxb.local/backend/v2/internal/application/i5"
	"gxb.local/backend/v2/internal/application/operator"
	eventscontent "gxb.local/backend/v2/internal/content/events"
	domainevents "gxb.local/backend/v2/internal/domain/events"
	d "gxb.local/backend/v2/internal/domain/events/wavee8g2"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/domain/objective"
	"gxb.local/backend/v2/internal/foundation/clock"
	"gxb.local/backend/v2/internal/foundation/ids"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/tx"
	heroproj "gxb.local/backend/v2/internal/projection/hero"
	"gxb.local/backend/v2/internal/protocol/httpedge"
)

type waveE8G2Fixture struct {
	modules  appevents.Modules
	activity stockruntime.ActivityDispatcher
	reward   stockruntime.ActivityRewardDispatcher
}

func waveE8G2Services(t *testing.T, p *pg.Pool) waveE8G2Fixture {
	t.Helper()
	content := contentstore.Store{Queryer: p}
	values := i5store.Store{Queryer: p}
	heroDB := characterstore.Store{Queryer: p}
	i5svc := compositeI5(p)
	heroSvc := apphero.Service{AcquisitionStore: heroDB, Acquisition: content,
		CollectionAdmission: apphero.CatalogCollectionAdmission{Content: content},
		FreshFacets:         characterbirth.FreshHeroFacets(), Content: content, Progression: content,
		ProgressionStore: heroDB, Economy: appi5.HeroProgressionDebiter{Store: values, Content: content}}
	choiceGrant := appevents.ChoiceGrant{HeroContent: content, Heroes: heroSvc, Fragments: content, Grants: i5svc,
		HeroWire: heroproj.StockAwardHero}
	modules, err := appevents.NewModules(appeventswavee8g2.Module(appeventswavee8g2.Child{
		ActivityID: d.ActivityID, Claims: eventstore.Store{}, Gifts: eventstore.ContentGifts{},
		Facts: eventstore.Store{}, Spends: values, Gains: values, Content: content,
		Rewards:      eventstore.ContentCatalogue{},
		Entitlements: appevents.Entitlements{Claims: eventstore.Store{}, Grant: choiceGrant},
	}))
	if err != nil {
		t.Fatal(err)
	}
	mutations := appevents.MutationRunner{
		Timed:  appgen.TimedRunner{Binder: appgen.Binder{Time: pg.AuthoritativeTime{Queryer: p}}, Runner: tx.Runner{DB: p}},
		Events: eventstore.Store{}, Fence: values, Players: i4store.PlayerRootLocker{},
		Receipts: kernelstore.Store{}, ReceiptRead: kernelstore.Reader{Queryer: p}, Modules: modules,
	}
	claims, err := appevents.NewClaimService(appevents.ClaimService{
		Runner: tx.Runner{DB: p}, Store: eventstore.Store{}, Fence: values, Players: i4store.PlayerRootLocker{},
		Levels: i4store.PlayerDirectoryReader{}, Content: content,
		Modules: modules, Mutations: mutations, ChoiceGrant: choiceGrant,
	})
	if err != nil {
		t.Fatal(err)
	}
	registrations := appevents.ActivityRegistrations(eventstore.Store{}, p, nil, modules, []int64{d.ActivityID})
	registry, err := activitydirectory.NewRegistry(registrations, nil)
	if err != nil {
		t.Fatal(err)
	}
	runtime := activitydirectory.Runtime{Directory: activitydirectory.Directory{Registry: registry}, Time: pg.AuthoritativeTime{Queryer: p}}
	return waveE8G2Fixture{
		modules:  modules,
		activity: stockruntime.ActivityDispatcher{Service: runtime, Reads: tx.Runner{DB: p}, Levels: i4store.PlayerDirectoryReader{}},
		reward:   stockruntime.ActivityRewardDispatcher{Service: claims},
	}
}

func (f waveE8G2Fixture) forActor(a identity.ActorContext) waveE8G2Fixture {
	f.activity.Authority = playtestAuthority{a}
	f.reward.Authority = playtestAuthority{a}
	return f
}

func waveE8G2Details(t *testing.T, f waveE8G2Fixture, a identity.ActorContext) (map[string]any, []map[string]any, map[string]any) {
	t.Helper()
	body := waveE1BReply(t, f.activity.Dispatch(ctx, playtestRequestOp(a, 234, map[string]any{"activity_id": d.ActivityID}, op())))
	details, _ := body["details"].(map[string]any)
	if details == nil {
		t.Fatalf("MID 234 missing details: %#v", body)
	}
	raw, _ := details["mission_list"].([]any)
	list := make([]map[string]any, 0, len(raw))
	for _, cell := range raw {
		entry, ok := cell.(map[string]any)
		if !ok {
			t.Fatalf("mission_list entry = %#v", cell)
		}
		list = append(list, entry)
	}
	base, _ := details["base_info"].(map[string]any)
	if base == nil {
		t.Fatalf("details carry no base_info: %#v", details)
	}
	return details, list, base
}

func waveE8G2Fact(t *testing.T, p *pg.Pool, a identity.ActorContext, kind, domain string, amount int64, at time.Time) {
	t.Helper()
	exec(t, p, `INSERT INTO event_player_facts(player_id,fact_key,kind,source_domain,source_business_key,delta,value,occurred_at) VALUES($1,$2,$3,$4,$5,$6,$7,$8)`,
		int64(a.PlayerID), "wavee8g2-"+uuid().String(), kind, domain, "wavee8g2-native", amount, amount, at.UTC())
}

func waveE8G2Spend(t *testing.T, p *pg.Pool, a identity.ActorContext, resource string, amount int64, at time.Time, version int64) {
	t.Helper()
	exec(t, p, `INSERT INTO player_spend_events(player_id,resource,at,amount,state_version) VALUES($1,$2,$3,$4,$5)`,
		int64(a.PlayerID), resource, at.UTC(), amount, version)
}

func waveE8G2Gain(t *testing.T, p *pg.Pool, a identity.ActorContext, resource string, amount int64, at time.Time, version int64) {
	t.Helper()
	exec(t, p, `INSERT INTO player_gain_events(player_id,resource,at,amount,state_version) VALUES($1,$2,$3,$4,$5)`,
		int64(a.PlayerID), resource, at.UTC(), amount, version)
}

// TestEventWaveE8G2Native deploys and schedules 1179 through the operator
// commands production uses, proves all nine cumulative producers feed the MID
// 234 details, claims the 24 missions in order through MID 231, grants the
// selected final skin, replays the first operation exactly and answers a
// post-end replay from the stored entitlement.
func TestEventWaveE8G2Native(t *testing.T) {
	p := pool(t)
	revision := installed(t, p)
	extensionReset(t, p, d.ActivityID)
	a := bornActor(t, p)
	f := waveE8G2Services(t, p).forActor(a)

	hooks, err := appevents.NewHookRegistry()
	if err != nil {
		t.Fatal(err)
	}
	commands := appevents.Commands{
		Store: eventstore.Store{}, Coverage: eventsCoverage{}, Gifts: eventstore.ContentGifts{},
		Catalogue: eventstore.ContentCatalogue{}, Hooks: hooks, DisplayUnsafe: appevents.DisplayUnsafeActivities{},
		Content: contentstore.Store{Queryer: p}, Modules: f.modules,
	}
	bus := operator.Bus{Runner: tx.Runner{DB: p}, Clock: clock.System{}, Store: operatorstore.Store{}, Handlers: commands.Handlers()}
	files, err := eventscontent.Definitions()
	if err != nil {
		t.Fatal(err)
	}
	var body json.RawMessage
	var days int64
	for _, file := range files {
		definition, err := domainevents.ParseDefinition(file.Body)
		if err != nil {
			t.Fatalf("%s: %v", file.Name, err)
		}
		if definition.ActivityID == d.ActivityID {
			body = json.RawMessage(file.Body)
			days = definition.DefaultDays
		}
	}
	if len(body) == 0 {
		t.Fatal("no shipped definition 1179.json")
	}
	key, _ := ids.NewUUID()
	cmd, err := operator.NewCommand("events.definition.deploy", operator.Envelope{Principal: "root", Role: operator.RoleRoot, Scope: "global", Reason: "wave e8g2 native", SemanticKey: key.String()}, body)
	if err != nil {
		t.Fatal(err)
	}
	outcome, err := bus.Execute(ctx, cmd)
	if err != nil || outcome.State != operator.StateApplied {
		t.Fatalf("deploy: %v %s %s", err, outcome.State, outcome.Result)
	}
	start := time.Now().UTC().Add(-time.Hour).Format(time.RFC3339)
	payload, err := json.Marshal(map[string]any{"activity_id": d.ActivityID, "logical_server_ids": []int64{int64(a.LogicalServerID)},
		"duration": fmt.Sprintf("%dh", days*24), "start": start})
	if err != nil {
		t.Fatal(err)
	}
	skey, _ := ids.NewUUID()
	scmd, err := operator.NewCommand("events.schedule", operator.Envelope{Principal: "root", Role: operator.RoleRoot, Scope: "global", Reason: "wave e8g2 native", SemanticKey: skey.String()}, payload)
	if err != nil {
		t.Fatal(err)
	}
	soutcome, err := bus.Execute(ctx, scmd)
	if err != nil || soutcome.State != operator.StateApplied {
		t.Fatalf("schedule: %v %s %s", err, soutcome.State, soutcome.Result)
	}

	_, list, base := waveE8G2Details(t, f, a)
	if len(list) != 24 || waveE8BNumber(t, base["cur_mission"]) != 1 {
		t.Fatalf("initial details list=%d base=%#v", len(list), base)
	}
	for index, mission := range list {
		if waveE8BNumber(t, mission["count"]) != 0 || waveE8BNumber(t, mission["is_award"]) != 0 {
			t.Fatalf("initial mission %d = %#v", index+1, mission)
		}
	}

	moment := time.Now().UTC().Add(-30 * time.Minute)
	waveE8G2Spend(t, p, a, "temporal:energy", 900, moment, 1)
	waveE8G2Spend(t, p, a, "temporal:skill_point", 30, moment, 2)
	waveE8G2Spend(t, p, a, "scalar:crystal", 4500, moment, 3)
	waveE8G2Fact(t, p, a, objective.VoyageFinishedKind, "voyage", 2, moment)
	waveE8G2Fact(t, p, a, objective.PVPWinKind, "top-floor", 7, moment)
	waveE8G2Fact(t, p, a, "EQUIPMENT_ENCHANTED", "equipment", 20, moment)
	waveE8G2Fact(t, p, a, objective.ChampionStageClearKind, "champion", 10, moment)
	waveE8G2Fact(t, p, a, objective.IntimacyImprovedKind, "intimacy", 2, moment)
	pieces, err := (contentstore.Store{Queryer: p}).HeroPieceMappingsTx(ctx, p, revision)
	if err != nil || len(pieces) == 0 {
		t.Fatalf("hero piece mappings: %v %d", err, len(pieces))
	}
	waveE8G2Gain(t, p, a, appevents.ItemGainResource(pieces[0].ItemID), 300, moment, 1)

	_, list, base = waveE8G2Details(t, f, a)
	if waveE8BNumber(t, base["cur_mission"]) != 1 {
		t.Fatalf("cur_mission = %#v", base["cur_mission"])
	}
	want := []int64{100, 2, 3, 500, 30, 300, 20, 80, 10, 1, 500, 2, 1000, 700, 20, 120, 2500, 20, 200, 30, 7, 900, 300, 4500}
	for index, expected := range want {
		if got := waveE8BNumber(t, list[index]["count"]); got != expected {
			t.Fatalf("mission %d count = %d, want %d (%#v)", index+1, got, expected, list[index])
		}
	}

	claim := func(awardID int64, choice int64, at operation.Context) httpedge.Response {
		t.Helper()
		params := map[string]any{"activity_id": d.ActivityID, "award_id": awardID}
		if choice > 0 {
			params["sub_award_id"] = choice
		}
		return f.reward.Dispatch(ctx, playtestRequestOp(a, 231, params, at))
	}
	beforePSP := waveE8AStackQuantity(t, p, a.PlayerID, 50001011)
	firstOp := op()
	first := claim(1, 0, firstOp)
	firstBody := waveE1BReply(t, first)
	firstAwards := waveE8AAwards(t, firstBody["awards"])
	if _, amount := waveE8AAwardItem(t, firstAwards, 50001011); amount != 10 {
		t.Fatalf("mission 1 award = %#v", firstAwards)
	}
	if waveE8BNumber(t, firstBody["base_info"].(map[string]any)["cur_mission"]) != 2 {
		t.Fatalf("mission 1 base_info = %#v", firstBody["base_info"])
	}
	if got := waveE8AStackQuantity(t, p, a.PlayerID, 50001011); got != beforePSP+10 {
		t.Fatalf("mission 1 stack = %d, want %d", got, beforePSP+10)
	}
	for awardID := int64(2); awardID < d.TotalMissions; awardID++ {
		response := claim(awardID, 0, op())
		reply := waveE1BReply(t, response)
		if response.HTTPStatus != http.StatusOK || len(waveE8AAwards(t, reply["awards"])) == 0 {
			t.Fatalf("mission %d claim status=%d body=%#v", awardID, response.HTTPStatus, reply)
		}
		if got := waveE8BNumber(t, reply["base_info"].(map[string]any)["cur_mission"]); got != awardID+1 {
			t.Fatalf("mission %d cur_mission = %d, want %d", awardID, got, awardID+1)
		}
	}
	beforeSkin := waveE8AStackQuantity(t, p, a.PlayerID, 50005020)
	final := claim(d.TotalMissions, 2, op())
	finalBody := waveE1BReply(t, final)
	if final.HTTPStatus != http.StatusOK {
		t.Fatalf("final claim status=%d body=%#v", final.HTTPStatus, finalBody)
	}
	finalAwards := waveE8AAwards(t, finalBody["awards"])
	if _, amount := waveE8AAwardItem(t, finalAwards, 50005020); amount != 1 {
		t.Fatalf("final award = %#v", finalAwards)
	}
	if got := waveE8AStackQuantity(t, p, a.PlayerID, 50005020); got != beforeSkin+1 {
		t.Fatalf("final skin stack = %d, want %d", got, beforeSkin+1)
	}
	_, list, base = waveE8G2Details(t, f, a)
	if waveE8BNumber(t, base["cur_mission"]) != 24 {
		t.Fatalf("all claimed cur_mission = %#v", base["cur_mission"])
	}
	for index, mission := range list {
		if waveE8BNumber(t, mission["is_award"]) != 1 {
			t.Fatalf("mission %d is_award = %#v", index+1, mission)
		}
	}

	stackBeforeReplay := waveE8AStackQuantity(t, p, a.PlayerID, 50001011)
	replay := claim(1, 0, firstOp)
	if replay.HTTPStatus != http.StatusOK || !reflect.DeepEqual(replay.Body, first.Body) {
		t.Fatalf("exact replay status=%d body=%#v first=%#v", replay.HTTPStatus, replay.Body, first.Body)
	}
	if got := waveE8AStackQuantity(t, p, a.PlayerID, 50001011); got != stackBeforeReplay {
		t.Fatalf("exact replay granted again: %d want %d", got, stackBeforeReplay)
	}

	// End the occurrence, then prove the stored operation and entitlement still
	// answer without running a fresh lifecycle gate.
	ended := time.Now().UTC().Add(-time.Minute)
	exec(t, p, `UPDATE event_occurrences SET ends_at=$1, claim_until=$1 WHERE activity_id=$2 AND logical_server_id=$3`,
		ended, d.ActivityID, int64(a.LogicalServerID))
	postEnd := claim(1, 0, firstOp)
	if postEnd.HTTPStatus != http.StatusOK || !reflect.DeepEqual(postEnd.Body, first.Body) {
		t.Fatalf("post-end receipt replay status=%d body=%#v", postEnd.HTTPStatus, postEnd.Body)
	}
	freshDuplicate := claim(1, 0, op())
	if freshDuplicate.HTTPStatus != http.StatusOK {
		t.Fatalf("post-end entitlement replay status=%d", freshDuplicate.HTTPStatus)
	}
	if got := waveE8AStackQuantity(t, p, a.PlayerID, 50001011); got != stackBeforeReplay {
		t.Fatalf("post-end replay granted again: %d want %d", got, stackBeforeReplay)
	}
}
