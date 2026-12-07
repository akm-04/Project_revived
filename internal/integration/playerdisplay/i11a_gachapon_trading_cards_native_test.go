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
	"gxb.local/backend/v2/internal/adapters/postgres/operatorstore"
	"gxb.local/backend/v2/internal/adapters/postgres/summonstore"
	"gxb.local/backend/v2/internal/application/operator"
	appsummon "gxb.local/backend/v2/internal/application/summon"
	anniversarygachadomain "gxb.local/backend/v2/internal/domain/events/anniversarygacha"
	wavee10adomain "gxb.local/backend/v2/internal/domain/events/wavee10a"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/clock"
	"gxb.local/backend/v2/internal/foundation/ids"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/tx"
)

// TestI11aGachaponTradingCardsNative proves TRADING_CARD_SUMMON_GRANT_V1 for
// the event gachapons 1068 and 1187: the pull transaction pays rate*pulls
// summon_coin, the reply carries the {table_id:-1, type:"summon_coin"} entry,
// an exact-op replay pays nothing again, and trading_card_gachapon_per_pull: 0
// disables it.
func TestI11aGachaponTradingCardsNative(t *testing.T) {
	p := pool(t)
	_ = installed(t, p)
	coin := func(a identity.ActorContext) int64 { return tradingCardCoin(t, p, a) }
	// The login reconciler also writes event_sevenlogin_state for these
	// occurrences; drop those rows before the occurrence delete.
	reset := func(activityID int64) {
		exec(t, p, "DELETE FROM event_sevenlogin_state WHERE occurrence_id IN (SELECT id FROM event_occurrences WHERE activity_id=$1)", activityID)
		extensionReset(t, p, activityID)
	}

	// Event 1068: one login coin per pull, charged 300-diamond rows.
	reset(wavee10adomain.GashaponActivityID)
	gashapon := waveE10AServices(t, p)
	waveE8D1DeployAndSchedule(t, p, gashapon.modules, wavee10adomain.GashaponActivityID, "7d", time.Now().UTC().Add(-time.Hour))

	single := bornActor(t, p)
	singleFixture := gashapon.forActor(single)
	gachaponChargeRows(t, p, single, 1)
	singleOp := op()
	singleBody, singleRaw := requireWaveE10AClaimOK(t, singleFixture.reward, single, map[string]any{"activity_id": wavee10adomain.GashaponActivityID, "sub_award_id": 1}, singleOp, "1068 single pull")
	if got := coin(single); got != 1 {
		t.Fatalf("1068 single pull balance = %d, want 1", got)
	}
	if entry := gachaponSummonCoinAward(t, singleBody); waveE1BNumber(t, entry["item_num"]) != 1 {
		t.Fatalf("1068 single pull summon_coin entry = %#v", entry)
	}
	replayStatus, replayBody := waveE10AClaim(t, singleFixture.reward, single, map[string]any{"activity_id": wavee10adomain.GashaponActivityID, "sub_award_id": 1}, singleOp)
	replayRaw, _ := json.Marshal(replayBody)
	if replayStatus != http.StatusOK || !bytes.Equal(singleRaw, replayRaw) || coin(single) != 1 {
		t.Fatalf("1068 single pull exact replay = %d %#v, balance %d", replayStatus, replayBody, coin(single))
	}

	ten := bornActor(t, p)
	tenFixture := gashapon.forActor(ten)
	gachaponChargeRows(t, p, ten, 10)
	tenOp := op()
	tenBody, tenRaw := requireWaveE10AClaimOK(t, tenFixture.reward, ten, map[string]any{"activity_id": wavee10adomain.GashaponActivityID, "sub_award_id": 2}, tenOp, "1068 ten pull")
	if got := coin(ten); got != 10 {
		t.Fatalf("1068 ten pull balance = %d, want 10", got)
	}
	if entry := gachaponSummonCoinAward(t, tenBody); waveE1BNumber(t, entry["item_num"]) != 10 {
		t.Fatalf("1068 ten pull summon_coin entry = %#v", entry)
	}
	if awards := waveE1BAwards(t, tenBody["awards"]); len(awards) != 11 {
		t.Fatalf("1068 ten pull awards = %d, want 11 (ten drops and one token entry)", len(awards))
	}
	replayStatus, replayBody = waveE10AClaim(t, tenFixture.reward, ten, map[string]any{"activity_id": wavee10adomain.GashaponActivityID, "sub_award_id": 2}, tenOp)
	replayRaw, _ = json.Marshal(replayBody)
	if replayStatus != http.StatusOK || !bytes.Equal(tenRaw, replayRaw) || coin(ten) != 10 {
		t.Fatalf("1068 ten pull exact replay = %d %#v, balance %d", replayStatus, replayBody, coin(ten))
	}

	// Event 1187: one draw coin per 150-medal game day.
	reset(anniversarygachadomain.ActivityID)
	anniversary := waveE7BServices(t, p)
	waveE8D1DeployAndSchedule(t, p, anniversary.modules, anniversarygachadomain.ActivityID, "30d", time.Now().UTC().Add(-12*24*time.Hour))

	gachaSingle := bornActor(t, p)
	gachaSingleFixture := anniversary.forActor(gachaSingle)
	gachaponMedalDays(t, p, gachaSingle, 1)
	gachaSingleOp := op()
	gachaSingleBody, gachaSingleRaw := gachaClaim(t, gachaSingleFixture, gachaSingle, 1, gachaSingleOp, "1187 single pull")
	if got := coin(gachaSingle); got != 1 {
		t.Fatalf("1187 single pull balance = %d, want 1", got)
	}
	if entry := gachaponSummonCoinAward(t, gachaSingleBody); waveE1BNumber(t, entry["item_num"]) != 1 {
		t.Fatalf("1187 single pull summon_coin entry = %#v", entry)
	}
	gachaReplayBody, gachaReplayRaw := gachaClaim(t, gachaSingleFixture, gachaSingle, 1, gachaSingleOp, "1187 single pull replay")
	if !bytes.Equal(gachaSingleRaw, gachaReplayRaw) || coin(gachaSingle) != 1 {
		t.Fatalf("1187 single pull exact replay paid again: %#v, balance %d", gachaReplayBody, coin(gachaSingle))
	}

	gachaTen := bornActor(t, p)
	gachaTenFixture := anniversary.forActor(gachaTen)
	gachaponMedalDays(t, p, gachaTen, 10)
	gachaTenOp := op()
	gachaTenBody, gachaTenRaw := gachaClaim(t, gachaTenFixture, gachaTen, 2, gachaTenOp, "1187 ten pull")
	if got := coin(gachaTen); got != 10 {
		t.Fatalf("1187 ten pull balance = %d, want 10", got)
	}
	if entry := gachaponSummonCoinAward(t, gachaTenBody); waveE1BNumber(t, entry["item_num"]) != 10 {
		t.Fatalf("1187 ten pull summon_coin entry = %#v", entry)
	}
	if awards := waveE1BAwards(t, gachaTenBody["awards"]); len(awards) != 11 {
		t.Fatalf("1187 ten pull awards = %d, want 11 (ten drops and one token entry)", len(awards))
	}
	_, gachaReplayRaw = gachaClaim(t, gachaTenFixture, gachaTen, 2, gachaTenOp, "1187 ten pull replay")
	if !bytes.Equal(gachaTenRaw, gachaReplayRaw) || coin(gachaTen) != 10 {
		t.Fatalf("1187 ten pull exact replay paid again: balance %d", coin(gachaTen))
	}

	// The operator overlay disables both event gachapons: no token entry, no grant.
	gachaponTuningSet(t, p, map[string]any{"version": 1, "trading_card_gachapon_per_pull": 0})
	disabled := bornActor(t, p)
	disabledFixture := gashapon.forActor(disabled)
	gachaponChargeRows(t, p, disabled, 1)
	disabledBody, _ := requireWaveE10AClaimOK(t, disabledFixture.reward, disabled, map[string]any{"activity_id": wavee10adomain.GashaponActivityID, "sub_award_id": 1}, op(), "1068 disabled pull")
	gachaponNoSummonCoinAward(t, disabledBody)
	if got := coin(disabled); got != 0 {
		t.Fatalf("a zero rate paid %d summon_coin", got)
	}
	gachaDisabled := bornActor(t, p)
	gachaDisabledFixture := anniversary.forActor(gachaDisabled)
	gachaponMedalDays(t, p, gachaDisabled, 1)
	gachaDisabledBody, _ := gachaClaim(t, gachaDisabledFixture, gachaDisabled, 1, op(), "1187 disabled pull")
	gachaponNoSummonCoinAward(t, gachaDisabledBody)
	if got := coin(gachaDisabled); got != 0 {
		t.Fatalf("a zero 1187 rate paid %d summon_coin", got)
	}
	gachaponTuningReset(t, p)
}

// gachaClaim dispatches one MID 231 1187 pull and returns the body and its JSON.
func gachaClaim(t *testing.T, fixture waveE7BFixture, actor identity.ActorContext, subAwardID int64, claimOp operation.Context, label string) (map[string]any, []byte) {
	t.Helper()
	response := fixture.reward.Dispatch(ctx, playtestRequestOp(actor, 231, map[string]any{"activity_id": anniversarygachadomain.ActivityID, "sub_award_id": subAwardID}, claimOp))
	if response.HTTPStatus != http.StatusOK {
		t.Fatalf("%s: %d %#v cause=%v", label, response.HTTPStatus, response.Body, response.Cause)
	}
	body := waveE1BReply(t, response)
	raw, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	return body, raw
}

// gachaponChargeRows seeds separate 300-diamond paid rows, one draw coin each.
func gachaponChargeRows(t *testing.T, p *pg.Pool, actor identity.ActorContext, rows int) {
	t.Helper()
	for index := 0; index < rows; index++ {
		exec(t, p, "INSERT INTO commerce_charge_events(event_id,player_id,logical_server_id,charge_id,qualifying_diamonds,at,operation_id)VALUES($1,$2,$3,1,300,$4,$5)",
			uuid().String(), int64(actor.PlayerID), int64(actor.LogicalServerID), time.Now().UTC(), uuid().String())
	}
}

// gachaponMedalDays seeds one qualifying 150-medal day per draw coin.
func gachaponMedalDays(t *testing.T, p *pg.Pool, actor identity.ActorContext, days int) {
	t.Helper()
	for day := 1; day <= days; day++ {
		exec(t, p, `INSERT INTO event_player_facts(player_id,fact_key,kind,source_domain,source_business_key,delta,value,occurred_at)
VALUES($1,$2,'DAILY_QUEST_MEDAL','native',$2,150,150,$3)`,
			int64(actor.PlayerID), "gachapon-medal-"+uuid().String(), time.Now().UTC().Add(-time.Duration(day)*24*time.Hour))
	}
}

// gachaponSummonCoinAward asserts the reply has exactly one summon_coin entry and returns it.
func gachaponSummonCoinAward(t *testing.T, body map[string]any) map[string]any {
	t.Helper()
	entries := gashaponCurrencyAwards(t, body)
	if len(entries) != 1 {
		t.Fatalf("summon_coin awards = %#v", body["awards"])
	}
	if entries[0]["type"] != "summon_coin" {
		t.Fatalf("summon_coin award = %#v", entries[0])
	}
	return entries[0]
}

func gachaponNoSummonCoinAward(t *testing.T, body map[string]any) {
	t.Helper()
	if entries := gashaponCurrencyAwards(t, body); len(entries) != 0 {
		t.Fatalf("a zero rate replied a summon_coin award: %#v", body["awards"])
	}
}

func gashaponCurrencyAwards(t *testing.T, body map[string]any) []map[string]any {
	t.Helper()
	var out []map[string]any
	for _, award := range waveE1BAwards(t, body["awards"]) {
		if waveE1BNumber(t, award["table_id"]) == -1 {
			out = append(out, award)
		}
	}
	return out
}

// gachaponTuningSet runs the real tuning.summon.set operator command.
func gachaponTuningSet(t *testing.T, p *pg.Pool, document map[string]any) {
	t.Helper()
	raw, err := json.Marshal(document)
	if err != nil {
		t.Fatal(err)
	}
	gachaponTuningCommand(t, p, appsummon.CommandTuningSet, raw)
}

// gachaponTuningReset restores the factory overlay so the next test sees the source rate.
func gachaponTuningReset(t *testing.T, p *pg.Pool) {
	t.Helper()
	gachaponTuningCommand(t, p, appsummon.CommandTuningReset, json.RawMessage("{}"))
}

func gachaponTuningCommand(t *testing.T, p *pg.Pool, name string, payload json.RawMessage) {
	t.Helper()
	var revision int64
	if err := p.QueryRow(ctx, "SELECT COALESCE(MAX(revision),0) FROM operator_tuning_history WHERE overlay='summon'").Scan(&revision); err != nil {
		t.Fatal(err)
	}
	key, err := ids.NewUUID()
	if err != nil {
		t.Fatal(err)
	}
	command, err := operator.NewCommand(name, operator.Envelope{
		Principal: "root", Role: operator.RoleRoot, Scope: "global", Reason: "T0076 gachapon trading cards native",
		SemanticKey: key.String(), ExpectedRevision: &revision,
	}, payload)
	if err != nil {
		t.Fatal(err)
	}
	bus := operator.Bus{Runner: tx.Runner{DB: p}, Clock: clock.System{}, Store: operatorstore.Store{},
		Handlers: appsummon.TuningCommands{Store: summonstore.Store{}, Content: contentstore.Store{Queryer: p}}.Handlers()}
	outcome, err := bus.Execute(ctx, command)
	if err != nil || outcome.State != operator.StateApplied {
		t.Fatalf("%s: %v %s %s", name, err, outcome.State, outcome.Result)
	}
}
