package combat

import (
	"strings"
	"testing"
	"time"

	"gxb.local/backend/v2/internal/foundation/payload"
)

func withClientCapable(t *testing.T, key ModeKey) {
	t.Helper()
	registration, found := registryIndex()[key]
	if !found {
		t.Fatalf("mode %s is not registered", key)
	}
	registration.ClientCapable = true
	registryIndex()[key] = registration
	t.Cleanup(func() { registryIndex()[key] = registration })
}

// qualifiedClientCapableModes is CLIENT_BATTLE_ROUTE_V3 ruling 9's conformant
// set: a mode is flagged only after its section-4 route conformance. Wave 1
// (T0075) TOP_FLOOR, TOP_FLOOR_TASK, WORKPLACE, MEMOIR_PLAYER, ADVENTURE_PVP;
// wave 2a (T0089) ONE_ON_ONE, EVENT_CENTRE_BOARD; arena modes registered by
// the composition root's event/LVBU bridge are covered by the event tests.
var qualifiedClientCapableModes = []ModeKey{ModeAdventureCoop, ModeAdventurePVP, ModeArena, ModeChampionsLeague, ModeEventCentreBoard, ModeIllusionTeam, ModeMemoirPlayer, ModeOccultTeam, ModeOneOnOne, ModeTopFloor, ModeTopFloorTask, ModeWorkplace}

func qualifiedClientCapable() map[ModeKey]bool {
	qualified := make(map[ModeKey]bool, len(qualifiedClientCapableModes))
	for _, key := range qualifiedClientCapableModes {
		qualified[key] = true
	}
	return qualified
}

// TestClientCapableModesAreExactlyTheQualifiedSet proves the flag covers its
// population by construction: every registered row is checked, an unknown or
// missing qualified key fails, and a flagged mode must have passed conformance.
func TestClientCapableModesAreExactlyTheQualifiedSet(t *testing.T) {
	qualified := qualifiedClientCapable()
	seen := map[ModeKey]bool{}
	for _, registration := range modeRegistrations {
		seen[registration.Key] = true
		if registration.ClientCapable != qualified[registration.Key] {
			t.Fatalf("mode %s ClientCapable=%v, want %v", registration.Key, registration.ClientCapable, qualified[registration.Key])
		}
	}
	for key := range qualified {
		if !seen[key] {
			t.Fatalf("qualified mode %s is not registered", key)
		}
	}
}

func TestRouteTuningValidationRanges(t *testing.T) {
	for _, testCase := range []struct {
		name   string
		mutate func(*RouteTuning)
	}{
		{"version zero", func(tuning *RouteTuning) { tuning.Version = 0 }},
		{"version two", func(tuning *RouteTuning) { tuning.Version = 2 }},
		{"default enum", func(tuning *RouteTuning) { tuning.Default = "MAYBE" }},
		{"fallback enum", func(tuning *RouteTuning) { tuning.Fallback = "MAYBE" }},
		{"modes nil", func(tuning *RouteTuning) { tuning.Modes = nil }},
		{"modes unknown key", func(tuning *RouteTuning) { tuning.Modes = map[ModeKey]Route{"NOT_A_MODE": RouteClient} }},
		{"modes not capable", func(tuning *RouteTuning) { tuning.Modes = map[ModeKey]Route{ModeArenaPlayoffs: RouteClient} }},
		{"job deadline below", func(tuning *RouteTuning) { tuning.JobDeadlineSeconds = MinJobDeadlineSeconds - 1 }},
		{"job deadline above", func(tuning *RouteTuning) { tuning.JobDeadlineSeconds = MaxJobDeadlineSeconds + 1 }},
		{"window below", func(tuning *RouteTuning) { tuning.Auto.SaturatedWindowSeconds = MinSaturatedWindowSeconds - 1 }},
		{"window above", func(tuning *RouteTuning) { tuning.Auto.SaturatedWindowSeconds = MaxSaturatedWindowSeconds + 1 }},
		{"threshold below", func(tuning *RouteTuning) { tuning.Auto.SaturatedThreshold = MinSaturatedThreshold - 1 }},
		{"threshold above", func(tuning *RouteTuning) { tuning.Auto.SaturatedThreshold = MaxSaturatedThreshold + 1 }},
		{"p95 below", func(tuning *RouteTuning) { tuning.Auto.P95ResolveMilliseconds = MinP95ResolveMilliseconds - 1 }},
		{"p95 above", func(tuning *RouteTuning) { tuning.Auto.P95ResolveMilliseconds = MaxP95ResolveMilliseconds + 1 }},
		{"min samples below", func(tuning *RouteTuning) { tuning.Auto.MinSamples = MinAutoSamples - 1 }},
		{"min samples above", func(tuning *RouteTuning) { tuning.Auto.MinSamples = MaxAutoSamples + 1 }},
		{"verify enum", func(tuning *RouteTuning) { tuning.Verify = "sometimes" }},
		{"permille below", func(tuning *RouteTuning) { tuning.VerifyPermille = MinVerifyPermille - 1 }},
		{"permille above", func(tuning *RouteTuning) { tuning.VerifyPermille = MaxVerifyPermille + 1 }},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			tuning := DefaultRouteTuning()
			testCase.mutate(&tuning)
			if err := tuning.Validate(); err == nil {
				t.Fatalf("accepted: %+v", tuning)
			}
		})
	}
}

func TestRouteTuningValidationAcceptsEveryRangeEdge(t *testing.T) {
	for name, tuning := range map[string]RouteTuning{
		"factory": DefaultRouteTuning(),
		"low": func() RouteTuning {
			value := DefaultRouteTuning()
			value.JobDeadlineSeconds = MinJobDeadlineSeconds
			value.Auto.SaturatedWindowSeconds = MinSaturatedWindowSeconds
			value.Auto.SaturatedThreshold = MinSaturatedThreshold
			value.Auto.P95ResolveMilliseconds = MinP95ResolveMilliseconds
			value.Auto.MinSamples = MinAutoSamples
			value.VerifyPermille = MinVerifyPermille
			value.Default = RouteServer
			return value
		}(),
		"high": func() RouteTuning {
			value := DefaultRouteTuning()
			value.JobDeadlineSeconds = MaxJobDeadlineSeconds
			value.Auto.SaturatedWindowSeconds = MaxSaturatedWindowSeconds
			value.Auto.SaturatedThreshold = MaxSaturatedThreshold
			value.Auto.P95ResolveMilliseconds = MaxP95ResolveMilliseconds
			value.Auto.MinSamples = MaxAutoSamples
			value.VerifyPermille = MaxVerifyPermille
			value.Default = RouteAuto
			value.Verify = VerifyAll
			return value
		}(),
	} {
		if err := tuning.Validate(); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
	}
}

const completeRouteDocument = `{"version":1,"default":"SERVER","modes":{},"job_deadline_seconds":30,"auto":{"saturated_window_seconds":60,"saturated_threshold":1,"p95_resolve_ms":6000,"min_samples":20},"verify":"off","verify_permille":0}`

func TestDecodeRouteTuningRefusesUnknownFieldsAndBadDocuments(t *testing.T) {
	if _, err := DecodeRouteTuning([]byte(completeRouteDocument)); err != nil {
		t.Fatalf("the complete document was refused: %v", err)
	}
	for name, document := range map[string]string{
		"top-level unknown field":   `{"version":1,"default":"SERVER","modes":{},"job_deadline_seconds":30,"auto":{"saturated_window_seconds":60,"saturated_threshold":1,"p95_resolve_ms":6000,"min_samples":20},"verify":"off","verify_permille":0,"extra":true}`,
		"nested unknown field":      `{"version":1,"default":"SERVER","modes":{},"job_deadline_seconds":30,"auto":{"saturated_window_seconds":60,"saturated_threshold":1,"p95_resolve_ms":6000,"min_samples":20,"extra":1},"verify":"off","verify_permille":0}`,
		"trailing data":             completeRouteDocument + ` {}`,
		"modes null":                `{"version":1,"default":"SERVER","modes":null,"job_deadline_seconds":30,"auto":{"saturated_window_seconds":60,"saturated_threshold":1,"p95_resolve_ms":6000,"min_samples":20},"verify":"off","verify_permille":0}`,
		"modes unknown key":         `{"version":1,"default":"SERVER","modes":{"NOT_A_MODE":"CLIENT"},"job_deadline_seconds":30,"auto":{"saturated_window_seconds":60,"saturated_threshold":1,"p95_resolve_ms":6000,"min_samples":20},"verify":"off","verify_permille":0}`,
		"modes non-capable key":     `{"version":1,"default":"SERVER","modes":{"ARENA_PLAYOFFS":"CLIENT"},"job_deadline_seconds":30,"auto":{"saturated_window_seconds":60,"saturated_threshold":1,"p95_resolve_ms":6000,"min_samples":20},"verify":"off","verify_permille":0}`,
		"modes bad route":           `{"version":1,"default":"SERVER","modes":{"NOT_A_MODE":"MAYBE"},"job_deadline_seconds":30,"auto":{"saturated_window_seconds":60,"saturated_threshold":1,"p95_resolve_ms":6000,"min_samples":20},"verify":"off","verify_permille":0}`,
		"job deadline out of range": `{"version":1,"default":"SERVER","modes":{},"job_deadline_seconds":121,"auto":{"saturated_window_seconds":60,"saturated_threshold":1,"p95_resolve_ms":6000,"min_samples":20},"verify":"off","verify_permille":0}`,
		"verify enum":               `{"version":1,"default":"SERVER","modes":{},"job_deadline_seconds":30,"auto":{"saturated_window_seconds":60,"saturated_threshold":1,"p95_resolve_ms":6000,"min_samples":20},"verify":"sometimes","verify_permille":0}`,
		"wrong version":             `{"version":2,"default":"SERVER","modes":{},"job_deadline_seconds":30,"auto":{"saturated_window_seconds":60,"saturated_threshold":1,"p95_resolve_ms":6000,"min_samples":20},"verify":"off","verify_permille":0}`,
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := DecodeRouteTuning([]byte(document)); err == nil {
				t.Fatalf("accepted: %s", document)
			}
		})
	}
}

func TestDecodeRouteTuningKeepsFactoryDefaultsForOmittedFields(t *testing.T) {
	tuning, err := DecodeRouteTuning([]byte(`{}`))
	if err != nil {
		t.Fatal(err)
	}
	if tuning.Default != RouteClient || tuning.Fallback != RouteFallbackNone || tuning.JobDeadlineSeconds != 30 || tuning.Auto.SaturatedWindowSeconds != 60 || tuning.Auto.MinSamples != 20 || tuning.Verify != VerifyOff {
		t.Fatalf("defaults=%+v", tuning)
	}
}

// TestStoredRouteTuningWithoutFallbackReadsNone is ruling 2's compatibility
// clause: a stored version-1 document written before the fallback member decodes
// as NONE, and a stored document that names an unknown value is refused by the
// command decoder.
func TestStoredRouteTuningWithoutFallbackReadsNone(t *testing.T) {
	stored := RouteTuning{}
	if err := payload.Decode("combat_route_tuning", payload.Current, []byte(completeRouteDocument), &stored); err != nil {
		t.Fatal(err)
	}
	if stored.Fallback != "" {
		t.Fatalf("a document without fallback decoded to %q before normalization", stored.Fallback)
	}
	NormalizeRouteTuning(&stored)
	if stored.Fallback != RouteFallbackNone {
		t.Fatalf("normalized fallback=%q, want NONE", stored.Fallback)
	}
	if _, err := DecodeRouteTuning([]byte(`{"version":1,"fallback":"MAYBE"}`)); err == nil {
		t.Fatal("an unknown fallback value was accepted")
	}
}

func TestDocumentRouteUsesExplicitEntryThenDefault(t *testing.T) {
	tuning := DefaultRouteTuning()
	tuning.Default = RouteClient
	tuning.Modes[ModeTopFloor] = RouteAuto
	if got := DocumentRoute(tuning, ModeTopFloor); got != RouteAuto {
		t.Fatalf("explicit route=%s", got)
	}
	if got := DocumentRoute(tuning, ModeArenaPlayoffs); got != RouteClient {
		t.Fatalf("default route=%s", got)
	}
}

func TestEffectiveRoutePrecedenceTable(t *testing.T) {
	base := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	withClientCapable(t, ModeTopFloor)
	const capable = ModeTopFloor

	highSamples := RouteSampleSnapshot{Now: base}
	for index := 0; index < 20; index++ {
		highSamples.ResolveDurations = append(highSamples.ResolveDurations, 7*time.Second)
	}
	lowSamples := RouteSampleSnapshot{Now: base}
	for index := 0; index < 20; index++ {
		lowSamples.ResolveDurations = append(lowSamples.ResolveDurations, 100*time.Millisecond)
	}
	saturated := RouteSampleSnapshot{Now: base, AdmissionRefusals: []time.Time{base.Add(-time.Second)}}
	outsideWindow := RouteSampleSnapshot{Now: base, AdmissionRefusals: []time.Time{base.Add(-61 * time.Second)}}

	for _, testCase := range []struct {
		name    string
		mode    ModeKey
		tuning  func() RouteTuning
		samples RouteSampleSnapshot
		want    Route
	}{
		{"unknown mode", ModeKey("NOT_A_MODE"), func() RouteTuning {
			tuning := DefaultRouteTuning()
			tuning.Default = RouteClient
			return tuning
		}, highSamples, RouteServer},
		{"not capable ignores default CLIENT", ModeArenaPlayoffs, func() RouteTuning {
			tuning := DefaultRouteTuning()
			tuning.Default = RouteClient
			return tuning
		}, highSamples, RouteServer},
		{"not capable ignores explicit entry", ModeArenaPlayoffs, func() RouteTuning {
			tuning := DefaultRouteTuning()
			tuning.Default = RouteClient
			tuning.Modes[ModeArenaPlayoffs] = RouteClient
			return tuning
		}, highSamples, RouteServer},
		{"capable default CLIENT", capable, func() RouteTuning {
			tuning := DefaultRouteTuning()
			tuning.Default = RouteClient
			return tuning
		}, highSamples, RouteClient},
		{"explicit beats default", capable, func() RouteTuning {
			tuning := DefaultRouteTuning()
			tuning.Default = RouteClient
			tuning.Modes[capable] = RouteServer
			return tuning
		}, highSamples, RouteServer},
		{"AUTO with no samples", capable, func() RouteTuning {
			tuning := DefaultRouteTuning()
			tuning.Modes[capable] = RouteAuto
			return tuning
		}, RouteSampleSnapshot{Now: base}, RouteServer},
		{"AUTO saturated refusal", capable, func() RouteTuning {
			tuning := DefaultRouteTuning()
			tuning.Modes[capable] = RouteAuto
			return tuning
		}, saturated, RouteClient},
		{"AUTO refusal outside window", capable, func() RouteTuning {
			tuning := DefaultRouteTuning()
			tuning.Modes[capable] = RouteAuto
			return tuning
		}, outsideWindow, RouteServer},
		{"default AUTO high p95", capable, func() RouteTuning {
			tuning := DefaultRouteTuning()
			tuning.Default = RouteAuto
			return tuning
		}, highSamples, RouteClient},
		{"default AUTO low p95", capable, func() RouteTuning {
			tuning := DefaultRouteTuning()
			tuning.Default = RouteAuto
			return tuning
		}, lowSamples, RouteServer},
		{"explicit SERVER beats default AUTO", capable, func() RouteTuning {
			tuning := DefaultRouteTuning()
			tuning.Default = RouteAuto
			tuning.Modes[capable] = RouteServer
			return tuning
		}, saturated, RouteServer},
		{"AUTO p95 exactly at threshold", capable, func() RouteTuning {
			tuning := DefaultRouteTuning()
			tuning.Modes[capable] = RouteAuto
			return tuning
		}, RouteSampleSnapshot{Now: base, ResolveDurations: repeatDuration(20, 6*time.Second)}, RouteClient},
		{"AUTO below min samples", capable, func() RouteTuning {
			tuning := DefaultRouteTuning()
			tuning.Modes[capable] = RouteAuto
			return tuning
		}, RouteSampleSnapshot{Now: base, ResolveDurations: repeatDuration(19, 7*time.Second)}, RouteServer},
		{"AUTO threshold two keeps one refusal", capable, func() RouteTuning {
			tuning := DefaultRouteTuning()
			tuning.Modes[capable] = RouteAuto
			tuning.Auto.SaturatedThreshold = 2
			return tuning
		}, saturated, RouteServer},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			if got := EffectiveRoute(testCase.tuning(), testCase.mode, testCase.samples); got != testCase.want {
				t.Fatalf("route=%s want %s", got, testCase.want)
			}
		})
	}
}

func TestAutoPredicateWindowBoundaryIsInclusive(t *testing.T) {
	now := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	tuning := DefaultRouteTuning()
	atBoundary := RouteSampleSnapshot{Now: now, AdmissionRefusals: []time.Time{now.Add(-60 * time.Second)}}
	if !AutoResolvesClient(tuning, atBoundary) {
		t.Fatal("a refusal exactly on the window boundary does not count")
	}
	justOutside := RouteSampleSnapshot{Now: now, AdmissionRefusals: []time.Time{now.Add(-60*time.Second - time.Nanosecond)}}
	if AutoResolvesClient(tuning, justOutside) {
		t.Fatal("a refusal outside the window counted")
	}
	future := RouteSampleSnapshot{Now: now, AdmissionRefusals: []time.Time{now.Add(time.Second)}}
	if AutoResolvesClient(tuning, future) {
		t.Fatal("a future refusal counted")
	}
}

func TestP95DurationIsNearestRank(t *testing.T) {
	if got := P95Duration(nil); got != 0 {
		t.Fatalf("empty p95=%s", got)
	}
	if got := P95Duration([]time.Duration{3 * time.Millisecond}); got != 3*time.Millisecond {
		t.Fatalf("single p95=%s", got)
	}
	values := make([]time.Duration, 0, 20)
	for index := 1; index <= 20; index++ {
		values = append(values, time.Duration(index)*time.Millisecond)
	}
	if got := P95Duration(values); got != 19*time.Millisecond {
		t.Fatalf("p95 of 1..20=%s want 19ms", got)
	}
}

func TestCheckRangeNamesTheField(t *testing.T) {
	err := checkRange("auto.min_samples", 4, MinAutoSamples, MaxAutoSamples)
	if err == nil || !strings.Contains(err.Error(), "auto.min_samples") {
		t.Fatalf("error=%v", err)
	}
}

func repeatDuration(count int, value time.Duration) []time.Duration {
	out := make([]time.Duration, count)
	for index := range out {
		out[index] = value
	}
	return out
}
