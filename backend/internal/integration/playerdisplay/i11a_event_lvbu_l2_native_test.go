//go:build postgres

package playerdisplay_test

import (
	"encoding/json"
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
	"gxb.local/backend/v2/internal/adapters/stockruntime"
	apphero "gxb.local/backend/v2/internal/application/characterhero"
	appevents "gxb.local/backend/v2/internal/application/events"
	appeventslvbu "gxb.local/backend/v2/internal/application/events/lvbu"
	appgen "gxb.local/backend/v2/internal/application/generation"
	appi5 "gxb.local/backend/v2/internal/application/i5"
	"gxb.local/backend/v2/internal/domain/character"
	cd "gxb.local/backend/v2/internal/domain/combat"
	d "gxb.local/backend/v2/internal/domain/events/lvbu"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/domain/modes"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/tx"
	heroproj "gxb.local/backend/v2/internal/projection/hero"
	"gxb.local/backend/v2/internal/protocol/httpedge"
)

type lvbuL2Fixture struct {
	lvbu   stockruntime.LvbuDispatcher
	reward stockruntime.ActivityRewardDispatcher
}

func lvbuL2Services(t *testing.T, p *pg.Pool) lvbuL2Fixture {
	t.Helper()
	content := contentstore.Store{Queryer: p}
	values := i5store.Store{Queryer: p}
	runner := tx.Runner{DB: p}
	receipts := kernelstore.Store{}
	privileges := privilegeProvider(p)
	i5svc := appi5.Service{Runner: runner, Store: values, Content: content, Privileges: privileges,
		Functions: appi5.PetStarterFunctionAnnouncements{}, Directory: i4store.DirectoryLevelProjection{},
		Backpack: values, Receipts: receipts, ReceiptRead: kernelstore.Reader{Queryer: p},
		RedeemSecret: []byte("i11a-event-lvbu-l2-fixture-key-0000")}
	heroDB := characterstore.Store{Queryer: p}
	heroSvc := apphero.Service{AcquisitionStore: heroDB, Acquisition: content,
		CollectionAdmission: apphero.CatalogCollectionAdmission{Content: content},
		FreshFacets:         characterbirth.FreshHeroFacets(), Content: content, Progression: content,
		ProgressionStore: heroDB, Economy: appi5.HeroProgressionDebiter{Store: values, Content: content}}
	service := appeventslvbu.Service{
		Timed: appgen.TimedRunner{Binder: appgen.Binder{Time: pg.AuthoritativeTime{Queryer: p}}, Runner: runner},
		Fresh: p, Store: eventstore.Store{}, Events: eventstore.Store{}, Content: content,
		Fence: values, Players: i4store.PlayerRootLocker{},
		Costs: appi5.MaterialCostDebiter{Store: values, Content: content}, Grants: i5svc,
		Receipts: receipts, ReceiptRead: kernelstore.Reader{Queryer: p},
		Heroes: heroSvc, HeroWire: heroproj.StockAwardHero, Fragments: content, Roster: heroDB,
		Awakenings: characterstore.RawAwakeningStore{}, Privileges: privileges, Stacks: values, Balances: values,
	}
	modules, err := appevents.NewModules(append(appevents.CoreModules(), appeventslvbu.Module(eventstore.Store{}, content, appi5.SettlementMail{Store: values}, &appeventslvbu.Service{}))...)
	if err != nil {
		t.Fatal(err)
	}
	claims := appevents.ClaimService{
		Runner: runner, Store: eventstore.Store{}, Fence: values, Players: i4store.PlayerRootLocker{},
		Levels: i4store.PlayerDirectoryReader{}, Content: content,
		Minigames:   map[int64]appevents.MinigameClaim{1083: service},
		Modules:     modules,
		ChoiceGrant: appevents.ChoiceGrant{HeroContent: content, Heroes: heroSvc, Fragments: content, Grants: i5svc, HeroWire: heroproj.StockAwardHero},
	}
	return lvbuL2Fixture{
		lvbu:   stockruntime.LvbuDispatcher{Service: service},
		reward: stockruntime.ActivityRewardDispatcher{Service: claims},
	}
}

func (f lvbuL2Fixture) forActor(a identity.ActorContext) (stockruntime.LvbuDispatcher, stockruntime.ActivityRewardDispatcher) {
	lvbu := f.lvbu
	lvbu.Authority = playtestAuthority{a}
	reward := f.reward
	reward.Authority = playtestAuthority{a}
	return lvbu, reward
}

func playtestRequestOp(a identity.ActorContext, mid uint16, params map[string]any, op operation.Context) httpedge.DispatchRequest {
	params["v_"] = "1.0.0"
	params["app_v"] = "1.0.0"
	params["platform"] = "android"
	var r httpedge.DispatchRequest
	r.Envelope.MID = mid
	r.Envelope.Params = params
	r.Envelope.Operation = op
	r.Envelope.ReceivedAt = time.Now().UTC()
	r.Envelope.Claims.Token = "playtest-admitted-actor"
	r.Envelope.Claims.Region = int64(a.LogicalServerID)
	return r
}

func setLvbuState(t *testing.T, p *pg.Pool, a identity.ActorContext, occurrenceID int64, apply func(*d.State)) {
	t.Helper()
	now := time.Now().UTC()
	initial, err := d.Initial(lvbuCatalog(t), modes.Day(now))
	if err != nil {
		t.Fatal(err)
	}
	transaction, err := p.Begin(ctx, tx.Options{Isolation: tx.Serializable})
	if err != nil {
		t.Fatal(err)
	}
	defer transaction.Rollback(ctx)
	store := eventstore.Store{}
	state, score, err := store.LockLvbuStateTx(ctx, transaction, a.PlayerID, occurrenceID, initial, now)
	if err != nil {
		t.Fatal(err)
	}
	apply(&state)
	if err := store.SaveLvbuStateTx(ctx, transaction, a.PlayerID, occurrenceID, state, score, now); err != nil {
		t.Fatal(err)
	}
	if err := transaction.Commit(ctx); err != nil {
		t.Fatal(err)
	}
}

func grantLvbuCoin(t *testing.T, p *pg.Pool, a identity.ActorContext, amount int64) {
	t.Helper()
	exec(t, p, "INSERT INTO player_currency_balances(player_id,resource_key,amount,state_version,updated_at)VALUES($1,'lvbu_coin',$2,1,clock_timestamp()) ON CONFLICT(player_id,resource_key)DO UPDATE SET amount=excluded.amount,state_version=player_currency_balances.state_version+1,updated_at=excluded.updated_at", int64(a.PlayerID), amount)
}

func grantLvbuItem(t *testing.T, p *pg.Pool, a identity.ActorContext, itemID, quantity int64) {
	t.Helper()
	exec(t, p, "INSERT INTO player_item_stacks(player_id,item_id,quantity,state_version,acquired_at,updated_at)VALUES($1,$2,$3,1,clock_timestamp(),clock_timestamp()) ON CONFLICT(player_id,item_id)DO UPDATE SET quantity=excluded.quantity,state_version=player_item_stacks.state_version+1,updated_at=excluded.updated_at", int64(a.PlayerID), itemID, quantity)
}

func lvbuItemCount(t *testing.T, p *pg.Pool, a identity.ActorContext, itemID int64) int64 {
	t.Helper()
	var quantity int64
	if err := p.Raw().QueryRow(ctx, "SELECT COALESCE((SELECT quantity FROM player_item_stacks WHERE player_id=$1 AND item_id=$2),0)", int64(a.PlayerID), itemID).Scan(&quantity); err != nil {
		t.Fatal(err)
	}
	return quantity
}

func lvbuStackQuantities(t *testing.T, p *pg.Pool, a identity.ActorContext) map[int64]int64 {
	t.Helper()
	rows, err := p.Raw().Query(ctx, "SELECT item_id,quantity FROM player_item_stacks WHERE player_id=$1", int64(a.PlayerID))
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	out := map[int64]int64{}
	for rows.Next() {
		var itemID, quantity int64
		if err := rows.Scan(&itemID, &quantity); err != nil {
			t.Fatal(err)
		}
		out[itemID] = quantity
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

func grantLvbuVip(t *testing.T, p *pg.Pool, a identity.ActorContext, charge, level int64) {
	t.Helper()
	revision, err := (contentstore.Store{Queryer: p}).ActiveRevision(ctx, p)
	if err != nil {
		t.Fatal(err)
	}
	exec(t, p, "INSERT INTO commerce_privilege_roots(player_id,logical_server_id,qualifying_charge,vip_level,monthly_state,content_revision,policy_version,origin_class,issuer,reason,state_version,created_at,updated_at)VALUES($1,$2,$3,$4,'QUALIFIED_ABSENT',$5,'C4A_MANUAL_PRIVILEGE_SNAPSHOT_V1','MANUAL_PRESERVATION','i11a-lvbu-l2','i11a-lvbu-l2 vip',1,$6,$6)",
		int64(a.PlayerID), int64(a.LogicalServerID), charge, level, revision, time.Now().UTC().Add(-time.Hour))
}

func seedLvbuHero(t *testing.T, p *pg.Pool, a identity.ActorContext, revision string, table, origin, partner, star int64) character.Hero {
	t.Helper()
	at := time.Now().UTC().Add(-time.Hour)
	h := character.Hero{PlayerID: a.PlayerID, PartnerID: partner, TableID: table, OriginTableID: origin, Star: star, Level: 1, Color: 1, CreationContentRevision: revision, RawSkills: character.NewHeroRawSkillSeed(), IllusionSkinID: character.DefaultIllusionSkinID, StateVersion: 1, CreatedAt: at, UpdatedAt: at}
	transaction, err := p.Begin(ctx, tx.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer transaction.Rollback(ctx)
	if err := (characterstore.Store{}).InsertHeroTx(ctx, transaction, h); err != nil {
		t.Fatal(err)
	}
	if _, err := transaction.Exec(ctx, "UPDATE player_hero_roots SET next_partner_id=GREATEST(next_partner_id,$2+1) WHERE player_id=$1", int64(a.PlayerID), partner); err != nil {
		t.Fatal(err)
	}
	if err := characterbirth.FreshHeroFacets().InitFreshHeroTx(ctx, transaction, h.Ref(), at); err != nil {
		t.Fatal(err)
	}
	if err := transaction.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	return h
}

func TestEventLvbuL2Economy(t *testing.T) {
	p := pool(t)
	installed(t, p)
	deployEventsDefinition(t, p, 1083)
	scheduleLvbu(t, p, time.Now().UTC().Add(-time.Hour))
	services := lvbuL2Services(t, p)
	occurrence := lvbuOccurrence(t, p, 1)
	catalog := lvbuCatalog(t)

	t.Run("summon free draw and five draw grants once and replays", func(t *testing.T) {
		a := actor(t, p)
		lvbu, _ := services.forActor(a)
		free := requireLvbuReply(t, 1428, lvbu.Dispatch(ctx, playtestRequest(a, 1428, map[string]any{"summon_type": int64(21), "summon_index": int64(1)})))
		if free["free_summon_times"] != int64(0) || free["summon_times"] != int64(1) || free["lucky_star"] != int64(0) {
			t.Fatalf("free draw %#v", free)
		}
		if got := currencyAmount(t, p, a, "crystal"); got != 1000 {
			t.Fatalf("crystal after free draw %d", got)
		}
		draw := op()
		params := map[string]any{"summon_type": int64(21), "summon_index": int64(3)}
		first := requireLvbuReply(t, 1428, lvbu.Dispatch(ctx, playtestRequestOp(a, 1428, params, draw)))
		awards, _ := first["awards"].([]any)
		if len(awards) != 5 || first["summon_times"] != int64(6) {
			t.Fatalf("five draw %#v", first)
		}
		if got := currencyAmount(t, p, a, "crystal"); got != 50 {
			t.Fatalf("crystal after five draw %d", got)
		}
		stacks := lvbuStackQuantities(t, p, a)
		replay := requireLvbuOK(t, lvbu.Dispatch(ctx, playtestRequestOp(a, 1428, params, draw)))
		firstWire, _ := json.Marshal(first)
		replayWire, _ := json.Marshal(replay)
		if string(firstWire) != string(replayWire) {
			t.Fatalf("replay reply %s want %s", replayWire, firstWire)
		}
		if got := currencyAmount(t, p, a, "crystal"); got != 50 {
			t.Fatalf("replay charged again: %d", got)
		}
		if !reflect.DeepEqual(stacks, lvbuStackQuantities(t, p, a)) {
			t.Fatal("replay granted items again")
		}
		requireLvbuRefused(t, lvbu.Dispatch(ctx, playtestRequest(a, 1428, map[string]any{"summon_type": int64(22), "summon_index": int64(1)})))
	})

	t.Run("summon lucky star hit", func(t *testing.T) {
		a := actor(t, p)
		setLvbuState(t, p, a, occurrence, func(state *d.State) {
			state.Luck = d.LuckCertain - 150
			state.Normal = d.LuckCertain - 150
		})
		lvbu, _ := services.forActor(a)
		body := requireLvbuReply(t, 1428, lvbu.Dispatch(ctx, playtestRequest(a, 1428, map[string]any{"summon_type": int64(21), "summon_index": int64(2)})))
		if body["lucky_star"] != int64(1) {
			t.Fatalf("star hit %#v", body)
		}
		awards, _ := body["awards"].([]any)
		row, _ := awards[0].(map[string]any)
		if row["table_id"] != int64(-1) || row["lucky_star"] != int64(1) {
			t.Fatalf("star row %#v", row)
		}
		if got := currencyAmount(t, p, a, "crystal"); got != 800 {
			t.Fatalf("crystal after star hit %d", got)
		}
	})

	t.Run("milestone claim through MID 231", func(t *testing.T) {
		a := actor(t, p)
		setLvbuState(t, p, a, occurrence, func(state *d.State) { state.SummonTimes = 10 })
		_, reward := services.forActor(a)
		claim := op()
		body := requireLvbuReply(t, 231, reward.Dispatch(ctx, playtestRequestOp(a, 231, map[string]any{"activity_id": int64(1083), "award_id": int64(1)}, claim)))
		awards, _ := body["awards"].([]map[string]any)
		if len(awards) != 1 {
			t.Fatalf("milestone awards %#v", body["awards"])
		}
		row := awards[0]
		if row["table_id"] != int64(50001317) || row["item_num"] != int64(2) {
			t.Fatalf("milestone award %#v", row)
		}
		if got := lvbuItemCount(t, p, a, 50001317); got != 2 {
			t.Fatalf("tickets after claim %d", got)
		}
		state, _, found, err := (eventstore.Store{}).ReadLvbuStateTx(ctx, p, a.PlayerID, occurrence)
		if err != nil || !found || state.IsAwards[0] != 1 {
			t.Fatalf("claim flag %+v found=%v err=%v", state.IsAwards, found, err)
		}
		replay := requireLvbuOK(t, reward.Dispatch(ctx, playtestRequestOp(a, 231, map[string]any{"activity_id": int64(1083), "award_id": int64(1)}, claim)))
		if replay["awards"] == nil {
			t.Fatalf("replay body %#v", replay)
		}
		if got := lvbuItemCount(t, p, a, 50001317); got != 2 {
			t.Fatalf("replay granted tickets again: %d", got)
		}
		requireLvbuRefused(t, reward.Dispatch(ctx, playtestRequest(a, 231, map[string]any{"activity_id": int64(1083), "award_id": int64(1)})))
		requireLvbuRefused(t, reward.Dispatch(ctx, playtestRequest(a, 231, map[string]any{"activity_id": int64(1083), "award_id": int64(2)})))
	})

	t.Run("star shop vip and per id limit", func(t *testing.T) {
		a := actor(t, p)
		setLvbuState(t, p, a, occurrence, func(state *d.State) { state.LuckyStar = 12 })
		lvbu, _ := services.forActor(a)
		requireLvbuRefused(t, lvbu.Dispatch(ctx, playtestRequest(a, 1437, map[string]any{"id": int64(7)})))
		grantLvbuVip(t, p, a, 20000, 9)
		vip := requireLvbuReply(t, 1437, lvbu.Dispatch(ctx, playtestRequest(a, 1437, map[string]any{"id": int64(7)})))
		if vip["lucky_star"] != int64(6) {
			t.Fatalf("vip exchange %#v", vip)
		}
		exchange, _ := vip["exchange_times"].([]any)
		if len(exchange) != 14 || exchange[6] != int64(1) {
			t.Fatalf("exchange times %#v", exchange)
		}
		if got := lvbuItemCount(t, p, a, 50001870); got != 1 {
			t.Fatalf("vip gift %d", got)
		}
		requireLvbuRefused(t, lvbu.Dispatch(ctx, playtestRequest(a, 1437, map[string]any{"id": int64(7)})))
		base := requireLvbuReply(t, 1437, lvbu.Dispatch(ctx, playtestRequest(a, 1437, map[string]any{"id": int64(1)})))
		if base["lucky_star"] != int64(4) {
			t.Fatalf("star cost %#v", base)
		}
		if got := lvbuItemCount(t, p, a, 120001084); got != 1 {
			t.Fatalf("star gift %d", got)
		}

		heroActor := bornActor(t, p)
		setLvbuState(t, p, heroActor, occurrence, func(state *d.State) { state.LuckyStar = 6 })
		grantLvbuVip(t, p, heroActor, 20000, 9)
		heroDispatcher, _ := services.forActor(heroActor)
		heroRow := requireLvbuReply(t, 1437, heroDispatcher.Dispatch(ctx, playtestRequest(heroActor, 1437, map[string]any{"id": int64(8)})))
		heroAwards, _ := heroRow["awards"].([]any)
		if len(heroAwards) != 1 {
			t.Fatalf("hero gift awards %#v", heroRow["awards"])
		}
		heroAward, _ := heroAwards[0].(map[string]any)
		if heroAward["table_id"] != int64(10001181) || heroAward["is_partner"] != true {
			t.Fatalf("hero gift row %#v", heroAward)
		}
		roster, err := (characterstore.Store{Queryer: p}).ListHeroesTx(ctx, p, heroActor.PlayerID)
		if err != nil || len(roster) != 1 || roster[0].OriginTableID != 10001181 {
			t.Fatalf("hero gift roster %+v err=%v", roster, err)
		}
	})

	t.Run("get card once per occurrence", func(t *testing.T) {
		a := bornActor(t, p)
		lvbu, _ := services.forActor(a)
		body := requireLvbuReply(t, 1438, lvbu.Dispatch(ctx, playtestRequest(a, 1438, map[string]any{})))
		awards, _ := body["awards"].([]any)
		row, _ := awards[0].(map[string]any)
		if row["table_id"] != int64(50001316) || row["item_num"] != int64(1) {
			t.Fatalf("card award %#v", row)
		}
		if body["fengxian_times"] != int64(0) {
			t.Fatalf("card reply %#v", body)
		}
		if got := lvbuItemCount(t, p, a, 50001316); got != 1 {
			t.Fatalf("card count %d", got)
		}
		requireLvbuRefused(t, lvbu.Dispatch(ctx, playtestRequest(a, 1438, map[string]any{})))
		held := bornActor(t, p)
		grantLvbuItem(t, p, held, 50001316, 1)
		heldDispatcher, _ := services.forActor(held)
		requireLvbuRefused(t, heldDispatcher.Dispatch(ctx, playtestRequest(held, 1438, map[string]any{})))
		owned := bornActor(t, p)
		seedLvbuHero(t, p, owned, installed(t, p), 10001041, 10001041, 1, 3)
		ownedDispatcher, _ := services.forActor(owned)
		requireLvbuRefused(t, ownedDispatcher.Dispatch(ctx, playtestRequest(owned, 1438, map[string]any{})))
	})

	t.Run("repair grants the hero once and refuses when owned", func(t *testing.T) {
		a := bornActor(t, p)
		grantLvbuCoin(t, p, a, 10000000)
		grantLvbuItem(t, p, a, 50001316, 1)
		lvbu, _ := services.forActor(a)
		repair := op()
		body := requireLvbuReply(t, 1429, lvbu.Dispatch(ctx, playtestRequestOp(a, 1429, map[string]any{}, repair)))
		partner, ok := body["partner_info"].(map[string]any)
		if !ok || partner["table_id"] != int64(10001041) {
			t.Fatalf("partner_info %#v", body["partner_info"])
		}
		if got := currencyAmount(t, p, a, "lvbu_coin"); got != 0 {
			t.Fatalf("lvbu_coin after repair %d", got)
		}
		if got := lvbuItemCount(t, p, a, 50001316); got != 0 {
			t.Fatalf("card after repair %d", got)
		}
		heroes, err := (characterstore.Store{Queryer: p}).ListHeroesTx(ctx, p, a.PlayerID)
		if err != nil || len(heroes) != 1 {
			t.Fatalf("roster after repair %d err=%v", len(heroes), err)
		}
		template, err := (contentstore.Store{Queryer: p}).HeroNormalSummonTx(ctx, p, installed(t, p), 10001041)
		if err != nil {
			t.Fatal(err)
		}
		heroes[0].Kind = template.Template.Kind
		want, err := heroproj.StockAwardHero(heroes[0])
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(partner, want) {
			t.Fatalf("partner_info is not the summon reply hero row: got %#v want %#v", partner, want)
		}
		firstWire, _ := json.Marshal(body)
		replay := requireLvbuOK(t, lvbu.Dispatch(ctx, playtestRequestOp(a, 1429, map[string]any{}, repair)))
		replayWire, _ := json.Marshal(replay)
		if string(firstWire) != string(replayWire) {
			t.Fatalf("replay reply %s", replayWire)
		}
		if heroes, err := (characterstore.Store{Queryer: p}).ListHeroesTx(ctx, p, a.PlayerID); err != nil || len(heroes) != 1 {
			t.Fatalf("replay granted another hero: %d err=%v", len(heroes), err)
		}
		grantLvbuCoin(t, p, a, 10000000)
		requireLvbuRefused(t, lvbu.Dispatch(ctx, playtestRequest(a, 1429, map[string]any{})))
		if got := currencyAmount(t, p, a, "lvbu_coin"); got != 10000000 {
			t.Fatalf("owned refusal debited %d", got)
		}
	})

	t.Run("shop gates fengxian and SP stage", func(t *testing.T) {
		revision := installed(t, p)
		a := bornActor(t, p)
		seedLvbuHero(t, p, a, revision, 10001041, 10001041, 10, 4)
		grantLvbuCoin(t, p, a, 100000000)
		lvbu, _ := services.forActor(a)
		buy := requireLvbuReply(t, 1430, lvbu.Dispatch(ctx, playtestRequest(a, 1430, map[string]any{"id": int64(3), "num": int64(2)})))
		if _, present := buy["awards"]; !present {
			t.Fatalf("shop reply %#v", buy)
		}
		if got := lvbuItemCount(t, p, a, 60001472); got != 2 {
			t.Fatalf("shop gift %d", got)
		}
		if got := currencyAmount(t, p, a, "lvbu_coin"); got != 100000000-160000 {
			t.Fatalf("shop price %d", got)
		}
		requireLvbuRefused(t, lvbu.Dispatch(ctx, playtestRequest(a, 1430, map[string]any{"id": int64(4), "num": int64(1)})))
		requireLvbuRefused(t, lvbu.Dispatch(ctx, playtestRequest(a, 1430, map[string]any{"id": int64(3), "num": int64(11)})))
		requireLvbuRefused(t, lvbu.Dispatch(ctx, playtestRequest(a, 1430, map[string]any{"id": int64(10), "num": int64(1)})))
		grantLvbuItem(t, p, a, 230001005, 1)
		requireLvbuReply(t, 1430, lvbu.Dispatch(ctx, playtestRequest(a, 1430, map[string]any{"id": int64(10), "num": int64(1)})))
		fengxian := requireLvbuReply(t, 1430, lvbu.Dispatch(ctx, playtestRequest(a, 1430, map[string]any{"id": int64(12), "num": int64(1)})))
		if fengxian["fengxian_times"] != int64(1) {
			t.Fatalf("fengxian reply %#v", fengxian)
		}
		setLvbuState(t, p, a, occurrence, func(state *d.State) { state.FengxianTimes = 80 })
		requireLvbuRefused(t, lvbu.Dispatch(ctx, playtestRequest(a, 1430, map[string]any{"id": int64(12), "num": int64(1)})))
		sp := requireLvbuReply(t, 3117, lvbu.Dispatch(ctx, playtestRequest(a, 3117, map[string]any{"id": int64(1), "num": int64(2)})))
		if sp["lvbusp_times"] != int64(2) {
			t.Fatalf("SP reply %#v", sp)
		}
		if got := lvbuItemCount(t, p, a, 40001276); got != 2 {
			t.Fatalf("SP gift %d", got)
		}
		requireLvbuRefused(t, lvbu.Dispatch(ctx, playtestRequest(a, 3117, map[string]any{"id": int64(2), "num": int64(1)})))
		setLvbuState(t, p, a, occurrence, func(state *d.State) { state.LvbuSPTimes = 179 })
		requireLvbuRefused(t, lvbu.Dispatch(ctx, playtestRequest(a, 3117, map[string]any{"id": int64(1), "num": int64(2)})))

		fiveStar := bornActor(t, p)
		seedLvbuHero(t, p, fiveStar, revision, 10001041, 10001041, 11, 5)
		grantLvbuCoin(t, p, fiveStar, 500000000)
		fiveDispatcher, _ := services.forActor(fiveStar)
		stageTwo := requireLvbuReply(t, 3117, fiveDispatcher.Dispatch(ctx, playtestRequest(fiveStar, 3117, map[string]any{"id": int64(2), "num": int64(500)})))
		if stageTwo["lvbusp_times"] != int64(500) {
			t.Fatalf("stage 2 SP %#v", stageTwo)
		}
	})

	t.Run("negative dollar forward with a short balance", func(t *testing.T) {
		a := actor(t, p)
		day := modes.Day(time.Now().UTC())
		state, err := d.Initial(catalog, day)
		if err != nil {
			t.Fatal(err)
		}
		state.CampaignID = 4
		state.EventID = 10001
		state.Walk = 1
		setLvbuState(t, p, a, occurrence, func(stored *d.State) {
			stored.CampaignID = 4
			stored.EventID = 10001
			stored.Walk = 1
		})
		grantLvbuCoin(t, p, a, 400)
		var chosen operation.Context
		for attempt := 0; attempt < 64; attempt++ {
			candidate := op()
			result, err := d.GoForward(state, catalog, 4, 10001, 1, 400, cd.NewStream(candidate.Derive("events.lvbu/1426/v1", 0)))
			if err == nil && result.Cost.LvbuCoin > 0 && result.Cost.LvbuCoin <= 400 {
				chosen = candidate
				break
			}
		}
		if chosen.ID.IsZero() {
			t.Fatal("no negative-dollar event row rolled")
		}
		lvbu, _ := services.forActor(a)
		body := requireLvbuReply(t, 1426, lvbu.Dispatch(ctx, playtestRequestOp(a, 1426, map[string]any{"campaign_id": int64(4), "event_id": int64(10001), "is_succ": int64(1)}, chosen)))
		if body["campaign_id"] != int64(5) || body["walk"] != int64(0) {
			t.Fatalf("short-balance move %#v", body)
		}
		if got := currencyAmount(t, p, a, "lvbu_coin"); got != 0 {
			t.Fatalf("lvbu_coin after clamped loss %d", got)
		}
	})
}
