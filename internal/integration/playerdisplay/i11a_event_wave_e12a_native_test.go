//go:build postgres

package playerdisplay_test

import (
	"net/http"
	"testing"
	"time"

	pg "gxb.local/backend/v2/internal/adapters/postgres"
	"gxb.local/backend/v2/internal/adapters/postgres/contentstore"
	"gxb.local/backend/v2/internal/adapters/postgres/eventstore"
	"gxb.local/backend/v2/internal/adapters/postgres/i4store"
	"gxb.local/backend/v2/internal/adapters/postgres/i5store"
	"gxb.local/backend/v2/internal/adapters/postgres/kernelstore"
	"gxb.local/backend/v2/internal/adapters/stockruntime"
	"gxb.local/backend/v2/internal/application/activitydirectory"
	appevents "gxb.local/backend/v2/internal/application/events"
	appwavee12a "gxb.local/backend/v2/internal/application/events/wavee12a"
	appgen "gxb.local/backend/v2/internal/application/generation"
	appi5 "gxb.local/backend/v2/internal/application/i5"
	d "gxb.local/backend/v2/internal/domain/events/wavee12a"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/tx"
	"gxb.local/backend/v2/internal/protocol/httpedge"
	"gxb.local/backend/v2/internal/protocol/replyconformance"
)

var waveE12ADisplayIDs = []int64{1026, 1091}

type waveE12AFixture struct {
	modules  appevents.Modules
	activity stockruntime.ActivityDispatcher
	gift     stockruntime.WaveE12AGiftDispatcher
	friend   stockruntime.WaveE12AFriendLimitDispatcher
}

func waveE12AServices(t *testing.T, p *pg.Pool) waveE12AFixture {
	t.Helper()
	content := contentstore.Store{Queryer: p}
	child := &appwavee12a.Child{
		ActivityID:  d.Activity1117ID,
		Claims:      eventstore.Store{},
		Costs:       appi5.MaterialCostDebiter{Store: i5store.Store{Queryer: p}, Content: content},
		Catalogue:   eventstore.ContentCatalogue{},
		Directory:   i4store.PlayerDirectoryReader{},
		Mail:        appi5.SettlementMail{Store: i5store.Store{Queryer: p}},
		Occurrences: eventstore.Store{},
		Clock:       pg.AuthoritativeTime{Queryer: p},
		Reads:       tx.Runner{DB: p},
	}
	modules, err := appevents.NewModules(appwavee12a.Module(child))
	if err != nil {
		t.Fatal(err)
	}
	runner := tx.Runner{DB: p}
	child.Mutations = &appevents.MutationRunner{
		Timed:  appgen.TimedRunner{Binder: appgen.Binder{Time: pg.AuthoritativeTime{Queryer: p}}, Runner: runner},
		Events: eventstore.Store{}, Fence: i5store.Store{Queryer: p}, Players: i4store.PlayerRootLocker{},
		Receipts: kernelstore.Store{}, ReceiptRead: kernelstore.Reader{Queryer: p}, Modules: modules,
	}
	activityIDs := append(append([]int64(nil), waveE12ADisplayIDs...), d.Activity1117ID)
	registrations := appevents.ActivityRegistrations(eventstore.Store{}, p, nil, modules, activityIDs)
	registry, err := activitydirectory.NewRegistry(registrations, nil)
	if err != nil {
		t.Fatal(err)
	}
	runtime := activitydirectory.Runtime{Directory: activitydirectory.Directory{Registry: registry}, Time: pg.AuthoritativeTime{Queryer: p}}
	return waveE12AFixture{
		modules:  modules,
		activity: stockruntime.ActivityDispatcher{Service: runtime, Reads: runner, Levels: i4store.PlayerDirectoryReader{}},
		gift:     stockruntime.WaveE12AGiftDispatcher{Gifts: child},
		friend:   stockruntime.WaveE12AFriendLimitDispatcher{Gifts: child},
	}
}

func (f waveE12AFixture) forActor(a identity.ActorContext) waveE12AFixture {
	f.activity.Authority = playtestAuthority{a}
	f.gift.Authority = playtestAuthority{a}
	f.friend.Authority = playtestAuthority{a}
	return f
}

func waveE12ASeed(t *testing.T, p *pg.Pool, a identity.ActorContext, name string, items map[int64]int64) {
	t.Helper()
	exec(t, p, `INSERT INTO player_directory_profiles(player_id,name,lev,vip,avatar_id,avatar_frame_id,conquer_lev,conquer_loop_id,state_version,created_at,updated_at)
		VALUES($1,$2,10,0,110001001,0,3,2,1,clock_timestamp(),clock_timestamp())
		ON CONFLICT(player_id) DO UPDATE SET name=excluded.name,state_version=player_directory_profiles.state_version+1,updated_at=clock_timestamp()`, int64(a.PlayerID), name)
	for itemID, quantity := range items {
		exec(t, p, `INSERT INTO player_item_stacks(player_id,item_id,quantity,state_version,acquired_at,updated_at)
			VALUES($1,$2,$3,1,clock_timestamp(),clock_timestamp())
			ON CONFLICT(player_id,item_id) DO UPDATE SET quantity=$3,state_version=player_item_stacks.state_version+1,updated_at=clock_timestamp()`, int64(a.PlayerID), itemID, quantity)
	}
}

func waveE12AStack(t *testing.T, p *pg.Pool, a identity.ActorContext, itemID int64) int64 {
	t.Helper()
	return scalar(t, p, "SELECT COALESCE((SELECT quantity FROM player_item_stacks WHERE player_id=$1 AND item_id=$2),0)", int64(a.PlayerID), itemID)
}

func waveE12ACall(t *testing.T, mid uint16, response httpedge.Response) map[string]any {
	t.Helper()
	if response.HTTPStatus != http.StatusOK {
		t.Fatalf("mid %d dispatch: %d %#v", mid, response.HTTPStatus, response.Body)
	}
	if violations := (replyconformance.Checker{}).Check(mid, response.Body); len(violations) != 0 {
		t.Fatalf("mid %d reply conformance: %v", mid, violations)
	}
	return response.Body
}

func waveE12ADetails(t *testing.T, f waveE12AFixture, a identity.ActorContext, activityID int64) map[string]any {
	t.Helper()
	response := f.activity.Dispatch(ctx, playtestRequestOp(a, 234, map[string]any{"activity_id": activityID}, op()))
	body := waveE12ACall(t, 234, response)
	details, ok := body["details"].(map[string]any)
	if !ok {
		t.Fatalf("234 %d details = %#v", activityID, body["details"])
	}
	return details
}

func waveE12AListed(t *testing.T, f waveE12AFixture, a identity.ActorContext, activityID int64) map[string]any {
	t.Helper()
	response := f.activity.Dispatch(ctx, playtestRequestOp(a, 229, map[string]any{}, op()))
	body := waveE12ACall(t, 229, response)
	rows, ok := body["list"].([]any)
	if !ok {
		t.Fatalf("229 list = %#v", body)
	}
	for _, element := range rows {
		row, ok := element.(map[string]any)
		if !ok || waveE11BNumber(t, row["table_id"]) != activityID {
			continue
		}
		if waveE11BNumber(t, row["is_open"]) != 1 {
			t.Fatalf("229 activity %d is_open = %#v", activityID, row["is_open"])
		}
		return row
	}
	t.Fatalf("229 does not list activity %d", activityID)
	return nil
}

func waveE12AGiveNum(t *testing.T, details map[string]any) int64 {
	t.Helper()
	base, ok := details["base_info"].(map[string]any)
	if !ok {
		t.Fatalf("details = %#v", details)
	}
	return waveE11BNumber(t, base["give_num"])
}

// TestEventWaveE12ANative deploys and schedules 1026, 1091 and 1117 through the
// production operator commands, then drives MIDs 229/234, 2407 and 2408: a
// gift debits the sender's stack, mails the recipient, increments the sender's
// give counter and records one receive row per unit, and refuses a self gift
// and both occurrence caps.
func TestEventWaveE12ANative(t *testing.T) {
	p := pool(t)
	installed(t, p)
	for _, activityID := range append(append([]int64(nil), waveE12ADisplayIDs...), d.Activity1117ID) {
		extensionReset(t, p, activityID)
	}
	a := bornActorOn(t, p, 1)
	b := bornActorOn(t, p, 1)
	third := bornActorOn(t, p, 1)
	waveE12ASeed(t, p, a, "Senior A", map[int64]int64{60001139: 5, 60001137: 5})
	waveE12ASeed(t, p, b, "Junior B", nil)
	waveE12ASeed(t, p, third, "Senior C", map[int64]int64{60001139: 5})
	base := waveE12AServices(t, p)
	f := base.forActor(a)
	fc := base.forActor(third)
	start := time.Now().UTC().Add(-time.Hour)
	for _, activityID := range append(append([]int64(nil), waveE12ADisplayIDs...), d.Activity1117ID) {
		waveE8D1DeployAndSchedule(t, p, base.modules, activityID, "7d", start)
	}

	// 1026 and 1091 are display banners: they list and answer an empty details
	// object (Activity1026 is a redirect banner; Activity1091.lua:1-17 reads the
	// sign model, not activity details).
	for _, activityID := range waveE12ADisplayIDs {
		waveE12AListed(t, f, a, activityID)
		if details := waveE12ADetails(t, f, a, activityID); len(details) != 0 {
			t.Fatalf("%d details = %#v, want the generic empty object", activityID, details)
		}
	}
	waveE12AListed(t, f, a, d.Activity1117ID)
	if got := waveE12AGiveNum(t, waveE12ADetails(t, f, a, d.Activity1117ID)); got != 0 {
		t.Fatalf("fresh give_num = %d", got)
	}

	occurrenceID := waveE1BOccurrence(t, p, a.LogicalServerID, d.Activity1117ID)
	friendBody := waveE12ACall(t, stockruntime.GiveFriendLimitMID, f.friend.Dispatch(ctx, playtestRequestOp(a, stockruntime.GiveFriendLimitMID, map[string]any{"player_id": int64(b.PlayerID)}, op())))
	if got := waveE11BNumber(t, friendBody["recieve_num"]); got != 0 {
		t.Fatalf("fresh recieve_num = %d", got)
	}

	sendOp := op()
	sendBody := waveE12ACall(t, stockruntime.AnniGiveGiftsMID, f.gift.Dispatch(ctx, playtestRequestOp(a, stockruntime.AnniGiveGiftsMID, map[string]any{
		"player_id": int64(b.PlayerID), "item_id": int64(60001139), "item_num": int64(2), "msg": "senior gift",
	}, sendOp)))
	if got := waveE12AGiveNum(t, sendBody); got != 2 {
		t.Fatalf("reply give_num = %d", got)
	}
	if got := waveE12AStack(t, p, a, 60001139); got != 3 {
		t.Fatalf("sender stack = %d, want 3", got)
	}
	if got := scalar(t, p, "SELECT count(*) FROM mail_attachments attachment JOIN mail_records record USING(mail_uuid) WHERE record.recipient_player_id=$1 AND record.source_kind='EVENT_GIFT' AND attachment.item_id=$2 AND attachment.amount=$3",
		int64(b.PlayerID), int64(60001139), int64(2)); got != 1 {
		t.Fatalf("recipient mail attachments = %d, want 1", got)
	}
	if got := scalar(t, p, "SELECT COALESCE((award_body->>'give_num')::bigint,0) FROM player_event_claims WHERE player_id=$1 AND occurrence_id=$2 AND period='state'",
		int64(a.PlayerID), occurrenceID); got != 2 {
		t.Fatalf("stored give_num = %d, want 2", got)
	}
	if got := scalar(t, p, "SELECT count(*) FROM player_event_claims WHERE player_id=$1 AND occurrence_id=$2 AND period='receive'", int64(b.PlayerID), occurrenceID); got != 2 {
		t.Fatalf("receive rows = %d, want 2", got)
	}
	if got := waveE12AGiveNum(t, waveE12ADetails(t, f, a, d.Activity1117ID)); got != 2 {
		t.Fatalf("229 give_num = %d, want 2", got)
	}
	friendBody = waveE12ACall(t, stockruntime.GiveFriendLimitMID, f.friend.Dispatch(ctx, playtestRequestOp(a, stockruntime.GiveFriendLimitMID, map[string]any{"player_id": int64(b.PlayerID)}, op())))
	if got := waveE11BNumber(t, friendBody["recieve_num"]); got != 2 {
		t.Fatalf("recieve_num = %d, want 2", got)
	}

	// The same operation replays its committed snapshot without a second debit,
	// mail or receive row.
	replayBody := waveE12ACall(t, stockruntime.AnniGiveGiftsMID, f.gift.Dispatch(ctx, playtestRequestOp(a, stockruntime.AnniGiveGiftsMID, map[string]any{
		"player_id": int64(b.PlayerID), "item_id": int64(60001139), "item_num": int64(2), "msg": "senior gift",
	}, sendOp)))
	if got := waveE12AGiveNum(t, replayBody); got != 2 {
		t.Fatalf("replay give_num = %d", got)
	}
	if got := waveE12AStack(t, p, a, 60001139); got != 3 {
		t.Fatalf("replayed stack = %d, want 3", got)
	}
	if got := scalar(t, p, "SELECT count(*) FROM mail_records WHERE recipient_player_id=$1 AND source_kind='EVENT_GIFT'", int64(b.PlayerID)); got != 1 {
		t.Fatalf("replayed mail rows = %d, want 1", got)
	}

	// A self gift and both occurrence caps are permanent refusals.
	if response := f.gift.Dispatch(ctx, playtestRequestOp(a, stockruntime.AnniGiveGiftsMID, map[string]any{
		"player_id": int64(a.PlayerID), "item_id": int64(60001139), "item_num": int64(1), "msg": "",
	}, op())); response.HTTPStatus != http.StatusConflict {
		t.Fatalf("self gift = %d %#v", response.HTTPStatus, response.Body)
	}
	overLimitParams := map[string]any{"player_id": int64(b.PlayerID), "item_id": int64(60001139), "item_num": int64(4), "msg": ""}
	response := f.gift.Dispatch(ctx, playtestRequestOp(a, stockruntime.AnniGiveGiftsMID, overLimitParams, op()))
	if response.HTTPStatus != http.StatusConflict {
		t.Fatalf("sender cap = %d %#v", response.HTTPStatus, response.Body)
	}
	if got := waveE12AStack(t, p, a, 60001139); got != 3 {
		t.Fatalf("refused send stack = %d, want 3", got)
	}

	// The recipient cap is per friend: C fills B's five units, then A's last
	// one is refused even though A still has sender allowance left.
	waveE12ACall(t, stockruntime.AnniGiveGiftsMID, fc.gift.Dispatch(ctx, playtestRequestOp(third, stockruntime.AnniGiveGiftsMID, map[string]any{
		"player_id": int64(b.PlayerID), "item_id": int64(60001139), "item_num": int64(3), "msg": "",
	}, op())))
	if got := scalar(t, p, "SELECT count(*) FROM player_event_claims WHERE player_id=$1 AND occurrence_id=$2 AND period='receive'", int64(b.PlayerID), occurrenceID); got != d.GiveLimit {
		t.Fatalf("recipient rows = %d, want %d", got, d.GiveLimit)
	}
	if response := f.gift.Dispatch(ctx, playtestRequestOp(a, stockruntime.AnniGiveGiftsMID, map[string]any{
		"player_id": int64(b.PlayerID), "item_id": int64(60001139), "item_num": int64(1), "msg": "",
	}, op())); response.HTTPStatus != http.StatusConflict {
		t.Fatalf("recipient cap = %d %#v", response.HTTPStatus, response.Body)
	}
}
