//go:build postgres

package playerdisplay_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"gxb.local/backend/v2/internal/adapters/postgres"
	"gxb.local/backend/v2/internal/adapters/postgres/contentstore"
	"gxb.local/backend/v2/internal/adapters/postgres/memoirstore"
	applicationcombat "gxb.local/backend/v2/internal/application/combat"
	"gxb.local/backend/v2/internal/application/i5"
	application "gxb.local/backend/v2/internal/application/memoir"
	"gxb.local/backend/v2/internal/domain/campaign"
	"gxb.local/backend/v2/internal/domain/combat"
	"gxb.local/backend/v2/internal/domain/economy"
	"gxb.local/backend/v2/internal/domain/grant"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/domain/march"
	"gxb.local/backend/v2/internal/domain/memoir"
	"gxb.local/backend/v2/internal/foundation/ids"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/payload"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

func memoirMode(t *testing.T, pool *postgres.Pool, clock *workplaceTime) application.Mode {
	t.Helper()
	base := marchMode(t, pool)
	fight := combatService(t, pool)
	owner := base.Grants.(i5.Service)
	mode := application.Mode{Timed: base.Timed, Fresh: pool, Store: memoirstore.Store{}, Content: contentstore.Store{Queryer: pool}, Fence: base.Fence, Functions: base.Functions, Heroes: base.Heroes, HeroLocks: base.HeroLocks, Roster: fight.Inputs.Heroes, Pets: fight.Inputs.Pets, Opponents: base.Opponents, Combat: fight, Grants: owner, Costs: base.Costs, Energy: owner, Exchange: owner, Receipts: base.Receipts, ReceiptRead: base.ReceiptRead, BattleCounts: battleCountObserver(pool)}
	mode.Timed.Binder.Time = clock
	return mode
}
func memoirRecord(t *testing.T, pool *postgres.Pool, actor identity.ActorContext) memoir.State {
	t.Helper()
	state, present, err := (memoirstore.Store{}).ReadTx(ctx, pool, actor.PlayerID)
	if err != nil || !present {
		t.Fatal(present, err)
	}
	return state
}
func memoirWin(t *testing.T, mode application.Mode, state memoir.State, actor identity.ActorContext, position int, partner int64) application.MonsterResult {
	t.Helper()
	kind := state.Board.Cells[position-1]
	fight := state.Board.Enemies[position]
	catalog, err := mode.Content.MemoirCatalogTx(ctx, mode.Fresh, state.Revision)
	if err != nil {
		t.Fatal(err)
	}
	if kind == memoir.Guardian {
		fight = catalog.BossBattle(fight)
	}
	waves := catalog.Fights[fight]
	if len(waves) == 0 {
		t.Fatal("no waves")
	}
	enemies := []combat.ActorStatus{}
	seen := map[int64]bool{}
	for _, identifier := range waves[len(waves)-1] {
		if !seen[identifier] {
			enemies = append(enemies, combat.ActorStatus{Identity: identifier, HP: 0, MP: 300})
			seen[identifier] = true
		}
	}
	return application.MonsterResult{Grid: position, Report: combat.Report{Win: true, Formation: []int64{partner}, Round: len(waves), Allies: []combat.ActorStatus{{Player: int64(actor.PlayerID), Identity: partner, HP: 1, MP: 500}}, Enemies: enemies}}
}
func TestI9_6CMemoirNativeLifecycle(t *testing.T) {
	pool := pool(t)
	actor, revision := bornActor(t, pool), installed(t, pool)
	clock := &workplaceTime{at: time.Now().UTC().Add(time.Hour)}
	mode := memoirMode(t, pool, clock)
	if _, err := mode.Info(ctx, actor, op()); !errors.Is(err, memoir.ErrRefused) {
		t.Fatal("gate", err)
	}
	compositeLevel(t, pool, actor, revision, 100)
	if _, err := mode.SaveMap(ctx, actor, memoir.InitialPosition, nil, op()); !errors.Is(err, memoir.ErrRefused) || !strings.Contains(err.Error(), "inactive run") {
		t.Fatal("save map cause", err)
	}
	bornHero(t, pool, actor, revision, 10001001, 1)
	grantGenuine(t, pool, actor, revision, "memoir keys", []grant.Line{{Kind: grant.StackItem, ItemID: 50001400, Amount: 3}, {Kind: grant.StackItem, ItemID: 50001401, Amount: 8}})
	if _, err := mode.Start(ctx, actor, 1, op()); !errors.Is(err, memoir.ErrInvalid) {
		t.Fatal("invalid girl", err)
	}
	catalog, err := mode.Content.MemoirCatalogTx(ctx, pool, revision)
	if err != nil {
		t.Fatal(err)
	}
	start := op()
	first, err := mode.Start(ctx, actor, catalog.Selected[0], start)
	if err != nil {
		t.Fatal("start", err)
	}
	repeated, err := mode.Start(ctx, actor, catalog.Selected[0], start)
	left, _ := combat.CanonicalJSON(first)
	right, _ := combat.CanonicalJSON(repeated)
	if err != nil || string(left) != string(right) {
		t.Fatal("start replay", err)
	}
	state := memoirRecord(t, pool, actor)
	if state.Board.CanExit(memoir.FinalPosition) || len(state.Opponents) == 0 {
		t.Fatal("map", state)
	}
	if _, err = mode.NextFloor(ctx, actor, memoir.FinalPosition, op()); !errors.Is(err, memoir.ErrRefused) {
		t.Fatal("guardian bypass", err)
	}
	if _, err = mode.SaveMap(ctx, actor, memoir.FinalPosition, []int{memoir.FinalPosition}, op()); err != nil {
		t.Fatal("stock walk stands on the final point", err)
	}
	if _, err = mode.NextFloor(ctx, actor, memoir.FinalPosition, op()); !errors.Is(err, memoir.ErrRefused) || !strings.Contains(err.Error(), "exit at 54 is closed") {
		t.Fatal("standing on the exit must not advance without the guardian", err)
	}
	saveOperation := op()
	saved, err := mode.SaveMap(ctx, actor, 10, []int{1, 2, 10, 11, 19}, saveOperation)
	if err != nil {
		t.Fatal("save movement", err)
	}
	savedAgain, err := mode.SaveMap(ctx, actor, 10, []int{1, 2, 10, 11, 19}, saveOperation)
	savedRaw, _ := combat.CanonicalJSON(saved)
	savedReplay, _ := combat.CanonicalJSON(savedAgain)
	if err != nil || string(savedRaw) != string(savedReplay) || memoirRecord(t, pool, actor).Board.Position != 10 {
		t.Fatal("save retry", err)
	}
	for index, kind := range state.Board.Cells {
		if kind != memoir.SmallBox {
			continue
		}
		boxOperation := op()
		opened, err := mode.OpenBox(ctx, actor, index+1, boxOperation)
		if err != nil {
			t.Fatal("small box", err)
		}
		replay, err := mode.OpenBox(ctx, actor, index+1, boxOperation)
		first, _ := combat.CanonicalJSON(opened)
		second, _ := combat.CanonicalJSON(replay)
		if err != nil || string(first) != string(second) {
			t.Fatal("box exact retry", err)
		}
		var remaining int64
		if err = pool.QueryRow(ctx, `SELECT quantity FROM player_item_stacks WHERE player_id=$1 AND item_id=50001401`, int64(actor.PlayerID)).Scan(&remaining); err != nil || remaining != 7 {
			t.Fatal("box retry charged twice", remaining, err)
		}
		break
	}
	for index, kind := range state.Board.Cells {
		if kind != memoir.BigBox {
			continue
		}
		errorsChannel := make(chan error, 2)
		var waiting sync.WaitGroup
		for attempt := 0; attempt < 2; attempt++ {
			waiting.Add(1)
			go func() { defer waiting.Done(); _, err := mode.OpenBox(ctx, actor, index+1, op()); errorsChannel <- err }()
		}
		waiting.Wait()
		close(errorsChannel)
		successes := 0
		for err := range errorsChannel {
			if err == nil {
				successes++
			} else if !errors.Is(err, memoir.ErrRefused) {
				t.Fatal("box concurrency", err)
			}
		}
		if successes != 1 {
			t.Fatal("box settled twice", successes)
		}
	}
	energy := func() int64 {
		var amount int64
		if err := pool.QueryRow(ctx, `SELECT stored_amount FROM player_temporal_resources WHERE player_id=$1 AND resource_key='energy'`, int64(actor.PlayerID)).Scan(&amount); err != nil {
			t.Fatal(err)
		}
		return amount
	}
	for floor := 1; floor <= 3; floor++ {
		exec(t, pool, `UPDATE player_temporal_resources SET stored_amount=1000,regen_anchor_at=NULL WHERE player_id=$1 AND resource_key='energy'`, int64(actor.PlayerID))
		fightOperation := op()
		startedReply, err := mode.StartFight(ctx, actor, memoir.GuardianPosition, fightOperation)
		if err != nil {
			t.Fatal("fight start", floor, err)
		}
		replayedStart, err := mode.StartFight(ctx, actor, memoir.GuardianPosition, fightOperation)
		firstStart, _ := combat.CanonicalJSON(startedReply)
		secondStart, _ := combat.CanonicalJSON(replayedStart)
		if err != nil || string(firstStart) != string(secondStart) {
			t.Fatal("START exact retry", err)
		}
		state = memoirRecord(t, pool, actor)
		pending := *state.Pending
		if _, err = mode.NextFloor(ctx, actor, memoir.FinalPosition, op()); !errors.Is(err, memoir.ErrRefused) || !strings.Contains(err.Error(), "battle is pending") {
			t.Fatal("pending floor cause", err)
		}
		balance := energy()
		if _, err = mode.StartFight(ctx, actor, memoir.GuardianPosition, op()); err != nil || energy() != balance {
			t.Fatal("paid retry", err)
		}
		if memoirRecord(t, pool, actor).Pending.Attempt != pending.Attempt {
			t.Fatal("attempt changed")
		}
		claim := memoirWin(t, mode, state, actor, memoir.GuardianPosition, 1)
		resultOperation := op()
		var result map[string]any
		if floor == 1 {
			type terminalReply struct {
				response  map[string]any
				operation operation.Context
				err       error
			}
			replies := make(chan terminalReply, 2)
			for attempt := 0; attempt < 2; attempt++ {
				go func() {
					operationContext := op()
					response, err := mode.MonsterResult(ctx, actor, claim, operationContext)
					replies <- terminalReply{response, operationContext, err}
				}()
			}
			accepted, duplicates := 0, 0
			for attempt := 0; attempt < 2; attempt++ {
				reply := <-replies
				if reply.err != nil {
					t.Fatal("concurrent terminal", reply.err)
				}
				if reply.response["error_code"] == nil {
					accepted++
					result, resultOperation = reply.response, reply.operation
				} else if reply.response["error_code"] == int64(combat.FightExistCode) {
					duplicates++
				} else {
					t.Fatal(reply.response)
				}
			}
			if accepted != 1 || duplicates != 1 {
				t.Fatal("terminal settled more than once", accepted, duplicates)
			}
		} else {
			result, err = mode.MonsterResult(ctx, actor, claim, resultOperation)
		}
		if err != nil || result["error_code"] != nil {
			t.Fatal("result", floor, result, err)
		}
		repeated, err := mode.MonsterResult(ctx, actor, claim, resultOperation)
		left, _ = combat.CanonicalJSON(result)
		right, _ = combat.CanonicalJSON(repeated)
		if err != nil || string(left) != string(right) {
			t.Fatal("exact result", err, string(left), string(right))
		}
		duplicate, err := mode.MonsterResult(ctx, actor, claim, op())
		if err != nil || duplicate["error_code"] != int64(combat.FightExistCode) {
			t.Fatal("duplicate", duplicate, err)
		}
		state = memoirRecord(t, pool, actor)
		if state.Pending != nil || state.Heroes[1].HP != 1 || state.MaxFloor[state.Girl] != floor || !state.Board.GuardianWon {
			t.Fatal("carry/progress", state)
		}
		if floor < 3 {
			nextOperation := op()
			first, err := mode.NextFloor(ctx, actor, memoir.FinalPosition, nextOperation)
			if err != nil {
				t.Fatal("next floor", err)
			}
			repeated, err := mode.NextFloor(ctx, actor, memoir.FinalPosition, nextOperation)
			left, _ := combat.CanonicalJSON(first)
			right, _ := combat.CanonicalJSON(repeated)
			if err != nil || string(left) != string(right) || memoirRecord(t, pool, actor).Floor != floor+1 {
				t.Fatal("next floor retry", err)
			}
		}
	}
	// Three first settlements count the fighting girl once each; replays and splits add nothing.
	if got := battleCount(t, pool, actor.PlayerID, 1); got != 3 {
		t.Fatalf("Girls Log monster count after three floors = %d, want 3", got)
	}
	finalOperation := op()
	final, err := mode.FinalAward(ctx, actor, memoir.FinalPosition, catalog.FinalGifts[0], finalOperation)
	if err != nil {
		t.Fatal("final", err)
	}
	finalAgain, err := mode.FinalAward(ctx, actor, memoir.FinalPosition, catalog.FinalGifts[0], finalOperation)
	finalRaw, _ := combat.CanonicalJSON(final)
	finalReplay, _ := combat.CanonicalJSON(finalAgain)
	if err != nil || string(finalRaw) != string(finalReplay) {
		t.Fatal("final retry", err)
	}
	if memoirRecord(t, pool, actor).Active() {
		t.Fatal("run did not end")
	}
	if _, err = mode.FinalAward(ctx, actor, memoir.FinalPosition, catalog.FinalGifts[0], op()); !errors.Is(err, memoir.ErrRefused) {
		t.Fatal("repeat final", err)
	}
	if _, err = mode.Start(ctx, actor, catalog.Selected[0], op()); err != nil {
		t.Fatal("unlimited reentry", err)
	}
	state = memoirRecord(t, pool, actor)
	if state.MaxFloor[state.Girl] != 3 {
		t.Fatal("lifetime maximum lost")
	}
	if _, err = mode.StartFight(ctx, actor, memoir.GuardianPosition, op()); err != nil {
		t.Fatal("withdraw start", err)
	}
	if _, err = mode.Abandon(ctx, actor, op()); err != nil {
		t.Fatal("withdraw", err)
	}
	if memoirRecord(t, pool, actor).Active() {
		t.Fatal("abandon")
	}
}

func TestI9_6CMemoirNativeRejectedLossReviveAndDeadline(t *testing.T) {
	pool := pool(t)
	actor, revision := bornActor(t, pool), installed(t, pool)
	clock := &workplaceTime{at: time.Now().UTC().Add(time.Hour)}
	mode := memoirMode(t, pool, clock)
	compositeLevel(t, pool, actor, revision, 100)
	bornHero(t, pool, actor, revision, 10001001, 1)
	grantGenuine(t, pool, actor, revision, "memoir revive", []grant.Line{{Kind: grant.ScalarCurrency, ResourceKey: "crystal", Amount: 1000}})
	catalog, err := mode.Content.MemoirCatalogTx(ctx, pool, revision)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = mode.Start(ctx, actor, catalog.Selected[0], op()); err != nil {
		t.Fatal(err)
	}
	exec(t, pool, `UPDATE player_temporal_resources SET stored_amount=0,regen_anchor_at=$2 WHERE player_id=$1 AND resource_key='energy'`, int64(actor.PlayerID), clock.at)
	if _, err = mode.StartFight(ctx, actor, memoir.GuardianPosition, op()); !errors.Is(err, economy.ErrInsufficientBalance) {
		t.Fatal("insufficient energy", err)
	}
	if memoirRecord(t, pool, actor).Pending != nil {
		t.Fatal("failed admission wrote pending")
	}
	exec(t, pool, `UPDATE player_temporal_resources SET stored_amount=1000,regen_anchor_at=NULL WHERE player_id=$1 AND resource_key='energy'`, int64(actor.PlayerID))
	if _, err = mode.StartFight(ctx, actor, memoir.GuardianPosition, op()); err != nil {
		t.Fatal(err)
	}
	state := memoirRecord(t, pool, actor)
	claim := memoirWin(t, mode, state, actor, memoir.GuardianPosition, 1)
	claim.Report.Win = false
	claim.Report.Allies[0].HP = 0
	for index := range claim.Report.Enemies {
		claim.Report.Enemies[index].HP = 1
	}
	result, err := mode.MonsterResult(ctx, actor, claim, op())
	if err != nil || result["error_code"] != nil {
		t.Fatal("loss", result, err)
	}
	state = memoirRecord(t, pool, actor)
	if state.Alive(1) || state.Board.GuardianWon || len(state.Drops) != 0 {
		t.Fatal("loss applied rewards or lost death")
	}
	if _, err = mode.StartFight(ctx, actor, memoir.GuardianPosition, op()); !errors.Is(err, memoir.ErrRefused) {
		t.Fatal("dead hero admitted", err)
	}
	if _, err = mode.Revive(ctx, actor, 999, op()); !errors.Is(err, memoir.ErrRefused) {
		t.Fatal("foreign revive", err)
	}
	reviveOperation := op()
	revived, err := mode.Revive(ctx, actor, 1, reviveOperation)
	if err != nil {
		t.Fatal("revive", err)
	}
	repeatedRevive, err := mode.Revive(ctx, actor, 1, reviveOperation)
	revivedRaw, _ := combat.CanonicalJSON(revived)
	revivedReplay, _ := combat.CanonicalJSON(repeatedRevive)
	if err != nil || string(revivedRaw) != string(revivedReplay) {
		t.Fatal("revive retry", err)
	}
	state = memoirRecord(t, pool, actor)
	if !state.Alive(1) || state.ReviveTimes != 1 {
		t.Fatal("revive carry")
	}
	if _, err = mode.Revive(ctx, actor, 1, op()); !errors.Is(err, memoir.ErrRefused) {
		t.Fatal("second revive", err)
	}
	if _, err = mode.StartFight(ctx, actor, memoir.GuardianPosition, op()); err != nil {
		t.Fatal(err)
	}
	state = memoirRecord(t, pool, actor)
	bornHero(t, pool, actor, revision, 10001002, 2)
	claim = memoirWin(t, mode, state, actor, memoir.GuardianPosition, 2)
	result, err = mode.MonsterResult(ctx, actor, claim, op())
	if err != nil || result["error_code"] != int64(combat.FightExistCode) {
		t.Fatal("unfrozen hero", result, err)
	}
	if memoirRecord(t, pool, actor).Pending != nil || memoirRecord(t, pool, actor).Board.GuardianWon {
		t.Fatal("rejection did not close")
	}
	if _, err = mode.StartFight(ctx, actor, memoir.GuardianPosition, op()); err != nil {
		t.Fatal(err)
	}
	state = memoirRecord(t, pool, actor)
	clock.at = clock.at.Add(2 * time.Hour)
	claim = memoirWin(t, mode, state, actor, memoir.GuardianPosition, 1)
	result, err = mode.MonsterResult(ctx, actor, claim, op())
	if err != nil || result["error_code"] != int64(combat.FightExistCode) || memoirRecord(t, pool, actor).Pending != nil {
		t.Fatal("late report", result, err)
	}
}
func TestI9_6CMemoirNativePlayerServerResolution(t *testing.T) {
	pool := pool(t)
	actor, revision := bornActor(t, pool), installed(t, pool)
	clock := &workplaceTime{at: time.Now().UTC().Add(time.Hour)}
	mode := memoirMode(t, pool, clock)
	compositeLevel(t, pool, actor, revision, 100)
	bornHero(t, pool, actor, revision, 10001001, 1)
	catalog, err := mode.Content.MemoirCatalogTx(ctx, pool, revision)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = mode.Start(ctx, actor, catalog.Selected[0], op()); err != nil {
		t.Fatal(err)
	}
	state := memoirRecord(t, pool, actor)
	grid := 0
	for index, kind := range state.Board.Cells {
		if kind == memoir.Player {
			grid = index + 1
			break
		}
	}
	if grid == 0 {
		t.Fatal("no player encounter")
	}
	before, err := combat.CanonicalJSON(state.Opponents)
	if err != nil {
		t.Fatal(err)
	}
	request := application.PlayerFight{Grid: grid, Formation: []int64{1}}
	fightOperation := op()
	response, err := mode.PlayerFight(ctx, actor, request, fightOperation)
	if err != nil {
		t.Fatal("server battle", err)
	}
	battle, present := response["battle_info"].(map[string]any)
	if !present || battle["battle_report"] == "" {
		t.Fatal(response)
	}
	if _, formations := battle["library_mission_formations"].(map[string]any); !formations {
		t.Fatal("stock SelectTeamNewWindow indexes battle_info.library_mission_formations", response)
	}
	if got := battleCount(t, pool, actor.PlayerID, 1); got != 1 {
		t.Fatalf("Girls Log player-battle count = %d, want 1", got)
	}
	after := memoirRecord(t, pool, actor)
	copied, err := combat.CanonicalJSON(after.Opponents)
	if err != nil || string(before) != string(copied) {
		t.Fatal("frozen opponent mutated", err)
	}
	if after.Pending != nil || len(after.Heroes) != 1 || after.Heroes[1].Identity != 1 {
		t.Fatal("server carry missing", after)
	}
	repeated, err := mode.PlayerFight(ctx, actor, request, fightOperation)
	if err != nil {
		t.Fatal("server replay", err)
	}
	left, _ := combat.CanonicalJSON(response)
	right, _ := combat.CanonicalJSON(repeated)
	if string(left) != string(right) {
		t.Fatal("server replay changed")
	}
	if got := battleCount(t, pool, actor.PlayerID, 1); got != 1 {
		t.Fatalf("Girls Log player-battle count after replay = %d, want 1", got)
	}
	if _, err = mode.Abandon(ctx, actor, op()); err != nil {
		t.Fatal(err)
	}
	repeated, err = mode.PlayerFight(ctx, actor, request, fightOperation)
	right, _ = combat.CanonicalJSON(repeated)
	if err != nil || string(left) != string(right) {
		t.Fatal("old operation lost after abandon", err)
	}
}

// TestI9_6CMemoirNativeEnemyInfoCarriesStockPlayerTeam covers MID 2309 for a
// PLAYER cell: MemoriesOfSchoolTeamInfoWindow.lua:328 reads team.player_name
// and :127-130 reads team.pet from enemy_info.
func TestI9_6CMemoirNativeEnemyInfoCarriesStockPlayerTeam(t *testing.T) {
	pool := pool(t)
	actor, revision := bornActor(t, pool), installed(t, pool)
	clock := &workplaceTime{at: time.Now().UTC().Add(time.Hour)}
	mode := memoirMode(t, pool, clock)
	compositeLevel(t, pool, actor, revision, 100)
	bornHero(t, pool, actor, revision, 10001001, 1)
	catalog, err := mode.Content.MemoirCatalogTx(ctx, pool, revision)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = mode.Start(ctx, actor, catalog.Selected[0], op()); err != nil {
		t.Fatal(err)
	}
	state := memoirRecord(t, pool, actor)
	grid := 0
	for index, kind := range state.Board.Cells {
		if kind == memoir.Player {
			grid = index + 1
			break
		}
	}
	if grid == 0 {
		t.Fatal("no player encounter")
	}
	key := int(state.Board.Enemies[grid])
	opponent := state.Opponents[key]
	raw, err := json.Marshal(state)
	if err != nil {
		t.Fatal(err)
	}
	var payload map[string]any
	if err = json.Unmarshal(raw, &payload); err != nil {
		t.Fatal(err)
	}
	opponents, present := payload["opponents"].(map[string]any)
	if !present {
		t.Fatal(payload["opponents"])
	}
	object, present := opponents[strconv.Itoa(key)].(map[string]any)
	if !present {
		t.Fatal(opponents)
	}
	object["pet"] = map[string]any{"pet_id": int64(1), "table_id": int64(10010001), "star": int64(1), "lev": int64(10)}
	raw, err = json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	exec(t, pool, `UPDATE memoir_players SET payload=$2::jsonb WHERE player_id=$1`, int64(actor.PlayerID), string(raw))
	info, err := mode.EnemyInfo(ctx, actor, grid, op())
	if err != nil {
		t.Fatal(err)
	}
	enemy, present := info["enemy_info"].(map[string]any)
	if !present {
		t.Fatal(info)
	}
	if opponent.Name == "" || enemy["player_name"] != opponent.Name {
		t.Fatalf("stock team window name: enemy_info.player_name=%v want %q", enemy["player_name"], opponent.Name)
	}
	pet, present := enemy["pet"].(map[string]any)
	if !present || pet["table_id"] != float64(10010001) {
		t.Fatalf("stock team window pet: enemy_info.pet=%v", enemy["pet"])
	}
}

// permanentMemoirWorker makes the real combat owner record and return a
// permanent resolver failure, as the launcher does for bad snapshots.
type permanentMemoirWorker struct{}

func (permanentMemoirWorker) Resolve(context.Context, []byte, string, [32]byte) (applicationcombat.WorkerOutput, error) {
	return applicationcombat.WorkerOutput{}, fmt.Errorf("%w: injected", combat.ErrResolverPermanent)
}

func TestI9_6CMemoirNativePlayerResolutionFailureIsRefused(t *testing.T) {
	pool := pool(t)
	actor, revision := bornActor(t, pool), installed(t, pool)
	clock := &workplaceTime{at: time.Now().UTC().Add(time.Hour)}
	mode := memoirMode(t, pool, clock)
	compositeLevel(t, pool, actor, revision, 100)
	bornHero(t, pool, actor, revision, 10001001, 1)
	catalog, err := mode.Content.MemoirCatalogTx(ctx, pool, revision)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = mode.Start(ctx, actor, catalog.Selected[0], op()); err != nil {
		t.Fatal(err)
	}
	state := memoirRecord(t, pool, actor)
	grid := 0
	for index, kind := range state.Board.Cells {
		if kind == memoir.Player {
			grid = index + 1
			break
		}
	}
	if grid == 0 {
		t.Fatal("no player encounter")
	}
	original := mode.Combat.(applicationcombat.Service)
	broken := original
	broken.Worker = permanentMemoirWorker{}
	mode.Combat = broken
	request := application.PlayerFight{Grid: grid, Formation: []int64{1}}
	response, err := mode.PlayerFight(ctx, actor, request, op())
	if !errors.Is(err, memoir.ErrFightUnavailable) || response != nil {
		t.Fatal("permanent resolution must refuse, not answer a success body", err, response)
	}
	if memoirRecord(t, pool, actor).Pending != nil {
		t.Fatal("refused attempt left a pending battle")
	}
	mode.Combat = original
	response, err = mode.PlayerFight(ctx, actor, request, op())
	if err != nil || response["battle_info"] == nil {
		t.Fatal("the encounter must stay playable after the refusal", err, response)
	}
}

type interruptedMemoirCombat struct {
	application.Combat
	interrupt bool
}

func (owner *interruptedMemoirCombat) Resolve(ctx context.Context, operationContext operation.Context, attempt ids.UUID) (applicationcombat.Resolved, error) {
	if owner.interrupt {
		owner.interrupt = false
		return applicationcombat.Resolved{}, combat.ErrResolverRetryable
	}
	return owner.Combat.Resolve(ctx, operationContext, attempt)
}

func (owner *interruptedMemoirCombat) ResolveForClientBattle(ctx context.Context, operationContext operation.Context, attempt ids.UUID, decision applicationcombat.ClientBattleDecision) (applicationcombat.Resolved, error) {
	if owner.interrupt {
		owner.interrupt = false
		return applicationcombat.Resolved{}, combat.ErrResolverRetryable
	}
	return owner.Combat.ResolveForClientBattle(ctx, operationContext, attempt, decision)
}

// TestClosureE4MemoirPlayerStartReplayIdentityNative: a player START whose only
// change is the formation replays the frozen pending attempt
// (I8_PARENT_CONTRACT_V1 generation_supersede).
func TestClosureE4MemoirPlayerStartReplayIdentityNative(t *testing.T) {
	pool := pool(t)
	actor, revision := bornActor(t, pool), installed(t, pool)
	clock := &workplaceTime{at: time.Now().UTC().Add(time.Hour)}
	mode := memoirMode(t, pool, clock)
	compositeLevel(t, pool, actor, revision, 100)
	bornHero(t, pool, actor, revision, 10001001, 1)
	bornHero(t, pool, actor, revision, 10001002, 2)
	catalog, err := mode.Content.MemoirCatalogTx(ctx, pool, revision)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = mode.Start(ctx, actor, catalog.Selected[0], op()); err != nil {
		t.Fatal(err)
	}
	state := memoirRecord(t, pool, actor)
	grid := 0
	for index, kind := range state.Board.Cells {
		if kind == memoir.Player {
			grid = index + 1
			break
		}
	}
	if grid == 0 {
		t.Fatal("no player encounter")
	}
	mode.Combat = &interruptedMemoirCombat{Combat: mode.Combat, interrupt: true}
	first := application.PlayerFight{Grid: grid, Formation: []int64{1}}
	if _, err = mode.PlayerFight(ctx, actor, first, op()); !errors.Is(err, combat.ErrResolverRetryable) {
		t.Fatalf("admission interruption err=%v", err)
	}
	pending := memoirRecord(t, pool, actor).Pending
	if pending == nil || pending.Grid != grid {
		t.Fatalf("pending %+v", pending)
	}
	energy := func() int64 {
		return scalar(t, pool, `SELECT stored_amount FROM player_temporal_resources WHERE player_id=$1 AND resource_key='energy'`, int64(actor.PlayerID))
	}
	attempts := func() int64 {
		return scalar(t, pool, `SELECT count(*) FROM combat_attempts WHERE actor_player_id=$1 AND domain_kind='MEMOIR'`, int64(actor.PlayerID))
	}
	if attempts() != 1 {
		t.Fatalf("admission attempts=%d want 1", attempts())
	}
	before := energy()
	second := application.PlayerFight{Grid: grid, Formation: []int64{2}}
	response, err := mode.PlayerFight(ctx, actor, second, op())
	if err != nil || response["battle_info"] == nil {
		t.Fatalf("a changed formation must replay the frozen pending attempt: %v %v", err, response)
	}
	if energy() != before || attempts() != 1 {
		t.Fatalf("the replay spent energy or started another attempt: energy %d->%d attempts %d", before, energy(), attempts())
	}
	battle := response["battle_info"].(map[string]any)
	health := battle["health_status"].(map[string]any)
	team, present := health["team_A"].(map[int64]combat.ActorStatus)
	if !present || team[1].Identity != 1 {
		t.Fatalf("the replay must carry the frozen formation 1: %v", health["team_A"])
	}
	if _, changed := team[2]; changed {
		t.Fatalf("the replay used the changed formation: %v", team)
	}
	if active := memoirRecord(t, pool, actor); active.Pending != nil {
		t.Fatal("the replay left the attempt pending")
	}
}

func TestI9_6CMemoirNativePlayerRecoveryAfterAdmission(t *testing.T) {
	pool := pool(t)
	actor, revision := bornActor(t, pool), installed(t, pool)
	clock := &workplaceTime{at: time.Now().UTC().Add(time.Hour)}
	mode := memoirMode(t, pool, clock)
	compositeLevel(t, pool, actor, revision, 100)
	bornHero(t, pool, actor, revision, 10001001, 1)
	catalog, err := mode.Content.MemoirCatalogTx(ctx, pool, revision)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = mode.Start(ctx, actor, catalog.Selected[0], op()); err != nil {
		t.Fatal(err)
	}
	state := memoirRecord(t, pool, actor)
	grid := 0
	for index, kind := range state.Board.Cells {
		if kind == memoir.Player {
			grid = index + 1
			break
		}
	}
	mode.Combat = &interruptedMemoirCombat{Combat: mode.Combat, interrupt: true}
	request := application.PlayerFight{Grid: grid, Formation: []int64{1}}
	fightOperation := op()
	if _, err = mode.PlayerFight(ctx, actor, request, fightOperation); !errors.Is(err, combat.ErrResolverRetryable) {
		t.Fatal("injected resolver interruption", err)
	}
	pending := memoirRecord(t, pool, actor).Pending
	if pending == nil {
		t.Fatal("admission not durable")
	}
	var before int64
	if err = pool.QueryRow(ctx, `SELECT stored_amount FROM player_temporal_resources WHERE player_id=$1 AND resource_key='energy'`, int64(actor.PlayerID)).Scan(&before); err != nil {
		t.Fatal(err)
	}
	if _, err = mode.Info(ctx, actor, op()); err != nil {
		t.Fatal("resume via INFO", err)
	}
	state = memoirRecord(t, pool, actor)
	if state.Pending != nil || len(state.Heroes) != 1 {
		t.Fatal("resume lost terminal state")
	}
	var after int64
	if err = pool.QueryRow(ctx, `SELECT stored_amount FROM player_temporal_resources WHERE player_id=$1 AND resource_key='energy'`, int64(actor.PlayerID)).Scan(&after); err != nil || before != after {
		t.Fatal("recovery charged twice", before, after, err)
	}
	replay, err := mode.PlayerFight(ctx, actor, request, fightOperation)
	if err != nil || replay["battle_info"] == nil {
		t.Fatal("original START did not find INFO settlement", err, replay)
	}
	if !state.Alive(1) {
		grantGenuine(t, pool, actor, revision, "memoir retry revive", []grant.Line{{Kind: grant.ScalarCurrency, ResourceKey: "crystal", Amount: 500}})
		if _, err = mode.Revive(ctx, actor, 1, op()); err != nil {
			t.Fatal(err)
		}
	}
	// A lost encounter stays playable; its recorded reply cannot turn into a free retry.
	if state.Board.Cells[grid-1] == memoir.Player {
		if _, err = mode.PlayerFight(ctx, actor, request, op()); err != nil {
			t.Fatal("new paid attempt after loss", err)
		}
		if memoirRecord(t, pool, actor).Sequence <= state.Sequence {
			t.Fatal("loss replay trapped a fresh request")
		}
	}
}

func memoirFinalState(revision string, girl int64) memoir.State {
	cells := make([]int64, memoir.BoardCells)
	for index := range cells {
		cells[index] = memoir.Road
	}
	cells[memoir.FinalPosition-1] = memoir.Endpoint
	return memoir.State{
		Occurrence: "native-tuning",
		Revision:   revision,
		Girl:       girl,
		Floor:      3,
		Board: memoir.Board{
			Cells:       cells,
			Open:        map[int]int64{memoir.InitialPosition: 1},
			Enemies:     map[int]int64{},
			Position:    memoir.InitialPosition,
			GuardianWon: true,
		},
		Heroes:    map[int64]combat.ActorStatus{},
		Enemies:   map[int]memoir.EnemyCarry{},
		Opponents: map[int]march.Enemy{},
		Drops:     []campaign.Item{},
		MaxFloor:  map[int64]int{},
	}
}

func memoirAwarded(value any, table int64) bool {
	rows, present := value.([]map[string]any)
	if !present {
		return false
	}
	for _, row := range rows {
		if row["table_id"] == table {
			return true
		}
	}
	return false
}

// TestI9_11T34MemoirTuningNative proves the operator overlay row reaches the
// final draw and that a rejected overlay still serves the source catalog.
func TestI9_11T34MemoirTuningNative(t *testing.T) {
	pool := pool(t)
	actor, revision := bornActor(t, pool), installed(t, pool)
	compositeLevel(t, pool, actor, revision, 100)
	clock := &workplaceTime{at: time.Now().UTC().Add(time.Hour)}
	mode := memoirMode(t, pool, clock)
	catalog, err := mode.Content.MemoirCatalogTx(ctx, pool, revision)
	if err != nil {
		t.Fatal(err)
	}
	// Each award gets its own occurrence: the reward receipt is keyed by it, and the two draws differ.
	restore := func(occurrence string) {
		state := memoirFinalState(revision, catalog.Selected[0])
		state.Occurrence = occurrence
		raw, version, err := payload.Encode(state)
		if err != nil {
			t.Fatal(err)
		}
		exec(t, pool, `INSERT INTO memoir_players(player_id,payload,payload_version,updated_at)VALUES($1,$2::jsonb,$3,now()) ON CONFLICT(player_id) DO UPDATE SET payload=EXCLUDED.payload,payload_version=EXCLUDED.payload_version,updated_at=EXCLUDED.updated_at`, int64(actor.PlayerID), string(raw), int(version))
	}
	restore("native-tuning")
	exec(t, pool, `INSERT INTO memoir_tuning(singleton,payload,payload_version,revision,updated_at)VALUES(true,$1::jsonb,1,1,now())`, `{"box_rates":{"597011":{"20001154":10000}}}`)
	t.Cleanup(func() { exec(t, pool, `DELETE FROM memoir_tuning`) })
	response, err := mode.FinalAward(ctx, actor, memoir.FinalPosition, catalog.FinalGifts[0], op())
	if err != nil {
		t.Fatal("tuned final award", err)
	}
	if !memoirAwarded(response["awards"], 20001154) {
		t.Fatalf("tuned guaranteed row missing from %#v", response["awards"])
	}
	exec(t, pool, `UPDATE memoir_tuning SET payload='{"box_rates":{"1":{"1":10000}}}'::jsonb,revision=2,updated_at=now()`)
	tuning, found, err := (memoirstore.Store{}).TuningTx(ctx, pool)
	if err != nil || !found {
		t.Fatal("overlay row", found, err)
	}
	if _, err = catalog.Tune(tuning); err == nil {
		t.Fatal("malformed overlay accepted")
	}
	restore("native-tuning-source")
	if _, err = mode.FinalAward(ctx, actor, memoir.FinalPosition, catalog.FinalGifts[0], op()); err != nil {
		t.Fatal("rejected overlay stopped the mode", err)
	}
}
