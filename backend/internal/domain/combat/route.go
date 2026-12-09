package combat

import (
	"fmt"
	"sort"
	"time"

	"gxb.local/backend/v2/internal/foundation/payload"
)

// Route is one client-battle route value of the combat_route_tuning overlay
// (CLIENT_BATTLE_ROUTE_V3 ruling 4).
type Route string

const (
	RouteServer Route = "SERVER"
	RouteClient Route = "CLIENT"
	RouteAuto   Route = "AUTO"
)

func (route Route) Valid() bool {
	return route == RouteServer || route == RouteClient || route == RouteAuto
}

// RouteFallback is the global fallback setting of the same overlay
// (CLIENT_BATTLE_DEFAULT_NO_SILENT_FALLBACK_V1 ruling 2).
type RouteFallback string

const (
	RouteFallbackNone   RouteFallback = "NONE"
	RouteFallbackServer RouteFallback = "SERVER"
)

func (fallback RouteFallback) Valid() bool {
	return fallback == RouteFallbackNone || fallback == RouteFallbackServer
}

// VerifyPolicy is the optional verifier setting of the same overlay.
type VerifyPolicy string

const (
	VerifyOff    VerifyPolicy = "off"
	VerifySample VerifyPolicy = "sample"
	VerifyAll    VerifyPolicy = "all"
)

func (policy VerifyPolicy) Valid() bool {
	return policy == VerifyOff || policy == VerifySample || policy == VerifyAll
}

// Payload bounds of CLIENT_BATTLE_ROUTE_V3 ruling 4.
const (
	RouteTuningVersion = 1

	MinJobDeadlineSeconds = 10
	MaxJobDeadlineSeconds = 120

	MinSaturatedWindowSeconds = 10
	MaxSaturatedWindowSeconds = 600
	MinSaturatedThreshold     = 1
	MaxSaturatedThreshold     = 100
	MinP95ResolveMilliseconds = 1000
	MaxP95ResolveMilliseconds = 20000
	MinAutoSamples            = 5
	MaxAutoSamples            = 500

	MinVerifyPermille = 0
	MaxVerifyPermille = 1000
)

// AutoTuning is the AUTO predicate's thresholds.
type AutoTuning struct {
	SaturatedWindowSeconds int `json:"saturated_window_seconds"`
	SaturatedThreshold     int `json:"saturated_threshold"`
	P95ResolveMilliseconds int `json:"p95_resolve_ms"`
	MinSamples             int `json:"min_samples"`
}

// RouteTuning is the complete stored combat_route_tuning document. The
// factory document is explicit: DefaultRouteTuning, never an absent overlay.
type RouteTuning struct {
	Version            int               `json:"version"`
	Default            Route             `json:"default"`
	Fallback           RouteFallback     `json:"fallback"`
	Modes              map[ModeKey]Route `json:"modes"`
	JobDeadlineSeconds int               `json:"job_deadline_seconds"`
	Auto               AutoTuning        `json:"auto"`
	Verify             VerifyPolicy      `json:"verify"`
	VerifyPermille     int               `json:"verify_permille"`
}

// DefaultRouteTuning is the factory document Reset writes. The revision-1
// migration seed of an existing database is never rewritten.
func DefaultRouteTuning() RouteTuning {
	return RouteTuning{
		Version:            RouteTuningVersion,
		Default:            RouteClient,
		Fallback:           RouteFallbackNone,
		Modes:              map[ModeKey]Route{},
		JobDeadlineSeconds: 30,
		Auto: AutoTuning{
			SaturatedWindowSeconds: 60,
			SaturatedThreshold:     1,
			P95ResolveMilliseconds: 6000,
			MinSamples:             20,
		},
		Verify:         VerifyOff,
		VerifyPermille: 0,
	}
}

// DecodeRouteTuning reads one command payload or stored document. Omitted
// fields keep their factory value; unknown fields, trailing data and any
// out-of-range value are refused before a writer sees the document.
func DecodeRouteTuning(raw []byte) (RouteTuning, error) {
	tuning := DefaultRouteTuning()
	if err := payload.Decode("combat_route_tuning", payload.Current, raw, &tuning); err != nil {
		return RouteTuning{}, err
	}
	if err := tuning.Validate(); err != nil {
		return RouteTuning{}, err
	}
	return tuning, nil
}

// NormalizeRouteTuning supplies the member a stored version-1 document written
// before CLIENT_BATTLE_DEFAULT_NO_SILENT_FALLBACK_V1 omits: an absent fallback
// decodes as NONE (ruling 2). A stored revision is never rewritten.
func NormalizeRouteTuning(tuning *RouteTuning) {
	if tuning.Fallback == "" {
		tuning.Fallback = RouteFallbackNone
	}
}

// Validate refuses the whole document when any field is outside ruling 4 or a
// modes key is not a CLIENT_CAPABLE mode. The previous document stays in force.
func (tuning RouteTuning) Validate() error {
	if tuning.Version != RouteTuningVersion {
		return fmt.Errorf("version must be %d", RouteTuningVersion)
	}
	if !tuning.Default.Valid() {
		return fmt.Errorf("default must be SERVER, CLIENT or AUTO")
	}
	if !tuning.Fallback.Valid() {
		return fmt.Errorf("fallback must be NONE or SERVER")
	}
	if tuning.Modes == nil {
		return fmt.Errorf("modes must be an object; use {} for no explicit mode")
	}
	keys := make([]string, 0, len(tuning.Modes))
	for key := range tuning.Modes {
		keys = append(keys, string(key))
	}
	sort.Strings(keys)
	for _, rawKey := range keys {
		key := ModeKey(rawKey)
		registration, found := LookupMode(key)
		if !found {
			return fmt.Errorf("mode %q is not registered", rawKey)
		}
		if !registration.ClientCapable {
			return fmt.Errorf("mode %q is not CLIENT_CAPABLE", rawKey)
		}
		if !tuning.Modes[key].Valid() {
			return fmt.Errorf("mode %q must be SERVER, CLIENT or AUTO", rawKey)
		}
	}
	if err := checkRange("job_deadline_seconds", int64(tuning.JobDeadlineSeconds), MinJobDeadlineSeconds, MaxJobDeadlineSeconds); err != nil {
		return err
	}
	if err := checkRange("auto.saturated_window_seconds", int64(tuning.Auto.SaturatedWindowSeconds), MinSaturatedWindowSeconds, MaxSaturatedWindowSeconds); err != nil {
		return err
	}
	if err := checkRange("auto.saturated_threshold", int64(tuning.Auto.SaturatedThreshold), MinSaturatedThreshold, MaxSaturatedThreshold); err != nil {
		return err
	}
	if err := checkRange("auto.p95_resolve_ms", int64(tuning.Auto.P95ResolveMilliseconds), MinP95ResolveMilliseconds, MaxP95ResolveMilliseconds); err != nil {
		return err
	}
	if err := checkRange("auto.min_samples", int64(tuning.Auto.MinSamples), MinAutoSamples, MaxAutoSamples); err != nil {
		return err
	}
	if !tuning.Verify.Valid() {
		return fmt.Errorf("verify must be off, sample or all")
	}
	if err := checkRange("verify_permille", int64(tuning.VerifyPermille), MinVerifyPermille, MaxVerifyPermille); err != nil {
		return err
	}
	return nil
}

func checkRange(name string, value int64, minimum, maximum int) error {
	if value < int64(minimum) || value > int64(maximum) {
		return fmt.Errorf("%s must be between %d and %d", name, minimum, maximum)
	}
	return nil
}

// RouteSampleSnapshot is the process-local AUTO input: the resolve durations
// and admission refusals the rings held at one instant.
type RouteSampleSnapshot struct {
	Now               time.Time
	ResolveDurations  []time.Duration
	AdmissionRefusals []time.Time
}

// DocumentRoute is the document's answer for one mode before the capability
// gate: the explicit modes entry, else the default.
func DocumentRoute(tuning RouteTuning, key ModeKey) Route {
	if route, found := tuning.Modes[key]; found {
		return route
	}
	return tuning.Default
}

// EffectiveRoute applies CLIENT_BATTLE_ROUTE_V3 ruling 4 in order: a mode
// outside CLIENT_CAPABLE is always SERVER; then the explicit entry; then the
// default; then AUTO resolves against the process-local samples.
func EffectiveRoute(tuning RouteTuning, key ModeKey, samples RouteSampleSnapshot) Route {
	registration, registered := LookupMode(key)
	if !registered {
		return RouteServer
	}
	return EffectiveRouteFor(registration, tuning, key, samples)
}

// EffectiveRouteFor is EffectiveRoute with the caller's registration, so a
// test-only CLIENT_CAPABLE seam can decide a request without changing the
// production registry. It applies the same order: capability, explicit entry,
// default, AUTO.
func EffectiveRouteFor(registration ModeRegistration, tuning RouteTuning, key ModeKey, samples RouteSampleSnapshot) Route {
	if !registration.ClientCapable {
		return RouteServer
	}
	route := DocumentRoute(tuning, key)
	if route != RouteAuto {
		return route
	}
	if AutoResolvesClient(tuning, samples) {
		return RouteClient
	}
	return RouteServer
}

// AutoResolvesClient is the AUTO predicate exactly as ruling 4 writes it:
//
//	CLIENT when, within saturated_window_seconds, the admission refusals reach
//	saturated_threshold, or when at least min_samples resolve durations exist
//	and their p95 is at or above p95_resolve_ms. Otherwise SERVER.
//
// The lower window bound is inclusive; a timestamp after Now is ignored.
func AutoResolvesClient(tuning RouteTuning, samples RouteSampleSnapshot) bool {
	window := time.Duration(tuning.Auto.SaturatedWindowSeconds) * time.Second
	since := samples.Now.Add(-window)
	refusals := 0
	for _, at := range samples.AdmissionRefusals {
		if at.Before(since) || at.After(samples.Now) {
			continue
		}
		refusals++
	}
	if refusals >= tuning.Auto.SaturatedThreshold {
		return true
	}
	if len(samples.ResolveDurations) < tuning.Auto.MinSamples {
		return false
	}
	return P95Duration(samples.ResolveDurations) >= time.Duration(tuning.Auto.P95ResolveMilliseconds)*time.Millisecond
}

// P95Duration is the nearest-rank 95th percentile of the durations; the empty
// set has no percentile and answers zero.
func P95Duration(durations []time.Duration) time.Duration {
	if len(durations) == 0 {
		return 0
	}
	ordered := append([]time.Duration(nil), durations...)
	sort.Slice(ordered, func(left, right int) bool { return ordered[left] < ordered[right] })
	rank := (95*len(ordered) + 99) / 100
	return ordered[rank-1]
}
