//go:build postgres

package playerdisplay_test

import (
	"context"
	"fmt"
	"testing"

	pg "gxb.local/backend/v2/internal/adapters/postgres"
	"gxb.local/backend/v2/internal/adapters/postgres/contentstore"
	app "gxb.local/backend/v2/internal/application/summon"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/changes"
	"gxb.local/backend/v2/internal/protocol/replyconformance"
)

// tradingCardCoin is the stored summon_coin balance; a player without the row holds zero.
func tradingCardCoin(t *testing.T, p *pg.Pool, a identity.ActorContext) int64 {
	t.Helper()
	var amount int64
	if err := p.QueryRow(ctx, `SELECT COALESCE((SELECT amount FROM player_currency_balances WHERE player_id=$1 AND resource_key='summon_coin'),0)`, int64(a.PlayerID)).Scan(&amount); err != nil {
		t.Fatal(err)
	}
	return amount
}

func TestI9_3ETradingCardNative(t *testing.T) {
	p := pool(t)
	installed(t, p)
	s := summonMode(p)
	// The HTTP edge opens the request change set F17 renders economy_ from.
	request := func() context.Context {
		tracked, _ := changes.Track(ctx)
		return tracked
	}

	a := companionActor(t, p)
	i911cScalar(t, p, a, "mana", 200000)
	for pull := 1; pull <= 19; pull++ {
		body, e := s.Summon(request(), a, app.Pull{Type: 1, Index: 2}, op())
		if e != nil {
			t.Fatal("Small pull", pull, e)
		}
		if _, present := body["stick_items"]; present || tradingCardCoin(t, p, a) != 0 {
			t.Fatalf("small pull %d paid a token early: %v %d", pull, body["stick_items"], tradingCardCoin(t, p, a))
		}
	}
	var carry string
	if err := p.QueryRow(ctx, `SELECT COALESCE(counters->>'trading_card_small_pulls','') FROM summon_players WHERE player_id=$1`, int64(a.PlayerID)).Scan(&carry); err != nil || carry != "19" {
		t.Fatalf("stored Small carry %q %v, want 19", carry, err)
	}
	body, e := s.Summon(request(), a, app.Pull{Type: 1, Index: 2}, op())
	if e != nil || tradingCardCoin(t, p, a) != 1 {
		t.Fatalf("the twentieth single Small pull paid %d tokens, want 1", tradingCardCoin(t, p, a))
	}
	entries, _ := body["stick_items"].([]any)
	if len(entries) != 1 || fmt.Sprint(entries[0]) != "map[item_id:-1 item_num:1 type:summon_coin]" {
		t.Fatalf("Small stick_items %v", body["stick_items"])
	}
	replyconformance.Check(t, 50, body)

	i911cScalar(t, p, a, "crystal", 2590)
	body, e = s.Summon(request(), a, app.Pull{Type: 2, Index: 2}, op())
	if e != nil || tradingCardCoin(t, p, a) != 11 {
		t.Fatalf("a medium ten-pull paid %d tokens in total, want 11", tradingCardCoin(t, p, a))
	}
	entries, _ = body["stick_items"].([]any)
	if len(entries) != 1 || fmt.Sprint(entries[0]) != "map[item_id:-1 item_num:10 type:summon_coin]" {
		t.Fatalf("medium stick_items %v", body["stick_items"])
	}
	if economy, ok := body["economy_"].(map[string]int64); !ok || economy["summon_coin"] != 11 {
		t.Fatalf("the reply does not report the new summon_coin balance: %v", body["economy_"])
	}
	replyconformance.Check(t, 50, body)

	// tuning.summon.reset in other tests leaves a factory row behind.
	exec(t, p, `DELETE FROM summon_tuning`)
	exec(t, p, `INSERT INTO summon_tuning(payload,updated_at)VALUES('{"version":1,"trading_card_medium_paid_per_pull":0}',now())`)
	i911cScalar(t, p, a, "crystal", 2590)
	body, e = s.Summon(request(), a, app.Pull{Type: 2, Index: 2}, op())
	economy, _ := body["economy_"].(map[string]int64)
	if _, present := body["stick_items"]; e != nil || present || tradingCardCoin(t, p, a) != 11 {
		t.Fatalf("a zero trading card rate paid %v, balance %d, %v", body["stick_items"], tradingCardCoin(t, p, a), e)
	}
	if _, reported := economy["summon_coin"]; reported {
		t.Fatalf("a zero trading card rate reported a summon_coin balance: %v", economy)
	}
	exec(t, p, `DELETE FROM summon_tuning`)

	b := companionActor(t, p)
	premium := summonMode(p)
	premium.Privileges = fixedVIP(9)
	i911cScalar(t, p, b, "crystal", 388)
	sxOperation := op()
	body, e = premium.Summon(request(), b, app.Pull{Type: 4, Index: 1}, sxOperation)
	if e != nil || tradingCardCoin(t, p, b) != 5 {
		t.Fatalf("one SX purchase paid %d tokens, want 5", tradingCardCoin(t, p, b))
	}
	entries, _ = body["stick_items"].([]any)
	if len(entries) != 1 || fmt.Sprint(entries[0]) != "map[item_id:-1 item_num:5 type:summon_coin]" {
		t.Fatalf("SX stick_items %v", body["stick_items"])
	}
	if economy, ok := body["economy_"].(map[string]int64); !ok || economy["summon_coin"] != 5 {
		t.Fatalf("the SX reply does not report the new summon_coin balance: %v", body["economy_"])
	}
	replyconformance.Check(t, 50, body)
	replay, e := premium.Summon(request(), b, app.Pull{Type: 4, Index: 1}, sxOperation)
	if e != nil || tradingCardCoin(t, p, b) != 5 || fmt.Sprint(replay["stick_items"]) != fmt.Sprint(body["stick_items"]) {
		t.Fatalf("the SX receipt replay paid again or changed the reply: balance %d, %v, %v", tradingCardCoin(t, p, b), replay["stick_items"], e)
	}

	catalog, e := (contentstore.Store{}).SummonCatalogTx(ctx, p, installed(t, p))
	if e != nil {
		t.Fatal(e)
	}
	stone, target := catalog.MagicFragment(10001001)
	if !target {
		t.Fatal("10001001 is not a Magic target")
	}
	if _, e = premium.SwitchMagic(ctx, b, 10001001, op()); e != nil {
		t.Fatal("a birth companion is a Magic target", e)
	}
	i911cScalar(t, p, b, "crystal", 500)
	body, e = premium.Magic(request(), b, app.MagicPull{Times: 1, Target: 10001001}, op())
	if e != nil || tradingCardCoin(t, p, b) != 7 {
		t.Fatalf("a Magic pull paid %d tokens in total, want 7", tradingCardCoin(t, p, b))
	}
	entries, _ = body["stick_items"].([]any)
	if len(entries) != 2 || fmt.Sprint(entries[0]) != fmt.Sprintf("map[item_id:%d item_num:%d]", stone, catalog.Policy.Magic.SingleFragments) || fmt.Sprint(entries[1]) != "map[item_id:-1 item_num:2 type:summon_coin]" {
		t.Fatalf("Magic stick_items %v", body["stick_items"])
	}
}
