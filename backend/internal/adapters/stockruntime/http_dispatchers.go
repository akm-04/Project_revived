package stockruntime

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"strconv"

	appboot "gxb.local/backend/v2/internal/application/bootstrap"
	"gxb.local/backend/v2/internal/application/clientlog"
	"gxb.local/backend/v2/internal/application/dailyreset"
	appi5 "gxb.local/backend/v2/internal/application/i5"
	domainclientlog "gxb.local/backend/v2/internal/domain/clientlog"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/domain/logicalserver"
	domainrt "gxb.local/backend/v2/internal/domain/realtimeauth"
	"gxb.local/backend/v2/internal/foundation/observability"
	"gxb.local/backend/v2/internal/foundation/tx"

	"gxb.local/backend/v2/internal/adapters/postgres/i4store"
	apprealtime "gxb.local/backend/v2/internal/application/realtimeauth"
	"gxb.local/backend/v2/internal/projection/lobby"
	"gxb.local/backend/v2/internal/protocol/httpedge"
)

// DiscoveryDispatcher implements the stock MID192 room discovery facade. Room
// and region remain claims only; endpoint selection follows canonical I3 actor
// authority through realtimeauth.Service.
type DiscoveryDispatcher struct {
	Realtime apprealtime.Service
	Tracker  *lobby.BootTracker
	Reads    tx.Runner
}

func (d DiscoveryDispatcher) Dispatch(ctx context.Context, req httpedge.DispatchRequest) httpedge.Response {
	room, err := requiredInt64(req.Envelope.Params, "room_id")
	if err != nil || room <= 0 {
		return failureReply(&classifiedFailure{class: failureMalformed, detail: "invalid_room", cause: err})
	}
	claims := apprealtime.Claims{
		Bearer: req.Envelope.Claims.Token,
		Region: req.Envelope.Claims.Region,
		RoomID: room,
	}
	var adm apprealtime.Admission
	if d.Reads.DB == nil {
		adm, err = d.Realtime.Discover(ctx, claims, req.Envelope.ReceivedAt)
	} else {
		_, err = d.Reads.Run(ctx, req.Envelope.Operation, appi5.DefaultProfile(), tx.Options{Isolation: tx.RepeatableRead, ReadOnly: true}, tx.RetryPolicy{MaxAttempts: 1}, nil, func(c context.Context, scope tx.Scope) error {
			var readErr error
			adm, readErr = d.Realtime.DiscoverTx(c, scope.Tx, claims, req.Envelope.ReceivedAt)
			return readErr
		})
	}
	if err != nil {
		return authFailure(err)
	}
	if d.Tracker != nil {
		_ = d.Tracker.Record(d.Tracker.Correlate(lobby.BootEvent{MID: 192, Kind: lobby.BootDiscovery, Phase: lobby.PhaseClientRequestObserved, At: req.Envelope.ReceivedAt, Key: string(adm.Domain.Role)}, adm.Domain.Actor.SessionID.UUID().String(), adm.Domain.Actor.ContextID.UUID().String(), ""))
	}
	return httpedge.Response{HTTPStatus: http.StatusOK, Body: map[string]any{
		"host": adm.Endpoint.Host, "port": int64(adm.Endpoint.Port), "room_id": adm.Domain.RoomID,
	}}
}

// LobbyDispatcher exposes only source-observed read-only Wave-S startup MIDs.
// It resolves the gameplay bearer on every request and never accepts the client
// region as identity authority.
type LobbyDispatcher struct {
	Authority  apprealtime.GameplayAuthorityPort
	Tracker    *lobby.BootTracker
	PlayerName func(context.Context, int64) (string, error)
}

func (d LobbyDispatcher) Dispatch(ctx context.Context, req httpedge.DispatchRequest) httpedge.Response {
	if d.Authority == nil {
		return failureReply(defect(nil))
	}
	if req.Envelope.Claims.Token == "" {
		return failureReply(sessionFailure())
	}
	actor, err := resolveGameplayActor(ctx, d.Authority, req.Envelope.Claims.Token, req.Envelope.ReceivedAt)
	if err != nil {
		return authFailure(err)
	}
	if req.Envelope.Claims.Region != int64(actor.LogicalServerID) {
		return failureReply(refusal(unprovenRefusalCode))
	}
	name := ""
	if d.PlayerName != nil {
		name, err = d.PlayerName(ctx, int64(actor.PlayerID))
		if err != nil {
			return failureFromRows(nil, err)
		}
	}
	body, ok := lobby.Explicit(req.Envelope.MID, lobby.BootstrapView{Actor: actor, PlayerName: name, Now: req.Envelope.ReceivedAt})
	if !ok {
		return failureReply(refusal(unprovenRefusalCode))
	}
	obj, ok := body.(map[string]any)
	if !ok {
		// Every I4 explicit facade is intentionally an object. Embedded MID1
		// records may contain arrays, but those are not routed here.
		return failureReply(defect(nil))
	}
	if d.Tracker != nil {
		kind := lobby.BootExplicitHTTP
		if req.Envelope.MID == 1056 || req.Envelope.MID == 124 {
			kind = lobby.BootLegitTimer
		}
		_ = d.Tracker.Record(d.Tracker.Correlate(lobby.BootEvent{MID: req.Envelope.MID, Kind: kind, Phase: lobby.PhaseClientRequestObserved, At: req.Envelope.ReceivedAt}, actor.SessionID.UUID().String(), actor.ContextID.UUID().String(), ""))
	}
	return httpedge.Response{HTTPStatus: http.StatusOK, Body: obj}
}

// authFailure classifies a rejected gameplay bearer by meaning: a region or room
// claim that does not match the canonical actor, or a bearer whose context a
// later selection superseded, is a permanent refusal whose empty error_msg does
// not restart the switched scene; a transient lookup fault remains retryable, an
// endpoint configuration fault is a server fault, and everything else is an
// expired, replaced or invalid session. Credential and canonical actor details
// are never reflected to stock callers.
func authFailure(err error) httpedge.Response {
	if isTransient(err) {
		return failureReply(unavailable(err))
	}
	if errors.Is(err, apprealtime.ErrRegionMismatch) || errors.Is(err, domainrt.ErrRoomNotAuthorized) || errors.Is(err, i4store.ErrContextSuperseded) {
		return failureReply(refusal(unprovenRefusalCode))
	}
	if errors.Is(err, apprealtime.ErrNoEndpoint) {
		return failureReply(defect(err))
	}
	return failureReply(sessionFailure())
}

func requiredInt64(m map[string]any, key string) (int64, error) {
	v, ok := m[key]
	if !ok {
		return 0, fmt.Errorf("missing %s", key)
	}
	return scalarInt64(v, key)
}

func scalarInt64(v any, key string) (int64, error) {
	switch n := v.(type) {
	case json.Number:
		return n.Int64()
	case int:
		return int64(n), nil
	case int32:
		return int64(n), nil
	case int64:
		return n, nil
	case float64:
		if math.IsNaN(n) || math.IsInf(n, 0) || math.Trunc(n) != n || n > math.MaxInt64 || n < math.MinInt64 {
			return 0, fmt.Errorf("non-integral %s", key)
		}
		return int64(n), nil
	case string:
		return strconv.ParseInt(n, 10, 64)
	default:
		return 0, fmt.Errorf("invalid %s type %T", key, v)
	}
}

// BootstrapDispatcher owns only the account-scope stock bootstrap MIDs 18 and
// 1. It deliberately ignores any injected gameplay token/region claim for
// account authority; MID18/MID1 authenticate the explicit SID+login_token pair.
type BootstrapDispatcher struct {
	Bootstrap  appboot.RuntimePort
	Tracker    *lobby.BootTracker
	LogURLs    ClientLogURLIssuer
	DailyReset dailyreset.Service
}

// ClientLogURLIssuer mints the per-session MID1 log_url (I85_CLIENT_LOG_INGEST_V1 R2).
type ClientLogURLIssuer interface {
	IssueLogURL(context.Context, clientlog.Owner, int32) (string, error)
	FallbackLogURL() string
}

func (d BootstrapDispatcher) Dispatch(ctx context.Context, req httpedge.DispatchRequest) httpedge.Response {
	if d.Bootstrap == nil {
		return failureReply(defect(nil))
	}
	creds := appboot.AccountCredentials{SID: stringParam(req.Envelope.Params, "sid"), LoginToken: stringParam(req.Envelope.Params, "login_token")}
	switch req.Envelope.MID {
	case 18:
		view, err := d.Bootstrap.MID18(ctx, creds, req.Envelope.Operation)
		if err != nil {
			return bootstrapFailure(err)
		}
		regions := make([]any, 0, len(view.Regions))
		for _, r := range view.Regions {
			regions = append(regions, map[string]any{"region_id": int64(r.RegionID), "name": r.Name, "cur_id": r.CurID, "max_player_id": r.MaxPlayerID})
		}
		players := make([]any, 0, len(view.Players))
		for _, p := range view.Players {
			players = append(players, map[string]any{"id": p.ID, "region": int64(p.Region), "lev": p.Level, "vip": p.VIP, "name": p.Name, "avatar_id": p.AvatarID, "avatar_frame_id": p.AvatarFrameID, "conquer_lev": p.ConquerLevel, "conquer_loop_id": p.ConquerLoopID})
		}
		recall := make([]any, 0, len(view.RecallRegions))
		for _, r := range view.RecallRegions {
			recall = append(recall, int64(r))
		}
		return httpedge.Response{HTTPStatus: http.StatusOK, Body: map[string]any{"regions": regions, "players": players, "recall_regions": recall}}
	case 1:
		region, err := requiredInt64(req.Envelope.Params, "region")
		if err != nil || region <= 0 || region > math.MaxInt32 {
			return failureReply(&classifiedFailure{class: failureMalformed, detail: "invalid_region", cause: err})
		}
		out, err := d.Bootstrap.MID1(ctx, appboot.RuntimeMID1Request{Credentials: creds, Region: identity.LogicalServerID(region), Operation: req.Envelope.Operation})
		if err != nil {
			return bootstrapFailure(err)
		}
		if d.Tracker != nil {
			for _, mid := range lobby.EmbeddedMID1Records {
				_ = d.Tracker.Record(d.Tracker.Correlate(lobby.BootEvent{MID: mid, Kind: lobby.BootEmbedded, Phase: lobby.PhaseServerIntent, At: req.Envelope.ReceivedAt}, out.ContextPlan.Selected.SessionID.UUID().String(), out.ContextPlan.Selected.ID.UUID().String(), ""))
			}
		}
		sessionID := out.ContextPlan.Selected.SessionID.UUID().String()
		observability.NoteActor(ctx, observability.RequestActor{AccountUID: string(out.UID), PlayerID: int64(out.Player.PlayerID), SessionID: sessionID})
		// Login already sends fresh counters, so its day is marked delivered. A marker failure only means the next
		// successful reply repeats the signal.
		_ = d.DailyReset.MarkLogin(ctx, identity.PlayerID(out.Player.PlayerID), req.Envelope.ReceivedAt)
		return httpedge.Response{HTTPStatus: http.StatusOK, Body: map[string]any{
			"token": out.Token, "region": int64(out.Region), "log_url": d.logURL(ctx, out, sessionID),
			"uid": out.UID, "detail": out.Detail, "is_new": out.IsNew,
			// These stock-consumed/defaulted sideband fields are source-backed.
			// server_time is the canonical request-time epoch; the remaining values
			// are the source defaults and introduce no gameplay authority.
			"server_time": req.Envelope.ReceivedAt.Unix(), "story_type": int64(0),
			"is_debug": int64(0), "is_old_top": int64(0),
		}}
	default:
		return failureReply(refusal(unprovenRefusalCode))
	}
}

// logURL never fails MID1: without a capability the base URL still collects
// uploads, unattributed (R3).
func (d BootstrapDispatcher) logURL(ctx context.Context, out appboot.MID1Result, sessionID string) string {
	if d.LogURLs == nil {
		return ""
	}
	owner := clientlog.Owner{AccountUID: string(out.UID), PlayerID: int64(out.Player.PlayerID), SessionRef: domainclientlog.SessionReference(sessionID)}
	issued, err := d.LogURLs.IssueLogURL(ctx, owner, out.Region)
	if err != nil {
		return d.LogURLs.FallbackLogURL()
	}
	return issued
}

func stringParam(m map[string]any, key string) string {
	v, _ := m[key].(string)
	return v
}

func bootstrapFailure(err error) httpedge.Response {
	switch {
	case errors.Is(err, logicalserver.ErrServerFull):
		// Recovered stock semantic: new-character capacity failure only. The
		// client reads 20018 on its failed-login branch, so this is not a 200.
		return failureReply(refusalWithBody(int64(20018), map[string]any{"error_msg": ""}))
	case errors.Is(err, appboot.ErrAccountAuth):
		// message.lua 20003 is the login-failed row; its non-empty text opens the
		// client's restart alert, which is the correct recovery for bad credentials.
		return failureReply(sessionFailure())
	case errors.Is(err, appboot.ErrSessionHold):
		// message.lua row 20029 shows "Server is maintaining, please wait" in the
		// login-failed alert; the client then exits, which is the intended relogin
		// recovery after an operator logout hold (G11; not 20003).
		return failureReply(refusalWithBody(int64(20029), map[string]any{"error_msg": "Server is maintaining, please wait"}))
	case errors.Is(err, logicalserver.ErrObservationRequired):
		return failureReply(refusal(unprovenRefusalCode))
	case errors.Is(err, logicalserver.ErrExistingLoginClosed):
		return failureReply(unavailable(err))
	default:
		return failureFromRows(nil, err)
	}
}
