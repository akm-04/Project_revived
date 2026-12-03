// Package combatreference runs the phase-timing harness's server reference:
// the pinned battle engine over exactly the prepared input and MRG32K3A seed a
// job carries, measured in process (CLIENT_BATTLE_ROUTE_V3 L2).
package combatreference

import (
	"encoding/json"
	"time"

	"gxb.local/backend/v2/internal/adapters/combatresolver"
	app "gxb.local/backend/v2/internal/application/combat"
	"gxb.local/backend/v2/internal/content/combatcorpus"
	d "gxb.local/backend/v2/internal/domain/combat"
	"gxb.local/backend/v2/internal/foundation/cputime"
)

// Factory opens one warmed engine per bench run.
type Factory struct {
	Corpus *combatcorpus.Corpus
}

var _ app.BenchReferenceFactory = Factory{}

// PrepareInput rebuilds the canonical transformed input through the resolver's
// own builder, the same function the combat worker launcher delegates to, so a
// bench job's prepared input is the exact one the issue seam would pin.
func (factory Factory) PrepareInput(snapshot d.Snapshot) (d.PreparedInput, error) {
	return combatresolver.PrepareInput(snapshot)
}

// NewRun warms the corpus once for the run's sequential references.
func (factory Factory) NewRun() (app.BenchReferenceResolver, error) {
	runner, err := combatresolver.NewPreparedRunner(factory.Corpus)
	if err != nil {
		return nil, err
	}
	return &reference{runner: runner}, nil
}

type reference struct {
	runner *combatresolver.PreparedRunner
}

// Resolve runs the engine and records the reference identity plus its wall and
// CPU durations. Both are the engine's run phase: the prepared input is bound
// and the VM is warm, so the binding and the corpus warm-up are outside the
// interval, which is the same boundary the phone's engine_ms uses. Nothing here
// writes an attempt or a resolution.
func (r *reference) Resolve(prepared json.RawMessage, seed [6]uint32) (d.BenchReference, error) {
	var wall, processCPU int64
	result, err := r.runner.ResolveObserved(prepared, seed, func() func() {
		started := time.Now()
		cpuStarted := cputime.Total()
		return func() {
			wall = time.Since(started).Milliseconds()
			processCPU = (cputime.Total() - cpuStarted).Milliseconds()
		}
	})
	if err != nil {
		return d.BenchReference{}, err
	}
	return d.BenchReference{
		Outcome:      result.Outcome,
		ReportSHA256: d.ReportHash(result.Report),
		Report:       append([]byte(nil), result.Report...),
		Draws:        result.EntropyDraws,
		Reseeds:      result.EntropyReseeds,
		WallMS:       wall,
		ProcessCPUS:  processCPU,
	}, nil
}

// Close drops the warmed engine.
func (r *reference) Close() { r.runner.Close() }
