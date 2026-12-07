//go:build postgres

package playerdisplay_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	pg "gxb.local/backend/v2/internal/adapters/postgres"
	"gxb.local/backend/v2/internal/adapters/postgres/characterbirth"
	"gxb.local/backend/v2/internal/adapters/postgres/characterstore"
	"gxb.local/backend/v2/internal/adapters/postgres/combatstore"
	"gxb.local/backend/v2/internal/adapters/postgres/contentstore"
	"gxb.local/backend/v2/internal/adapters/postgres/eventstore"
	"gxb.local/backend/v2/internal/adapters/postgres/i4store"
	"gxb.local/backend/v2/internal/adapters/postgres/i5store"
	"gxb.local/backend/v2/internal/adapters/postgres/kernelstore"
	"gxb.local/backend/v2/internal/adapters/postgres/operatorstore"
	"gxb.local/backend/v2/internal/adapters/stockruntime"
	ca "gxb.local/backend/v2/internal/application/characterasset"
	apphero "gxb.local/backend/v2/internal/application/characterhero"
	"gxb.local/backend/v2/internal/application/combat"
	appevents "gxb.local/backend/v2/internal/application/events"
	appeventslvbu "gxb.local/backend/v2/internal/application/events/lvbu"
	appgen "gxb.local/backend/v2/internal/application/generation"
	appi5 "gxb.local/backend/v2/internal/application/i5"
	"gxb.local/backend/v2/internal/application/operator"
	cd "gxb.local/backend/v2/internal/domain/combat"
	d "gxb.local/backend/v2/internal/domain/events/lvbu"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/domain/modes"
	"gxb.local/backend/v2/internal/foundation/clock"
	"gxb.local/backend/v2/internal/foundation/ids"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/policy"
	"gxb.local/backend/v2/internal/foundation/tx"
	heroproj "gxb.local/backend/v2/internal/projection/hero"
	"gxb.local/backend/v2/internal/protocol/replyconformance"
)

type lvbuL3Fixture struct {
	dispatcher stockruntime.LvbuDispatcher
	service    appeventslvbu.Service
	modules    appevents.Modules
}

// lvbuL3Combat is the production-shaped combat owner: the client battle route
// reads its tuning, device cache and prepared-input builder here, so a fixture
// without them would refuse every job (T0089).
func lvbuL3Combat(t *testing.T, p *pg.Pool) combat.Service {
	t.Helper()
	return combatService(t, p)
}

func lvbuL3Services(t *testing.T, p *pg.Pool) lvbuL3Fixture {
	t.Helper()
	content := contentstore.Store{Queryer: p}
	values := i5store.Store{Queryer: p}
	runner := tx.Runner{DB: p}
	receipts := kernelstore.Store{}
	privileges := privilegeProvider(p)
	i5svc := appi5.Service{Runner: runner, Store: values, Content: content, Privileges: privileges,
		Functions: appi5.PetStarterFunctionAnnouncements{}, Directory: i4store.DirectoryLevelProjection{},
		Backpack: values, Receipts: receipts, ReceiptRead: kernelstore.Reader{Queryer: p},
		RedeemSecret: []byte("i11a-event-lvbu-l3-fixture-key-0000")}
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
		Combat: lvbuL3Combat(t, p), Directory: i4store.PlayerDirectoryReader{},
	}
	modules, err := appevents.NewModules(append(appevents.CoreModules(), appeventslvbu.Module(eventstore.Store{}, content, appi5.SettlementMail{Store: values}, &service))...)
	if err != nil {
		t.Fatal(err)
	}
	return lvbuL3Fixture{dispatcher: stockruntime.LvbuDispatcher{Service: service}, service: service, modules: modules}
}

func (f lvbuL3Fixture) forActor(a identity.ActorContext) stockruntime.LvbuDispatcher {
	lvbu := f.dispatcher
	lvbu.Authority = playtestAuthority{a}
	return lvbu
}

func setLvbuScore(t *testing.T, p *pg.Pool, a identity.ActorContext, occurrenceID, score int64) {
	t.Helper()
	exec(t, p, "UPDATE player_event_lvbu_state SET score=$3 WHERE player_id=$1 AND occurrence_id=$2", int64(a.PlayerID), occurrenceID, score)
}

// scheduleLvbuOn schedules event 1083 on one server for a fixed duration.
func scheduleLvbuOn(t *testing.T, p *pg.Pool, server int64, start time.Time, duration string) appevents.OccurrenceView {
	t.Helper()
	modules, err := appevents.NewModules(append(appevents.CoreModules(), appeventslvbu.Module(eventstore.Store{}, contentstore.Store{Queryer: p}, appi5.SettlementMail{Store: i5store.Store{Queryer: p}}, &appeventslvbu.Service{}))...)
	if err != nil {
		t.Fatal(err)
	}
	hooks, err := appevents.NewHookRegistry()
	if err != nil {
		t.Fatal(err)
	}
	commands := appevents.Commands{Store: eventstore.Store{}, Coverage: eventsCoverage{}, Gifts: eventstore.ContentGifts{}, Catalogue: eventstore.ContentCatalogue{}, Hooks: hooks, DisplayUnsafe: appevents.DisplayUnsafeActivities{}, Content: contentstore.Store{Queryer: p}, Modules: modules}
	bus := operator.Bus{Runner: tx.Runner{DB: p}, Clock: clock.System{}, Store: operatorstore.Store{}, Handlers: commands.Handlers()}
	payload, _ := json.Marshal(map[string]any{"activity_id": int64(1083), "logical_server_ids": []int64{server}, "duration": duration, "start": start.UTC().Format(time.RFC3339)})
	key, _ := ids.NewUUID()
	command, err := operator.NewCommand("events.schedule", operator.Envelope{Principal: "root", Role: operator.RoleRoot, Scope: "global", Reason: "i11a event lvbu l3 native", SemanticKey: key.String()}, json.RawMessage(payload))
	if err != nil {
		t.Fatal(err)
	}
	outcome, err := bus.Execute(ctx, command)
	if err != nil || outcome.State != operator.StateApplied {
		t.Fatalf("schedule 1083 on server %d: %v %s %s", server, err, outcome.State, outcome.Result)
	}
	var result map[string]any
	if err := json.Unmarshal(outcome.Result, &result); err != nil {
		t.Fatalf("schedule result %s: %v", outcome.Result, err)
	}
	rows, _ := result["occurrences"].([]any)
	if len(rows) != 1 {
		t.Fatalf("schedule result %s", outcome.Result)
	}
	raw, _ := json.Marshal(rows[0])
	var view appevents.OccurrenceView
	if err := json.Unmarshal(raw, &view); err != nil {
		t.Fatal(err)
	}
	return view
}

func TestEventLvbuL3Tournament(t *testing.T) {
	p := pool(t)
	installed(t, p)
	deployEventsDefinition(t, p, 1083)
	scheduleLvbu(t, p, time.Now().UTC().Add(-time.Hour))
	services := lvbuL3Services(t, p)
	occurrence := lvbuOccurrence(t, p, 1)
	catalog := lvbuCatalog(t)
	ticket := int64(50001317)

	t.Run("battle, record, report and rank", func(t *testing.T) {
		a := actor(t, p)
		rival := bornActor(t, p)
		setLvbuState(t, p, rival, occurrence, func(state *d.State) {
			state.PartnerIDs = []int64{10001001, 10001002, 10001003, 10001004, 10001006}
		})
		setLvbuScore(t, p, rival, occurrence, 100)
		// Still on the starter team: never set a team, so never a candidate.
		idle := bornActor(t, p)
		setLvbuState(t, p, idle, occurrence, func(*d.State) {})
		setLvbuScore(t, p, idle, occurrence, 1)
		grantLvbuItem(t, p, a, ticket, 1)
		lvbu := services.forActor(a)
		run := op()
		body := requireLvbuReply(t, 1431, lvbu.Dispatch(ctx, playtestRequestOp(a, 1431, map[string]any{}, run)))
		wins, _ := body["wins"].(int64)
		dollars, _ := body["dollars"].(int64)
		rounds, _ := body["battle_result"].([]any)
		if wins < 0 || wins > 8 || len(rounds) < 1 || len(rounds) > 9 {
			t.Fatalf("battle %#v", body)
		}
		if losses := countTournamentLosses(rounds); losses != int64(len(rounds))-wins {
			t.Fatalf("round wins %d of %d rounds", wins, len(rounds))
		}
		match, err := d.MatchRewardFor(catalog, wins)
		if err != nil {
			t.Fatal(err)
		}
		if dollars != match.Dollars {
			t.Fatalf("dollars %d want %d without the up hero", dollars, match.Dollars)
		}
		if got := lvbuItemCount(t, p, a, ticket); got != 0 {
			t.Fatalf("ticket after the run %d", got)
		}
		if got := currencyAmount(t, p, a, "lvbu_coin"); got != dollars {
			t.Fatalf("lvbu_coin after the run %d want %d", got, dollars)
		}
		_, score, found, err := (eventstore.Store{}).ReadLvbuStateTx(ctx, p, a.PlayerID, occurrence)
		if err != nil || !found || score != match.Point {
			t.Fatalf("ladder score %d want %d found=%v err=%v", score, match.Point, found, err)
		}
		var records int64
		if err := p.Raw().QueryRow(ctx, "SELECT count(*) FROM player_event_lvbu_record WHERE player_id=$1 AND occurrence_id=$2", int64(a.PlayerID), occurrence).Scan(&records); err != nil {
			t.Fatal(err)
		}
		if records != 1 {
			t.Fatalf("records after one run %d", records)
		}
		sawHuman := false
		for _, raw := range rounds {
			round, _ := raw.(map[string]any)
			if round["self_team"] == "" || round["enemy_team"] == "" || round["star"] == nil {
				t.Fatalf("round row %#v", round)
			}
			if round["player_id"] == int64(0) {
				if round["player_name"] == "" || round["avatar_id"] == nil || round["lev"] != int64(1) {
					t.Fatalf("robot round row %#v", round)
				}
			} else {
				sawHuman = true
				if round["player_id"] == int64(idle.PlayerID) {
					t.Fatalf("starter-team player fielded %#v", round)
				}
				if round["lev"] != int64(1) || round["avatar_id"] != int64(110001001) || round["conquer_lev"] == nil {
					t.Fatalf("human round row %#v", round)
				}
			}
		}
		if !sawHuman {
			t.Fatal("the nearest rival was never fielded")
		}
		replay := requireLvbuOK(t, lvbu.Dispatch(ctx, playtestRequestOp(a, 1431, map[string]any{}, run)))
		if !sameLvbuJSON(t, body, replay) {
			t.Fatalf("replay reply %#v want %#v", replay, body)
		}
		if got := currencyAmount(t, p, a, "lvbu_coin"); got != dollars {
			t.Fatalf("replay granted again: %d", got)
		}
		if got := lvbuItemCount(t, p, a, ticket); got != 0 {
			t.Fatalf("replay debited again: %d", got)
		}
		requireLvbuRefused(t, lvbu.Dispatch(ctx, playtestRequest(a, 1431, map[string]any{})))

		// A second run proves 1432 answers the newest record first.
		grantLvbuItem(t, p, a, ticket, 1)
		second := requireLvbuReply(t, 1431, lvbu.Dispatch(ctx, playtestRequest(a, 1431, map[string]any{})))
		secondWins, _ := second["wins"].(int64)
		secondRounds, _ := second["battle_result"].([]any)
		secondMatch, err := d.MatchRewardFor(catalog, secondWins)
		if err != nil {
			t.Fatal(err)
		}
		response := lvbu.Dispatch(ctx, playtestRequest(a, 1432, map[string]any{}))
		if response.HTTPStatus != http.StatusOK {
			t.Fatalf("1432: %d %#v", response.HTTPStatus, response.Body)
		}
		replyconformance.Check(t, 1432, response.JSON)
		list, ok := response.JSON.([]map[string]any)
		if !ok || len(list) != 2 {
			t.Fatalf("1432 reply %#v", response.JSON)
		}
		if list[0]["wins"] != secondWins || list[1]["wins"] != wins || list[0]["record_id"] == "" {
			t.Fatalf("1432 order %#v", list)
		}
		firstList, _ := list[1]["list"].([]any)
		secondList, _ := list[0]["list"].([]any)
		if len(firstList) != len(rounds) || len(secondList) != len(secondRounds) {
			t.Fatalf("1432 round lists %#v", list)
		}
		recordID, err := ids.ParseUUID(list[0]["record_id"].(string))
		if err != nil {
			t.Fatal(err)
		}
		report := requireLvbuReply(t, 1433, lvbu.Dispatch(ctx, playtestRequest(a, 1433, map[string]any{"record_id": recordID.String(), "index": int64(1)})))
		entries, _ := report["report"].([]any)
		if len(entries) != 1 {
			t.Fatalf("1433 report %#v", report)
		}
		entry, _ := entries[0].(map[string]any)
		content, _ := entry["content"].(string)
		var decoded map[string]any
		if content == "" || json.Unmarshal([]byte(content), &decoded) != nil || decoded["fighter"] == nil {
			t.Fatalf("1433 content %q", content)
		}

		third := bornActor(t, p)
		setLvbuState(t, p, third, occurrence, func(*d.State) {})
		setLvbuScore(t, p, third, occurrence, 50)
		selfScore := match.Point + secondMatch.Point
		rank := requireLvbuReply(t, 1436, lvbu.Dispatch(ctx, playtestRequest(a, 1436, map[string]any{})))
		rows, _ := rank["list"].([]any)
		var ranked, ahead int64
		if err := p.Raw().QueryRow(ctx, "SELECT count(*) FILTER (WHERE score>0), count(*) FILTER (WHERE score>$3 OR (score=$3 AND player_id<$4)) FROM player_event_lvbu_state WHERE occurrence_id=$1 AND player_id<>$2",
			occurrence, int64(a.PlayerID), selfScore, int64(a.PlayerID)).Scan(&ranked, &ahead); err != nil {
			t.Fatal(err)
		}
		if rank["self_score"] != selfScore || int64(len(rows)) != ranked+1 || rank["self_rank"] != ahead+1 {
			t.Fatalf("1436 rank %#v want %d rows and rank %d", rank, ranked+1, ahead+1)
		}
		previous := int64(1 << 62)
		for index, raw := range rows {
			row, _ := raw.(map[string]any)
			score, _ := row["score"].(int64)
			if row["player_id"] == int64(0) || row["player_name"] == nil || row["avatar_id"] == int64(0) || row["conquer_lev"] == nil || score > previous {
				t.Fatalf("1436 row %d %#v", index, row)
			}
			previous = score
		}
	})

	t.Run("up hero raises the win reward", func(t *testing.T) {
		a := bornActor(t, p)
		seedLvbuHero(t, p, a, installed(t, p), 10001242, 10001242, 1, 5)
		grantLvbuItem(t, p, a, ticket, 1)
		lvbu := services.forActor(a)
		body := requireLvbuReply(t, 1431, lvbu.Dispatch(ctx, playtestRequest(a, 1431, map[string]any{})))
		wins, _ := body["wins"].(int64)
		match, err := d.MatchRewardFor(catalog, wins)
		if err != nil {
			t.Fatal(err)
		}
		want := d.RewardDollars(match.Dollars, 20)
		if body["dollars"] != want {
			t.Fatalf("up-hero dollars %#v want %d", body["dollars"], want)
		}
	})

	t.Run("report expires after the retention window", func(t *testing.T) {
		a := actor(t, p)
		grantLvbuItem(t, p, a, ticket, 1)
		lvbu := services.forActor(a)
		requireLvbuReply(t, 1431, lvbu.Dispatch(ctx, playtestRequest(a, 1431, map[string]any{})))
		response := lvbu.Dispatch(ctx, playtestRequest(a, 1432, map[string]any{}))
		list, _ := response.JSON.([]map[string]any)
		if len(list) != 1 {
			t.Fatalf("1432 reply %#v", response.JSON)
		}
		recordID := list[0]["record_id"].(string)
		identifier, err := ids.ParseUUID(recordID)
		if err != nil {
			t.Fatal(err)
		}
		expiredService := services.service
		expiredService.Timed.Binder.Time = lvbuFixedTime(time.Now().UTC().Add(16 * 24 * time.Hour))
		expired, err := expiredService.BattleReport(ctx, a, identifier, 1, op())
		if err != nil {
			t.Fatalf("expired report: %v", err)
		}
		rows, _ := expired["report"].([]any)
		entry, _ := rows[0].(map[string]any)
		if _, present := entry["content"]; present {
			t.Fatalf("expired report served %#v", entry)
		}
	})

	t.Run("records purge with the settled occurrence", func(t *testing.T) {
		a := actor(t, p)
		now := time.Now().UTC()
		initial, err := d.Initial(catalog, modes.Day(now))
		if err != nil {
			t.Fatal(err)
		}
		var definitionRevision int64
		if err := p.Raw().QueryRow(ctx, "SELECT definition_revision FROM event_occurrences WHERE id=$1", occurrence).Scan(&definitionRevision); err != nil {
			t.Fatal(err)
		}
		insert := func(settled time.Time) int64 {
			var id int64
			err := p.Raw().QueryRow(ctx, "INSERT INTO event_occurrences(logical_server_id,activity_id,definition_revision,starts_at,ends_at,claim_until,source,revision,settled_at,created_at)VALUES(1,1083,$6,$1,$2,$3,'OPERATOR',1,$4,$5) RETURNING id",
				now.Add(-30*24*time.Hour), now.Add(-29*24*time.Hour), now.Add(-28*24*time.Hour), settled, now, definitionRevision).Scan(&id)
			if err != nil {
				t.Fatal(err)
			}
			return id
		}
		old, recent := insert(now.Add(-16*24*time.Hour)), insert(now.Add(-14*24*time.Hour))
		store := eventstore.Store{}
		records := map[int64]ids.UUID{}
		for _, occurrenceID := range []int64{old, recent} {
			recordID, err := ids.NewUUID()
			if err != nil {
				t.Fatal(err)
			}
			records[occurrenceID] = recordID
			tr, err := p.Begin(ctx, tx.Options{Isolation: tx.Serializable})
			if err != nil {
				t.Fatal(err)
			}
			if err := store.SaveLvbuStateTx(ctx, tr, a.PlayerID, occurrenceID, initial, 0, now); err != nil {
				t.Fatal(err)
			}
			record := d.Record{ID: recordID, OccurrenceID: occurrenceID, PlayerID: a.PlayerID, CreatedAt: now, Wins: 1, Losses: 0, Dollars: 1000,
				Rounds: []d.Round{{PlayerName: "rival", SelfTeam: "1|2", EnemyTeam: "3|4", Star: 1}}}
			if err := store.InsertLvbuRecordTx(ctx, tr, record); err != nil {
				t.Fatal(err)
			}
			if err := tr.Commit(ctx); err != nil {
				t.Fatal(err)
			}
		}
		tr, err := p.Begin(ctx, tx.Options{Isolation: tx.Serializable})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := (appeventslvbu.Child{Store: store}).PurgeMinigameTx(ctx, tr, now.Add(-15*24*time.Hour), 500); err != nil {
			t.Fatal(err)
		}
		if err := tr.Commit(ctx); err != nil {
			t.Fatal(err)
		}
		for occurrenceID, want := range map[int64]bool{old: false, recent: true} {
			_, found, err := store.ReadLvbuRecordTx(ctx, p, a.PlayerID, records[occurrenceID])
			if err != nil || found != want {
				t.Fatalf("record of occurrence %d kept=%v want %v err=%v", occurrenceID, found, want, err)
			}
		}
	})

	t.Run("settlement mails rank rewards once", func(t *testing.T) {
		const server = identity.LogicalServerID(2)
		view := scheduleLvbuOn(t, p, int64(server), time.Now().UTC().Add(-25*time.Hour), "1d")
		players := make([]identity.ActorContext, 0, 11)
		scores := []int64{110, 100, 90, 80, 70, 60, 50, 40, 30, 20, 10}
		for _, score := range scores {
			player := bornActorOn(t, p, server)
			setLvbuState(t, p, player, view.ID, func(*d.State) {})
			setLvbuScore(t, p, player, view.ID, score)
			players = append(players, player)
		}
		stored, err := (eventstore.Store{}).OccurrenceTx(ctx, p, view.ID)
		if err != nil || stored == nil || stored.ClaimUntil == nil {
			t.Fatalf("occurrence %d: %v %#v", view.ID, err, stored)
		}
		at := stored.ClaimUntil.Add(time.Minute)
		jobs := appevents.Jobs{Runner: tx.Runner{DB: p}, Operations: operation.Factory{Clock: clock.System{}}, Store: eventstore.Store{}, Clock: clock.System{},
			Players: i4store.EventPlayerSource{}, Mail: appi5.SettlementMail{Store: i5store.Store{Queryer: p}}, Content: contentstore.Store{Queryer: p}, Modules: services.modules}
		settle := func(when time.Time) {
			currentOccurrence, err := (eventstore.Store{}).OccurrenceTx(ctx, p, view.ID)
			if err != nil || currentOccurrence == nil {
				t.Fatalf("read the occurrence: %v", err)
			}
			current, err := (operation.Factory{Clock: clock.Fixed{T: when}}).New(policy.Set{})
			if err != nil {
				t.Fatal(err)
			}
			if err := jobs.SettleOccurrence(ctx, current, *currentOccurrence, when); err != nil {
				t.Fatalf("settle: %v", err)
			}
		}
		settle(at)
		firstKey := fmt.Sprintf("event:%d:%d:lvbu:rank", view.ID, int64(players[0].PlayerID))
		secondKey := fmt.Sprintf("event:%d:%d:lvbu:rank", view.ID, int64(players[1].PlayerID))
		eleventhKey := fmt.Sprintf("event:%d:%d:lvbu:rank", view.ID, int64(players[10].PlayerID))
		type rankItem struct{ itemID, amount int64 }
		wantMail := map[string]struct {
			diamond int64
			items   []rankItem
		}{
			firstKey:    {200, []rankItem{{50009390, 1}, {120001205, 1}, {50009456, 1}}},
			secondKey:   {150, []rankItem{{50009390, 1}, {120001205, 1}, {50009456, 1}}},
			eleventhKey: {50, []rankItem{{120001205, 1}, {50005148, 30}}},
		}
		for key, want := range wantMail {
			var mails int64
			if err := p.Raw().QueryRow(ctx, "SELECT count(*) FROM mail_records WHERE source_kind=$1 AND source_key=$2", appeventslvbu.TournamentRankSourceKind, key).Scan(&mails); err != nil {
				t.Fatal(err)
			}
			if mails != 1 {
				t.Fatalf("rank mail %q count %d", key, mails)
			}
			rows, err := p.Raw().Query(ctx, "SELECT grant_line_kind, COALESCE(resource_key,''), COALESCE(item_id,0), amount FROM mail_attachments attachment JOIN mail_records record ON record.mail_uuid=attachment.mail_uuid WHERE record.source_key=$1 ORDER BY ordinal", key)
			if err != nil {
				t.Fatal(err)
			}
			diamond := int64(0)
			items := []rankItem{}
			for rows.Next() {
				var kind, resource string
				var itemID, amount int64
				if err := rows.Scan(&kind, &resource, &itemID, &amount); err != nil {
					t.Fatal(err)
				}
				switch kind {
				case "SCALAR_CURRENCY":
					if resource != "crystal" {
						t.Fatalf("rank mail %q scalar %q", key, resource)
					}
					diamond += amount
				case "STACK_ITEM":
					items = append(items, rankItem{itemID, amount})
				default:
					t.Fatalf("rank mail %q line %q", key, kind)
				}
			}
			if err := rows.Err(); err != nil {
				t.Fatal(err)
			}
			if diamond != want.diamond || !reflect.DeepEqual(items, want.items) {
				t.Fatalf("rank mail %q diamond %d items %+v want %d %+v", key, diamond, items, want.diamond, want.items)
			}
		}
		exec(t, p, "UPDATE event_occurrences SET settled_at=NULL WHERE id=$1", view.ID)
		settle(at.Add(time.Minute))
		for _, key := range []string{firstKey, secondKey, eleventhKey} {
			var mails int64
			if err := p.Raw().QueryRow(ctx, "SELECT count(*) FROM mail_records WHERE source_kind=$1 AND source_key=$2", appeventslvbu.TournamentRankSourceKind, key).Scan(&mails); err != nil {
				t.Fatal(err)
			}
			if mails != 1 {
				t.Fatalf("a rerun mailed rank %q again: %d", key, mails)
			}
		}
	})
}

// TestStartChoiceConformanceLvbuTournament is START_REPLAY_GUARD_V1 ruling 2 for
// ModeLvbuTournament: the round teams are the server-chosen lineup frozen at
// START, and a same-stage START replays the stored attempt whatever battle the
// caller offers.
func TestStartChoiceConformanceLvbuTournament(t *testing.T) {
	p := pool(t)
	revision := installed(t, p)
	fight := lvbuL3Combat(t, p)
	a := actor(t, p)
	opContext, err := (operation.Factory{Clock: clock.System{}}).New(policy.Set{})
	if err != nil {
		t.Fatal(err)
	}
	timed, err := (appgen.Binder{Time: pg.AuthoritativeTime{Queryer: p}}).Bind(ctx, opContext)
	if err != nil {
		t.Fatal(err)
	}
	locator := cd.Locator{DomainKind: d.TournamentFamily, AuthorityScope: "1", DomainLocator: "conformance:1"}
	fingerprint := sha256.Sum256([]byte("i11a-lvbu-tournament-conformance"))
	request := func(wave int64) combat.StartRequest {
		return combat.StartRequest{Mode: cd.ModeLvbuTournament, Actor: a, Locator: locator, GenerationRef: "LVBU_TOURNAMENT_CONFORMANCE",
			StartFingerprint: hex.EncodeToString(fingerprint[:]), ResultDeadline: timed.DecisionAt().Add(time.Minute),
			Battle: combat.BattleRequest{CampaignType: d.TournamentCampaignType, BattleID: d.TournamentBattleID, TeamA: lvbuConformanceTeam([]int64{10001001, 10001002}), WavesB: [][]combat.Participant{lvbuConformanceTeam([]int64{wave})}, Context: &cd.BattleContext{Transform: d.TournamentTemplateProfileID}}}
	}
	scope := func(transaction tx.Tx) ca.CoherentReadScope {
		coherent, err := ca.NewCoherentReadScope(tx.Scope{Tx: transaction, Operation: timed.Operation(), Attempt: 1, Options: tx.Options{Isolation: tx.Serializable}}, revision, timed.DecisionAt())
		if err != nil {
			t.Fatal(err)
		}
		return coherent
	}
	first, err := p.Begin(ctx, tx.Options{Isolation: tx.Serializable})
	if err != nil {
		t.Fatal(err)
	}
	started, err := fight.StartManyTx(ctx, first, scope(first), []combat.StartRequest{request(10001003)})
	if err != nil {
		t.Fatalf("first START: %v", err)
	}
	if err := first.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	second, err := p.Begin(ctx, tx.Options{Isolation: tx.Serializable})
	if err != nil {
		t.Fatal(err)
	}
	defer second.Rollback(ctx)
	replayed, err := fight.StartManyTx(ctx, second, scope(second), []combat.StartRequest{request(10001004)})
	if err != nil {
		t.Fatalf("second START: %v", err)
	}
	if len(started) != 1 || len(replayed) != 1 || !replayed[0].Replayed || replayed[0].Attempt.ID != started[0].Attempt.ID {
		t.Fatalf("a same-stage START did not replay the frozen attempt: %+v %+v", started, replayed)
	}
}

func lvbuConformanceTeam(tableIDs []int64) []combat.Participant {
	out := make([]combat.Participant, 0, len(tableIDs))
	for _, tableID := range tableIDs {
		out = append(out, combat.Participant{Origin: cd.Template, Kind: cd.HeroActor, Identity: tableID, TemplateParams: d.TournamentTemplate(tableID)})
	}
	return out
}

func countTournamentLosses(rounds []any) int64 {
	losses := int64(0)
	for _, raw := range rounds {
		round, _ := raw.(map[string]any)
		if star, _ := round["star"].(int64); star == 0 {
			losses++
		}
	}
	return losses
}

// lvbuFixedTime is the decision clock of the expired-report read.
type lvbuFixedTime time.Time

func (f lvbuFixedTime) Now(context.Context) (time.Time, error) { return time.Time(f).UTC(), nil }

// sameLvbuJSON compares two replies by value; a replay returns the stored JSON
// as maps, so key order alone differs from the first typed reply.
func sameLvbuJSON(t *testing.T, left, right any) bool {
	t.Helper()
	var first, second any
	leftRaw, _ := json.Marshal(left)
	rightRaw, _ := json.Marshal(right)
	if json.Unmarshal(leftRaw, &first) != nil || json.Unmarshal(rightRaw, &second) != nil {
		t.Fatal("reply is not JSON")
	}
	return reflect.DeepEqual(first, second)
}

// lvbuFixedRounds fixes the combat result of each staged tournament round so a
// native test can pin the win and the loss reward branch. START, the terminal
// settlement, the ticket debit, the grant, the score and the record still run
// the production path; only the battle entropy is replaced.
type lvbuFixedRounds struct {
	appeventslvbu.CombatPort
	pool  *pg.Pool
	stars []int64
}

// ResolveBatchForClientBattle keeps the fixed stars on the request-path wave
// (T0089): without it the promoted production method would resolve the real
// battles and the pinned reward rows would no longer be fixed.
func (f lvbuFixedRounds) ResolveBatchForClientBattle(c context.Context, op operation.Context, attempts []ids.UUID, _ combat.ClientBattleDecision) ([]combat.Resolved, error) {
	resolved := make([]combat.Resolved, len(attempts))
	for index, attempt := range attempts {
		current, err := f.Resolve(c, op, attempt)
		if err != nil {
			return nil, err
		}
		resolved[index] = current
	}
	return resolved, nil
}

func (f lvbuFixedRounds) Resolve(c context.Context, op operation.Context, attemptID ids.UUID) (combat.Resolved, error) {
	attempt, found, err := (combatstore.Store{}).ReadAttemptTx(c, f.pool, attemptID)
	if err != nil {
		return combat.Resolved{}, err
	}
	if !found {
		return combat.Resolved{}, combat.ErrAttemptNotFound
	}
	locator := attempt.Locator.DomainLocator
	round, err := strconv.ParseInt(locator[strings.LastIndexByte(locator, ':')+1:], 10, 64)
	if err != nil || round < 1 || round > int64(len(f.stars)) {
		return combat.Resolved{}, fmt.Errorf("fixed round %q", locator)
	}
	report := []byte(fmt.Sprintf(`{"fighter":{},"round":%q}`, locator))
	resolution := cd.Resolution{AttemptID: attempt.ID.String(), SnapshotHash: attempt.SnapshotHash, RulesCorpusID: attempt.RulesCorpusID,
		Outcome: cd.Outcome{Star: f.stars[round-1]}, ReportSHA256: cd.ReportHash(report), ReportBytes: int64(len(report)), ReportEncoding: cd.ReportEncoding}
	hash, _, err := resolution.Hash()
	if err != nil {
		return combat.Resolved{}, err
	}
	transaction, err := f.pool.Begin(c, tx.Options{Isolation: tx.ReadCommitted})
	if err != nil {
		return combat.Resolved{}, err
	}
	defer transaction.Rollback(c)
	store := combatstore.Store{}
	if err := store.InsertResolutionTx(c, transaction, hash, resolution, report); err != nil {
		return combat.Resolved{}, err
	}
	next, err := attempt.Resolve(hash)
	if err != nil {
		return combat.Resolved{}, err
	}
	if err := store.SaveAttemptTx(c, transaction, next, attempt.StateVersion); err != nil {
		return combat.Resolved{}, err
	}
	if err := transaction.Commit(c); err != nil {
		return combat.Resolved{}, err
	}
	return combat.Resolved{Attempt: next, Resolution: resolution, Report: report}, nil
}

// TestEventLvbuL3TournamentRewardRows pins the currency and score of every
// activity_lvbu_match row on a fixed win/loss stream, through 1431's
// production ticket, grant, score and record writes. The client result window
// prints base = dollars/(1+rate) (LvbuWorldCampusResultWindow.lua:90-107), so
// each case also checks that the reply divides back to the table dollars.
func TestEventLvbuL3TournamentRewardRows(t *testing.T) {
	p := pool(t)
	revision := installed(t, p)
	deployEventsDefinition(t, p, 1083)
	scheduleLvbu(t, p, time.Now().UTC().Add(-time.Hour))
	fixture := lvbuL3Services(t, p)
	occurrence := lvbuOccurrence(t, p, 1)
	ticket := int64(50001317)

	play := func(t *testing.T, a identity.ActorContext, stars []int64) map[string]any {
		t.Helper()
		fixed := fixture.service
		fixed.Combat = lvbuFixedRounds{CombatPort: fixture.service.Combat, pool: p, stars: stars}
		lvbu := stockruntime.LvbuDispatcher{Service: fixed}
		lvbu.Authority = playtestAuthority{a}
		return requireLvbuReply(t, 1431, lvbu.Dispatch(ctx, playtestRequest(a, 1431, map[string]any{})))
	}

	// activity_lvbu_match.lua:9-62. A run stops at 8 wins or 2 losses; the
	// draws after the stop only fill the wave that crossed it.
	runs := []struct {
		wins, losses   int64
		stars          []int64
		dollars, point int64
	}{
		{0, 2, []int64{0, 0, 0, 0, 0, 0, 0, 0, 0}, 1000, 1},
		{1, 2, []int64{1, 0, 0, 0, 0, 0, 0, 0, 0}, 50000, 2},
		{2, 2, []int64{1, 1, 0, 0, 0, 0, 0, 0, 0}, 100000, 3},
		{3, 2, []int64{1, 1, 1, 0, 0, 0, 0, 0, 0}, 150000, 4},
		{4, 2, []int64{1, 1, 1, 1, 0, 0, 0, 0, 0}, 200000, 5},
		{5, 2, []int64{1, 1, 1, 1, 1, 0, 0, 0, 0}, 300000, 6},
		{6, 2, []int64{1, 1, 1, 1, 1, 1, 0, 0, 0}, 400000, 8},
		{7, 2, []int64{1, 1, 1, 1, 1, 1, 1, 0, 0}, 500000, 10},
		{8, 0, []int64{1, 1, 1, 1, 1, 1, 1, 1, 0}, 800000, 15},
	}
	for _, run := range runs {
		t.Run(fmt.Sprintf("%d_wins_%d_losses", run.wins, run.losses), func(t *testing.T) {
			a := bornActor(t, p)
			grantLvbuItem(t, p, a, ticket, 1)
			beforeCoin, beforeCrystal := currencyAmount(t, p, a, "lvbu_coin"), currencyAmount(t, p, a, "crystal")
			beforeStacks := lvbuStackQuantities(t, p, a)
			body := play(t, a, run.stars)
			if body["wins"] != run.wins || body["dollars"] != run.dollars {
				t.Fatalf("reply wins/dollars %#v want %d/%d", body, run.wins, run.dollars)
			}
			rounds, _ := body["battle_result"].([]any)
			if int64(len(rounds)) != run.wins+run.losses {
				t.Fatalf("rounds %d want %d", len(rounds), run.wins+run.losses)
			}
			for index, raw := range rounds {
				round, _ := raw.(map[string]any)
				if round["star"] != run.stars[index] {
					t.Fatalf("round %d star %#v want %d", index+1, round["star"], run.stars[index])
				}
			}
			if got := currencyAmount(t, p, a, "lvbu_coin") - beforeCoin; got != run.dollars {
				t.Fatalf("lvbu_coin grant %d want %d", got, run.dollars)
			}
			if got := currencyAmount(t, p, a, "crystal"); got != beforeCrystal {
				t.Fatalf("crystal %d want %d", got, beforeCrystal)
			}
			afterStacks := lvbuStackQuantities(t, p, a)
			for itemID, quantity := range beforeStacks {
				want := quantity
				if itemID == ticket {
					want--
				}
				if afterStacks[itemID] != want {
					t.Fatalf("item %d after the run %d want %d", itemID, afterStacks[itemID], want)
				}
			}
			for itemID, quantity := range afterStacks {
				if _, present := beforeStacks[itemID]; !present && quantity != 0 {
					t.Fatalf("unexpected item %d x%d", itemID, quantity)
				}
			}
			var wins, losses, dollars int64
			if err := p.Raw().QueryRow(ctx, "SELECT wins,losses,dollars FROM player_event_lvbu_record WHERE player_id=$1 AND occurrence_id=$2", int64(a.PlayerID), occurrence).Scan(&wins, &losses, &dollars); err != nil {
				t.Fatal(err)
			}
			if wins != run.wins || losses != run.losses || dollars != run.dollars {
				t.Fatalf("record %d/%d/%d want %d/%d/%d", wins, losses, dollars, run.wins, run.losses, run.dollars)
			}
			_, score, found, err := (eventstore.Store{}).ReadLvbuStateTx(ctx, p, a.PlayerID, occurrence)
			if err != nil || !found || score != run.point {
				t.Fatalf("score %d want %d found=%v err=%v", score, run.point, found, err)
			}
		})
	}

	// misc.lua:7552-7562 rates by the up hero's star (5 stars = 20%, 3 = 5%).
	t.Run("up_hero_rate_scales_a_win", func(t *testing.T) {
		a := bornActor(t, p)
		seedLvbuHero(t, p, a, revision, 10001242, 10001242, 1, 5)
		grantLvbuItem(t, p, a, ticket, 1)
		before := currencyAmount(t, p, a, "lvbu_coin")
		body := play(t, a, []int64{1, 1, 1, 1, 1, 1, 1, 1, 0})
		if body["wins"] != int64(8) || body["dollars"] != int64(960000) {
			t.Fatalf("up-hero win %#v", body)
		}
		if got := currencyAmount(t, p, a, "lvbu_coin") - before; got != 960000 {
			t.Fatalf("up-hero win grant %d", got)
		}
		if base := body["dollars"].(int64) * 100 / 120; base != 800000 {
			t.Fatalf("client base %d want the 800000 table row", base)
		}
	})
	t.Run("up_hero_rate_scales_a_loss", func(t *testing.T) {
		a := bornActor(t, p)
		seedLvbuHero(t, p, a, revision, 10001242, 10001242, 1, 3)
		grantLvbuItem(t, p, a, ticket, 1)
		before := currencyAmount(t, p, a, "lvbu_coin")
		body := play(t, a, []int64{0, 0, 0, 0, 0, 0, 0, 0, 0})
		if body["wins"] != int64(0) || body["dollars"] != int64(1050) {
			t.Fatalf("up-hero loss %#v", body)
		}
		if got := currencyAmount(t, p, a, "lvbu_coin") - before; got != 1050 {
			t.Fatalf("up-hero loss grant %d", got)
		}
		if base := body["dollars"].(int64) * 100 / 105; base != 1000 {
			t.Fatalf("client base %d want the 1000 table row", base)
		}
	})
}

// TestT0126LvbuStaleRunReplacedNative is BUGS #165: a paid tournament run whose
// client jobs expired under fallback NONE used to be resumed forever, so every
// 1431 tap answered a permanent failure. The start path must close the stale
// attempts, keep the paid admission (no second ticket), remove the record and
// stage a fresh run; a run whose attempts are still live still resumes.
func TestT0126LvbuStaleRunReplacedNative(t *testing.T) {
	p := pool(t)
	installed(t, p)
	deployEventsDefinition(t, p, 1083)
	scheduleLvbu(t, p, time.Now().UTC().Add(-time.Hour))
	services := lvbuL3Services(t, p)
	occurrence := lvbuOccurrence(t, p, 1)
	actor := actor(t, p)
	ticket := int64(50001317)
	grantLvbuItem(t, p, actor, ticket, 1)

	// The failing harness route: CLIENT with fallback NONE, so an expired job is
	// a permanent failure instead of a silent server fallback.
	current, found, err := (combatstore.Store{}).RouteTuningCurrentTx(ctx, p, false)
	if err != nil || !found {
		t.Fatalf("route tuning found=%v err=%v", found, err)
	}
	t.Cleanup(func() { t0069Route(t, p, func(tuning *cd.RouteTuning) { *tuning = current.Tuning }) })
	t0069Route(t, p, func(tuning *cd.RouteTuning) {
		tuning.Default = cd.RouteClient
		tuning.Fallback = cd.RouteFallbackNone
		tuning.Modes = map[cd.ModeKey]cd.Route{}
		tuning.JobDeadlineSeconds = cd.MaxJobDeadlineSeconds
	})
	header := t0075HeaderContext(t)
	driver, ok := services.service.Combat.(combat.Service)
	if !ok {
		t.Fatalf("lvbu combat service is %T", services.service.Combat)
	}

	// 1. The run is admitted: nine rounds stage and the first wave defers. The
	// ticket is debited at admission.
	_, err = services.service.Battle(header, actor, op())
	deferred := t0069Deferral(t, err)
	if len(deferred.Jobs) != cd.ClientBatchMax {
		t.Fatalf("the first wave carries %d jobs", len(deferred.Jobs))
	}
	pending, found, err := (eventstore.Store{}).ReadPendingLvbuRecordTx(ctx, p, actor.PlayerID, occurrence)
	if err != nil || !found || len(pending.Rounds) != d.TournamentRounds {
		t.Fatalf("pending run found=%v rounds=%d err=%v", found, len(pending.Rounds), err)
	}
	if got := lvbuItemCount(t, p, actor, ticket); got != 0 {
		t.Fatalf("ticket after admission %d", got)
	}

	// 2. Every job expires under fallback NONE. The next re-send issues the
	// ninth round, and the re-send after it records the permanent failure on
	// every attempt: the run can no longer resolve and the request fails
	// (BUGS #165).
	for _, job := range deferred.Jobs {
		t0097ExpireDeadline(t, p, job.AttemptID)
	}
	_, err = services.service.Battle(header, actor, op())
	ninth := t0069Deferral(t, err)
	if len(ninth.Jobs) != 1 {
		t.Fatalf("the re-send issued %d jobs", len(ninth.Jobs))
	}
	t0097ExpireDeadline(t, p, ninth.Jobs[0].AttemptID)
	if _, err = services.service.Battle(header, actor, op()); err == nil || combat.IsClientBattleRequired(err) {
		t.Fatalf("the stale run still resolves: %v", err)
	}
	stale := t0126Attempts(t, p, actor.PlayerID)
	if len(stale) != d.TournamentRounds {
		t.Fatalf("stale run attempts %d", len(stale))
	}
	for _, attemptID := range stale {
		attempt := t0066ReadAttempt(t, p, attemptID)
		if attempt.State != cd.Staged || attempt.ResolverStatus != cd.ResolverPermanentFailed {
			t.Fatalf("stale attempt %s state=%s status=%s", attemptID, attempt.State, attempt.ResolverStatus)
		}
	}

	// 3. The next tap replaces the dead run: the stale attempts close, the
	// record stops being the resume point, the fresh run keeps the paid
	// admission, and its first wave defers.
	_, err = services.service.Battle(header, actor, op())
	fresh := t0069Deferral(t, err)
	if len(fresh.Jobs) != cd.ClientBatchMax {
		t.Fatalf("the fresh wave carries %d jobs", len(fresh.Jobs))
	}
	for _, job := range fresh.Jobs {
		for _, staleID := range stale {
			if job.AttemptID == staleID {
				t.Fatalf("the fresh wave reissued the stale attempt %s", staleID)
			}
		}
	}
	if _, found, err := (eventstore.Store{}).ReadLvbuRecordTx(ctx, p, actor.PlayerID, pending.ID); err != nil || found {
		t.Fatalf("the stale record survived: found=%v err=%v", found, err)
	}
	replacement, found, err := (eventstore.Store{}).ReadPendingLvbuRecordTx(ctx, p, actor.PlayerID, occurrence)
	if err != nil || !found || replacement.ID == pending.ID {
		t.Fatalf("replacement pending ID=%s old=%s found=%v err=%v", replacement.ID, pending.ID, found, err)
	}
	for _, attemptID := range stale {
		attempt := t0066ReadAttempt(t, p, attemptID)
		if attempt.State != cd.Terminal || attempt.TerminalKind != "LVBU_TOURNAMENT_EXPIRED" {
			t.Fatalf("stale attempt %s closed as %s/%s", attemptID, attempt.State, attempt.TerminalKind)
		}
	}
	if got := lvbuItemCount(t, p, actor, ticket); got != 0 {
		t.Fatalf("the replacement debited a second ticket: %d", got)
	}

	// 4. A re-send with the fresh run still live resumes it: the same jobs and
	// no new attempts.
	_, err = services.service.Battle(header, actor, op())
	again := t0069Deferral(t, err)
	t0089SameJobSet(t, fresh.Jobs, again.Jobs)
	if live := t0126Attempts(t, p, actor.PlayerID); len(live) != 2*d.TournamentRounds {
		t.Fatalf("attempts after the resume %d", len(live))
	}

	// 5. The fresh run plays out normally and settles once.
	t0089CannedUploadJobs(t, driver, actor, fresh.Jobs, []int64{0, 2, 2, 2, 2, 2, 2, 2})
	_, err = services.service.Battle(header, actor, op())
	last := t0069Deferral(t, err)
	if len(last.Jobs) != 1 {
		t.Fatalf("the deciding wave carries %d jobs", len(last.Jobs))
	}
	t0089CannedUploadJobs(t, driver, actor, last.Jobs, []int64{2})
	body, err := services.service.Battle(header, actor, op())
	if err != nil {
		t.Fatalf("settled replacement: %v", err)
	}
	if wins, _ := body["wins"].(int64); wins != 8 {
		t.Fatalf("replacement wins=%v body=%#v", body["wins"], body)
	}
	records, err := services.service.RecordList(ctx, actor, op())
	if err != nil || len(records) != 1 {
		t.Fatalf("record list %d err=%v", len(records), err)
	}
	if got := lvbuItemCount(t, p, actor, ticket); got != 0 {
		t.Fatalf("ticket after the replacement run %d", got)
	}
}

// t0126Attempts lists one player's LVBU attempts, oldest first.
func t0126Attempts(t *testing.T, p *pg.Pool, player identity.PlayerID) []ids.UUID {
	t.Helper()
	rows, err := p.Raw().Query(ctx, "SELECT attempt_id::text FROM combat_attempts WHERE domain_kind='LVBU_TOURNAMENT' AND actor_player_id=$1 ORDER BY started_at, attempt_id", int64(player))
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	out := []ids.UUID{}
	for rows.Next() {
		var raw string
		if err := rows.Scan(&raw); err != nil {
			t.Fatal(err)
		}
		identifier, err := ids.ParseUUID(raw)
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, identifier)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}
