package combat

import (
	"testing"
	"time"

	d "gxb.local/backend/v2/internal/domain/combat"
)

var routeTestBase = time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)

func TestRouteSamplesResolveRingDropsTheOldestAt512(t *testing.T) {
	samples := NewRouteSamples(routeTestBase)
	for index := 0; index < 600; index++ {
		samples.ObserveResolve(time.Duration(index) * time.Millisecond)
	}
	snapshot := samples.Snapshot(routeTestBase, time.Minute)
	if len(snapshot.ResolveDurations) != routeSampleCapacity {
		t.Fatalf("ring=%d want %d", len(snapshot.ResolveDurations), routeSampleCapacity)
	}
	if snapshot.ResolveDurations[0] != 88*time.Millisecond {
		t.Fatalf("oldest=%s want 88ms", snapshot.ResolveDurations[0])
	}
	if snapshot.ResolveDurations[len(snapshot.ResolveDurations)-1] != 599*time.Millisecond {
		t.Fatalf("newest=%s", snapshot.ResolveDurations[len(snapshot.ResolveDurations)-1])
	}
}

func TestRouteSamplesRefusalRingPrunesToTheLargestWindow(t *testing.T) {
	samples := NewRouteSamples(routeTestBase)
	samples.ObserveAdmissionRefusal(routeTestBase)
	samples.ObserveAdmissionRefusal(routeTestBase.Add(300 * time.Second))
	samples.ObserveAdmissionRefusal(routeTestBase.Add(601 * time.Second))
	now := routeTestBase.Add(601 * time.Second)
	if got := samples.Snapshot(now, 600*time.Second); len(got.AdmissionRefusals) != 2 {
		t.Fatalf("600s window refusals=%d want 2", len(got.AdmissionRefusals))
	}
	if got := samples.Snapshot(now, 60*time.Second); len(got.AdmissionRefusals) != 1 {
		t.Fatalf("60s window refusals=%d want 1", len(got.AdmissionRefusals))
	}
}

func TestRouteSamplesRestartStartsEmpty(t *testing.T) {
	first := NewRouteSamples(routeTestBase)
	first.ObserveResolve(5 * time.Second)
	first.ObserveAdmissionRefusal(routeTestBase)

	restarted := NewRouteSamples(routeTestBase.Add(time.Hour))
	snapshot := restarted.Snapshot(routeTestBase.Add(time.Hour), time.Minute)
	if len(snapshot.ResolveDurations) != 0 || len(snapshot.AdmissionRefusals) != 0 {
		t.Fatalf("restart kept samples: %+v", snapshot)
	}
	if !restarted.StartedAt().Equal(routeTestBase.Add(time.Hour)) {
		t.Fatalf("restart start=%s", restarted.StartedAt())
	}
	if d.AutoResolvesClient(d.DefaultRouteTuning(), snapshot) {
		t.Fatal("AUTO resolved CLIENT without samples")
	}
}

func TestRouteSamplesNilAndNegativeInputsAreIgnored(t *testing.T) {
	var absent *RouteSamples
	absent.ObserveResolve(time.Second)
	absent.ObserveAdmissionRefusal(routeTestBase)
	if !absent.StartedAt().IsZero() {
		t.Fatal("nil samples has a start time")
	}
	if snapshot := absent.Snapshot(routeTestBase, time.Minute); !snapshot.Now.Equal(routeTestBase) || len(snapshot.ResolveDurations) != 0 {
		t.Fatalf("snapshot=%+v", snapshot)
	}
	samples := NewRouteSamples(routeTestBase)
	samples.ObserveResolve(-time.Second)
	if got := samples.Snapshot(routeTestBase, time.Minute); len(got.ResolveDurations) != 0 {
		t.Fatal("negative duration was recorded")
	}
}
