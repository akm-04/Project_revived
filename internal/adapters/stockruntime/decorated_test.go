package stockruntime

import (
	"context"
	"reflect"
	"sync"
	"testing"
	"time"

	"gxb.local/backend/v2/internal/application/dailyreset"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/changes"
	"gxb.local/backend/v2/internal/foundation/observability"
	"gxb.local/backend/v2/internal/protocol/httpedge"
	"gxb.local/backend/v2/internal/protocol/wire"
)

func decorate(body map[string]any, status int) httpedge.Response {
	return Decorated{Next: httpedge.DispatcherFunc(func(ctx context.Context, _ httpedge.DispatchRequest) httpedge.Response {
		changes.Balance(ctx, "crystal", 90)
		changes.Balance(ctx, "mana", 7)
		changes.FunctionOpened(ctx, 12)
		changes.FunctionOpened(ctx, 3)
		return httpedge.Response{HTTPStatus: status, Body: body}
	})}.Dispatch(context.Background(), httpedge.DispatchRequest{})
}

func TestDecoratedMergesCommittedChanges(t *testing.T) {
	got := decorate(map[string]any{"economy_": map[string]int64{"mana": 5}, "new_funcs_": []int64{3, 40}}, 200).Body
	if !reflect.DeepEqual(got["economy_"], map[string]any{"crystal": int64(90), "mana": int64(5)}) {
		t.Fatalf("economy_ %v", got["economy_"])
	}
	if !reflect.DeepEqual(got["new_funcs_"], []int64{3, 12, 40}) {
		t.Fatalf("new_funcs_ %v", got["new_funcs_"])
	}
}

func TestDecoratedLeavesRefusalsAlone(t *testing.T) {
	for _, response := range []httpedge.Response{decorate(map[string]any{"error_code": 1}, 200), decorate(map[string]any{"error": "x"}, 503)} {
		if _, has := response.Body["economy_"]; has {
			t.Fatalf("decorated a refusal: %v", response.Body)
		}
	}
	if got := decorate(map[string]any{"error_code": 0}, 200).Body; got["economy_"] == nil {
		t.Fatal("error_code 0 is not a refusal")
	}
}

type memoryMarkers struct {
	mutex sync.Mutex
	days  map[identity.PlayerID]int64
}

func (m *memoryMarkers) Advance(_ context.Context, player identity.PlayerID, day int64) (bool, error) {
	m.mutex.Lock()
	defer m.mutex.Unlock()
	if m.days == nil {
		m.days = map[identity.PlayerID]int64{}
	}
	if m.days[player] >= day {
		return false, nil
	}
	m.days[player] = day
	return true, nil
}

func (m *memoryMarkers) Pending(_ context.Context, player identity.PlayerID, day int64) (bool, error) {
	m.mutex.Lock()
	defer m.mutex.Unlock()
	return m.days[player] < day, nil
}

func (m *memoryMarkers) Set(_ context.Context, player identity.PlayerID, day int64) error {
	m.mutex.Lock()
	defer m.mutex.Unlock()
	if m.days == nil {
		m.days = map[identity.PlayerID]int64{}
	}
	m.days[player] = day
	return nil
}

func resetContext(player identity.PlayerID) context.Context {
	ctx, _ := observability.WithRequestNote(context.Background())
	observability.NoteActor(ctx, observability.RequestActor{PlayerID: int64(player)})
	return ctx
}

func dispatchReset(t *testing.T, markers *memoryMarkers, at time.Time, ctx context.Context, status int, body map[string]any) httpedge.Response {
	t.Helper()
	return dispatchResetForMID(t, markers, 1856, at, ctx, status, body)
}

func dispatchResetForMID(t *testing.T, markers *memoryMarkers, mid uint16, at time.Time, ctx context.Context, status int, body map[string]any) httpedge.Response {
	t.Helper()
	service := dailyreset.Service{Markers: markers, Counters: dailyreset.ZeroCounters{}}
	dispatcher := Decorated{DailyReset: service, Next: httpedge.DispatcherFunc(func(context.Context, httpedge.DispatchRequest) httpedge.Response {
		return httpedge.Response{HTTPStatus: status, Body: body}
	})}
	return dispatcher.Dispatch(ctx, httpedge.DispatchRequest{Envelope: wire.RequestEnvelope{ReceivedAt: at, MID: mid}})
}

func dailyUpdates(t *testing.T, response httpedge.Response) map[string]any {
	t.Helper()
	economy, _ := response.Body["economy_"].(map[string]any)
	updates, _ := economy["updates"].(map[string]any)
	return updates
}

// The client dispatches ECONOMY only when economy_ exists (Backend.lua:716-740), so the decorator must create it.
func TestDecoratedAddsTheDailyResetSignalOncePerGameDay(t *testing.T) {
	markers := &memoryMarkers{}
	player := identity.PlayerID(1000001)
	at := time.Date(2026, 11, 11, 21, 0, 0, 0, time.UTC) // 05:00:00 GMT+8
	first := dispatchReset(t, markers, at, resetContext(player), 200, map[string]any{})
	if first.Body["economy_"].(map[string]any)["daily_updates"] != int64(1) {
		t.Fatalf("first reply economy_ %#v", first.Body["economy_"])
	}
	if got := dailyUpdates(t, first); !reflect.DeepEqual(got, map[string]any{"buy_mana_times": int64(0), "buy_energy_times": int64(0), "buy_skill_times": int64(0)}) {
		t.Fatalf("updates %#v", got)
	}
	second := dispatchReset(t, markers, at.Add(time.Minute), resetContext(player), 200, map[string]any{})
	if _, present := second.Body["economy_"]; present {
		t.Fatalf("second reply of the day carried a reset: %#v", second.Body)
	}
	next := dispatchReset(t, markers, at.Add(24*time.Hour), resetContext(player), 200, map[string]any{})
	if next.Body["economy_"].(map[string]any)["daily_updates"] != int64(1) {
		t.Fatalf("next game day economy_ %#v", next.Body["economy_"])
	}
}

func TestDecoratedResetKeepsAWrittenEconomyAndFollowsTheRefusalGate(t *testing.T) {
	markers := &memoryMarkers{}
	player := identity.PlayerID(1000002)
	at := time.Date(2026, 11, 11, 21, 0, 0, 0, time.UTC)
	for _, untouched := range []httpedge.Response{
		dispatchReset(t, markers, at, resetContext(player), 200, map[string]any{"error_code": int64(1)}),
		dispatchReset(t, markers, at, resetContext(player), 503, map[string]any{"error": "down"}),
	} {
		if _, present := untouched.Body["economy_"]; present {
			t.Fatalf("refusal or failure was decorated: %#v", untouched.Body)
		}
	}
	merged := dispatchReset(t, markers, at, resetContext(player), 200, map[string]any{"economy_": map[string]int64{"mana": 7}})
	economy := merged.Body["economy_"].(map[string]any)
	if economy["mana"] != int64(7) || economy["daily_updates"] != int64(1) {
		t.Fatalf("merged economy_ %#v", economy)
	}
}

// MF5: keys the dispatcher wrote itself win over the decorator's reset additions.
func TestDecoratedDailyResetKeepsDispatcherWrittenKeys(t *testing.T) {
	markers := &memoryMarkers{}
	player := identity.PlayerID(1000003)
	at := time.Date(2026, 11, 11, 21, 0, 0, 0, time.UTC)
	response := dispatchReset(t, markers, at, resetContext(player), 200, map[string]any{"economy_": map[string]any{"daily_updates": int64(5), "updates": map[string]any{"custom": int64(1)}}})
	economy := response.Body["economy_"].(map[string]any)
	if economy["daily_updates"] != int64(5) || economy["updates"].(map[string]any)["custom"] != int64(1) {
		t.Fatalf("dispatcher-written reset keys were overwritten: %#v", economy)
	}
}

// D-09: a read MID is not covered by R6 undelivered replay, so it must repeat the reset signal without consuming
// the marker. A dropped read reply then leaves the marker pending for the next read or state reply.
func TestDecoratedReadMIDRepeatsTheResetWithoutConsumingIt(t *testing.T) {
	markers := &memoryMarkers{}
	player := identity.PlayerID(1000005)
	at := time.Date(2026, 11, 11, 21, 0, 0, 0, time.UTC)
	for read := range 2 {
		response := dispatchResetForMID(t, markers, 56, at, resetContext(player), 200, map[string]any{})
		economy, ok := response.Body["economy_"].(map[string]any)
		if !ok || economy["daily_updates"] != int64(1) {
			t.Fatalf("read %d economy_ %#v", read, response.Body["economy_"])
		}
	}
	if markers.days[player] != 0 {
		t.Fatalf("a read MID advanced the marker to day %d", markers.days[player])
	}
	state := dispatchResetForMID(t, markers, 1856, at.Add(time.Minute), resetContext(player), 200, map[string]any{})
	if state.Body["economy_"].(map[string]any)["daily_updates"] != int64(1) {
		t.Fatalf("the first state reply did not carry the pending reset: %#v", state.Body["economy_"])
	}
	if markers.days[player] == 0 {
		t.Fatal("a state MID did not advance the marker")
	}
	for name, mid := range map[string]uint16{"state": 1856, "read": 56} {
		if _, present := dispatchResetForMID(t, markers, mid, at.Add(2*time.Minute), resetContext(player), 200, map[string]any{}).Body["economy_"]; present {
			t.Fatalf("%s reply after consumption repeated the reset", name)
		}
	}
}

type pendingFunctions []int64

func (p pendingFunctions) PendingFunctionAnnouncementIDs(context.Context, identity.PlayerID) ([]int64, error) {
	return p, nil
}

func dispatchPending(pending pendingFunctions, mid uint16, body map[string]any, status int) httpedge.Response {
	return dispatchPendingIn(&AnnouncementSessions{}, "session-1", pending, mid, body)
}

func dispatchPendingIn(announced *AnnouncementSessions, session string, pending pendingFunctions, mid uint16, body map[string]any) httpedge.Response {
	ctx, _ := observability.WithRequestNote(context.Background())
	observability.NoteActor(ctx, observability.RequestActor{PlayerID: 1000004, SessionID: session})
	status := 200
	return Decorated{
		PendingFunctions: pending,
		Announced:        announced,
		Next: httpedge.DispatcherFunc(func(context.Context, httpedge.DispatchRequest) httpedge.Response {
			return httpedge.Response{HTTPStatus: status, Body: body}
		}),
	}.Dispatch(ctx, httpedge.DispatchRequest{Envelope: wire.RequestEnvelope{MID: mid}})
}

// BUGS #168: new_funcs_ reopens function_show and function 31 re-issues
// LOAD_WORLD_MAP, so a pending announcement goes out once per session; a new
// session (relog after a lost reply) gets it once more (BUGS #114).
func TestDecoratedReplaysPendingAnnouncementOncePerSession(t *testing.T) {
	announced := &AnnouncementSessions{}
	first := dispatchPendingIn(announced, "session-1", pendingFunctions{31, 33}, 112, map[string]any{})
	if !reflect.DeepEqual(first.Body["new_funcs_"], []int64{31, 33}) {
		t.Fatalf("first reply new_funcs_ %v", first.Body["new_funcs_"])
	}
	for attempt := 0; attempt < 5; attempt++ {
		again := dispatchPendingIn(announced, "session-1", pendingFunctions{31, 33}, 112, map[string]any{})
		if _, present := again.Body["new_funcs_"]; present {
			t.Fatalf("attempt %d replayed in the same session: %v", attempt, again.Body["new_funcs_"])
		}
	}
	relog := dispatchPendingIn(announced, "session-2", pendingFunctions{33}, 56, map[string]any{})
	if !reflect.DeepEqual(relog.Body["new_funcs_"], []int64{33}) {
		t.Fatalf("new session new_funcs_ %v", relog.Body["new_funcs_"])
	}
	if _, present := dispatchPending(pendingFunctions{33}, 112, map[string]any{}, 200).Body["new_funcs_"]; !present {
		t.Fatal("a fresh tracker did not replay")
	}
	if _, present := (Decorated{PendingFunctions: pendingFunctions{33}, Next: httpedge.DispatcherFunc(func(context.Context, httpedge.DispatchRequest) httpedge.Response {
		return httpedge.Response{HTTPStatus: 200, Body: map[string]any{}}
	})}).Dispatch(resetContext(1000004), httpedge.DispatchRequest{Envelope: wire.RequestEnvelope{MID: 112}}).Body["new_funcs_"]; present {
		t.Fatal("replay ran without a session tracker")
	}
}

// BUGS #114: a function whose reply was lost repeats on later successful replies
// until the client acknowledges it, but never on the login reply.
func TestDecoratedReplaysUnacknowledgedFunctionAnnouncements(t *testing.T) {
	replay := dispatchPending(pendingFunctions{33}, 112, map[string]any{}, 200)
	if !reflect.DeepEqual(replay.Body["new_funcs_"], []int64{33}) {
		t.Fatalf("later reply new_funcs_ %v", replay.Body["new_funcs_"])
	}
	if _, present := dispatchPending(pendingFunctions{33}, loginMID, map[string]any{}, 200).Body["new_funcs_"]; present {
		t.Fatal("login reply carried a pending announcement")
	}
	if _, present := dispatchPending(pendingFunctions{33}, 112, map[string]any{"error_code": int64(1)}, 200).Body["new_funcs_"]; present {
		t.Fatal("refusal carried a pending announcement")
	}
	if _, present := dispatchPending(nil, 112, map[string]any{}, 200).Body["new_funcs_"]; present {
		t.Fatal("a nil pending reader still wrote new_funcs_")
	}
}
