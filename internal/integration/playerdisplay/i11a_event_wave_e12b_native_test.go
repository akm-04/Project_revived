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
	appwavee12b "gxb.local/backend/v2/internal/application/events/wavee12b"
	appgen "gxb.local/backend/v2/internal/application/generation"
	appi5 "gxb.local/backend/v2/internal/application/i5"
	d "gxb.local/backend/v2/internal/domain/events/wavee12b"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/tx"
	"gxb.local/backend/v2/internal/protocol/httpedge"
)

type waveE12BFixture struct {
	modules  appevents.Modules
	activity stockruntime.ActivityDispatcher
	wave     stockruntime.WaveE12BDispatcher
}

func waveE12BServices(t *testing.T, p *pg.Pool) waveE12BFixture {
	t.Helper()
	content := contentstore.Store{Queryer: p}
	child := &appwavee12b.Child{
		ActivityID: d.ActivityID, Claims: eventstore.Store{},
		Costs:        appi5.MaterialCostDebiter{Store: i5store.Store{Queryer: p}, Content: content},
		Entitlements: extensionEntitlements(p),
	}
	modules, err := appevents.NewModules(appwavee12b.Module(child))
	if err != nil {
		t.Fatal(err)
	}
	mutations := appevents.MutationRunner{
		Timed:  appgen.TimedRunner{Binder: appgen.Binder{Time: pg.AuthoritativeTime{Queryer: p}}, Runner: tx.Runner{DB: p}},
		Events: eventstore.Store{}, Fence: i5store.Store{Queryer: p}, Players: i4store.PlayerRootLocker{},
		Receipts: kernelstore.Store{}, ReceiptRead: kernelstore.Reader{Queryer: p}, Modules: modules,
	}
	child.Mutations = &mutations
	registrations := appevents.ActivityRegistrations(eventstore.Store{}, p, nil, modules, []int64{d.ActivityID})
	registry, err := activitydirectory.NewRegistry(registrations, nil)
	if err != nil {
		t.Fatal(err)
	}
	runtime := activitydirectory.Runtime{Directory: activitydirectory.Directory{Registry: registry}, Time: pg.AuthoritativeTime{Queryer: p}}
	return waveE12BFixture{
		modules:  modules,
		activity: stockruntime.ActivityDispatcher{Service: runtime, Reads: tx.Runner{DB: p}, Levels: i4store.PlayerDirectoryReader{}},
		wave:     stockruntime.WaveE12BDispatcher{Balloon: child},
	}
}

func (f waveE12BFixture) forActor(a identity.ActorContext) waveE12BFixture {
	f.activity.Authority = playtestAuthority{a}
	f.wave.Authority = playtestAuthority{a}
	return f
}

func (f waveE12BFixture) send(t *testing.T, a identity.ActorContext, mid uint16, params map[string]any, at operation.Context) httpedge.Response {
	t.Helper()
	if params == nil {
		params = map[string]any{}
	}
	return f.wave.Dispatch(ctx, playtestRequestOp(a, mid, params, at))
}

func waveE12BDetails(t *testing.T, f waveE12BFixture, a identity.ActorContext) map[string]any {
	t.Helper()
	list := waveE1BReply(t, f.activity.Dispatch(ctx, playtestRequest(a, 229, map[string]any{})))
	rows, ok := list["list"].([]any)
	if !ok {
		t.Fatalf("MID 229 list = %#v", list["list"])
	}
	for _, element := range rows {
		row, ok := element.(map[string]any)
		if !ok || waveE10DNumber(t, row["table_id"]) != d.ActivityID {
			continue
		}
		details, ok := row["details"].(map[string]any)
		if !ok {
			t.Fatalf("MID 229 details = %#v", row["details"])
		}
		return details
	}
	t.Fatalf("MID 229 does not list %d", d.ActivityID)
	return nil
}

func waveE12BReply(t *testing.T, response httpedge.Response, mid uint16) map[string]any {
	t.Helper()
	if response.HTTPStatus != http.StatusOK {
		t.Fatalf("MID %d = %d %#v", mid, response.HTTPStatus, response.Body)
	}
	return response.Body
}

func waveE12BNumbers(t *testing.T, value any) []int64 {
	t.Helper()
	switch values := value.(type) {
	case []int64:
		return values
	case []any:
		out := make([]int64, 0, len(values))
		for _, item := range values {
			out = append(out, waveE10DNumber(t, item))
		}
		return out
	default:
		t.Fatalf("number list = %#v", value)
		return nil
	}
}

func waveE12BStack(t *testing.T, p *pg.Pool, a identity.ActorContext, itemID int64) int64 {
	t.Helper()
	return scalar(t, p, "SELECT COALESCE((SELECT quantity FROM player_item_stacks WHERE player_id=$1 AND item_id=$2),0)", int64(a.PlayerID), itemID)
}

func waveE12BField(t *testing.T, details map[string]any, section, field string) int64 {
	t.Helper()
	object, ok := details[section].(map[string]any)
	if !ok {
		t.Fatalf("details.%s = %#v", section, details[section])
	}
	return waveE10DNumber(t, object[field])
}

// TestEventWaveE12BNative deploys and schedules 1225 through the operator
// commands production uses, then drives the five dedicated MIDs against a
// fresh PostgreSQL database: the dart purchase, mission 10001/10002, weighted
// draws until the special prize, next pool, both daily refreshes, exact
// replays, refusals and the MID 229 projection.
func TestEventWaveE12BNative(t *testing.T) {
	p := pool(t)
	revision := installed(t, p)
	exec(t, p, `UPDATE gxb_content_activation SET revision_id=$1, activation_version=activation_version+1, activated_at=clock_timestamp() WHERE slot='content'`, revision)
	extensionReset(t, p, d.ActivityID)
	a := bornActor(t, p)
	f := waveE12BServices(t, p).forActor(a)
	start := time.Now().UTC().Add(-time.Hour)
	waveE8D1DeployAndSchedule(t, p, f.modules, d.ActivityID, "7d", start)

	details := waveE12BDetails(t, f, a)
	if waveE12BField(t, details, "base_info", "round") != 1 ||
		waveE12BField(t, details, "base_info", "daily_refresh") != 0 ||
		waveE12BField(t, details, "base_info", "get_special") != 0 ||
		waveE12BField(t, details, "base_info", "get_skin_pool") != 0 {
		t.Fatalf("initial base_info = %#v", details["base_info"])
	}
	dropInfo, ok := details["drop_info"].(map[string]any)
	if !ok {
		t.Fatalf("initial drop_info = %#v", details["drop_info"])
	}
	if ids := waveE12BNumbers(t, dropInfo["item_ids"]); len(ids) != d.BalloonCells {
		t.Fatalf("initial item_ids = %v", ids)
	}
	if waveE12BField(t, details, "mission_info", "mission_id") != 10001 ||
		waveE12BField(t, details, "mission_info", "is_complete") != 0 {
		t.Fatalf("initial mission_info = %#v", details["mission_info"])
	}

	t.Run("buy-and-missions", func(t *testing.T) {
		exec(t, p, "INSERT INTO player_currency_balances(player_id,resource_key,amount,state_version,updated_at)VALUES($1,'crystal',10000,1,clock_timestamp()) ON CONFLICT(player_id,resource_key) DO UPDATE SET amount=10000,state_version=player_currency_balances.state_version+1,updated_at=clock_timestamp()", int64(a.PlayerID))
		before := waveE12BStack(t, p, a, d.DartItemID)
		buyOp := op()
		waveE12BReply(t, f.send(t, a, stockruntime.BalloonBuyMID, map[string]any{"num": int64(3)}, buyOp), stockruntime.BalloonBuyMID)
		if got, want := waveE12BStack(t, p, a, d.DartItemID), before+3; got != want {
			t.Fatalf("3028 darts = %d, want %d", got, want)
		}
		if got := crystalBalance(t, p, a); got != 10000-3*d.BuyPrice {
			t.Fatalf("3028 crystal = %d", got)
		}
		waveE12BReply(t, f.send(t, a, stockruntime.BalloonBuyMID, map[string]any{"num": int64(3)}, buyOp), stockruntime.BalloonBuyMID)
		if got := waveE12BStack(t, p, a, d.DartItemID); got != before+3 {
			t.Fatalf("3028 replay granted again: %d", got)
		}

		before = waveE12BStack(t, p, a, d.DartItemID)
		claimOp := op()
		claim := waveE12BReply(t, f.send(t, a, stockruntime.BalloonMissionAwardMID, nil, claimOp), stockruntime.BalloonMissionAwardMID)
		if got := len(waveE8AAwards(t, claim["awards"])); got != 1 {
			t.Fatalf("3027 10001 awards = %d", got)
		}
		if waveE12BField(t, claim, "mission_info", "mission_id") != 10002 ||
			waveE12BField(t, claim, "mission_info", "is_complete") != 0 {
			t.Fatalf("3027 mission_info = %#v", claim["mission_info"])
		}
		if got := waveE12BStack(t, p, a, d.DartItemID); got != before+1 {
			t.Fatalf("3027 darts = %d, want %d", got, before+1)
		}
		waveE12BReply(t, f.send(t, a, stockruntime.BalloonMissionAwardMID, nil, claimOp), stockruntime.BalloonMissionAwardMID)
		if got := waveE12BStack(t, p, a, d.DartItemID); got != before+1 {
			t.Fatalf("3027 replay granted again: %d", got)
		}
		if response := f.send(t, a, stockruntime.BalloonMissionAwardMID, nil, op()); response.HTTPStatus != http.StatusConflict {
			t.Fatalf("3027 incomplete mission = %d %#v, want 409", response.HTTPStatus, response.Body)
		}
	})

	t.Run("draw-next-refresh", func(t *testing.T) {
		waveE12BReply(t, f.send(t, a, stockruntime.BalloonBuyMID, map[string]any{"num": int64(20)}, op()), stockruntime.BalloonBuyMID)
		draws := int64(0)
		special := false
		for pos := int64(1); pos <= d.BalloonCells; pos++ {
			drawOp := op()
			draw := waveE12BReply(t, f.send(t, a, stockruntime.BalloonDrawPoolMID, map[string]any{"pos": pos}, drawOp), stockruntime.BalloonDrawPoolMID)
			draws++
			if waveE12BField(t, draw, "base_info", "get_special") == 1 {
				special = true
			}
			if got := waveE12BField(t, draw, "mission_info", "drop_time"); got != draws {
				t.Fatalf("3024 drop_time = %d, want %d", got, draws)
			}
			dropInfo, ok := draw["drop_info"].(map[string]any)
			if !ok {
				t.Fatalf("3024 drop_info = %#v", draw["drop_info"])
			}
			ids := waveE12BNumbers(t, dropInfo["item_ids"])
			if len(ids) != d.BalloonCells || ids[pos-1] == 0 {
				t.Fatalf("3024 pos %d item_ids = %v", pos, ids)
			}
			if got := len(waveE8AAwards(t, draw["awards"])); got != 1 {
				t.Fatalf("3024 awards = %d", got)
			}
			if pos == 1 {
				raw, _ := json.Marshal(draw)
				replay, _ := json.Marshal(waveE12BReply(t, f.send(t, a, stockruntime.BalloonDrawPoolMID, map[string]any{"pos": pos}, drawOp), stockruntime.BalloonDrawPoolMID))
				if !bytes.Equal(raw, replay) {
					t.Fatalf("3024 exact replay = %s", replay)
				}
				if response := f.send(t, a, stockruntime.BalloonDrawPoolMID, map[string]any{"pos": pos}, op()); response.HTTPStatus != http.StatusConflict {
					t.Fatalf("3024 popped position = %d %#v, want 409", response.HTTPStatus, response.Body)
				}
			}
			if special {
				break
			}
		}
		if !special {
			t.Fatal("the special prize was not drawn in 16 pops")
		}
		if draws < 10 {
			t.Fatalf("the special prize came after %d draws, before mission 10002", draws)
		}
		if response := f.send(t, a, stockruntime.BalloonDrawPoolMID, map[string]any{"pos": int64(d.BalloonCells + 1)}, op()); response.HTTPStatus != http.StatusBadRequest {
			t.Fatalf("3024 position 17 = %d %#v, want 400", response.HTTPStatus, response.Body)
		}

		nextOp := op()
		next := waveE12BReply(t, f.send(t, a, stockruntime.BalloonNextPoolMID, nil, nextOp), stockruntime.BalloonNextPoolMID)
		if waveE12BField(t, next, "base_info", "round") != 2 || waveE12BField(t, next, "base_info", "get_special") != 0 {
			t.Fatalf("3025 base_info = %#v", next["base_info"])
		}
		if got := waveE12BField(t, next, "mission_info", "drop_time"); got != draws {
			t.Fatalf("3025 drop_time = %d, want %d", got, draws)
		}
		dropInfo, ok := next["drop_info"].(map[string]any)
		if !ok {
			t.Fatalf("3025 drop_info = %#v", next["drop_info"])
		}
		for _, id := range waveE12BNumbers(t, dropInfo["item_ids"]) {
			if id != 0 {
				t.Fatalf("3025 did not reset the board: %v", dropInfo["item_ids"])
			}
		}
		raw, _ := json.Marshal(next)
		replay, _ := json.Marshal(waveE12BReply(t, f.send(t, a, stockruntime.BalloonNextPoolMID, nil, nextOp), stockruntime.BalloonNextPoolMID))
		if !bytes.Equal(raw, replay) {
			t.Fatalf("3025 exact replay = %s", replay)
		}
		if response := f.send(t, a, stockruntime.BalloonNextPoolMID, nil, op()); response.HTTPStatus != http.StatusConflict {
			t.Fatalf("3025 without a special = %d %#v, want 409", response.HTTPStatus, response.Body)
		}

		exec(t, p, "UPDATE player_currency_balances SET amount=1000,state_version=state_version+1,updated_at=clock_timestamp() WHERE player_id=$1 AND resource_key='crystal'", int64(a.PlayerID))
		first := waveE12BReply(t, f.send(t, a, stockruntime.BalloonRefreshPoolMID, nil, op()), stockruntime.BalloonRefreshPoolMID)
		if waveE12BField(t, first, "base_info", "daily_refresh") != 1 {
			t.Fatalf("3026 first refresh = %#v", first["base_info"])
		}
		if got := crystalBalance(t, p, a); got != 1000 {
			t.Fatalf("3026 first refresh cost = %d, want free", got)
		}
		second := waveE12BReply(t, f.send(t, a, stockruntime.BalloonRefreshPoolMID, nil, op()), stockruntime.BalloonRefreshPoolMID)
		if waveE12BField(t, second, "base_info", "daily_refresh") != 2 {
			t.Fatalf("3026 second refresh = %#v", second["base_info"])
		}
		if got := crystalBalance(t, p, a); got != 990 {
			t.Fatalf("3026 second refresh crystal = %d, want 990", got)
		}

		details = waveE12BDetails(t, f, a)
		if waveE12BField(t, details, "base_info", "round") != 2 ||
			waveE12BField(t, details, "base_info", "daily_refresh") != 2 ||
			waveE12BField(t, details, "mission_info", "drop_time") != draws {
			t.Fatalf("MID 229 after draws = %#v", details)
		}
		if waveE12BField(t, details, "mission_info", "mission_id") != 10002 ||
			waveE12BField(t, details, "mission_info", "is_complete") != 0 {
			t.Fatalf("MID 229 mission after %d draws = %#v", draws, details["mission_info"])
		}
		advance := waveE12BReply(t, f.send(t, a, stockruntime.BalloonMissionAwardMID, nil, op()), stockruntime.BalloonMissionAwardMID)
		if waveE12BField(t, advance, "mission_info", "mission_id") != 10003 {
			t.Fatalf("3027 10002 = %#v", advance["mission_info"])
		}
		if response := f.send(t, a, stockruntime.BalloonMissionAwardMID, nil, op()); response.HTTPStatus != http.StatusConflict {
			t.Fatalf("3027 mission 10003 at %d darts = %d %#v, want 409", draws, response.HTTPStatus, response.Body)
		}
	})

	t.Run("parameters", func(t *testing.T) {
		for _, testCase := range []struct {
			mid    uint16
			params map[string]any
		}{
			{mid: stockruntime.BalloonDrawPoolMID, params: map[string]any{"pos": int64(0)}},
			{mid: stockruntime.BalloonBuyMID, params: map[string]any{"num": int64(0)}},
			{mid: stockruntime.BalloonNextPoolMID, params: map[string]any{"unexpected": int64(1)}},
		} {
			if response := f.send(t, a, testCase.mid, testCase.params, op()); response.HTTPStatus != http.StatusBadRequest {
				t.Fatalf("MID %d params %#v = %d %#v, want 400", testCase.mid, testCase.params, response.HTTPStatus, response.Body)
			}
		}
	})
}
