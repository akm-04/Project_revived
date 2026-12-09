//go:build postgres

package playerdisplay_test

import (
	"bytes"
	"encoding/json"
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
	appwavee10d "gxb.local/backend/v2/internal/application/events/wavee10d"
	appgen "gxb.local/backend/v2/internal/application/generation"
	appi5 "gxb.local/backend/v2/internal/application/i5"
	d "gxb.local/backend/v2/internal/domain/events/wavee10d"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/tx"
	"gxb.local/backend/v2/internal/protocol/httpedge"
	"gxb.local/backend/v2/internal/protocol/replyconformance"
)

type waveE12CFixture struct {
	modules  appevents.Modules
	activity stockruntime.ActivityDispatcher
	wave     stockruntime.WaveE10DDispatcher
}

func waveE12CServices(t *testing.T, p *pg.Pool) waveE12CFixture {
	t.Helper()
	content := contentstore.Store{Queryer: p}
	child := &appwavee10d.Child{
		ActivityID: d.Activity1223ID, Claims: eventstore.Store{}, Gifts: eventstore.ContentGifts{},
		Costs:        appi5.MaterialCostDebiter{Store: i5store.Store{Queryer: p}, Content: content},
		Entitlements: extensionEntitlements(p),
	}
	modules, err := appevents.NewModules(appwavee10d.Module(child))
	if err != nil {
		t.Fatal(err)
	}
	mutations := appevents.MutationRunner{
		Timed:  appgen.TimedRunner{Binder: appgen.Binder{Time: pg.AuthoritativeTime{Queryer: p}}, Runner: tx.Runner{DB: p}},
		Events: eventstore.Store{}, Fence: i5store.Store{Queryer: p}, Players: i4store.PlayerRootLocker{},
		Receipts: kernelstore.Store{}, ReceiptRead: kernelstore.Reader{Queryer: p}, Modules: modules,
	}
	child.Mutations = &mutations
	registrations := appevents.ActivityRegistrations(eventstore.Store{}, p, nil, modules, []int64{d.Activity1223ID})
	registry, err := activitydirectory.NewRegistry(registrations, nil)
	if err != nil {
		t.Fatal(err)
	}
	runtime := activitydirectory.Runtime{Directory: activitydirectory.Directory{Registry: registry}, Time: pg.AuthoritativeTime{Queryer: p}}
	return waveE12CFixture{
		modules:  modules,
		activity: stockruntime.ActivityDispatcher{Service: runtime, Reads: tx.Runner{DB: p}, Levels: i4store.PlayerDirectoryReader{}},
		wave:     stockruntime.WaveE10DDispatcher{Contract: child},
	}
}

func (f waveE12CFixture) forActor(a identity.ActorContext) waveE12CFixture {
	f.activity.Authority = playtestAuthority{a}
	f.wave.Authority = playtestAuthority{a}
	return f
}

func (f waveE12CFixture) send(t *testing.T, a identity.ActorContext, mid uint16, params map[string]any, at operation.Context) httpedge.Response {
	t.Helper()
	if params == nil {
		params = map[string]any{}
	}
	return f.wave.Dispatch(ctx, playtestRequestOp(a, mid, params, at))
}

// waveE12CDetails reads the 1223 details the activity list serves.
func waveE12CDetails(t *testing.T, f waveE12CFixture, a identity.ActorContext) map[string]any {
	t.Helper()
	list := waveE1BReply(t, f.activity.Dispatch(ctx, playtestRequest(a, 229, map[string]any{})))
	rows, ok := list["list"].([]any)
	if !ok {
		t.Fatalf("MID 229 list = %#v", list["list"])
	}
	for _, element := range rows {
		row, ok := element.(map[string]any)
		if !ok || waveE10DNumber(t, row["table_id"]) != d.Activity1223ID {
			continue
		}
		details, ok := row["details"].(map[string]any)
		if !ok {
			t.Fatalf("MID 229 details = %#v", row["details"])
		}
		return details
	}
	t.Fatalf("MID 229 does not list %d", d.Activity1223ID)
	return nil
}

func waveE12CReply(t *testing.T, response httpedge.Response, mid uint16) map[string]any {
	t.Helper()
	if response.HTTPStatus != http.StatusOK {
		t.Fatalf("MID %d = %d %#v", mid, response.HTTPStatus, response.Body)
	}
	replyconformance.Check(t, mid, response.Body)
	return response.Body
}

func waveE12CNumber(t *testing.T, object map[string]any, field string) int64 {
	t.Helper()
	return waveE10DNumber(t, object[field])
}

func waveE12CBaseInfo(t *testing.T, reply map[string]any) map[string]any {
	t.Helper()
	base, ok := reply["base_info"].(map[string]any)
	if !ok {
		t.Fatalf("base_info = %#v", reply["base_info"])
	}
	return base
}

// TestEventWaveE12CNative deploys and schedules 1223 through the operator
// commands production uses, then drives MIDs 3004/3005 against a fresh
// PostgreSQL database: ticket purchases, a single pull outside the pity, five
// ten pulls whose draw counter cannot pass the fifty-draw Up safety, exact
// replays and the parameter refusal.
func TestEventWaveE12CNative(t *testing.T) {
	p := pool(t)
	revision := installed(t, p)
	exec(t, p, `UPDATE gxb_content_activation SET revision_id=$1, activation_version=activation_version+1, activated_at=clock_timestamp() WHERE slot='content'`, revision)
	extensionReset(t, p, d.Activity1223ID)
	a := bornActor(t, p)
	f := waveE12CServices(t, p).forActor(a)
	start := time.Now().UTC().Add(-time.Hour)
	waveE8D1DeployAndSchedule(t, p, f.modules, d.Activity1223ID, "7d", start)

	details := waveE12CDetails(t, f, a)
	if waveE12CNumber(t, details, "buy_times") != 0 || waveE12CNumber(t, details, "up_count") != 0 {
		t.Fatalf("initial 1223 details = %#v", details)
	}

	t.Run("ticket-and-single-pull", func(t *testing.T) {
		exec(t, p, "INSERT INTO player_currency_balances(player_id,resource_key,amount,state_version,updated_at)VALUES($1,'crystal',6000,1,clock_timestamp()) ON CONFLICT(player_id,resource_key) DO UPDATE SET amount=6000,state_version=player_currency_balances.state_version+1,updated_at=clock_timestamp()", int64(a.PlayerID))
		buyOp := op()
		buy := waveE12CReply(t, f.send(t, a, stockruntime.ActivityContractTicketMID, map[string]any{"num": int64(2)}, buyOp), stockruntime.ActivityContractTicketMID)
		if got := waveE12CNumber(t, buy, "buy_times"); got != 2 {
			t.Fatalf("3004 buy_times = %d", got)
		}
		if got := crystalBalance(t, p, a); got != 6000-2*d.ContractTicketPrice {
			t.Fatalf("3004 crystal = %d", got)
		}
		if got := waveE8AStackQuantity(t, p, a.PlayerID, d.ContractTicketItemID); got != 2 {
			t.Fatalf("3004 tickets = %d, want 2", got)
		}
		waveE12CReply(t, f.send(t, a, stockruntime.ActivityContractTicketMID, map[string]any{"num": int64(2)}, buyOp), stockruntime.ActivityContractTicketMID)
		if got := crystalBalance(t, p, a); got != 6000-2*d.ContractTicketPrice {
			t.Fatalf("3004 replay crystal = %d", got)
		}
		if got := waveE8AStackQuantity(t, p, a.PlayerID, d.ContractTicketItemID); got != 2 {
			t.Fatalf("3004 replay tickets = %d", got)
		}

		singleOp := op()
		single := waveE12CReply(t, f.send(t, a, stockruntime.ActivityContractSummonMID, map[string]any{"id": int64(1)}, singleOp), stockruntime.ActivityContractSummonMID)
		awards := waveE8AAwards(t, single["awards"])
		if len(awards) != 1 || waveE10DNumber(t, awards[0]["table_id"]) <= 0 || waveE10DNumber(t, awards[0]["item_num"]) <= 0 {
			t.Fatalf("3005 single awards = %#v", single["awards"])
		}
		base := waveE12CBaseInfo(t, single)
		if got := waveE12CNumber(t, base, "buy_times"); got != 2 {
			t.Fatalf("3005 single buy_times = %d", got)
		}
		if got := waveE12CNumber(t, base, "up_count"); got != 0 {
			t.Fatalf("3005 single up_count = %d, want 0", got)
		}
		if got := waveE8AStackQuantity(t, p, a.PlayerID, d.ContractTicketItemID); got != 1 {
			t.Fatalf("3005 single tickets = %d, want 1", got)
		}
		raw, _ := json.Marshal(single)
		replay, _ := json.Marshal(waveE12CReply(t, f.send(t, a, stockruntime.ActivityContractSummonMID, map[string]any{"id": int64(1)}, singleOp), stockruntime.ActivityContractSummonMID))
		if !bytes.Equal(raw, replay) {
			t.Fatalf("3005 single replay = %s", replay)
		}
		if got := waveE8AStackQuantity(t, p, a.PlayerID, d.ContractTicketItemID); got != 1 {
			t.Fatalf("3005 replay tickets = %d", got)
		}
		if details := waveE12CDetails(t, f, a); waveE12CNumber(t, details, "up_count") != 0 || waveE12CNumber(t, details, "buy_times") != 2 {
			t.Fatalf("1223 details after the single pull = %#v", details)
		}
	})

	t.Run("ten-pulls-up-safety", func(t *testing.T) {
		pull := bornActor(t, p)
		puller := f.forActor(pull)
		exec(t, p, "INSERT INTO player_item_stacks(player_id,item_id,quantity,state_version,acquired_at,updated_at)VALUES($1,$2,50,1,clock_timestamp(),clock_timestamp()) ON CONFLICT(player_id,item_id)DO UPDATE SET quantity=50,state_version=player_item_stacks.state_version+1,updated_at=clock_timestamp()", int64(pull.PlayerID), d.ContractTicketItemID)
		upAwarded := false
		for pullNumber := 1; pullNumber <= 5; pullNumber++ {
			reply := waveE12CReply(t, puller.send(t, pull, stockruntime.ActivityContractSummonMID, map[string]any{"id": int64(2)}, op()), stockruntime.ActivityContractSummonMID)
			awards := waveE8AAwards(t, reply["awards"])
			if len(awards) != int(d.ContractTenDraws) {
				t.Fatalf("3005 ten pull %d awards = %d", pullNumber, len(awards))
			}
			base := waveE12CBaseInfo(t, reply)
			upCount := waveE12CNumber(t, base, "up_count")
			if upCount < 0 || upCount >= d.ContractUpSafe {
				t.Fatalf("3005 ten pull %d up_count = %d", pullNumber, upCount)
			}
			for _, award := range awards {
				if waveE10DNumber(t, award["table_id"]) != 10001271 {
					continue
				}
				upAwarded = true
				if upCount > int64(d.ContractTenDraws-1) {
					t.Fatalf("3005 ten pull %d did not reset up_count: %d", pullNumber, upCount)
				}
			}
			if got := waveE8AStackQuantity(t, p, pull.PlayerID, d.ContractTicketItemID); got != int64(50-10*pullNumber) {
				t.Fatalf("3005 ten pull %d tickets = %d", pullNumber, got)
			}
		}
		if !upAwarded {
			t.Fatal("fifty ten-pull draws did not award the Up girl")
		}
	})

	// The stored counter is what the client shows and what forces the next
	// draw: seed the draw before the safety and the first ten-pull draw is the
	// Up girl, with the counter reset.
	t.Run("up-safety-forced", func(t *testing.T) {
		forced := bornActor(t, p)
		forcedRun := f.forActor(forced)
		occurrence := waveE1BOccurrence(t, p, forced.LogicalServerID, d.Activity1223ID)
		exec(t, p, "INSERT INTO player_item_stacks(player_id,item_id,quantity,state_version,acquired_at,updated_at)VALUES($1,$2,11,1,clock_timestamp(),clock_timestamp())", int64(forced.PlayerID), d.ContractTicketItemID)
		exec(t, p, `INSERT INTO player_event_claims(player_id,occurrence_id,tier,period,choice,claimed_at,grant_receipt,award_body,payload_version)
			VALUES($1,$2,1,'contract_state',1,clock_timestamp(),'seed',$3::jsonb,1)`, int64(forced.PlayerID), occurrence, `{"up_count":49,"rare_count":0}`)
		if got := waveE12CNumber(t, waveE12CDetails(t, forcedRun, forced), "up_count"); got != 49 {
			t.Fatalf("details up_count = %d, want the stored 49", got)
		}
		single := waveE12CReply(t, forcedRun.send(t, forced, stockruntime.ActivityContractSummonMID, map[string]any{"id": int64(1)}, op()), stockruntime.ActivityContractSummonMID)
		if gottenAwards := waveE8AAwards(t, single["awards"]); len(gottenAwards) != 1 {
			t.Fatalf("single pull awards = %#v", single["awards"])
		}
		if got := waveE12CNumber(t, waveE12CBaseInfo(t, single), "up_count"); got != 49 {
			t.Fatalf("single pull up_count = %d, want the untouched 49", got)
		}
		if got := waveE12CNumber(t, waveE12CDetails(t, forcedRun, forced), "up_count"); got != 49 {
			t.Fatalf("details after the single pull = %d, want 49", got)
		}
		reply := waveE12CReply(t, forcedRun.send(t, forced, stockruntime.ActivityContractSummonMID, map[string]any{"id": int64(2)}, op()), stockruntime.ActivityContractSummonMID)
		awards := waveE8AAwards(t, reply["awards"])
		if len(awards) != int(d.ContractTenDraws) || waveE10DNumber(t, awards[0]["table_id"]) != 10001271 {
			t.Fatalf("forced Up awards = %#v", reply["awards"])
		}
		if got := waveE12CNumber(t, waveE12CBaseInfo(t, reply), "up_count"); got > int64(d.ContractTenDraws-1) {
			t.Fatalf("forced Up up_count = %d, want the counter reset", got)
		}
		if got := waveE8AStackQuantity(t, p, forced.PlayerID, d.ContractTicketItemID); got != 0 {
			t.Fatalf("forced Up tickets = %d", got)
		}
	})

	t.Run("parameters", func(t *testing.T) {
		for _, params := range []map[string]any{
			{"id": int64(3)},
			{"id": int64(0)},
			{"id": int64(1), "times": int64(1)},
		} {
			if response := f.send(t, a, stockruntime.ActivityContractSummonMID, params, op()); response.HTTPStatus != http.StatusBadRequest {
				t.Fatalf("3005 params %#v = %d %#v, want 400", params, response.HTTPStatus, response.Body)
			}
		}
		if response := f.send(t, a, stockruntime.ActivityContractTicketMID, map[string]any{"num": int64(0)}, op()); response.HTTPStatus != http.StatusBadRequest {
			t.Fatalf("3004 num 0 = %d %#v, want 400", response.HTTPStatus, response.Body)
		}
	})
}
