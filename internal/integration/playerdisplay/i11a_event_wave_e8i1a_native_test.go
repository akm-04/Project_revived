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
	"gxb.local/backend/v2/internal/adapters/postgres/commerceprivilegestore"
	"gxb.local/backend/v2/internal/adapters/postgres/contentstore"
	"gxb.local/backend/v2/internal/adapters/postgres/eventstore"
	"gxb.local/backend/v2/internal/adapters/postgres/i4store"
	"gxb.local/backend/v2/internal/adapters/postgres/i5store"
	"gxb.local/backend/v2/internal/adapters/stockruntime"
	"gxb.local/backend/v2/internal/application/activitydirectory"
	apphero "gxb.local/backend/v2/internal/application/characterhero"
	cp "gxb.local/backend/v2/internal/application/commerceprivilege"
	appevents "gxb.local/backend/v2/internal/application/events"
	appeventswavee8i1a "gxb.local/backend/v2/internal/application/events/wavee8i1a"
	appi5 "gxb.local/backend/v2/internal/application/i5"
	"gxb.local/backend/v2/internal/application/operator"
	"gxb.local/backend/v2/internal/content/registry"
	d "gxb.local/backend/v2/internal/domain/events/wavee8i1a"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/domain/modes"
	"gxb.local/backend/v2/internal/foundation/ids"
	"gxb.local/backend/v2/internal/foundation/tx"
	heroproj "gxb.local/backend/v2/internal/projection/hero"
	"gxb.local/backend/v2/internal/protocol/httpedge"
)

type waveE8I1AFixture struct {
	modules  appevents.Modules
	activity stockruntime.ActivityDispatcher
	reward   stockruntime.ActivityRewardDispatcher
	rebate   appeventswavee8i1a.Child
}

// waveE8I1AServices builds the production constructors of the six windows:
// the shared claim ledger, the commerceprivilege charge ledger, the i5 spend
// ledger, the prior-occurrence reader and the pinned gift expansion.
func waveE8I1AServices(t *testing.T, p *pg.Pool) waveE8I1AFixture {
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
	choiceGrant := appevents.ChoiceGrant{HeroContent: content, Heroes: heroSvc, Fragments: content, Grants: i5svc,
		HeroWire: heroproj.StockAwardHero, Exchange: i5svc}
	privilege := privilegeProvider(p)

	ids := appeventswavee8i1a.ActivityIDs()
	list := make([]appevents.Module, 0, len(ids))
	var rebate appeventswavee8i1a.Child
	for _, activityID := range ids {
		child := appeventswavee8i1a.Child{
			ActivityID:   activityID,
			Entitlements: appevents.Entitlements{Claims: eventstore.Store{}, Grant: choiceGrant},
			Claims:       eventstore.Store{}, Charges: commerceprivilegestore.Store{},
			ServerPlayers: commerceprivilegestore.Store{}, Privileges: privilege,
			Spends: values, Occurrences: eventstore.Store{}, Gifts: eventstore.ContentGifts{},
		}
		list = append(list, appeventswavee8i1a.Module(child))
		if activityID == d.GoddessBlessingActivityID {
			rebate = child
		}
	}
	modules, err := appevents.NewModules(list...)
	if err != nil {
		t.Fatal(err)
	}
	claims := extensionClaims(t, p, modules)
	registrations := appevents.ActivityRegistrations(eventstore.Store{}, p, nil, modules, ids)
	registry, err := activitydirectory.NewRegistry(registrations, nil)
	if err != nil {
		t.Fatal(err)
	}
	runtime := activitydirectory.Runtime{Directory: activitydirectory.Directory{Registry: registry}, Time: pg.AuthoritativeTime{Queryer: p}}
	return waveE8I1AFixture{
		modules:  modules,
		activity: stockruntime.ActivityDispatcher{Service: runtime, Reads: runner, Levels: i4store.PlayerDirectoryReader{}},
		reward:   stockruntime.ActivityRewardDispatcher{Service: claims},
		rebate:   rebate,
	}
}

func (f waveE8I1AFixture) forActor(a identity.ActorContext) waveE8I1AFixture {
	f.activity.Authority = playtestAuthority{a}
	f.reward.Authority = playtestAuthority{a}
	return f
}

func waveE8I1ADetails(t *testing.T, activity stockruntime.ActivityDispatcher, a identity.ActorContext, activityID int64) map[string]any {
	t.Helper()
	body := waveE1BReply(t, activity.Dispatch(ctx, playtestRequestOp(a, 234, map[string]any{"activity_id": activityID}, op())))
	if got := waveE8BNumber(t, body["table_id"]); got != activityID {
		t.Fatalf("MID 234 table_id = %d, want %d", got, activityID)
	}
	details, ok := body["details"].(map[string]any)
	if !ok {
		t.Fatalf("MID 234(%d) missing details: %#v", activityID, body)
	}
	return details
}

// waveE8I1AChargeRow writes one paid row directly; the actor's own charge goes
// through the commerce charge tap, the other server players exist only to make
// event 1024's player_num and 1130's prior 1129 server charge real.
func waveE8I1AChargeRow(t *testing.T, p *pg.Pool, server identity.LogicalServerID, player identity.PlayerID, at time.Time, diamonds int64) {
	t.Helper()
	exec(t, p, "INSERT INTO commerce_charge_events(event_id,player_id,logical_server_id,charge_id,qualifying_diamonds,at,operation_id)VALUES(gen_random_uuid(),$1,$2,80001002,$3,$4,gen_random_uuid())", int64(player), int64(server), diamonds, at.UTC())
}

// waveE8I1AExtraPlayers births count bare players on the server so the
// distinct-player counts of 1024 and the prior 1129 run can reach their rows.
func waveE8I1AExtraPlayers(t *testing.T, p *pg.Pool, server identity.LogicalServerID, count int) []identity.PlayerID {
	t.Helper()
	players := make([]identity.PlayerID, 0, count)
	for index := 0; index < count; index++ {
		account := uuid()
		var playerID int64
		transaction, err := p.Begin(ctx, tx.Options{Isolation: tx.ReadCommitted})
		if err != nil {
			t.Fatal(err)
		}
		defer transaction.Rollback(ctx)
		if err := transaction.QueryRow(ctx, "UPDATE logical_servers SET next_player_id=next_player_id+1 WHERE logical_server_id=$1 RETURNING next_player_id-1", int64(server)).Scan(&playerID); err != nil {
			t.Fatal(err)
		}
		if _, err := transaction.Exec(ctx, "INSERT INTO accounts(account_id,account_uid,status,created_at)VALUES($1,$2,'ACTIVE',clock_timestamp())", account.String(), account.String()); err != nil {
			t.Fatal(err)
		}
		if _, err := transaction.Exec(ctx, "INSERT INTO players(player_id,account_id,logical_server_id,created_at,bootstrap_profile_version)VALUES($1,$2,$3,clock_timestamp(),'t0076-e8i1a-native')", playerID, account.String(), int64(server)); err != nil {
			t.Fatal(err)
		}
		if err := transaction.Commit(ctx); err != nil {
			t.Fatal(err)
		}
		players = append(players, identity.PlayerID(playerID))
	}
	return players
}

func waveE8I1ACrystals(t *testing.T, p *pg.Pool, player identity.PlayerID) int64 {
	t.Helper()
	var amount int64
	if err := p.Raw().QueryRow(ctx, "SELECT amount FROM player_currency_balances WHERE player_id=$1 AND resource_key='crystal'", int64(player)).Scan(&amount); err != nil {
		t.Fatalf("crystal balance: %v", err)
	}
	return amount
}

// waveE8I1APrior1129 deploys an unowned DISPLAY 1129 definition and schedules
// the run whose server charge prices 1130's server discount.
func waveE8I1APrior1129(t *testing.T, p *pg.Pool, modules appevents.Modules, start time.Time) {
	t.Helper()
	body := json.RawMessage(`{"activity_id":1129,"revision":1,"archetype":"DISPLAY","client_requirements":{"min_code_version":"1.631.0"},"default_days":3}`)
	key, err := ids.NewUUID()
	if err != nil {
		t.Fatal(err)
	}
	command, err := operator.NewCommand("events.definition.deploy", operator.Envelope{Principal: "root", Role: operator.RoleRoot, Scope: "global", Reason: "T0076-E8I1A prior 1129", SemanticKey: key.String()}, body)
	if err != nil {
		t.Fatal(err)
	}
	outcome, err := extensionBus(t, p, modules).Execute(ctx, command)
	if err != nil || outcome.State != operator.StateApplied {
		t.Fatalf("deploy 1129: %v %s %s", err, outcome.State, outcome.Result)
	}
	payload, _ := json.Marshal(map[string]any{
		"activity_id": 1129, "logical_server_ids": []int64{1},
		"duration": "24h", "start": start.Format(time.RFC3339),
	})
	key, _ = ids.NewUUID()
	command, err = operator.NewCommand("events.schedule", operator.Envelope{Principal: "root", Role: operator.RoleRoot, Scope: "global", Reason: "T0076-E8I1A prior 1129", SemanticKey: key.String()}, payload)
	if err != nil {
		t.Fatal(err)
	}
	outcome, err = extensionBus(t, p, modules).Execute(ctx, command)
	if err != nil || outcome.State != operator.StateApplied {
		t.Fatalf("schedule 1129: %v %s %s", err, outcome.State, outcome.Result)
	}
}

// waveE8I1AActivate makes the freshly installed builtin catalogue the active
// revision: the deploy pin resolves the event gifts against active content, and
// this worktree's bundle is newer than the template the shared cluster built.
func waveE8I1AActivate(t *testing.T, p *pg.Pool) string {
	t.Helper()
	bundle, err := registry.LoadBuiltinBundle()
	if err != nil {
		t.Fatal(err)
	}
	current, found, err := (contentstore.Store{}).ReadActivation(ctx, p)
	if err != nil {
		t.Fatal(err)
	}
	if found && current.RevisionID == bundle.RevisionID() {
		return bundle.RevisionID()
	}
	service := registry.Service{Runner: tx.Runner{DB: p}, Repo: contentstore.Store{}, Fresh: p, Providers: registry.DefaultProviderSet()}
	if _, err := service.ActivateBuiltin(ctx, op(), bundle, current, "T0076-E8I1A native"); err != nil {
		t.Fatalf("activate builtin %s: %v", bundle.RevisionID(), err)
	}
	return bundle.RevisionID()
}

// TestEventWaveE8I1ANative deploys and schedules the six shipped definitions
// through the operator commands production uses, then proves each window's
// MID 234 details, its MID 231 claim (or its absence) and the exact replay.
func TestEventWaveE8I1ANative(t *testing.T) {
	p := pool(t)
	revision := installed(t, p)
	if active := waveE8I1AActivate(t, p); active != revision {
		t.Fatalf("active revision %s, installed %s", active, revision)
	}
	waveIDs := appeventswavee8i1a.ActivityIDs()
	for _, activityID := range append(append([]int64{}, waveIDs...), 1129) {
		extensionReset(t, p, activityID)
	}
	a := bornActor(t, p)
	server := a.LogicalServerID
	exec(t, p, "DELETE FROM commerce_charge_events WHERE logical_server_id=$1", int64(server))
	exec(t, p, "DELETE FROM player_spend_events WHERE player_id=$1", int64(a.PlayerID))
	exec(t, p, "UPDATE player_currency_balances SET amount=9000, updated_at=clock_timestamp() WHERE player_id=$1 AND resource_key='crystal'", int64(a.PlayerID))
	f := waveE8I1AServices(t, p).forActor(a)

	start := modes.DayBegins(modes.Day(time.Now().UTC()))
	for _, spec := range []struct {
		activityID int64
		duration   string
	}{
		{d.ServerChargeActivityID, "7d"},
		{d.HeroSellingActivityID, "7d"},
		{d.SkinChargeActivityID, "96h"},
		{d.SkinDiscountActivityID, "3d"},
		{d.MoegirlsGiftActivityID, "permanent"},
		{d.GoddessBlessingActivityID, "1d"},
	} {
		waveE8D1DeployAndSchedule(t, p, f.modules, spec.activityID, spec.duration, start)
	}
	waveE8I1APrior1129(t, p, f.modules, start.Add(-10*24*time.Hour))

	chargeAt := start.Add(-9*24*time.Hour - 12*time.Hour)
	extras := waveE8I1AExtraPlayers(t, p, server, 9)
	for _, player := range append(append([]identity.PlayerID{}, extras...), a.PlayerID) {
		waveE8I1AChargeRow(t, p, server, player, chargeAt, 10000)
	}

	claim := func(activityID, awardID int64) httpedge.Response {
		t.Helper()
		return f.reward.Dispatch(ctx, playtestRequestOp(a, 231, map[string]any{"activity_id": activityID, "award_id": awardID}, op()))
	}

	// Fresh details: no charge, no award, no claim.
	details := waveE8I1ADetails(t, f.activity, a, d.ServerChargeActivityID)
	if waveE8BNumber(t, details["player_num"]) != 0 || waveE8BNumber(t, details["is_charged"]) != 0 ||
		details["is_awards"] != "0|0|0|0|0|0|0|0|0|0|0|0|0|0|0|0" {
		t.Fatalf("1024 fresh details = %#v", details)
	}
	details = waveE8I1ADetails(t, f.activity, a, d.HeroSellingActivityID)
	if waveE8BNumber(t, details["day_count"]) != 1 || waveE8BNumber(t, details["charge_count"]) != 0 ||
		waveE8BNumber(t, details["award_count"]) != 0 || details["is_awards"] != "0|0|0|0|0|0|0" {
		t.Fatalf("1040 fresh details = %#v", details)
	}
	if rows, ok := details["ids"].([]any); !ok || len(rows) != 0 {
		t.Fatalf("1040 fresh ids = %#v", details["ids"])
	}
	details = waveE8I1ADetails(t, f.activity, a, d.SkinChargeActivityID)
	if waveE8BNumber(t, details["charge"]) != 0 || waveE8BNumber(t, details["is_awarded"]) != 0 {
		t.Fatalf("1108 fresh details = %#v", details)
	}
	details = waveE8I1ADetails(t, f.activity, a, d.SkinDiscountActivityID)
	discounts, ok := details["discounts"].([]any)
	if !ok || len(discounts) != 2 || fmt.Sprint(discounts[0]) != "1" || fmt.Sprint(discounts[1]) != "0.7" {
		t.Fatalf("1130 fresh discounts = %#v", details["discounts"])
	}
	if waveE8BNumber(t, details["charge"]) != 0 || waveE8BNumber(t, details["is_awarded"]) != 0 {
		t.Fatalf("1130 fresh details = %#v", details)
	}
	details = waveE8I1ADetails(t, f.activity, a, d.MoegirlsGiftActivityID)
	if cells, ok := details["is_awarded"].([]any); !ok || len(cells) != 3 {
		t.Fatalf("1133 fresh is_awarded = %#v", details["is_awarded"])
	}
	details = waveE8I1ADetails(t, f.activity, a, d.GoddessBlessingActivityID)
	base, ok := details["base_info"].(map[string]any)
	if !ok || waveE8BNumber(t, base["charge_count"]) != 0 || waveE8BNumber(t, base["return_count"]) != 0 || waveE8BNumber(t, base["rebate_rate"]) != 10000 {
		t.Fatalf("1143 fresh base_info = %#v", details["base_info"])
	}
	// 1024, 1108 and 1130 need a recharge first; 1133 is a crystal purchase, so
	// only its catalogue is idle before any charge.
	for _, activityID := range []int64{d.ServerChargeActivityID, d.SkinChargeActivityID, d.SkinDiscountActivityID} {
		if response := claim(activityID, 1); response.HTTPStatus != http.StatusConflict {
			t.Fatalf("%d fresh claim status = %d %#v", activityID, response.HTTPStatus, response.Body)
		}
	}
	for _, activityID := range []int64{d.HeroSellingActivityID, d.GoddessBlessingActivityID} {
		if response := claim(activityID, 1); response.HTTPStatus == http.StatusOK {
			t.Fatalf("%d has no MID 231 arm: %#v", activityID, response.Body)
		}
	}

	// One 10000-diamond tap charges the actor in the event day and lifts VIP
	// above the 1024 VIP-3 tab; 1143's hook grants the same 10000 back.
	charge := chargeService(p)
	charge.Rebate = f.rebate
	if _, err := charge.Tap(ctx, a, cp.TapRequest{ChargeID: 80001002, IntentID: uuid().String()}, opPinned(revision)); err != nil {
		t.Fatal("rebate tap", err)
	}
	var rebateGranted int64
	if err := p.Raw().QueryRow(ctx, "SELECT COALESCE((award_body->>'granted')::bigint,0) FROM player_event_claims WHERE player_id=$1 AND occurrence_id=(SELECT MAX(id) FROM event_occurrences WHERE activity_id=$2) AND tier=$3 AND period=$4",
		int64(a.PlayerID), d.GoddessBlessingActivityID, d.GoddessRebateRowID, appevents.PermanentPeriod()).Scan(&rebateGranted); err != nil {
		t.Fatal("1143 rebate row", err)
	}
	if rebateGranted != 10000 {
		t.Fatalf("1143 rebate granted = %d, want 10000", rebateGranted)
	}
	now := time.Now().UTC()
	for _, player := range extras {
		waveE8I1AChargeRow(t, p, server, player, now, 10000)
	}

	details = waveE8I1ADetails(t, f.activity, a, d.ServerChargeActivityID)
	if waveE8BNumber(t, details["player_num"]) != 10 || waveE8BNumber(t, details["is_charged"]) != 1 {
		t.Fatalf("1024 charged details = %#v", details)
	}
	if details = waveE8I1ADetails(t, f.activity, a, d.HeroSellingActivityID); waveE8BNumber(t, details["charge_count"]) != 10000 {
		t.Fatalf("1040 event-day charge = %#v", details)
	}
	if details = waveE8I1ADetails(t, f.activity, a, d.SkinChargeActivityID); waveE8BNumber(t, details["charge"]) != 10000 {
		t.Fatalf("1108 lifetime charge = %#v", details)
	}
	details = waveE8I1ADetails(t, f.activity, a, d.SkinDiscountActivityID)
	if waveE8BNumber(t, details["charge"]) != 10000 {
		t.Fatalf("1130 lifetime charge = %#v", details)
	}
	details = waveE8I1ADetails(t, f.activity, a, d.GoddessBlessingActivityID)
	base, _ = details["base_info"].(map[string]any)
	if waveE8BNumber(t, base["charge_count"]) != 10000 || waveE8BNumber(t, base["return_count"]) != 10000 || waveE8BNumber(t, base["rebate_rate"]) != 10000 {
		t.Fatalf("1143 charged base_info = %#v", base)
	}

	// 1040 awards are MID 1051's: one pack item 50001342, gift 90001077.
	i911bStack(t, p, a, 50001342, 1)
	heroSell := stockruntime.Decorated{Next: stockruntime.HeroSellAwardDispatcher{Authority: playtestAuthority{a}, Service: itemsEnergyComposition(p, p, a).Service}}
	response := heroSell.Dispatch(ctx, i911bRequest(a, 1051, map[string]any{"gift_id": int64(90001077)}, opPinned(revision)))
	if response.HTTPStatus != http.StatusOK {
		t.Fatalf("1051 status %d body %#v", response.HTTPStatus, response.Body)
	}
	details = waveE8I1ADetails(t, f.activity, a, d.HeroSellingActivityID)
	if waveE8BNumber(t, details["award_count"]) != 1 || details["is_awards"] != "1|0|0|0|0|0|0" {
		t.Fatalf("1040 after award = %#v", details)
	}

	// 1024 row 1 (10 players) and row 9 (10 players, VIP 3).
	before := waveE8AStackQuantity(t, p, a.PlayerID, 50001002)
	first1024 := claim(d.ServerChargeActivityID, 1)
	body := waveE1BReply(t, first1024)
	awards := waveE8AAwards(t, body["awards"])
	for item, amount := range map[int64]int64{50001002: 10, 50001538: 1, 50001012: 2, 50001014: 1} {
		if _, got := waveE8AAwardItem(t, awards, item); got != amount {
			t.Fatalf("1024 row 1 award %d = x%d, want x%d", item, got, amount)
		}
	}
	if got := waveE8AStackQuantity(t, p, a.PlayerID, 50001002); got != before+10 {
		t.Fatalf("1024 row 1 granted 50001002 = %d, want %d", got, before+10)
	}
	replay := claim(d.ServerChargeActivityID, 1)
	if replay.HTTPStatus != http.StatusOK || !reflect.DeepEqual(replay.Body, first1024.Body) {
		t.Fatalf("1024 replay status=%d body=%#v", replay.HTTPStatus, replay.Body)
	}
	if response := claim(d.ServerChargeActivityID, 9); response.HTTPStatus != http.StatusOK {
		t.Fatalf("1024 VIP row 9 status=%d body=%#v", response.HTTPStatus, response.Body)
	}
	details = waveE8I1ADetails(t, f.activity, a, d.ServerChargeActivityID)
	if details["is_awards"] != "1|0|0|0|0|0|0|0|1|0|0|0|0|0|0|0" {
		t.Fatalf("1024 after claims is_awards = %v", details["is_awards"])
	}

	// 1108 gift 90005008 is the skin 50001761 plus hero item 10001148.
	response = claim(d.SkinChargeActivityID, 1)
	body = waveE1BReply(t, response)
	awards = waveE8AAwards(t, body["awards"])
	if _, amount := waveE8AAwardItem(t, awards, 50001761); amount != 1 {
		t.Fatalf("1108 award 50001761 = x%d", amount)
	}
	if details = waveE8I1ADetails(t, f.activity, a, d.SkinChargeActivityID); waveE8BNumber(t, details["is_awarded"]) != 1 {
		t.Fatalf("1108 after claim = %#v", details)
	}
	skinBefore := waveE8AStackQuantity(t, p, a.PlayerID, 50001761)
	duplicate := claim(d.SkinChargeActivityID, 1)
	if duplicate.HTTPStatus != http.StatusOK || !reflect.DeepEqual(duplicate.Body, body) {
		t.Fatalf("1108 duplicate status=%d body=%#v", duplicate.HTTPStatus, duplicate.Body)
	}
	if got := waveE8AStackQuantity(t, p, a.PlayerID, 50001761); got != skinBefore {
		t.Fatalf("1108 duplicate granted again: %d", got)
	}

	// 1130 prices the 3888 skin at the 0.7 server discount of the prior 1129
	// run (100000 server diamonds): need 2722, the player charged 10000.
	response = claim(d.SkinDiscountActivityID, 1)
	body = waveE1BReply(t, response)
	awards = waveE8AAwards(t, body["awards"])
	if _, amount := waveE8AAwardItem(t, awards, 50001643); amount != 1 {
		t.Fatalf("1130 award 50001643 = x%d", amount)
	}
	if details = waveE8I1ADetails(t, f.activity, a, d.SkinDiscountActivityID); waveE8BNumber(t, details["is_awarded"]) != 1 {
		t.Fatalf("1130 after claim = %#v", details)
	}

	// 1133 buys gift 1 for 2500 crystals, answers its stored awards on a
	// repeat and debits again only for another gift row.
	crystals := waveE8I1ACrystals(t, p, a.PlayerID)
	purchase := claim(d.MoegirlsGiftActivityID, 1)
	body = waveE1BReply(t, purchase)
	awards = waveE8AAwards(t, body["awards"])
	for item, amount := range map[int64]int64{50001002: 60, 50001010: 50} {
		if _, got := waveE8AAwardItem(t, awards, item); got != amount {
			t.Fatalf("1133 gift 1 award %d = x%d, want x%d", item, got, amount)
		}
	}
	if got := waveE8I1ACrystals(t, p, a.PlayerID); got != crystals-2500 {
		t.Fatalf("1133 crystal debit = %d, want %d", got, crystals-2500)
	}
	replay = claim(d.MoegirlsGiftActivityID, 1)
	if replay.HTTPStatus != http.StatusOK || !reflect.DeepEqual(replay.Body, purchase.Body) {
		t.Fatalf("1133 replay status=%d body=%#v", replay.HTTPStatus, replay.Body)
	}
	if got := waveE8I1ACrystals(t, p, a.PlayerID); got != crystals-2500 {
		t.Fatalf("1133 replay debited again: %d", got)
	}
	duplicate = claim(d.MoegirlsGiftActivityID, 1)
	if duplicate.HTTPStatus != http.StatusOK || !reflect.DeepEqual(duplicate.Body, purchase.Body) {
		t.Fatalf("1133 duplicate status=%d body=%#v", duplicate.HTTPStatus, duplicate.Body)
	}
	if got := waveE8I1ACrystals(t, p, a.PlayerID); got != crystals-2500 {
		t.Fatalf("1133 duplicate debited again: %d", got)
	}
	second := claim(d.MoegirlsGiftActivityID, 2)
	waveE1BReply(t, second)
	if got := waveE8I1ACrystals(t, p, a.PlayerID); got != crystals-5000 {
		t.Fatalf("1133 second gift crystal debit = %d, want %d", got, crystals-5000)
	}
	details = waveE8I1ADetails(t, f.activity, a, d.MoegirlsGiftActivityID)
	if cells, ok := details["is_awarded"].([]any); !ok || len(cells) != 3 || waveE8BNumber(t, cells[0]) != 1 || waveE8BNumber(t, cells[1]) != 1 || waveE8BNumber(t, cells[2]) != 0 {
		t.Fatalf("1133 after claims = %#v", details["is_awarded"])
	}
}
