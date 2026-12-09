package stockruntime

import (
	"context"
	"net/http"
	"testing"
	"time"

	appsavedpreset "gxb.local/backend/v2/internal/application/charactersavedpreset"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/protocol/httpedge"
	"gxb.local/backend/v2/internal/protocol/wire"
)

type lookupCountingAuthority struct {
	actor  identity.ActorContext
	calls  int
	tokens []string
}

func (a *lookupCountingAuthority) ResolveGameplayBearer(_ context.Context, raw string, _ time.Time) (identity.ActorContext, error) {
	a.calls++
	a.tokens = append(a.tokens, raw)
	return a.actor, nil
}

func savedPresetStateRequest(t *testing.T, token string, region int64, now time.Time) httpedge.DispatchRequest {
	t.Helper()
	return httpedge.DispatchRequest{Envelope: wire.RequestEnvelope{
		MID: 1793, ReceivedAt: now,
		Params: map[string]any{"team_str": "1", "team_name_str": "A", "pet_str": ""},
		Claims: wire.CredentialClaims{Token: token, Region: region},
	}}
}

func TestUndeliveredReplayResolvesTheBearerOnceForAStateMID(t *testing.T) {
	now := time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC)
	actor := actorForHTTP(t)
	authority := &lookupCountingAuthority{actor: actor}
	service := &savedPresetFakeService{out: appsavedpreset.MutationResult{Wire: appsavedpreset.WireProjection{SaveTeam: "1", SaveTeamName: "A", SavePet: "0"}}}
	taker := &replayTaker{}
	guard := UndeliveredReplay{
		Next:      SavedPresetDispatcher{Authority: authority, Service: service},
		Authority: authority,
		Marks:     taker,
		Window:    10 * time.Minute,
	}
	response := guard.Dispatch(context.Background(), savedPresetStateRequest(t, "bearer", 1, now))
	if response.HTTPStatus != http.StatusOK {
		t.Fatalf("response=%#v", response)
	}
	if authority.calls != 1 || len(authority.tokens) != 1 || authority.tokens[0] != "bearer" {
		t.Fatalf("authority calls=%d tokens=%v", authority.calls, authority.tokens)
	}
	if taker.calls != 1 {
		t.Fatalf("take mark calls=%d", taker.calls)
	}
	if service.got.PlayerID != actor.PlayerID {
		t.Fatalf("service actor=%#v", service.got)
	}
}

func TestUndeliveredReplayKeepsTheRegionCheckOnTheResolvedActor(t *testing.T) {
	now := time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC)
	authority := &lookupCountingAuthority{actor: actorForHTTP(t)}
	service := &savedPresetFakeService{}
	taker := &replayTaker{}
	guard := UndeliveredReplay{
		Next:      SavedPresetDispatcher{Authority: authority, Service: service},
		Authority: authority,
		Marks:     taker,
		Window:    10 * time.Minute,
	}
	response := guard.Dispatch(context.Background(), savedPresetStateRequest(t, "bearer", 2, now))
	if response.HTTPStatus != http.StatusConflict || response.Body["error_code"] != unprovenRefusalCode {
		t.Fatalf("response=%#v", response)
	}
	if authority.calls != 1 || taker.calls != 1 {
		t.Fatalf("authority calls=%d take mark calls=%d", authority.calls, taker.calls)
	}
	if service.got.PlayerID != 0 {
		t.Fatalf("a region-mismatched request reached the service: %#v", service.got)
	}
}

func TestDispatcherResolvesTheBearerWithoutUndeliveredReplay(t *testing.T) {
	now := time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC)
	actor := actorForHTTP(t)
	authority := &lookupCountingAuthority{actor: actor}
	service := &savedPresetFakeService{out: appsavedpreset.MutationResult{Wire: appsavedpreset.WireProjection{SaveTeam: "1", SaveTeamName: "A", SavePet: "0"}}}
	dispatcher := SavedPresetDispatcher{Authority: authority, Service: service}
	response := dispatcher.Dispatch(context.Background(), savedPresetStateRequest(t, "bearer", 1, now))
	if response.HTTPStatus != http.StatusOK {
		t.Fatalf("response=%#v", response)
	}
	if authority.calls != 1 || service.got.PlayerID != actor.PlayerID {
		t.Fatalf("authority calls=%d service actor=%#v", authority.calls, service.got)
	}
}

func TestResolvedActorIsNotReusedForADifferentBearer(t *testing.T) {
	now := time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC)
	cached := actorForHTTP(t)
	fresh := cached
	fresh.PlayerID = 100002
	authority := &lookupCountingAuthority{actor: fresh}
	service := &savedPresetFakeService{out: appsavedpreset.MutationResult{Wire: appsavedpreset.WireProjection{SaveTeam: "1", SaveTeamName: "A", SavePet: "0"}}}
	dispatcher := SavedPresetDispatcher{Authority: authority, Service: service}
	ctx := withResolvedActor(context.Background(), "bearer-a", cached)
	response := dispatcher.Dispatch(ctx, savedPresetStateRequest(t, "bearer-b", 1, now))
	if response.HTTPStatus != http.StatusOK {
		t.Fatalf("response=%#v", response)
	}
	if authority.calls != 1 || service.got.PlayerID != fresh.PlayerID {
		t.Fatalf("authority calls=%d service actor=%#v", authority.calls, service.got)
	}
	service.got = identity.ActorContext{}
	ctx = withResolvedActor(context.Background(), "bearer-a", cached)
	response = dispatcher.Dispatch(ctx, savedPresetStateRequest(t, "bearer-a", 1, now))
	if response.HTTPStatus != http.StatusOK || authority.calls != 1 || service.got.PlayerID != cached.PlayerID {
		t.Fatalf("response=%#v authority calls=%d service actor=%#v", response, authority.calls, service.got)
	}
}
