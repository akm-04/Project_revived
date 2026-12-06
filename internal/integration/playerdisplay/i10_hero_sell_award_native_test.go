//go:build postgres

package playerdisplay_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"gxb.local/backend/v2/internal/adapters/stockruntime"
	"gxb.local/backend/v2/internal/protocol/replyconformance"
)

// TestI10HeroSellAwardNative runs MID 1051 through the dispatcher the API
// registers: the gift's owning pack item is the paid proof and is debited once.
func TestI10HeroSellAwardNative(t *testing.T) {
	database := pool(t)
	a, rev, _ := i911bFixture(t, database)
	composition := itemsEnergyComposition(database, database, a)
	dispatcher := stockruntime.Decorated{Next: stockruntime.HeroSellAwardDispatcher{Authority: playtestAuthority{a}, Service: composition.Service}}

	const (
		heroSellGift = int64(90001077)
		heroSellPack = int64(50001342)
		juice        = int64(50001004)
		manga        = int64(50001009)
	)

	unknown := dispatcher.Dispatch(ctx, i911bRequest(a, 1051, map[string]any{"gift_id": int64(1)}, opPinned(rev)))
	if unknown.HTTPStatus != http.StatusConflict {
		t.Fatalf("unknown gift status %d body %#v", unknown.HTTPStatus, unknown.Body)
	}
	noStack := dispatcher.Dispatch(ctx, i911bRequest(a, 1051, map[string]any{"gift_id": heroSellGift}, opPinned(rev)))
	if noStack.HTTPStatus != http.StatusConflict || noStack.Body["error_code"] != int64(40002) {
		t.Fatalf("missing pack stack status %d body %#v", noStack.HTTPStatus, noStack.Body)
	}

	i911bStack(t, database, a, heroSellPack, 1)
	exact := opPinned(rev)
	first := dispatcher.Dispatch(ctx, i911bRequest(a, 1051, map[string]any{"gift_id": heroSellGift}, exact))
	if first.HTTPStatus != http.StatusOK {
		t.Fatalf("first status %d body %#v", first.HTTPStatus, first.Body)
	}
	replyconformance.Check(t, 1051, first.Body)
	awards := awardRows(t, first.Body["awards"])
	if len(awards) != 3 {
		t.Fatalf("awards %#v", first.Body)
	}
	if number(t, awards[0]["table_id"]) != juice || number(t, awards[0]["item_num"]) != 5 ||
		number(t, awards[1]["table_id"]) != manga || number(t, awards[1]["item_num"]) != 5 {
		t.Fatalf("stack awards %#v", awards)
	}
	if awards[2]["is_partner"] != true || number(t, awards[2]["table_id"]) != 10001231 {
		t.Fatalf("hero award %#v", awards[2])
	}
	if i911bStackQuantity(t, database, a, heroSellPack) != 0 {
		t.Fatalf("pack stack not consumed: %d", i911bStackQuantity(t, database, a, heroSellPack))
	}
	if i911bStackQuantity(t, database, a, juice) != 5 || i911bStackQuantity(t, database, a, manga) != 5 {
		t.Fatalf("stack awards not granted: juice=%d manga=%d", i911bStackQuantity(t, database, a, juice), i911bStackQuantity(t, database, a, manga))
	}

	replay := dispatcher.Dispatch(ctx, i911bRequest(a, 1051, map[string]any{"gift_id": heroSellGift}, exact))
	if replay.HTTPStatus != http.StatusOK {
		t.Fatalf("replay status %d body %#v", replay.HTTPStatus, replay.Body)
	}
	firstJSON, _ := json.Marshal(first.Body)
	replayJSON, _ := json.Marshal(replay.Body)
	if string(firstJSON) != string(replayJSON) {
		t.Fatalf("replay body %s != %s", replayJSON, firstJSON)
	}
	if i911bStackQuantity(t, database, a, juice) != 5 || i911bStackQuantity(t, database, a, manga) != 5 {
		t.Fatal("exact-op replay granted twice")
	}

	second := dispatcher.Dispatch(ctx, i911bRequest(a, 1051, map[string]any{"gift_id": heroSellGift}, opPinned(rev)))
	if second.HTTPStatus != http.StatusConflict || second.Body["error_code"] != int64(40002) {
		t.Fatalf("second call status %d body %#v", second.HTTPStatus, second.Body)
	}

	// A gift that carries a scalar proves the economy_ hook the client reads.
	scalarGift, scalarPack := int64(90002022), int64(50001349)
	scalarActor, scalarRev, _ := i911bFixture(t, database)
	scalarDispatcher := stockruntime.Decorated{Next: stockruntime.HeroSellAwardDispatcher{Authority: playtestAuthority{scalarActor}, Service: itemsEnergyComposition(database, database, scalarActor).Service}}
	i911bStack(t, database, scalarActor, scalarPack, 1)
	scalarReply := scalarDispatcher.Dispatch(ctx, i911bRequest(scalarActor, 1051, map[string]any{"gift_id": scalarGift}, opPinned(scalarRev)))
	if scalarReply.HTTPStatus != http.StatusOK {
		t.Fatalf("scalar gift status %d body %#v", scalarReply.HTTPStatus, scalarReply.Body)
	}
	economy, _ := scalarReply.Body["economy_"].(map[string]any)
	if economy == nil || economy["mana"] != int64(20000) {
		t.Fatalf("economy_ %#v", scalarReply.Body)
	}

	// D476: the operator can withdraw a gift; the next command is a 409.
	overlayActor, overlayRev, _ := i911bFixture(t, database)
	overlayDispatcher := stockruntime.Decorated{Next: stockruntime.HeroSellAwardDispatcher{Authority: playtestAuthority{overlayActor}, Service: itemsEnergyComposition(database, database, overlayActor).Service}}
	i911bStack(t, database, overlayActor, heroSellPack, 1)
	exec(t, database, `INSERT INTO items_energy_tuning(payload,updated_at)VALUES('{"hero_sell_gifts":{"90001077":{"off":true}}}'::jsonb,now()) ON CONFLICT(singleton)DO UPDATE SET payload=excluded.payload,updated_at=excluded.updated_at`)
	t.Cleanup(func() { exec(t, database, `DELETE FROM items_energy_tuning`) })
	withdrawn := overlayDispatcher.Dispatch(ctx, i911bRequest(overlayActor, 1051, map[string]any{"gift_id": heroSellGift}, opPinned(overlayRev)))
	if withdrawn.HTTPStatus != http.StatusConflict {
		t.Fatalf("withdrawn gift status %d body %#v", withdrawn.HTTPStatus, withdrawn.Body)
	}
	if i911bStackQuantity(t, database, overlayActor, heroSellPack) != 1 {
		t.Fatal("withdrawn gift consumed the pack")
	}
}
