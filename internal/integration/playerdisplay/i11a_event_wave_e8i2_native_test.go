//go:build postgres

package playerdisplay_test

import (
	"net/http"
	"reflect"
	"strconv"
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
	"gxb.local/backend/v2/internal/adapters/postgres/kernelstore"
	"gxb.local/backend/v2/internal/adapters/stockruntime"
	"gxb.local/backend/v2/internal/application/activitydirectory"
	apphero "gxb.local/backend/v2/internal/application/characterhero"
	appevents "gxb.local/backend/v2/internal/application/events"
	appwavee8i2 "gxb.local/backend/v2/internal/application/events/wavee8i2"
	appgeneration "gxb.local/backend/v2/internal/application/generation"
	appi5 "gxb.local/backend/v2/internal/application/i5"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/tx"
	heroproj "gxb.local/backend/v2/internal/projection/hero"
	"gxb.local/backend/v2/internal/protocol/httpedge"
)

type waveE8I2Fixture struct {
	modules   appevents.Modules
	activity  stockruntime.ActivityDispatcher
	reward    stockruntime.ActivityRewardDispatcher
	award1124 stockruntime.HotSpringAwardDispatcher
	award1231 stockruntime.HotSpringAwardDispatcher
	buyFund   stockruntime.BuyFundNewDispatcher
}

// waveE8I2Services builds the production constructors of the three windows and
// attaches one shared mutation runner, as the composition root does.
func waveE8I2Services(t *testing.T, p *pg.Pool, a identity.ActorContext) waveE8I2Fixture {
	t.Helper()
	content := contentstore.Store{Queryer: p}
	values := i5store.Store{Queryer: p}
	runner := tx.Runner{DB: p}
	receipts := kernelstore.Store{}
	privilege := privilegeProvider(p)
	i5svc := compositeI5(p)
	heroDB := characterstore.Store{Queryer: p}
	heroSvc := apphero.Service{AcquisitionStore: heroDB, Acquisition: content,
		CollectionAdmission: apphero.CatalogCollectionAdmission{Content: content},
		FreshFacets:         characterbirth.FreshHeroFacets(), Content: content, Progression: content,
		ProgressionStore: heroDB, Economy: appi5.HeroProgressionDebiter{Store: values, Content: content}}
	choiceGrant := appevents.ChoiceGrant{HeroContent: content, Heroes: heroSvc, Fragments: content, Grants: i5svc,
		HeroWire: heroproj.StockAwardHero, Exchange: i5svc}

	hotSpring := func(activityID int64) *appwavee8i2.HotSpring {
		return &appwavee8i2.HotSpring{
			ActivityID: activityID, Claims: eventstore.Store{}, Charges: commerceprivilegestore.Store{},
			Gifts:        eventstore.ContentGifts{},
			Entitlements: appevents.Entitlements{Claims: eventstore.Store{}, Grant: choiceGrant},
		}
	}
	hotSpring1124 := hotSpring(1124)
	hotSpring1231 := hotSpring(1231)
	fund := &appwavee8i2.Fund{
		Claims: eventstore.Store{}, Levels: i4store.PlayerDirectoryReader{}, Privileges: privilege,
		Costs:        appi5.MaterialCostDebiter{Store: values, Content: content},
		Entitlements: appevents.Entitlements{Claims: eventstore.Store{}, Grant: choiceGrant},
	}
	modules, err := appevents.NewModules(append(appevents.CoreModules(),
		appwavee8i2.HotSpringModule(hotSpring1124),
		appwavee8i2.HotSpringModule(hotSpring1231),
		appwavee8i2.FundModule(fund))...)
	if err != nil {
		t.Fatal(err)
	}
	mutations := appevents.MutationRunner{
		Timed:  appgeneration.TimedRunner{Binder: appgeneration.Binder{Time: pg.AuthoritativeTime{Queryer: p}}, Runner: runner},
		Events: eventstore.Store{}, Fence: values, Players: i4store.PlayerRootLocker{},
		Receipts: receipts, ReceiptRead: kernelstore.Reader{Queryer: p}, Modules: modules,
	}
	hotSpring1124.Mutations = &mutations
	hotSpring1231.Mutations = &mutations
	fund.Mutations = &mutations
	claims := extensionClaims(t, p, modules)
	registrations := appevents.ActivityRegistrations(eventstore.Store{}, p, nil, modules, []int64{1124, 1231, 1128})
	registry, err := activitydirectory.NewRegistry(registrations, nil)
	if err != nil {
		t.Fatal(err)
	}
	runtime := activitydirectory.Runtime{Directory: activitydirectory.Directory{Registry: registry}, Time: pg.AuthoritativeTime{Queryer: p}}
	return waveE8I2Fixture{
		modules:   modules,
		activity:  stockruntime.ActivityDispatcher{Authority: playtestAuthority{a}, Service: runtime, Reads: runner, Levels: i4store.PlayerDirectoryReader{}},
		reward:    stockruntime.ActivityRewardDispatcher{Authority: playtestAuthority{a}, Service: claims},
		award1124: stockruntime.HotSpringAwardDispatcher{Authority: playtestAuthority{a}, Service: hotSpring1124},
		award1231: stockruntime.HotSpringAwardDispatcher{Authority: playtestAuthority{a}, Service: hotSpring1231},
		buyFund:   stockruntime.BuyFundNewDispatcher{Authority: playtestAuthority{a}, Service: fund},
	}
}

func waveE8I2Details(t *testing.T, activity stockruntime.ActivityDispatcher, a identity.ActorContext, activityID int64) map[string]any {
	t.Helper()
	body := waveE1BReply(t, activity.Dispatch(ctx, playtestRequestOp(a, 234, map[string]any{"activity_id": activityID}, op())))
	details, ok := body["details"].(map[string]any)
	if !ok {
		t.Fatalf("MID 234(%d) missing details: %#v", activityID, body)
	}
	return details
}

func waveE8I2AwardCount(t *testing.T, body map[string]any) int {
	t.Helper()
	awards, ok := body["awards"]
	if !ok {
		t.Fatalf("reply has no awards: %#v", body)
	}
	switch list := awards.(type) {
	case []map[string]any:
		if len(list) == 0 {
			t.Fatalf("reply awards are empty: %#v", body)
		}
		return len(list)
	case []any:
		if len(list) == 0 {
			t.Fatalf("reply awards are empty: %#v", body)
		}
		return len(list)
	default:
		t.Fatalf("reply awards = %#v", awards)
		return 0
	}
}

func waveE8I2Flags(t *testing.T, value any) []int64 {
	t.Helper()
	switch list := value.(type) {
	case []int64:
		return append([]int64(nil), list...)
	case []any:
		out := make([]int64, len(list))
		for index, element := range list {
			out[index] = waveE8BNumber(t, element)
		}
		return out
	default:
		t.Fatalf("flags = %#v", value)
		return nil
	}
}

func waveE8I2SetCrystal(t *testing.T, p *pg.Pool, player identity.PlayerID, amount int64) {
	t.Helper()
	exec(t, p, "INSERT INTO player_currency_balances(player_id,resource_key,amount,state_version,updated_at)VALUES($1,'crystal',$2,1,clock_timestamp()) ON CONFLICT(player_id,resource_key)DO UPDATE SET amount=excluded.amount,state_version=player_currency_balances.state_version+1,updated_at=excluded.updated_at", int64(player), amount)
}

func waveE8I2Crystals(t *testing.T, p *pg.Pool, player identity.PlayerID) int64 {
	t.Helper()
	var amount int64
	if err := p.Raw().QueryRow(ctx, "SELECT amount FROM player_currency_balances WHERE player_id=$1 AND resource_key='crystal'", int64(player)).Scan(&amount); err != nil {
		t.Fatalf("crystal balance: %v", err)
	}
	return amount
}

// TestEventWaveE8I2Native deploys and schedules the three shipped definitions
// through the operator commands production uses, then proves the hot-spring
// charge gates, the fund purchase and rebate gates and exact replay.
func TestEventWaveE8I2Native(t *testing.T) {
	p := pool(t)
	revision := installed(t, p)
	if active := waveE8I1AActivate(t, p); active != revision {
		t.Fatalf("active revision %s, installed %s", active, revision)
	}
	for _, activityID := range []int64{1124, 1231, 1128} {
		extensionReset(t, p, activityID)
	}
	a := bornActor(t, p)
	exec(t, p, "DELETE FROM commerce_charge_events WHERE player_id=$1", int64(a.PlayerID))
	exec(t, p, "UPDATE player_progression SET level=75, updated_at=clock_timestamp() WHERE player_id=$1", int64(a.PlayerID))
	exec(t, p, "UPDATE player_directory_profiles SET lev=75, state_version=state_version+1, updated_at=clock_timestamp() WHERE player_id=$1", int64(a.PlayerID))
	waveE8I2SetCrystal(t, p, a.PlayerID, 20000)
	grantLvbuVip(t, p, a, 3000, 5)
	f := waveE8I2Services(t, p, a)

	start := time.Now().UTC().Add(-time.Hour)
	waveE8D1DeployAndSchedule(t, p, f.modules, 1124, "3d", start)
	waveE8D1DeployAndSchedule(t, p, f.modules, 1231, "3d", start)
	waveE8D1DeployAndSchedule(t, p, f.modules, 1128, "permanent", start)
	waveE8I1AChargeRow(t, p, a.LogicalServerID, a.PlayerID, start.Add(time.Minute), 30000)

	details := waveE8I2Details(t, f.activity, a, 1124)
	if got := waveE8I2Flags(t, details["award_str"]); len(got) != 3 || got[0] != 0 || got[1] != 0 || got[2] != 0 {
		t.Fatalf("1124 fresh award_str = %v", got)
	}
	if got := waveE8BNumber(t, details["charge"]); got != 30000 {
		t.Fatalf("1124 charge = %d", got)
	}

	award := func(d stockruntime.HotSpringAwardDispatcher, mid uint16, activityID, awardID int64, o operation.Context) httpedge.Response {
		return d.Dispatch(ctx, playtestRequestOp(a, mid, map[string]any{"activity_id": activityID, "award_id": awardID}, o))
	}

	firstOp := op()
	first := waveE1BReply(t, award(f.award1124, stockruntime.HotSpring1124AwardMID, 1124, 1, firstOp))
	firstAwards := waveE8I2AwardCount(t, first)
	if replay := waveE1BReply(t, award(f.award1124, stockruntime.HotSpring1124AwardMID, 1124, 1, firstOp)); !reflect.DeepEqual(first, replay) {
		t.Fatalf("1124 replay = %#v, want %#v", replay, first)
	}
	again := waveE1BReply(t, award(f.award1124, stockruntime.HotSpring1124AwardMID, 1124, 1, op()))
	if awards := waveE8I2AwardCount(t, again); awards != firstAwards {
		t.Fatalf("1124 second operation awards = %d, want %d", awards, firstAwards)
	}
	if refused := award(f.award1124, stockruntime.HotSpring1124AwardMID, 1124, 2, op()); refused.HTTPStatus != http.StatusConflict {
		t.Fatalf("1124 excluded row status = %d %#v", refused.HTTPStatus, refused.Body)
	}
	waveE1BReply(t, award(f.award1124, stockruntime.HotSpring1124AwardMID, 1124, 3, op()))
	details = waveE8I2Details(t, f.activity, a, 1124)
	if got := waveE8I2Flags(t, details["award_str"]); got[0] != 1 || got[1] != 0 || got[2] != 1 {
		t.Fatalf("1124 claimed award_str = %v", got)
	}

	waveE8I2AwardCount(t, waveE1BReply(t, award(f.award1231, stockruntime.HotSpring1231AwardMID, 1231, 2, op())))
	if refused := award(f.award1231, stockruntime.HotSpring1231AwardMID, 1231, 1, op()); refused.HTTPStatus != http.StatusConflict {
		t.Fatalf("1231 excluded row status = %d %#v", refused.HTTPStatus, refused.Body)
	}
	details = waveE8I2Details(t, f.activity, a, 1231)
	if got := waveE8I2Flags(t, details["award_str"]); got[0] != 0 || got[1] != 1 || got[2] != 0 {
		t.Fatalf("1231 claimed award_str = %v", got)
	}

	details = waveE8I2Details(t, f.activity, a, 1128)
	if got := waveE8I2Flags(t, details["is_buy"]); len(got) != 3 || got[0] != 0 || got[1] != 0 || got[2] != 0 {
		t.Fatalf("1128 fresh is_buy = %v", got)
	}
	for _, fundID := range []int64{1, 2, 3} {
		key := "is_awards_" + strconv.FormatInt(fundID, 10)
		flags := waveE8I2Flags(t, details[key])
		if len(flags) != 6 {
			t.Fatalf("1128 %s = %v", key, flags)
		}
		for _, flag := range flags {
			if flag != 0 {
				t.Fatalf("1128 fresh %s = %v", key, flags)
			}
		}
	}

	buy := func(fundID int64, o operation.Context) httpedge.Response {
		return f.buyFund.Dispatch(ctx, playtestRequestOp(a, stockruntime.BuyFundNewMID, map[string]any{"fund_id": fundID}, o))
	}
	claim := func(fundID, row int64, o operation.Context) httpedge.Response {
		return f.reward.Dispatch(ctx, playtestRequestOp(a, 231, map[string]any{"activity_id": 1128, "award_id": fundID, "sub_award_id": row}, o))
	}

	if got := waveE8I2Crystals(t, p, a.PlayerID); got != 20000 {
		t.Fatalf("starting crystal = %d", got)
	}
	buyOp := op()
	waveE1BReply(t, buy(1, buyOp))
	if got := waveE8I2Crystals(t, p, a.PlayerID); got != 19200 {
		t.Fatalf("crystal after fund 1 = %d, want 19200", got)
	}
	if replay := waveE1BReply(t, buy(1, buyOp)); waveE8BNumber(t, replay["is_buy"]) != 1 {
		t.Fatalf("fund 1 replay = %#v", replay)
	}
	if got := waveE8I2Crystals(t, p, a.PlayerID); got != 19200 {
		t.Fatalf("crystal after fund 1 replay = %d", got)
	}
	if refused := buy(1, op()); refused.HTTPStatus != http.StatusConflict {
		t.Fatalf("fund 1 rebuy status = %d %#v", refused.HTTPStatus, refused.Body)
	}
	if refused := claim(2, 1, op()); refused.HTTPStatus != http.StatusConflict {
		t.Fatalf("unbought fund 2 claim status = %d %#v", refused.HTTPStatus, refused.Body)
	}
	for _, row := range []int64{0, 7, 15} {
		if refused := claim(1, row, op()); refused.HTTPStatus != http.StatusBadRequest {
			t.Fatalf("sub_award_id %d status = %d %#v", row, refused.HTTPStatus, refused.Body)
		}
	}
	claimOp := op()
	claimedBody := waveE1BReply(t, claim(1, 1, claimOp))
	waveE8I2AwardCount(t, claimedBody)
	if got := waveE8I2Crystals(t, p, a.PlayerID); got != 20000 {
		t.Fatalf("crystal after rebate = %d, want 20000", got)
	}
	if replay := waveE1BReply(t, claim(1, 1, claimOp)); !reflect.DeepEqual(claimedBody, replay) {
		t.Fatalf("rebate replay = %#v, want %#v", replay, claimedBody)
	}
	if refused := claim(1, 1, op()); refused.HTTPStatus != http.StatusConflict {
		t.Fatalf("rebate duplicate status = %d %#v", refused.HTTPStatus, refused.Body)
	}
	if got := waveE8I2Crystals(t, p, a.PlayerID); got != 20000 {
		t.Fatalf("crystal after rebate duplicate = %d", got)
	}

	exec(t, p, "UPDATE player_progression SET level=14, updated_at=clock_timestamp() WHERE player_id=$1", int64(a.PlayerID))
	exec(t, p, "UPDATE player_directory_profiles SET lev=14, state_version=state_version+1, updated_at=clock_timestamp() WHERE player_id=$1", int64(a.PlayerID))
	if refused := claim(1, 2, op()); refused.HTTPStatus != http.StatusConflict {
		t.Fatalf("rebate row 2 below level status = %d %#v", refused.HTTPStatus, refused.Body)
	}
	if got := waveE8I2Crystals(t, p, a.PlayerID); got != 20000 {
		t.Fatalf("crystal after level-gated rebate = %d", got)
	}
	exec(t, p, "UPDATE player_progression SET level=75, updated_at=clock_timestamp() WHERE player_id=$1", int64(a.PlayerID))
	exec(t, p, "UPDATE player_directory_profiles SET lev=75, state_version=state_version+1, updated_at=clock_timestamp() WHERE player_id=$1", int64(a.PlayerID))

	waveE1BReply(t, buy(2, op()))
	if got := waveE8I2Crystals(t, p, a.PlayerID); got != 16500 {
		t.Fatalf("crystal after fund 2 = %d, want 16500", got)
	}
	details = waveE8I2Details(t, f.activity, a, 1128)
	if got := waveE8I2Flags(t, details["is_buy"]); got[0] != 1 || got[1] != 1 || got[2] != 0 {
		t.Fatalf("1128 is_buy after two buys = %v", got)
	}
	if got := waveE8I2Flags(t, details["is_awards_1"]); got[0] != 1 || got[1] != 0 {
		t.Fatalf("1128 is_awards_1 = %v", got)
	}

	waveE8I2SetCrystal(t, p, a.PlayerID, 100)
	if refused := buy(3, op()); refused.HTTPStatus != http.StatusConflict || waveE8BNumber(t, refused.Body["error_code"]) != int64(20005) {
		t.Fatalf("fund 3 without crystal = %d %#v", refused.HTTPStatus, refused.Body)
	}
	if got := waveE8I2Crystals(t, p, a.PlayerID); got != 100 {
		t.Fatalf("crystal after refused buy = %d", got)
	}
}
