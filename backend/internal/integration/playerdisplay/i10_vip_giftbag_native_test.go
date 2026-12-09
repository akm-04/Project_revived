//go:build postgres

package playerdisplay_test

import (
	"net/http"
	"testing"
	"time"

	pg "gxb.local/backend/v2/internal/adapters/postgres"
	"gxb.local/backend/v2/internal/adapters/stockruntime"
	"gxb.local/backend/v2/internal/application/commerceprivilege"
	"gxb.local/backend/v2/internal/domain/identity"
	d "gxb.local/backend/v2/internal/domain/privilege"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/protocol/httpedge"
	"gxb.local/backend/v2/internal/protocol/replyconformance"
)

const (
	i10GiftBagOnce      = int64(90002002)
	i10GiftBagChained   = int64(90002003)
	i10GiftBagVipXP     = int64(90002277)
	i10GiftBagNotListed = int64(80002001)
)

func i10ChargeDispatch(t *testing.T, dispatcher stockruntime.ChargeDispatcher, a identity.ActorContext, mid uint16, params map[string]any, op operation.Context) httpedge.Response {
	t.Helper()
	return dispatcher.Dispatch(ctx, playtestRequestOp(a, mid, params, op))
}

func i10GiftBagCatalogue(t *testing.T, p *pg.Pool, revision string) map[int64]d.GiftBagProduct {
	t.Helper()
	catalog, err := (commerceprivilege.Charge{Content: chargeService(p).Content}).Content.ChargeCatalogTx(ctx, p, revision)
	if err != nil {
		t.Fatal(err)
	}
	bags := make(map[int64]d.GiftBagProduct, len(catalog.GiftBags))
	for _, bag := range catalog.GiftBags {
		bags[bag.ID] = bag
	}
	return bags
}

func i10GiftBags(t *testing.T, body map[string]any) map[int64]d.GiftBag {
	t.Helper()
	rows, ok := body["giftbags"].([]d.GiftBag)
	if !ok {
		t.Fatalf("354 giftbags is not the typed row array: %#v", body["giftbags"])
	}
	out := make(map[int64]d.GiftBag, len(rows))
	for _, row := range rows {
		out[row.ChargeID] = row
	}
	return out
}

// TestI10VipGiftBagNative proves the VIP window gift-bag backend end to end: 354
// advertises the source page-2 bags the tap accepts, the one-shot and
// require_charge terms hold across two taps, the reward (gift items + crystal +
// mana) settles atomically with the gift's vip_exp, the receipt is idempotent,
// a rebuy is a 409 and the D476 overlay withdraws a bag from both reads and the
// tap. 80002001 stays refused: it is not a recharge-table product.
func TestI10VipGiftBagNative(t *testing.T) {
	p := pool(t)
	revision := installed(t, p)
	at := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	a := bornActor(t, p)
	dispatcher := stockruntime.ChargeDispatcher{Authority: playtestAuthority{actor: a}, Service: chargeService(p)}
	catalog := i10GiftBagCatalogue(t, p, revision)
	first, listed := catalog[i10GiftBagOnce]
	second, chained := catalog[i10GiftBagChained]
	if !listed || !chained || first.Crystal <= 0 || len(first.Items) == 0 || second.RequireCharge != i10GiftBagOnce {
		t.Fatalf("installed gift bags missing: %+v %+v", first, second)
	}

	list := i10ChargeDispatch(t, dispatcher, a, 354, map[string]any{}, op())
	if list.HTTPStatus != http.StatusOK {
		t.Fatalf("MID 354: %+v", list)
	}
	replyconformance.Check(t, 354, list.Body)
	if bags := i10GiftBags(t, list.Body); bags[i10GiftBagOnce].EndTime != -1 || bags[i10GiftBagChained].ChargeID != 0 {
		t.Fatalf("354 before buying = %+v, want %d listed without a countdown and the chained bag waiting", bags, i10GiftBagOnce)
	}

	startCrystal := crystalBalance(t, p, a)
	intent := uuid().String()
	tap := i10ChargeDispatch(t, dispatcher, a, 32000, map[string]any{"charge_id": i10GiftBagOnce, "intent_id": intent}, op())
	if tap.HTTPStatus != http.StatusOK {
		t.Fatalf("MID 32000 gift bag: %+v", tap)
	}
	params := segment(t, tap.Body)
	if number(t, params["delta"]) != first.Crystal || number(t, params["charge_id"]) != i10GiftBagOnce {
		t.Fatalf("recharge params = %#v", params)
	}
	if got := crystalBalance(t, p, a); got != startCrystal+first.Crystal {
		t.Fatalf("crystal %d -> %d, want +%d", startCrystal, got, first.Crystal)
	}
	if got := chargeStackQuantity(t, p, a, first.Items[0]); got != first.ItemNums[0] {
		t.Fatalf("gift item %d quantity %d, want %d", first.Items[0], got, first.ItemNums[0])
	}
	root, ok, err := chargeService(p).Store.ReadPrivilegeTx(ctx, p, a.PlayerID, false)
	if err != nil || !ok || root.Charge != first.VIPXP {
		t.Fatalf("privilege root = %+v %v, want the gift's %d vip xp", root, err, first.VIPXP)
	}
	var ledger int64
	if err := p.QueryRow(ctx, `SELECT COALESCE(sum(qualifying_diamonds),0) FROM commerce_charge_events WHERE player_id=$1 AND charge_id=$2`, int64(a.PlayerID), i10GiftBagOnce).Scan(&ledger); err != nil {
		t.Fatal(err)
	}
	if ledger != first.Crystal {
		t.Fatalf("paid ledger = %d, want the gift's %d base diamonds", ledger, first.Crystal)
	}

	replay := i10ChargeDispatch(t, dispatcher, a, 32000, map[string]any{"charge_id": i10GiftBagOnce, "intent_id": intent}, op())
	if replay.HTTPStatus != http.StatusOK || number(t, segment(t, replay.Body)["delta"]) != first.Crystal {
		t.Fatalf("replay: %+v", replay)
	}
	if got := crystalBalance(t, p, a); got != startCrystal+first.Crystal {
		t.Fatalf("replay granted again: %d", got)
	}
	rebuy := i10ChargeDispatch(t, dispatcher, a, 32000, map[string]any{"charge_id": i10GiftBagOnce, "intent_id": uuid().String()}, op())
	if rebuy.HTTPStatus != http.StatusConflict {
		t.Fatalf("one-shot rebuy: %+v", rebuy)
	}

	list = i10ChargeDispatch(t, dispatcher, a, 354, map[string]any{}, op())
	bags := i10GiftBags(t, list.Body)
	if _, still := bags[i10GiftBagOnce]; still {
		t.Fatalf("354 kept the bought one-shot bag: %+v", bags)
	}
	if unlocked := bags[i10GiftBagChained]; unlocked.ChargeID != i10GiftBagChained || unlocked.ChargeCount != 0 {
		t.Fatalf("354 did not unlock %d after %d: %+v", i10GiftBagChained, i10GiftBagOnce, bags)
	}
	emit := i10ChargeDispatch(t, dispatcher, a, 32000, map[string]any{"charge_id": i10GiftBagChained, "intent_id": uuid().String()}, op())
	if emit.HTTPStatus != http.StatusOK {
		t.Fatalf("chained gift bag: %+v", emit)
	}

	xpBag, xpListed := catalog[i10GiftBagVipXP]
	if !xpListed || xpBag.VIPXP <= 0 {
		t.Fatalf("vip-xp gift bag missing: %+v", xpBag)
	}
	xpStart := crystalBalance(t, p, a)
	xpTap := i10ChargeDispatch(t, dispatcher, a, 32000, map[string]any{"charge_id": i10GiftBagVipXP, "intent_id": uuid().String()}, op())
	if xpTap.HTTPStatus != http.StatusOK {
		t.Fatalf("vip-xp gift bag: %+v", xpTap)
	}
	root, ok, err = chargeService(p).Store.ReadPrivilegeTx(ctx, p, a.PlayerID, false)
	if err != nil || !ok || root.Charge != xpBag.VIPXP {
		t.Fatalf("privilege after %d = %+v %v, want the gift's %d vip xp", i10GiftBagVipXP, root, err, xpBag.VIPXP)
	}
	if got := crystalBalance(t, p, a); got != xpStart+xpBag.Crystal {
		t.Fatalf("crystal after vip-xp bag %d -> %d, want +%d", xpStart, got, xpBag.Crystal)
	}

	unknown := i10ChargeDispatch(t, dispatcher, a, 32000, map[string]any{"charge_id": i10GiftBagNotListed, "intent_id": uuid().String()}, op())
	if unknown.HTTPStatus != http.StatusConflict {
		t.Fatalf("80002001 is not a recharge product and must refuse: %+v", unknown)
	}

	overlay := `{"version":1,"mode":"GRANT","products":{"90002004":{"off":true}}}`
	exec(t, p, `INSERT INTO commerce_recharge_tuning(singleton,payload,updated_at)VALUES(true,$1::jsonb,$2) ON CONFLICT(singleton) DO UPDATE SET payload=excluded.payload,updated_at=excluded.updated_at`, overlay, at)
	t.Cleanup(func() { exec(t, p, `DELETE FROM commerce_recharge_tuning`) })
	list = i10ChargeDispatch(t, dispatcher, a, 354, map[string]any{}, op())
	if _, shown := i10GiftBags(t, list.Body)[90002004]; shown {
		t.Fatalf("D476 off bag still advertised: %+v", list.Body["giftbags"])
	}
	withdrawn := i10ChargeDispatch(t, dispatcher, a, 32000, map[string]any{"charge_id": int64(90002004), "intent_id": uuid().String()}, op())
	if withdrawn.HTTPStatus != http.StatusConflict {
		t.Fatalf("D476 off bag tap: %+v", withdrawn)
	}
}
