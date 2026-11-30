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
	"gxb.local/backend/v2/internal/content/combatcorpus"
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

func lvbuL3Combat(t *testing.T, p *pg.Pool) combat.Service {
	t.Helper()
	corpus, err := combatcorpus.Load()
	if err != nil {
		t.Fatal(err)
	}
	return combat.Service{Rules: corpus, Keys: combatKeys{}, Worker: combatLauncher(t), Store: combatstore.Store{},
		Content: contentstore.Store{Queryer: p}, Runner: tx.Runner{DB: p}, Fresh: p}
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
	modules, err := appevents.NewModules(append(appevents.CoreModules(), appeventslvbu.Module(eventstore.Store{}, content, appi5.SettlementMail{Store: values}))...)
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
	modules, err := appevents.NewModules(append(appevents.CoreModules(), appeventslvbu.Module(eventstore.Store{}, contentstore.Store{Queryer: p}, appi5.SettlementMail{Store: i5store.Store{Queryer: p}}))...)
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
		first, second := bornActorOn(t, p, server), bornActorOn(t, p, server)
		for player, score := range map[identity.ActorContext]int64{first: 30, second: 10} {
			setLvbuState(t, p, player, view.ID, func(*d.State) {})
			setLvbuScore(t, p, player, view.ID, score)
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
		firstKey := fmt.Sprintf("event:%d:%d:lvbu:rank", view.ID, int64(first.PlayerID))
		secondKey := fmt.Sprintf("event:%d:%d:lvbu:rank", view.ID, int64(second.PlayerID))
		for key, want := range map[string]int64{firstKey: 200, secondKey: 150} {
			var mails, diamond, attachments int64
			if err := p.Raw().QueryRow(ctx, "SELECT count(*) FROM mail_records WHERE source_kind=$1 AND source_key=$2", appeventslvbu.TournamentRankSourceKind, key).Scan(&mails); err != nil {
				t.Fatal(err)
			}
			if mails != 1 {
				t.Fatalf("rank mail %q count %d", key, mails)
			}
			if err := p.Raw().QueryRow(ctx, "SELECT COALESCE(sum(amount) FILTER (WHERE grant_line_kind='SCALAR_CURRENCY' AND resource_key='crystal'),0), count(*) FROM mail_attachments attachment JOIN mail_records record ON record.mail_uuid=attachment.mail_uuid WHERE record.source_key=$1", key).Scan(&diamond, &attachments); err != nil {
				t.Fatal(err)
			}
			if diamond != want || attachments != 4 {
				t.Fatalf("rank mail %q diamond %d attachments %d", key, diamond, attachments)
			}
		}
		exec(t, p, "UPDATE event_occurrences SET settled_at=NULL WHERE id=$1", view.ID)
		settle(at.Add(time.Minute))
		for _, key := range []string{firstKey, secondKey} {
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
