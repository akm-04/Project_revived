//go:build postgres

package playerdisplay_test

import (
	"encoding/json"
	"net/http"
	"slices"
	"testing"
	"time"

	"gxb.local/backend/v2/internal/adapters/stockruntime"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/protocol/httpedge"
	"gxb.local/backend/v2/internal/protocol/replyconformance"
)

func i10ShopDispatch(t *testing.T, dispatcher stockruntime.ShopDispatcher, a identity.ActorContext, mid uint16, params map[string]any, op operation.Context) httpedge.Response {
	t.Helper()
	request := playtestRequest(a, mid, params)
	request.Envelope.Operation = op
	return dispatcher.Dispatch(ctx, request)
}

// TestI10ShopType30Native proves CPO-26 option A: the stock Summon shop
// (xyd.ShopType.SUMMON = 30, SummonWindow.lua:795-798) opens six currency-25
// slots from dropbox 640001..640006, the D476 overlay reprices a slot and a
// purchase debits summon_coin and grants the item in one idempotent command.
func TestI10ShopType30Native(t *testing.T) {
	p := pool(t)
	revision := installed(t, p)
	at := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	clock := &i911cFixedClock{at: at}
	a := i911cPlayer(t, p, revision)
	dispatcher := i911cCompositionAt(p, a, clock).Dispatcher

	list := i10ShopDispatch(t, dispatcher, a, 37, map[string]any{}, i911cFixedOperation(at, 30))
	if list.HTTPStatus != http.StatusOK {
		t.Fatalf("MID 37: %+v", list)
	}
	replyconformance.Check(t, 37, list.Body)
	served, _ := list.Body["list"].([]int64)
	if !slices.Contains(served, int64(30)) {
		t.Fatalf("MID 37 list %v does not offer the Summon shop", served)
	}

	load := i10ShopDispatch(t, dispatcher, a, 32, map[string]any{"shop_type": int64(30)}, i911cFixedOperation(at, 30))
	if load.HTTPStatus != http.StatusOK || load.Body["shop_type"] != int64(30) {
		t.Fatalf("MID 32 type 30: %+v", load)
	}
	replyconformance.Check(t, 32, load.Body)
	items := i911cItems(t, load)
	if len(items) != 6 {
		t.Fatalf("type 30 slot count %d, want 6", len(items))
	}
	for position, item := range items {
		if item["index"] != int64(position+1) || item["sell_type"] != int64(25) {
			t.Fatalf("slot %d is not currency 25: %#v", position+1, item)
		}
		if item["sell_price"].(int64) <= 0 {
			t.Fatalf("slot %d has no price: %#v", position+1, item)
		}
	}
	first := items[0]
	index := first["index"].(int64)
	itemID := first["item_id"].(int64)
	itemNum := first["item_num"].(int64)

	overlay := `{"revision":1,"rows":[{"shop_type":30,"index":1,"sell_price":7}]}`
	exec(t, p, `INSERT INTO shop_tuning(singleton,payload,payload_version,revision,updated_at)VALUES(true,$1::jsonb,1,1,$2)`, overlay, at)
	t.Cleanup(func() {
		exec(t, p, `DELETE FROM shop_tuning`)
	})
	tuned := i911cLoad(t, dispatcher, a, 30, at, 31)
	if tuned[0]["index"] != index || tuned[0]["sell_price"] != int64(7) {
		t.Fatalf("D476 reprice = %#v, want index %d price 7", tuned[0], index)
	}

	const startingBalance = int64(100)
	i911cScalar(t, p, a, "summon_coin", startingBalance)
	op := i911cFixedOperation(at, 32)
	buy := i10ShopDispatch(t, dispatcher, a, 33, map[string]any{"shop_type": int64(30), "index": index}, op)
	if buy.HTTPStatus != http.StatusOK || buy.Body["isbuy"] != int64(1) || buy.Body["buy_times"] != int64(1) {
		t.Fatalf("MID 33 type 30: %+v", buy)
	}
	replyconformance.Check(t, 33, buy.Body)
	if got := i911cScalarAmount(t, p, a, "summon_coin"); got != startingBalance-7 {
		t.Fatalf("summon_coin %d -> %d, want %d", startingBalance, got, startingBalance-7)
	}
	if got := i911cStackAmount(t, p, a, itemID); got != itemNum {
		t.Fatalf("granted item %d quantity %d, want %d", itemID, got, itemNum)
	}

	replay := i10ShopDispatch(t, dispatcher, a, 33, map[string]any{"shop_type": int64(30), "index": index}, op)
	if replay.HTTPStatus != http.StatusOK {
		t.Fatalf("replay: %+v", replay)
	}
	firstJSON, _ := json.Marshal(buy.Body)
	replayJSON, _ := json.Marshal(replay.Body)
	if string(firstJSON) != string(replayJSON) {
		t.Fatalf("replay body %s != %s", replayJSON, firstJSON)
	}
	if got := i911cScalarAmount(t, p, a, "summon_coin"); got != startingBalance-7 {
		t.Fatalf("replay debited again: %d", got)
	}
	if got := i911cStackAmount(t, p, a, itemID); got != itemNum {
		t.Fatalf("replay granted again: %d", got)
	}

	again := i10ShopDispatch(t, dispatcher, a, 33, map[string]any{"shop_type": int64(30), "index": index}, i911cFixedOperation(at, 33))
	if again.HTTPStatus != http.StatusConflict || again.Body["error_code"] != int64(35028) {
		t.Fatalf("second purchase of a sold slot: %+v", again)
	}
}
