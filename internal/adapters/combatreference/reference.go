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
// CPU durations. Nothing here writes an attempt or a resolution.
func (r *reference) Resolve(prepared json.RawMessage, seed [6]uint32) (d.BenchReference, error) {
	cpuStarted := cputime.Total()
	started := time.Now()
	result, err := r.runner.Resolve(prepared, seed)
	wall := time.Since(started)
	cpu := cputime.Total() - cpuStarted
	if err != nil {
		return d.BenchReference{}, err
	}
	return d.BenchReference{
		Outcome:      result.Outcome,
		ReportSHA256: d.ReportHash(result.Report),
		Report:       append([]byte(nil), result.Report...),
		Draws:        result.EntropyDraws,
		Reseeds:      result.EntropyReseeds,
		WallMS:       wall.Milliseconds(),
		CPUS:         cpu.Milliseconds(),
	}, nil
}

// Close drops the warmed engine.
func (r *reference) Close() { r.runner.Close() }
