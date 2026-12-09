package stockruntime

import (
	"context"
	"net/http"
	"slices"
	"sync"

	"gxb.local/backend/v2/internal/application/dailyreset"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/changes"
	"gxb.local/backend/v2/internal/foundation/observability"
	"gxb.local/backend/v2/internal/protocol/httpedge"
	"gxb.local/backend/v2/internal/protocol/mids"
)

// PendingFunctionAnnouncements reads the I5 player-core unlock rows whose stock
// announcement the client has not acknowledged yet.
type PendingFunctionAnnouncements interface {
	PendingFunctionAnnouncementIDs(context.Context, identity.PlayerID) ([]int64, error)
}

// Decorated adds the stock common hook keys economy_ and new_funcs_ (I9_MODE_FRAMEWORK_V1 F17, D93) from the state its
// owners committed during the request. Keys the dispatcher wrote itself win; refusals and failures stay untouched.
// When DailyReset is set, a successful reply of a new game day also carries economy_.daily_updates: a state-changing
// reply advances the marker once, while a read reply only peeks and repeats the signal until a state reply consumes it
// (a read reply is not replay-protected, so consuming it there would lose the day on a dropped reply).
// PendingFunctions replays an announcement whose reply was lost, once per session in Announced, until the client
// acknowledges it; the login reply never carries it because the client's playFuncGuide listener does not exist yet.
type Decorated struct {
	Next             httpedge.Dispatcher
	DailyReset       dailyreset.Service
	PendingFunctions PendingFunctionAnnouncements
	Announced        *AnnouncementSessions
}

// AnnouncementSessions remembers which function announcements each player's current session was already sent.
// new_funcs_ reopens function_show and function 31 re-issues LOAD_WORLD_MAP (SelfPlayer.lua:545-549), so a replay on
// every reply loops the client (BUGS #168); once per session still recovers a reply lost before a relog (BUGS #114).
type AnnouncementSessions struct {
	mu   sync.Mutex
	sent map[announcementKey]string
}

type announcementKey struct{ player, function int64 }

// claim returns the functions not yet sent in session and marks them sent.
func (a *AnnouncementSessions) claim(player int64, session string, functions []int64) []int64 {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.sent == nil {
		a.sent = map[announcementKey]string{}
	}
	unsent := make([]int64, 0, len(functions))
	for _, function := range functions {
		key := announcementKey{player, function}
		if a.sent[key] == session {
			continue
		}
		a.sent[key] = session
		unsent = append(unsent, function)
	}
	return unsent
}

// loginMID is the bootstrap reply; it carries only func_ids (SelfPlayer.lua:171,260-276), never func guides.
const loginMID uint16 = 1

func (d Decorated) Dispatch(ctx context.Context, req httpedge.DispatchRequest) httpedge.Response {
	tracked, set := changes.Track(ctx)
	response := d.Next.Dispatch(tracked, req)
	succeeded := response.HTTPStatus == 0 || response.HTTPStatus == http.StatusOK
	if !succeeded || response.JSON != nil || response.Body == nil || stockRefusal(response.Body) {
		return response
	}
	mergeEconomy(response.Body, set.Balances())
	mergeNewFunctions(response.Body, set.Functions())
	d.mergePendingFunctions(ctx, req, response.Body, set.Functions())
	d.mergeDailyReset(ctx, req, response.Body)
	for key, value := range set.MissionFields() {
		if key == "redmarks_" {
			if existing, ok := response.Body[key].(map[string]any); ok {
				merged := map[string]any{}
				for k, v := range value.(map[string]any) {
					merged[k] = v
				}
				for k, v := range existing {
					merged[k] = v
				}
				response.Body[key] = merged
				continue
			}
		}
		if _, written := response.Body[key]; !written {
			response.Body[key] = value
		}
	}
	return response
}

// mergeDailyReset adds the reset signal for the player's first successful reply of the game day. A state-changing
// reply advances the durable marker; a read reply only peeks, so a reply lost in transit is repeated by the next read
// instead of losing the day. A marker or counter failure keeps the reply; the next successful reply retries it.
func (d Decorated) mergeDailyReset(ctx context.Context, req httpedge.DispatchRequest, body map[string]any) {
	if d.DailyReset.Markers == nil {
		return
	}
	economy, mergeable := economyForReset(body)
	if !mergeable {
		return
	}
	actor := observability.ActingActor(ctx)
	if actor.PlayerID <= 0 {
		return
	}
	player := identity.PlayerID(actor.PlayerID)
	var counters dailyreset.Counters
	var carries bool
	var err error
	if mids.StateChanging(req.Envelope.MID) {
		counters, carries, err = d.DailyReset.Advance(ctx, player, req.Envelope.ReceivedAt)
	} else {
		counters, carries, err = d.DailyReset.Pending(ctx, player, req.Envelope.ReceivedAt)
	}
	if err != nil || !carries {
		return
	}
	if _, written := economy["daily_updates"]; !written {
		economy["daily_updates"] = int64(1)
	}
	if _, written := economy["updates"]; !written {
		economy["updates"] = map[string]any{
			"buy_mana_times":   counters.BuyManaTimes,
			"buy_energy_times": counters.BuyEnergyTimes,
			"buy_skill_times":  counters.BuySkillTimes,
		}
	}
	body["economy_"] = economy
}

func economyForReset(body map[string]any) (map[string]any, bool) {
	economy := map[string]any{}
	switch written := body["economy_"].(type) {
	case nil:
	case map[string]any:
		for key, value := range written {
			economy[key] = value
		}
	case map[string]int64:
		for key, value := range written {
			economy[key] = value
		}
	default:
		return nil, false
	}
	return economy, true
}

func stockRefusal(body map[string]any) bool {
	code, present := body["error_code"]
	return present && code != 0 && code != int64(0) && code != float64(0)
}

func mergeEconomy(body map[string]any, balances map[string]int64) {
	if len(balances) == 0 {
		return
	}
	economy := map[string]any{}
	for key, amount := range balances {
		economy[key] = amount
	}
	switch written := body["economy_"].(type) {
	case nil:
	case map[string]any:
		for key, value := range written {
			economy[key] = value
		}
	case map[string]int64:
		for key, value := range written {
			economy[key] = value
		}
	default:
		return
	}
	body["economy_"] = economy
}

func (d Decorated) mergePendingFunctions(ctx context.Context, req httpedge.DispatchRequest, body map[string]any, opened []int64) {
	if d.PendingFunctions == nil || d.Announced == nil || req.Envelope.MID == loginMID {
		return
	}
	actor := observability.ActingActor(ctx)
	if actor.PlayerID <= 0 {
		return
	}
	d.Announced.claim(actor.PlayerID, actor.SessionID, opened)
	pending, err := d.PendingFunctions.PendingFunctionAnnouncementIDs(ctx, identity.PlayerID(actor.PlayerID))
	if err != nil {
		return
	}
	mergeNewFunctions(body, d.Announced.claim(actor.PlayerID, actor.SessionID, pending))
}

func mergeNewFunctions(body map[string]any, opened []int64) {
	if len(opened) == 0 {
		return
	}
	switch written := body["new_funcs_"].(type) {
	case nil:
		body["new_funcs_"] = opened
	case []int64:
		union := append(slices.Clone(written), opened...)
		slices.Sort(union)
		body["new_funcs_"] = slices.Compact(union)
	}
}
