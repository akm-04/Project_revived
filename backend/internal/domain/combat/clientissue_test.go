package combat

import (
	"testing"
	"time"
)

func TestAcceptedClientEngineABIIsOneCodeConstant(t *testing.T) {
	if !AcceptedClientEngineABI(ClientEngineABI) {
		t.Fatal("the code constant is not accepted")
	}
	for _, abi := range []string{"", "GXB_CLIENT_ENGINE_V0", "GXB_CLIENT_ENGINE_V2", "GXB_CLIENT_ENGINE_V3", "GXB_CLIENT_ENGINE_V4", "gxb_client_engine_v5", "GXB_CLIENT_ENGINE_V05"} {
		if AcceptedClientEngineABI(abi) {
			t.Fatalf("%q is accepted", abi)
		}
	}
}

func TestClientJobWindowKeepsFiveSecondMargin(t *testing.T) {
	for _, seconds := range []int{MinJobDeadlineSeconds, 30, MaxJobDeadlineSeconds} {
		if got, want := ClientJobWindow(seconds), time.Duration(seconds)*time.Second+5*time.Second; got != want {
			t.Fatalf("window(%d) = %s, want %s", seconds, got, want)
		}
	}
}

// TestEffectiveRouteForUsesTheCallersRegistration is the T0063/T0069 test seam:
// a copy with ClientCapable set takes CLIENT while the production registry stays
// unflagged, and capability still outranks the explicit entry and default.
func TestEffectiveRouteForUsesTheCallersRegistration(t *testing.T) {
	base := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	registration, found := LookupMode(ModeArenaPlayoffs)
	if !found {
		t.Fatal("ARENA_PLAYOFFS is not registered")
	}
	if registration.ClientCapable {
		t.Fatal("the production registry already flags ARENA_PLAYOFFS")
	}
	tuning := DefaultRouteTuning()
	tuning.Modes = map[ModeKey]Route{ModeArenaPlayoffs: RouteClient}
	samples := RouteSampleSnapshot{Now: base}
	if got := EffectiveRouteFor(registration, tuning, ModeArenaPlayoffs, samples); got != RouteServer {
		t.Fatalf("unflagged registration routed %s", got)
	}
	flagged := registration
	flagged.ClientCapable = true
	if got := EffectiveRouteFor(flagged, tuning, ModeArenaPlayoffs, samples); got != RouteClient {
		t.Fatalf("flagged registration routed %s", got)
	}
	tuning.Modes = map[ModeKey]Route{}
	tuning.Default = RouteAuto
	if got := EffectiveRouteFor(flagged, tuning, ModeArenaPlayoffs, samples); got != RouteServer {
		t.Fatalf("AUTO without evidence routed %s", got)
	}
	samples.AdmissionRefusals = []time.Time{base.Add(-time.Second)}
	if got := EffectiveRouteFor(flagged, tuning, ModeArenaPlayoffs, samples); got != RouteClient {
		t.Fatalf("AUTO with a refusal routed %s", got)
	}
}
