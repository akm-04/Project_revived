//go:build postgres

package playerdisplay_test

import (
	"encoding/json"
	"strconv"
	"strings"
	"testing"
	"time"

	"gxb.local/backend/v2/internal/adapters/postgres"
	"gxb.local/backend/v2/internal/adapters/postgres/commerceprivilegestore"
	"gxb.local/backend/v2/internal/adapters/postgres/contentstore"
	"gxb.local/backend/v2/internal/adapters/postgres/eventstore"
	"gxb.local/backend/v2/internal/adapters/postgres/i4store"
	"gxb.local/backend/v2/internal/adapters/postgres/i5store"
	"gxb.local/backend/v2/internal/adapters/postgres/kernelstore"
	"gxb.local/backend/v2/internal/adapters/postgres/rankingstore"
	"gxb.local/backend/v2/internal/adapters/stockruntime"
	"gxb.local/backend/v2/internal/application/activitydirectory"
	"gxb.local/backend/v2/internal/application/commerceprivilege"
	appevents "gxb.local/backend/v2/internal/application/events"
	appwavee10f "gxb.local/backend/v2/internal/application/events/wavee10f"
	appeventswavee8d2 "gxb.local/backend/v2/internal/application/events/wavee8d2"
	appgen "gxb.local/backend/v2/internal/application/generation"
	appi5 "gxb.local/backend/v2/internal/application/i5"
	"gxb.local/backend/v2/internal/application/operator"
	eventscontent "gxb.local/backend/v2/internal/content/events"
	"gxb.local/backend/v2/internal/domain/events/wavee10f"
	"gxb.local/backend/v2/internal/domain/identity"
	eventranking "gxb.local/backend/v2/internal/domain/ranking"
	"gxb.local/backend/v2/internal/foundation/clock"
	"gxb.local/backend/v2/internal/foundation/ids"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/policy"
	"gxb.local/backend/v2/internal/foundation/tx"
)

var waveE10FActivityIDs = []int64{wavee10f.CombatPowerRankingActivityID, wavee10f.NewServerPushActivityID}

func waveE10FModules(t *testing.T, p *postgres.Pool) appevents.Modules {
	t.Helper()
	child := func(activityID int64) *appwavee10f.Child {
		return &appwavee10f.Child{
			ActivityID: activityID, BoardPolicy: eventranking.TopForceBoard.Policy,
			Rankings: eventstore.RankingBridge{Store: rankingstore.Store{}},
			Profiles: i4store.PlayerDirectoryReader{},
			Claims:   eventstore.Store{}, Gifts: eventstore.ContentGifts{},
			Rewards:     eventstore.ContentCatalogue{},
			Definitions: eventstore.Store{}, Occurrences: eventstore.Store{},
			Mail: appi5.SettlementMail{Store: i5store.Store{Queryer: p}},
		}
	}
	modules, err := appevents.NewModules(append(appevents.CoreModules(),
		appwavee10f.Module(child(wavee10f.CombatPowerRankingActivityID)),
		appwavee10f.Module(child(wavee10f.NewServerPushActivityID)))...)
	if err != nil {
		t.Fatal(err)
	}
	return modules
}

// waveE10FDeployAndSchedule deploys the shipped definition and schedules it on
// one server at a chosen instant.
func waveE10FDeployAndSchedule(t *testing.T, p *postgres.Pool, modules appevents.Modules, activityID int64, server int64, duration string, start time.Time) {
	t.Helper()
	files, err := eventscontent.Definitions()
	if err != nil {
		t.Fatal(err)
	}
	var body json.RawMessage
	for _, file := range files {
		if file.Name == strconv.FormatInt(activityID, 10)+".json" {
			body = file.Body
		}
	}
	if body == nil {
		t.Fatalf("no shipped definition %d", activityID)
	}
	key, err := ids.NewUUID()
	if err != nil {
		t.Fatal(err)
	}
	command, err := operator.NewCommand("events.definition.deploy", operator.Envelope{Principal: "root", Role: operator.RoleRoot, Scope: "global", Reason: "T0076-E10F native", SemanticKey: key.String()}, body)
	if err != nil {
		t.Fatal(err)
	}
	outcome, err := extensionBus(t, p, modules).Execute(ctx, command)
	if err != nil || outcome.State != operator.StateApplied {
		t.Fatalf("deploy %d: %v %s %s", activityID, err, outcome.State, outcome.Result)
	}
	payload, _ := json.Marshal(map[string]any{
		"activity_id": activityID, "logical_server_ids": []int64{server},
		"duration": duration, "start": start.UTC().Format(time.RFC3339),
	})
	key, _ = ids.NewUUID()
	command, err = operator.NewCommand("events.schedule", operator.Envelope{Principal: "root", Role: operator.RoleRoot, Scope: "global", Reason: "T0076-E10F native", SemanticKey: key.String()}, payload)
	if err != nil {
		t.Fatal(err)
	}
	outcome, err = extensionBus(t, p, modules).Execute(ctx, command)
	if err != nil || outcome.State != operator.StateApplied {
		t.Fatalf("schedule %d: %v %s %s", activityID, err, outcome.State, outcome.Result)
	}
}

func waveE10FActivity(t *testing.T, p *postgres.Pool, a identity.ActorContext, modules appevents.Modules) stockruntime.ActivityDispatcher {
	t.Helper()
	registrations := appevents.ActivityRegistrations(eventstore.Store{}, p, nil, modules, waveE10FActivityIDs)
	registry, err := activitydirectory.NewRegistry(registrations, nil)
	if err != nil {
		t.Fatal(err)
	}
	runtime := activitydirectory.Runtime{Directory: activitydirectory.Directory{Registry: registry}, Time: postgres.AuthoritativeTime{Queryer: p}}
	return stockruntime.ActivityDispatcher{Authority: playtestAuthority{a}, Service: runtime, Reads: tx.Runner{DB: p}, Levels: i4store.PlayerDirectoryReader{}}
}

// waveE10FScore stores one top-five-force board row, exactly the shape the
// ranking refresh job writes.
func waveE10FScore(t *testing.T, p *postgres.Pool, server identity.LogicalServerID, player identity.PlayerID, score int64) {
	t.Helper()
	at := time.Now().UTC().Truncate(time.Second)
	revision := strings.Repeat("a", 64)
	row := eventranking.ScoreRow{
		Policy: eventranking.TopForceBoard.Policy, Server: server, Player: player, Score: score,
		ScoreSince: at.Add(-time.Hour), Revision: revision,
		Metric: eventranking.BoardMetric{Player: player, Owner: eventranking.TopForceBoard.SourceOwner, Policy: eventranking.TopForceBoard.SourcePolicy,
			Semantics: eventranking.TopForceBoard.SourceSemantics, Revision: revision, PopulationDigest: strings.Repeat("b", 64),
			FieldID: eventranking.TopForceBoard.FieldID, Value: score, SourceVersion: 1, PopulationVersion: 1, ObservedAt: at},
		UpdatedAt: at,
	}
	transaction, err := p.Begin(ctx, tx.Options{Isolation: tx.ReadCommitted})
	if err != nil {
		t.Fatal(err)
	}
	defer transaction.Rollback(ctx)
	if err := (rankingstore.Store{}).UpsertScoreRowTx(ctx, transaction, row); err != nil {
		t.Fatal(err)
	}
	if err := transaction.Commit(ctx); err != nil {
		t.Fatal(err)
	}
}

func waveE10FCharge(t *testing.T, p *postgres.Pool) commerceprivilege.Charge {
	t.Helper()
	resolver := appwavee10f.PackResolver{
		Occurrences: eventstore.Store{}, Claims: eventstore.Store{},
		Gifts: eventstore.ContentGifts{}, Definitions: eventstore.Store{},
	}
	router := appeventswavee8d2.Router{Resolvers: []appeventswavee8d2.PackResolver{resolver}, Fallback: waveE8D2RefusePacks{}}
	content := contentstore.Store{Queryer: p}
	values := i5store.Store{Queryer: p}
	i5svc := compositeI5(p)
	return commerceprivilege.Charge{
		Timed:       appgen.TimedRunner{Binder: appgen.Binder{Time: postgres.AuthoritativeTime{Queryer: p}}, Runner: tx.Runner{DB: p}},
		Fresh:       p,
		Fence:       values,
		Facts:       appi5.ObjectiveFacts{Owner: i5svc, Open: values},
		Store:       commerceprivilegestore.Store{},
		Content:     content,
		EventPacks:  router,
		Grants:      i5svc,
		Effects:     appi5.PrivilegeTransitionOwner{Store: values, Content: content},
		Directory:   i4store.DirectoryLevelProjection{},
		Receipts:    kernelstore.Store{},
		ReceiptRead: kernelstore.Reader{Queryer: p},
	}
}

func waveE10FItemQuantity(t *testing.T, p *postgres.Pool, a identity.ActorContext, item int64) int64 {
	t.Helper()
	var quantity int64
	if err := p.Raw().QueryRow(ctx, `SELECT COALESCE(SUM(quantity), 0) FROM player_item_stacks WHERE player_id=$1 AND item_id=$2`, int64(a.PlayerID), item).Scan(&quantity); err != nil {
		t.Fatal(err)
	}
	return quantity
}

func waveE10FRankRows(t *testing.T, value any) []map[string]any {
	t.Helper()
	rows, ok := value.([]any)
	if !ok {
		t.Fatalf("rank_list = %#v, want an array", value)
	}
	out := make([]map[string]any, 0, len(rows))
	for _, row := range rows {
		typed, ok := row.(map[string]any)
		if !ok {
			t.Fatalf("rank row = %#v", row)
		}
		out = append(out, typed)
	}
	return out
}

func TestEventWaveE10FNative(t *testing.T) {
	p := pool(t)
	revision := installed(t, p)
	modules := waveE10FModules(t, p)
	now := time.Now().UTC().Truncate(time.Second)

	// 1196 on server 1 is running; its board is read through the real rank
	// bridge from stored top-five-force rows.
	waveE10FDeployAndSchedule(t, p, modules, wavee10f.CombatPowerRankingActivityID, 1, "1d", now.Add(-time.Hour))
	players := []identity.ActorContext{
		bornActorOn(t, p, 1), bornActorOn(t, p, 1), bornActorOn(t, p, 1), bornActorOn(t, p, 1),
	}
	scores := []int64{400, 300, 200, 100}
	for index, player := range players {
		exec(t, p, `UPDATE player_directory_profiles SET name=$2,lev=30 WHERE player_id=$1`, int64(player.PlayerID), "wave-e10f-"+strconv.Itoa(index))
		waveE10FScore(t, p, 1, player.PlayerID, scores[index])
	}
	viewer := players[2]
	details := waveE2Details(t, waveE10FActivity(t, p, viewer, modules), viewer, wavee10f.CombatPowerRankingActivityID)
	rankRows := waveE10FRankRows(t, details["rank_list"])
	if len(rankRows) != 4 {
		t.Fatalf("rank_list size = %d, want 4: %#v", len(rankRows), details)
	}
	for index, want := range []int64{400, 300, 200, 100} {
		row := rankRows[index]
		if number(t, row["force"]) != want || number(t, row["rank"]) != int64(index+1) || number(t, row["player_id"]) != int64(players[index].PlayerID) {
			t.Fatalf("rank row %d = %#v, want force %d", index, row, want)
		}
		if row["player_name"] != "wave-e10f-"+strconv.Itoa(index) || number(t, row["lev"]) != 30 || number(t, row["region"]) != 1 {
			t.Fatalf("rank card %d = %#v", index, row)
		}
	}
	myRank, ok := details["my_rank"].(map[string]any)
	if !ok || number(t, myRank["rank"]) != 3 || number(t, myRank["force"]) != 200 {
		t.Fatalf("my_rank = %#v", details["my_rank"])
	}

	// 1155 on server 1: fresh details, then each pack purchase through the
	// commerce tap with the event pack router.
	waveE10FDeployAndSchedule(t, p, modules, wavee10f.NewServerPushActivityID, 1, "1d", now.Add(-time.Hour))
	activity := waveE10FActivity(t, p, viewer, modules)
	details = waveE2Details(t, activity, viewer, wavee10f.NewServerPushActivityID)
	var occurrenceStart int64
	if err := p.Raw().QueryRow(ctx, `SELECT extract(epoch FROM starts_at)::bigint FROM event_occurrences WHERE activity_id=$1 AND logical_server_id=1 AND settled_at IS NULL`, wavee10f.NewServerPushActivityID).Scan(&occurrenceStart); err != nil {
		t.Fatal(err)
	}
	if details["lev_time"] != occurrenceStart || details["buy_times"] != "0|0|0|0|0|0" {
		t.Fatalf("1155 fresh details = %#v, want lev_time %d", details, occurrenceStart)
	}

	charge := waveE10FCharge(t, p)
	startCrystal := crystalBalance(t, p, viewer)
	firstItems := map[int64]int64{}
	for _, itemID := range []int64{50001015, 50001013, 50001403, 40001004, 50001010} {
		firstItems[itemID] = waveE10FItemQuantity(t, p, viewer, itemID)
	}
	var firstSix map[string]any
	for index := 0; index < 3; index++ {
		tapBody, err := charge.Tap(ctx, viewer, commerceprivilege.TapRequest{ChargeID: 80006006, IntentID: "e10f-1155-6-" + strconv.Itoa(index)}, opPinned(revision))
		if err != nil {
			t.Fatalf("tap 80006006 #%d: %v", index, err)
		}
		if index == 0 {
			firstSix = tapBody
		}
	}
	if _, err := charge.Tap(ctx, viewer, commerceprivilege.TapRequest{ChargeID: 80006006, IntentID: "e10f-1155-6-over"}, opPinned(revision)); err == nil {
		t.Fatal("80006006 buy past its buy_limit must be refused")
	}
	body, err := charge.Tap(ctx, viewer, commerceprivilege.TapRequest{ChargeID: 80006001, IntentID: "e10f-1155-1-0"}, opPinned(revision))
	if err != nil {
		t.Fatalf("tap 80006001: %v", err)
	}
	lastParams := segment(t, body)
	if _, err := charge.Tap(ctx, viewer, commerceprivilege.TapRequest{ChargeID: 80006001, IntentID: "e10f-1155-1-over"}, opPinned(revision)); err == nil {
		t.Fatal("80006001 buy past its buy_limit must be refused")
	}
	if got := crystalBalance(t, p, viewer) - startCrystal; got != 3*60+300 {
		t.Fatalf("1155 crystal grant = %d, want %d", got, 3*60+300)
	}
	if number(t, lastParams["charge"]) != 480 {
		t.Fatalf("1155 VIP charge = %#v, want 480", lastParams["charge"])
	}
	if got := waveE10FItemQuantity(t, p, viewer, 50001015) - firstItems[50001015]; got != 60 {
		t.Fatalf("1155 stack 50001015 = %d, want 60", got)
	}
	if got := waveE10FItemQuantity(t, p, viewer, 50001013) - firstItems[50001013]; got != 60 {
		t.Fatalf("1155 stack 50001013 = %d, want 60", got)
	}
	if got := waveE10FItemQuantity(t, p, viewer, 50001403) - firstItems[50001403]; got != 1 {
		t.Fatalf("1155 stack 50001403 = %d, want 1", got)
	}
	if got := waveE10FItemQuantity(t, p, viewer, 40001004) - firstItems[40001004]; got != 50 {
		t.Fatalf("1155 stack 40001004 = %d, want 50", got)
	}
	if got := waveE10FItemQuantity(t, p, viewer, 50001010) - firstItems[50001010]; got != 5 {
		t.Fatalf("1155 stack 50001010 = %d, want 5", got)
	}
	details = waveE2Details(t, activity, viewer, wavee10f.NewServerPushActivityID)
	if details["buy_times"] != "3|1|0|0|0|0" {
		t.Fatalf("1155 bought details = %#v", details)
	}

	// The same intent replays the stored reply and grants nothing: no crystal,
	// no item and no extra buy_times position.
	replayCrystal := crystalBalance(t, p, viewer)
	replayStack := waveE10FItemQuantity(t, p, viewer, 50001015)
	replay, err := charge.Tap(ctx, viewer, commerceprivilege.TapRequest{ChargeID: 80006006, IntentID: "e10f-1155-6-0"}, opPinned(revision))
	if err != nil {
		t.Fatalf("replay 80006006: %v", err)
	}
	// The stored reply round-trips through JSON, so compare its encoded form
	// rather than Go's int64/float64 decode types.
	replayJSON, err := json.Marshal(replay)
	if err != nil {
		t.Fatal(err)
	}
	firstJSON, err := json.Marshal(firstSix)
	if err != nil {
		t.Fatal(err)
	}
	if string(replayJSON) != string(firstJSON) {
		t.Fatalf("replay reply = %s, want the original %s", replayJSON, firstJSON)
	}
	if got := crystalBalance(t, p, viewer); got != replayCrystal {
		t.Fatalf("replay crystal = %d, want %d", got, replayCrystal)
	}
	if got := waveE10FItemQuantity(t, p, viewer, 50001015); got != replayStack {
		t.Fatalf("replay stack = %d, want %d", got, replayStack)
	}
	details = waveE2Details(t, activity, viewer, wavee10f.NewServerPushActivityID)
	if details["buy_times"] != "3|1|0|0|0|0" {
		t.Fatalf("replayed 1155 details = %#v, want buy_times 3|1|0|0|0|0", details)
	}

	// 1196 on server 2 ended 25 hours ago: settlement mails each ranked player's
	// activity_attr_range_reward row once, and a rerun mails nothing again.
	waveE10FDeployAndSchedule(t, p, modules, wavee10f.CombatPowerRankingActivityID, 2, "1h", now.Add(-26*time.Hour))
	ended := make([]identity.ActorContext, 0, 4)
	for _, score := range []int64{40, 30, 20, 10} {
		player := bornActorOn(t, p, 2)
		waveE10FScore(t, p, 2, player.PlayerID, score)
		ended = append(ended, player)
	}
	var occurrenceID int64
	if err := p.Raw().QueryRow(ctx, `SELECT id FROM event_occurrences WHERE activity_id=$1 AND logical_server_id=2 AND settled_at IS NULL ORDER BY id DESC LIMIT 1`, wavee10f.CombatPowerRankingActivityID).Scan(&occurrenceID); err != nil {
		t.Fatal(err)
	}
	stored, err := (eventstore.Store{}).OccurrenceTx(ctx, p, occurrenceID)
	if err != nil || stored == nil || stored.ClaimUntil == nil {
		t.Fatalf("occurrence %d: %v %#v", occurrenceID, err, stored)
	}
	jobs := appevents.Jobs{Runner: tx.Runner{DB: p}, Operations: operation.Factory{Clock: clock.System{}}, Store: eventstore.Store{},
		Clock: clock.System{}, Players: i4store.EventPlayerSource{}, Mail: appi5.SettlementMail{Store: i5store.Store{Queryer: p}},
		Content: contentstore.Store{Queryer: p}, Modules: modules}
	settle := func(when time.Time) {
		t.Helper()
		current, err := (eventstore.Store{}).OccurrenceTx(ctx, p, occurrenceID)
		if err != nil || current == nil {
			t.Fatalf("read the occurrence: %v", err)
		}
		operationContext, err := (operation.Factory{Clock: clock.Fixed{T: when}}).New(policy.Set{})
		if err != nil {
			t.Fatal(err)
		}
		if err := jobs.SettleOccurrence(ctx, operationContext, *current, when); err != nil {
			t.Fatalf("settle: %v", err)
		}
	}
	at := stored.ClaimUntil.Add(time.Minute)
	settle(at)
	wantRewards := []struct {
		crystal int64
		items   int64
	}{{500, 180}, {450, 100}, {400, 80}, {300, 50}}
	for index, player := range ended {
		key := appevents.RankedSettlementMailKey(occurrenceID, player.PlayerID)
		var mails int64
		if err := p.Raw().QueryRow(ctx, `SELECT count(*) FROM mail_records WHERE source_kind=$1 AND source_key=$2`, appevents.RankedSettlementMailSourceKind, key).Scan(&mails); err != nil {
			t.Fatal(err)
		}
		if mails != 1 {
			t.Fatalf("rank mail %q count %d", key, mails)
		}
		rows, err := p.Raw().Query(ctx, `SELECT grant_line_kind, COALESCE(resource_key,''), COALESCE(item_id,0), amount FROM mail_attachments attachment JOIN mail_records record ON record.mail_uuid=attachment.mail_uuid WHERE record.source_key=$1 ORDER BY ordinal`, key)
		if err != nil {
			t.Fatal(err)
		}
		crystal, items := int64(0), int64(0)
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
				crystal += amount
			case "STACK_ITEM":
				if itemID != 40001040 {
					t.Fatalf("rank mail %q item %d", key, itemID)
				}
				items += amount
			default:
				t.Fatalf("rank mail %q line %q", key, kind)
			}
		}
		if err := rows.Err(); err != nil {
			t.Fatal(err)
		}
		if crystal != wantRewards[index].crystal || items != wantRewards[index].items {
			t.Fatalf("rank mail %q crystal %d items %d, want %d %d", key, crystal, items, wantRewards[index].crystal, wantRewards[index].items)
		}
	}
	exec(t, p, `UPDATE event_occurrences SET settled_at=NULL WHERE id=$1`, occurrenceID)
	settle(at.Add(time.Minute))
	for _, player := range ended {
		key := appevents.RankedSettlementMailKey(occurrenceID, player.PlayerID)
		var mails int64
		if err := p.Raw().QueryRow(ctx, `SELECT count(*) FROM mail_records WHERE source_kind=$1 AND source_key=$2`, appevents.RankedSettlementMailSourceKind, key).Scan(&mails); err != nil {
			t.Fatal(err)
		}
		if mails != 1 {
			t.Fatalf("a rerun mailed rank %q again: %d", key, mails)
		}
	}
}

// waveE10FRankMailAttachment reads one rank mail's crystal and item totals.
func waveE10FRankMailAttachment(t *testing.T, p *postgres.Pool, key string) (crystal, items int64) {
	t.Helper()
	rows, err := p.Raw().Query(ctx, `SELECT grant_line_kind, COALESCE(item_id,0), amount FROM mail_attachments attachment JOIN mail_records record ON record.mail_uuid=attachment.mail_uuid WHERE record.source_key=$1 ORDER BY ordinal`, key)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var kind string
		var itemID, amount int64
		if err := rows.Scan(&kind, &itemID, &amount); err != nil {
			t.Fatal(err)
		}
		switch kind {
		case "SCALAR_CURRENCY":
			crystal += amount
		case "STACK_ITEM":
			if itemID != 40001040 {
				t.Fatalf("rank mail %q item %d, want 40001040", key, itemID)
			}
			items += amount
		default:
			t.Fatalf("rank mail %q line %q", key, kind)
		}
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return crystal, items
}

// TestEventWaveE10FSettlesRankPastHundredNative proves 1196 settles every rank
// activity_attr_range_reward.lua rewards (rows reach 10000), not only the top
// 100 the shared board read serves. 101 ranked players force a second page, and
// rank 101 must receive the range-10000 row (50 crystal, 20 items).
func TestEventWaveE10FSettlesRankPastHundredNative(t *testing.T) {
	p := pool(t)
	installed(t, p)
	modules := waveE10FModules(t, p)
	rankBridgeServer(t, p, 3)
	now := time.Now().UTC().Truncate(time.Second)
	waveE10FDeployAndSchedule(t, p, modules, wavee10f.CombatPowerRankingActivityID, 3, "1h", now.Add(-26*time.Hour))
	ranked := make([]identity.ActorContext, 0, 101)
	for index := 0; index < 101; index++ {
		player := bornActorOn(t, p, 3)
		waveE10FScore(t, p, 3, player.PlayerID, int64(101-index))
		ranked = append(ranked, player)
	}
	var occurrenceID int64
	if err := p.Raw().QueryRow(ctx, `SELECT id FROM event_occurrences WHERE activity_id=$1 AND logical_server_id=3 AND settled_at IS NULL ORDER BY id DESC LIMIT 1`, wavee10f.CombatPowerRankingActivityID).Scan(&occurrenceID); err != nil {
		t.Fatal(err)
	}
	stored, err := (eventstore.Store{}).OccurrenceTx(ctx, p, occurrenceID)
	if err != nil || stored == nil || stored.ClaimUntil == nil {
		t.Fatalf("occurrence %d: %v %#v", occurrenceID, err, stored)
	}
	jobs := appevents.Jobs{Runner: tx.Runner{DB: p}, Operations: operation.Factory{Clock: clock.System{}}, Store: eventstore.Store{},
		Clock: clock.System{}, Players: i4store.EventPlayerSource{}, Mail: appi5.SettlementMail{Store: i5store.Store{Queryer: p}},
		Content: contentstore.Store{Queryer: p}, Modules: modules}
	operationContext, err := (operation.Factory{Clock: clock.Fixed{T: stored.ClaimUntil.Add(time.Minute)}}).New(policy.Set{})
	if err != nil {
		t.Fatal(err)
	}
	if err := jobs.SettleOccurrence(ctx, operationContext, *stored, stored.ClaimUntil.Add(time.Minute)); err != nil {
		t.Fatalf("settle: %v", err)
	}
	for _, testCase := range []struct {
		rank    int
		crystal int64
		items   int64
	}{{100, 100, 30}, {101, 50, 20}} {
		key := appevents.RankedSettlementMailKey(occurrenceID, ranked[testCase.rank-1].PlayerID)
		crystal, items := waveE10FRankMailAttachment(t, p, key)
		if crystal != testCase.crystal || items != testCase.items {
			t.Fatalf("rank %d mail crystal %d items %d, want %d %d", testCase.rank, crystal, items, testCase.crystal, testCase.items)
		}
	}
	var settledAt *time.Time
	if err := p.Raw().QueryRow(ctx, `SELECT settled_at FROM event_occurrences WHERE id=$1`, occurrenceID).Scan(&settledAt); err != nil {
		t.Fatal(err)
	}
	if settledAt == nil {
		t.Fatal("occurrence must settle after every eligible recipient was mailed")
	}
}
