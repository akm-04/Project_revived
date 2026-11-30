package combat

import (
	"strings"
	"testing"
	"time"

	d "gxb.local/backend/v2/internal/domain/combat"
)

func factoryRevision() RouteTuningRevision {
	return RouteTuningRevision{
		Revision:   1,
		Tuning:     d.DefaultRouteTuning(),
		Command:    "factory",
		CommandKey: "factory",
		AppliedAt:  routeTestBase,
	}
}

func TestBuildRouteStatusNoSamplesAndJobTableAbsent(t *testing.T) {
	samples := NewRouteSamples(routeTestBase)
	status := buildRouteStatus(factoryRevision(), samples, routeTestBase.Add(10*time.Second))
	if status.Revision != 1 {
		t.Fatalf("revision=%d", status.Revision)
	}
	if len(status.Modes) != len(d.RegisteredModeKeys()) {
		t.Fatalf("modes=%d want %d", len(status.Modes), len(d.RegisteredModeKeys()))
	}
	for _, mode := range status.Modes {
		if mode.ClientCapable || mode.Effective != d.RouteServer || mode.Configured != d.RouteServer {
			t.Fatalf("mode=%+v", mode)
		}
	}
	if status.Auto.State != "warming up (samples 0/20)" {
		t.Fatalf("auto state=%q", status.Auto.State)
	}
	if !status.Auto.ProcessLocal {
		t.Fatal("AUTO state is not labelled process-local")
	}
	if status.Auto.Reset != "reset at restart "+routeTestBase.Format(time.RFC3339) {
		t.Fatalf("auto reset=%q", status.Auto.Reset)
	}
	if status.Auto.LastRefusals == nil || len(status.Auto.LastRefusals) != 0 {
		t.Fatalf("last refusals=%v", status.Auto.LastRefusals)
	}
	if status.Jobs.Available || status.Jobs.Note != "job table not yet installed" {
		t.Fatalf("jobs=%+v", status.Jobs)
	}
}

func TestBuildRouteStatusReportsSamplesAndRefusals(t *testing.T) {
	samples := NewRouteSamples(routeTestBase)
	samples.ObserveResolve(10 * time.Millisecond)
	samples.ObserveResolve(20 * time.Millisecond)
	samples.ObserveResolve(30 * time.Millisecond)
	samples.ObserveAdmissionRefusal(routeTestBase.Add(5 * time.Second))
	now := routeTestBase.Add(10 * time.Second)
	status := buildRouteStatus(factoryRevision(), samples, now)
	if status.Auto.ResolveSamples != 3 || status.Auto.P95ResolveMS != 30 {
		t.Fatalf("auto=%+v", status.Auto)
	}
	if status.Auto.AdmissionRefusals != 1 || len(status.Auto.LastRefusals) != 1 {
		t.Fatalf("refusals=%+v", status.Auto)
	}
	if !status.Auto.LastRefusals[0].Equal(routeTestBase.Add(5 * time.Second)) {
		t.Fatalf("last refusal=%s", status.Auto.LastRefusals[0])
	}
	if status.Auto.State != "warming up (samples 3/20)" {
		t.Fatalf("state=%q", status.Auto.State)
	}
}

func TestBuildRouteStatusAutoDocumentStaysServerWithoutCapability(t *testing.T) {
	tuning := d.DefaultRouteTuning()
	tuning.Default = d.RouteAuto
	samples := NewRouteSamples(routeTestBase)
	samples.ObserveAdmissionRefusal(routeTestBase.Add(time.Second))
	status := buildRouteStatus(RouteTuningRevision{Revision: 2, Tuning: tuning, Command: CommandRouteSet, AppliedAt: routeTestBase}, samples, routeTestBase.Add(2*time.Second))
	if !status.Auto.ResolvesClient {
		t.Fatal("AUTO predicate did not see the refusal")
	}
	for _, mode := range status.Modes {
		if mode.Configured != d.RouteAuto || mode.Effective != d.RouteServer {
			t.Fatalf("mode=%+v", mode)
		}
	}
}

func TestLastRefusalTimestampsNewestFirstAndBounded(t *testing.T) {
	values := make([]time.Time, 0, 15)
	for index := 0; index < 15; index++ {
		values = append(values, routeTestBase.Add(time.Duration(index)*time.Second))
	}
	got := lastRefusalTimestamps(values)
	if len(got) != lastRouteRefusals {
		t.Fatalf("count=%d", len(got))
	}
	if !got[0].After(got[len(got)-1]) {
		t.Fatal("refusals are not newest first")
	}
	if !strings.EqualFold(got[0].UTC().Format(time.RFC3339), routeTestBase.Add(14*time.Second).Format(time.RFC3339)) {
		t.Fatalf("newest=%s", got[0])
	}
}
