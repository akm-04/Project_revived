//go:build postgres

package playerdisplay_test

import (
	"encoding/json"
	"testing"

	pg "gxb.local/backend/v2/internal/adapters/postgres"
	d "gxb.local/backend/v2/internal/domain/events/zhuge"
	"gxb.local/backend/v2/internal/domain/identity"
)

// zhugeNeighbourIndex maps grid coordinates to the first-page point index.
func zhugeNeighbourIndex(x, y int64) int64 {
	if x < 1 || x > d.MapRows || y < 1 || y > d.MapColumns {
		return 0
	}
	return (x-1)*d.MapColumns + y
}

// zhugeMoveScout picks a first-page road area that has an unpassed event
// neighbour (so one move proves reveal-on-adjacency) and a page-two event that
// must stay hidden. The wire hides event ids, so the native reads the stored
// state to choose areas a player could not see yet.
func zhugeMoveScout(t *testing.T, state d.State, catalog d.Catalog) (start, eventNeighbour, hidden int64) {
	t.Helper()
	for index := int64(1); index <= d.PageCells && start == 0; index++ {
		point := state.Map.Points[index]
		if point.EventID != 0 || point.IsPassed != 0 {
			continue
		}
		for _, neighbour := range []int64{
			zhugeNeighbourIndex(point.X-1, point.Y),
			zhugeNeighbourIndex(point.X+1, point.Y),
			zhugeNeighbourIndex(point.X, point.Y-1),
			zhugeNeighbourIndex(point.X, point.Y+1),
		} {
			if neighbour == 0 || neighbour > d.PageCells {
				continue
			}
			candidate := state.Map.Points[neighbour]
			if candidate.EventID == 0 || candidate.IsPassed != 0 || !zhugeSafeEvent(catalog, candidate.EventID) {
				continue
			}
			start, eventNeighbour = index, neighbour
			break
		}
	}
	for index := int64(d.PageCells + 1); index <= d.BlockCount; index++ {
		if state.Map.Points[index].EventID != 0 {
			hidden = index
			break
		}
	}
	return start, eventNeighbour, hidden
}

func zhugeWireEventID(t *testing.T, body map[string]any, index int64) int64 {
	t.Helper()
	return zhugePoint(body, index)["event_id"].(int64)
}

func zhugeStoredEventPositions(t *testing.T, p *pg.Pool, a identity.ActorContext, occurrence int64) map[int64]bool {
	t.Helper()
	state := zhugeStoredState(t, p, a, occurrence)
	out := map[int64]bool{}
	for index := int64(1); index <= d.BlockCount; index++ {
		if state.Map.Points[index].EventID != 0 {
			out[index] = true
		}
	}
	return out
}

func zhugePositionsDiffer(first, second map[int64]bool) bool {
	for index := range first {
		if !second[index] {
			return true
		}
	}
	return false
}

// TestEventZhugeMoveRevealNative walks the stock window's move path on the
// production dispatcher: a fresh map hides every object, moving to a road area
// answers the current area at zero cost (the client re-anchors its avatar on a
// point==0 area, ZhugeNewAdventureWindow.lua:64-82,529-575), the orthogonal
// event neighbour becomes visible while the next page stays hidden, and the
// next adjacent move is accepted instead of the owner's 409/35028
// "Not Available".
func TestEventZhugeMoveRevealNative(t *testing.T) {
	p := pool(t)
	revision := installed(t, p)
	service, claims, modules := zhugeNativeDependencies(t, p)
	occurrence := zhugeNativeOccurrence(t, p, zhugeNativeServer, modules)
	a := bornActorOn(t, p, zhugeNativeServer)
	zhugeNativeLevel(t, p, a)
	bornHero(t, p, a, revision, 10001008, 1)
	fixture := zhugeNativeFixtureFor(t, p, a, service, claims, modules)

	catalog := zhugeCatalog(t)
	var reset map[string]any
	var state d.State
	var start, eventNeighbour, hidden int64
	for attempt := 0; attempt < 8 && start == 0; attempt++ {
		reset = requireZhugeReply(t, 2182, fixture.zhuge.Dispatch(ctx, playtestRequest(a, 2182, map[string]any{})))
		state = zhugeStoredState(t, p, a, occurrence)
		start, eventNeighbour, hidden = zhugeMoveScout(t, state, catalog)
	}
	if start == 0 {
		t.Fatal("eight generated maps carried no safe event next to a road area")
	}
	for index, raw := range zhugePoints(reset) {
		point := raw.(map[string]any)
		if point["event_id"] != int64(0) || point["dialog_id"] != int64(0) {
			t.Fatalf("a fresh map leaked object fields at point %d: %#v", index+1, point)
		}
	}
	startCost := state.Map.Points[start].Point
	neighbourCost := state.Map.Points[eventNeighbour].Point
	if startCost < 1 || startCost > 7 {
		t.Fatalf("road start cost %d, want zhuge_block_point 1..7", startCost)
	}
	if neighbourCost != 0 {
		t.Fatalf("event area cost %d, want the client's point==0 object state", neighbourCost)
	}

	requireZhugeReply(t, 2176, fixture.zhuge.Dispatch(ctx, playtestRequest(a, 2176, map[string]any{"partner_ids": "10001008"})))
	first := requireZhugeReply(t, 2181, fixture.zhuge.Dispatch(ctx, playtestRequest(a, 2181, map[string]any{"index": start})))
	moved := zhugePoint(first, start)
	if moved["point"] != int64(0) || moved["is_passed"] != int64(1) || moved["is_searched"] != int64(1) {
		t.Fatalf("the moved-to area is not the client anchor: %#v", moved)
	}
	if got := zhugeBase(first)["cur_point"]; got != start {
		t.Fatalf("cur_point = %#v, want %d", got, start)
	}
	if got := zhugeWireEventID(t, first, eventNeighbour); got != state.Map.Points[eventNeighbour].EventID {
		t.Fatalf("the adjacent object is hidden: event %d, want %d", got, state.Map.Points[eventNeighbour].EventID)
	}
	if got := zhugePoint(first, eventNeighbour)["point"]; got != int64(0) {
		t.Fatalf("the revealed object lost its point==0 icon state: %#v", zhugePoint(first, eventNeighbour))
	}
	if got := zhugeWireEventID(t, first, hidden); got != int64(0) {
		t.Fatalf("a next-page object leaked: point %d event %d", hidden, got)
	}
	stored := zhugeStoredState(t, p, a, occurrence)
	if stored.Map.Points[start].Point != startCost {
		t.Fatalf("the reply mutated the stored cost: %d, want %d", stored.Map.Points[start].Point, startCost)
	}

	second := requireZhugeReply(t, 2181, fixture.zhuge.Dispatch(ctx, playtestRequest(a, 2181, map[string]any{"index": eventNeighbour})))
	if got := zhugeBase(second)["cur_point"]; got != eventNeighbour {
		t.Fatalf("second move cur_point = %#v, want %d", got, eventNeighbour)
	}
	wantEnergy := int64(d.MaxEnergy) - startCost - 1 - neighbourCost - 1
	if got := zhugeBase(second)["cur_energy"]; got != wantEnergy {
		t.Fatalf("energy after two moves = %#v, want %d", got, wantEnergy)
	}
	if got := zhugePoint(second, eventNeighbour)["is_passed"]; got != int64(0) {
		t.Fatalf("an event area passed before its dialog: %#v", zhugePoint(second, eventNeighbour))
	}

	eventID := stored.Map.Points[eventNeighbour].EventID
	event, present := catalog.MazeEvent(eventID)
	if !present || len(event.Dialogs) == 0 {
		t.Fatalf("event %d has no dialogs", eventID)
	}
	current := requireZhugeReply(t, 2197, fixture.zhuge.Dispatch(ctx, playtestRequest(a, 2197, map[string]any{"index": eventNeighbour, "event_id": eventID, "dialog_id": event.Dialogs[0]})))
	for step := 0; step < 12; step++ {
		point := zhugePoint(current, eventNeighbour)
		if point["is_passed"] == int64(1) {
			break
		}
		dialogID := point["dialog_id"].(int64)
		dialog, present := catalog.Dialog(dialogID)
		if !present {
			t.Fatalf("dialog %d missing", dialogID)
		}
		params := map[string]any{}
		if dialog.ResultType == 8 {
			params["open_index"] = zhugeOpenCell(t, current, eventNeighbour)
		}
		current = requireZhugeReply(t, 2198, fixture.zhuge.Dispatch(ctx, playtestRequest(a, 2198, map[string]any{"index": eventNeighbour, "event_id": eventID, "dialog_id": dialogID, "params": params})))
	}
	if got := zhugePoint(current, eventNeighbour)["is_passed"]; got != int64(1) {
		t.Fatalf("the event did not clear: %#v", zhugePoint(current, eventNeighbour))
	}

	// The owner's refusal cases: walking back onto the searched road area and
	// onto the cleared event must answer, not 409 "Not Available".
	back := requireZhugeReply(t, 2181, fixture.zhuge.Dispatch(ctx, playtestRequest(a, 2181, map[string]any{"index": start})))
	if got := zhugeBase(back)["cur_point"]; got != start {
		t.Fatalf("re-entry cur_point = %#v, want %d", got, start)
	}
	energyBeforeFree := zhugeBase(back)["cur_energy"].(int64)
	free := requireZhugeReply(t, 2181, fixture.zhuge.Dispatch(ctx, playtestRequest(a, 2181, map[string]any{"index": eventNeighbour})))
	if got := zhugeBase(free)["cur_point"]; got != eventNeighbour {
		t.Fatalf("cleared event cur_point = %#v, want %d", got, eventNeighbour)
	}
	if got := zhugeBase(free)["cur_energy"].(int64); got != energyBeforeFree {
		t.Fatalf("the cleared event charged %d stamina", energyBeforeFree-got)
	}
	same := requireZhugeReply(t, 2181, fixture.zhuge.Dispatch(ctx, playtestRequest(a, 2181, map[string]any{"index": eventNeighbour})))
	if got := zhugeBase(same)["cur_point"]; got != eventNeighbour {
		t.Fatalf("current-area resend cur_point = %#v, want %d", got, eventNeighbour)
	}
}

// TestEventZhugeMapRandomnessNative proves a reset draws object positions per
// operation: two resets differ, one operation replays byte-identical, and a
// second player does not inherit the first player's layout.
func TestEventZhugeMapRandomnessNative(t *testing.T) {
	p := pool(t)
	revision := installed(t, p)
	service, claims, modules := zhugeNativeDependencies(t, p)
	occurrence := zhugeNativeOccurrence(t, p, zhugeNativeServer, modules)
	a := bornActorOn(t, p, zhugeNativeServer)
	zhugeNativeLevel(t, p, a)
	bornHero(t, p, a, revision, 10001008, 1)
	fixture := zhugeNativeFixtureFor(t, p, a, service, claims, modules)

	reset := func() map[int64]bool {
		requireZhugeReply(t, 2182, fixture.zhuge.Dispatch(ctx, playtestRequest(a, 2182, map[string]any{})))
		positions := zhugeStoredEventPositions(t, p, a, occurrence)
		if len(positions) != 8 {
			t.Fatalf("event positions = %d, want 8", len(positions))
		}
		return positions
	}
	first := reset()
	different := false
	for attempt := 0; attempt < 8 && !different; attempt++ {
		different = zhugePositionsDiffer(first, reset())
	}
	if !different {
		t.Fatalf("nine resets kept the same event positions: %v", first)
	}

	fixed := op()
	replayRequest := playtestRequestOp(a, 2182, map[string]any{}, fixed)
	replayA := requireZhugeReply(t, 2182, fixture.zhuge.Dispatch(ctx, replayRequest))
	replayB := requireZhugeReply(t, 2182, fixture.zhuge.Dispatch(ctx, replayRequest))
	firstJSON, err := json.Marshal(replayA)
	if err != nil {
		t.Fatal(err)
	}
	secondJSON, err := json.Marshal(replayB)
	if err != nil {
		t.Fatal(err)
	}
	if string(firstJSON) != string(secondJSON) {
		t.Fatalf("a replayed reset returned a different reply: %s vs %s", firstJSON, secondJSON)
	}

	other := bornActorOn(t, p, zhugeNativeServer)
	zhugeNativeLevel(t, p, other)
	otherFixture := zhugeNativeFixtureFor(t, p, other, service, claims, modules)
	shared := false
	for attempt := 0; attempt < 8 && !shared; attempt++ {
		requireZhugeReply(t, 2182, otherFixture.zhuge.Dispatch(ctx, playtestRequest(other, 2182, map[string]any{})))
		shared = !zhugePositionsDiffer(first, zhugeStoredEventPositions(t, p, other, occurrence))
	}
	if shared {
		t.Fatalf("a second player kept the first player's event positions: %v", first)
	}
}
