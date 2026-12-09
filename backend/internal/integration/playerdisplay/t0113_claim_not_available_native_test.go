//go:build postgres

package playerdisplay_test

import (
	"bytes"
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"gxb.local/backend/v2/internal/adapters/postgres/contentstore"
	"gxb.local/backend/v2/internal/adapters/postgres/i5store"
	"gxb.local/backend/v2/internal/adapters/stockruntime"
	"gxb.local/backend/v2/internal/application/events/wavee1a"
	"gxb.local/backend/v2/internal/application/i5"
	"gxb.local/backend/v2/internal/domain/grant"
	"gxb.local/backend/v2/internal/domain/mail"
	"gxb.local/backend/v2/internal/foundation/tx"
)

// TestT0113IllusionMailClaimsParadiseCoin claims an ILLUSION_SETTLEMENT mail
// through the stock MID 369 path; paradise_coin must resolve as an ENABLED_R4
// scalar (eco_type.lua:151-155, "Fantasy Coin").
func TestT0113IllusionMailClaimsParadiseCoin(t *testing.T) {
	p := pool(t)
	installed(t, p)
	a := bornActor(t, p)
	values := i5store.Store{Queryer: p}
	transaction, err := p.Begin(ctx, tx.Options{Isolation: tx.Serializable})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err = (i5.SettlementMail{Store: values}).DeliverTx(ctx, transaction, i5.SettlementMailRequest{
		Recipient: a.PlayerID, SourceKind: "ILLUSION_SETTLEMENT", SourceKey: "t0113",
		Title: "Fantasy Settlement", Sender: "Fantasy", Body: "Fantasy boss 1 on day 1",
		PolicyVersion: "I9_ILLUSION_POLICY_V1", At: time.Now().UTC(),
		Lines: []grant.Line{{Kind: grant.ScalarCurrency, ResourceKey: "paradise_coin", Amount: 1600}},
	}); err != nil {
		transaction.Rollback(ctx)
		t.Fatal(err)
	}
	if err = transaction.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	list, _, _, err := values.ListMail(ctx, a.PlayerID, time.Now().UTC(), 20)
	if err != nil {
		t.Fatal(err)
	}
	var address mail.Address
	found := false
	for _, record := range list {
		if record.SourceKind == "ILLUSION_SETTLEMENT" {
			address, found = record.Address, true
		}
	}
	if !found {
		t.Fatal("settlement mail not listed")
	}
	claimed, err := compositeI5(p).ClaimMail(ctx, a, address, op())
	if err != nil {
		t.Fatalf("claim paradise_coin mail: %v", err)
	}
	if len(claimed.Rewards) != 1 || claimed.Rewards[0].ResourceKey != "paradise_coin" || claimed.Rewards[0].ItemNum != 1600 {
		t.Fatalf("claim rewards = %+v", claimed.Rewards)
	}
	if got := scalarAmount(t, p, a, "paradise_coin"); got != 1600 {
		t.Fatalf("paradise_coin balance = %d, want 1600", got)
	}
}

// TestT0113FirstRechargeAwardChoice drives MID 231 the way
// FirstStoreConfirmAwardWindow.lua:11-13,65 does: activity 1001 with
// award_id 1..3 selects that activity_first_charge.lua row's gift, while one
// player still owns only the single claim-ledger row.
func TestT0113FirstRechargeAwardChoice(t *testing.T) {
	p := pool(t)
	revision := installed(t, p)
	extensionReset(t, p, wavee1a.FirstRechargeActivityID)
	modules := waveE1AModules(t, p)
	waveE1ADeployAndSchedule(t, p, modules, wavee1a.FirstRechargeActivityID, "permanent")
	a := bornActor(t, p)
	tapRecharge(t, p, revision, a, 80001002, uuid().String())
	service := extensionClaims(t, p, modules)
	reward := stockruntime.ActivityRewardDispatcher{Authority: playtestAuthority{a}, Service: service}

	body, raw := requireWaveE1AClaimOK(t, reward, a, map[string]any{"activity_id": wavee1a.FirstRechargeActivityID, "award_id": int64(2)}, "1001 award 2")
	awards, ok := body["awards"].([]map[string]any)
	if !ok {
		t.Fatalf("awards = %#v", body["awards"])
	}
	hanXiandi := false
	for _, award := range awards {
		table, tableOK := numberValue(award["table_id"])
		if tableOK && table == 10001170 && award["is_partner"] == true {
			hanXiandi = true
		}
	}
	if !hanXiandi {
		t.Fatalf("award 2 did not grant Han Xiandi (activity_first_charge row 2 -> gift 90001737): %s", raw)
	}
	for _, award := range []int64{1, 3} {
		if status, body := waveE1AClaim(t, reward, a, op(), map[string]any{"activity_id": wavee1a.FirstRechargeActivityID, "award_id": award}); status != http.StatusConflict {
			t.Fatalf("second claim with award %d: %d %#v, want 409", award, status, body)
		}
	}
	if got := scalar(t, p, `SELECT count(*) FROM player_event_claims c JOIN event_occurrences o ON o.id=c.occurrence_id WHERE c.player_id=$1 AND o.activity_id=$2`, int64(a.PlayerID), wavee1a.FirstRechargeActivityID); got != 1 {
		t.Fatalf("claim ledger rows = %d, want one", got)
	}
	if status, body := waveE1AClaim(t, reward, a, op(), map[string]any{"activity_id": wavee1a.FirstRechargeActivityID, "award_id": int64(4)}); status != http.StatusBadRequest {
		t.Fatalf("award_id 4: %d %#v, want 400", status, body)
	}

	// A fresh player's no-award claim keeps the legacy gift 90001001.
	fresh := bornActor(t, p)
	tapRecharge(t, p, revision, fresh, 80001002, uuid().String())
	freshReward := stockruntime.ActivityRewardDispatcher{Authority: playtestAuthority{fresh}, Service: service}
	before := stackQuantity(t, p, fresh.PlayerID, 50001002)
	requireWaveE1AClaimOK(t, freshReward, fresh, map[string]any{"activity_id": wavee1a.FirstRechargeActivityID}, "1001 no award")
	if got := stackQuantity(t, p, fresh.PlayerID, 50001002) - before; got != 10 {
		t.Fatalf("no-award claim granted %d of 50001002, want 10", got)
	}
}

// TestT0113SevenDayGoalOverflowMail claims 1020 at level 43 with the gift's
// item stack nearly full: the fitting units land in the stack, the excess waits
// in overflow mail, and replay never grants or mails twice.
func TestT0113SevenDayGoalOverflowMail(t *testing.T) {
	p := pool(t)
	revision := installed(t, p)
	extensionReset(t, p, wavee1a.SevenDayGoalActivityID)
	modules := waveE1AModules(t, p)
	waveE1ADeployAndSchedule(t, p, modules, wavee1a.SevenDayGoalActivityID, "permanent")
	a := bornActor(t, p)
	exec(t, p, `UPDATE player_directory_profiles SET lev=43 WHERE player_id=$1`, int64(a.PlayerID))
	reward := stockruntime.ActivityRewardDispatcher{Authority: playtestAuthority{a}, Service: extensionClaims(t, p, modules)}

	item := int64(50001004)
	resolved, err := (contentstore.Store{}).ResolveResourceTx(ctx, p, revision, grant.Line{Kind: grant.StackItem, ItemID: item, Amount: 1})
	if err != nil || resolved.Stack == nil || resolved.Stack.StackCap < 10 {
		t.Fatalf("fixture stack item unresolved: %v", err)
	}
	capacity := resolved.Stack.StackCap
	existing := stackQuantity(t, p, a.PlayerID, item)
	if existing < capacity-4 {
		grantGenuine(t, p, a, revision, "t0113 fill stack", []grant.Line{{Kind: grant.StackItem, ItemID: item, Amount: capacity - 4 - existing}})
	}
	if got := stackQuantity(t, p, a.PlayerID, item); got != capacity-4 {
		t.Fatalf("fixture stack = %d, want %d", got, capacity-4)
	}

	firstOp := op()
	first := reward.Dispatch(ctx, playtestRequestOp(a, 231, map[string]any{"activity_id": wavee1a.SevenDayGoalActivityID}, firstOp))
	if first.HTTPStatus != http.StatusOK {
		t.Fatalf("1020 claim: %d %#v", first.HTTPStatus, first.Body)
	}
	if got := stackQuantity(t, p, a.PlayerID, item); got != capacity {
		t.Fatalf("claim saved %d/%d units, want a full stack", got, capacity)
	}
	if got := scalar(t, p, `SELECT COALESCE(sum(a.amount),0) FROM mail_attachments a JOIN mail_records m USING(mail_uuid) WHERE m.recipient_player_id=$1 AND m.source_kind='GRANT_OVERFLOW' AND a.item_id=$2`, int64(a.PlayerID), item); got != 6 {
		t.Fatalf("overflow mail carries %d of %d, want 6", got, item)
	}
	raw, _ := json.Marshal(first.Body)

	replay := reward.Dispatch(ctx, playtestRequestOp(a, 231, map[string]any{"activity_id": wavee1a.SevenDayGoalActivityID}, firstOp))
	replayRaw, _ := json.Marshal(replay.Body)
	if replay.HTTPStatus != http.StatusOK || !bytes.Equal(raw, replayRaw) {
		t.Fatalf("replay = %d %s, want %s", replay.HTTPStatus, replayRaw, raw)
	}
	if stackQuantity(t, p, a.PlayerID, item) != capacity {
		t.Fatal("replay granted into a full stack")
	}
	requireWaveE1AClaimOK(t, reward, a, map[string]any{"activity_id": wavee1a.SevenDayGoalActivityID}, "1020 duplicate")
	if got := scalar(t, p, `SELECT count(*) FROM mail_records WHERE recipient_player_id=$1 AND source_kind='GRANT_OVERFLOW'`, int64(a.PlayerID)); got != 1 {
		t.Fatalf("overflow mails = %d, want one", got)
	}
}
