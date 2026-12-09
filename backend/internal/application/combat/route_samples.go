package combat

import (
	"sync"
	"time"

	d "gxb.local/backend/v2/internal/domain/combat"
)

// routeSampleCapacity is the CLIENT_BATTLE_ROUTE_V3 ruling 4 ring bound.
const routeSampleCapacity = 512

// RouteSamples keeps the AUTO predicate's process-local evidence
// (CLIENT_BATTLE_ROUTE_V3 ruling 4). It is never persisted: a restart starts
// every ring empty and marks the auto state as warming up again.
type RouteSamples struct {
	mutex             sync.Mutex
	startedAt         time.Time
	resolveDurations  []time.Duration
	admissionRefusals []time.Time
}

// NewRouteSamples starts one process's empty rings at startedAt.
func NewRouteSamples(startedAt time.Time) *RouteSamples {
	return &RouteSamples{
		startedAt:         startedAt.UTC(),
		resolveDurations:  make([]time.Duration, 0, routeSampleCapacity),
		admissionRefusals: make([]time.Time, 0, routeSampleCapacity),
	}
}

// StartedAt is the process start the status read calls "reset at restart".
func (samples *RouteSamples) StartedAt() time.Time {
	if samples == nil {
		return time.Time{}
	}
	samples.mutex.Lock()
	defer samples.mutex.Unlock()
	return samples.startedAt
}

// ObserveResolve records one completed server resolve duration. The oldest
// entry leaves when the ring is full.
func (samples *RouteSamples) ObserveResolve(duration time.Duration) {
	if samples == nil || duration < 0 {
		return
	}
	samples.mutex.Lock()
	defer samples.mutex.Unlock()
	samples.resolveDurations = append(samples.resolveDurations, duration)
	if len(samples.resolveDurations) > routeSampleCapacity {
		samples.resolveDurations = samples.resolveDurations[len(samples.resolveDurations)-routeSampleCapacity:]
	}
}

// ObserveAdmissionRefusal records one edge admission refusal. Timestamps older
// than the largest configurable window can never satisfy the predicate, so they
// are pruned here; the status read prunes to the configured window.
func (samples *RouteSamples) ObserveAdmissionRefusal(at time.Time) {
	if samples == nil {
		return
	}
	at = at.UTC()
	cutoff := at.Add(-time.Duration(d.MaxSaturatedWindowSeconds) * time.Second)
	samples.mutex.Lock()
	defer samples.mutex.Unlock()
	samples.admissionRefusals = append(samples.admissionRefusals, at)
	kept := samples.admissionRefusals[:0]
	for _, recorded := range samples.admissionRefusals {
		if !recorded.Before(cutoff) {
			kept = append(kept, recorded)
		}
	}
	samples.admissionRefusals = kept
	if len(samples.admissionRefusals) > routeSampleCapacity {
		samples.admissionRefusals = samples.admissionRefusals[len(samples.admissionRefusals)-routeSampleCapacity:]
	}
}

// Snapshot copies the rings and prunes the refusal timestamps to window for
// the pure domain predicate.
func (samples *RouteSamples) Snapshot(now time.Time, window time.Duration) d.RouteSampleSnapshot {
	now = now.UTC()
	if samples == nil {
		return d.RouteSampleSnapshot{Now: now}
	}
	samples.mutex.Lock()
	defer samples.mutex.Unlock()
	snapshot := d.RouteSampleSnapshot{
		Now:              now,
		ResolveDurations: append([]time.Duration(nil), samples.resolveDurations...),
	}
	since := now.Add(-window)
	for _, recorded := range samples.admissionRefusals {
		if recorded.Before(since) || recorded.After(now) {
			continue
		}
		snapshot.AdmissionRefusals = append(snapshot.AdmissionRefusals, recorded)
	}
	return snapshot
}
