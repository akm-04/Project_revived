package combat

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"os"
	"strconv"

	"gxb.local/backend/v2/internal/application/operator"
	d "gxb.local/backend/v2/internal/domain/combat"
	"gxb.local/backend/v2/internal/foundation/tx"
)

// Commands and read of the L2 phase-timing harness (CLIENT_BATTLE_ROUTE_V3 L2;
// owner request 2026-12-01). The command is ClassLive: the harness measures a
// live client, and it is a root-only operator surface.
const (
	CommandClientBenchStart = "combat.client_bench.start"
	ReadClientBenchStatus   = "combat.client_bench.status"
	ReadClientBenchEvidence = "combat.client_bench.evidence"
)

// Stable refusal codes of the harness surface.
const (
	CodeBenchInvalid     = "CLIENT_BENCH_INVALID"
	CodeBenchOffline     = "CLIENT_BENCH_OFFLINE"
	CodeBenchUnavailable = "CLIENT_BENCH_UNAVAILABLE"
	CodeBenchUnknown     = "CLIENT_BENCH_UNKNOWN"
)

// ClientBenchCommands groups the harness command and read for the CLI and GUI.
type ClientBenchCommands struct {
	Service ClientBenchService
}

// Module is the combat harness module. Its command and read share one
// process-local run store with the MID 9903 upload dispatcher.
func (commands ClientBenchCommands) Module() operator.Module {
	return operator.Module{
		ID:         "combat",
		Title:      "Client battle bench",
		Role:       operator.RoleRoot,
		LogChannel: "combat",
		Screen:     operator.Screen{Tab: "Combat", Columns: []string{"bench_id", "mode", "done", "mismatches", "ratio"}},
		Commands: []operator.CommandSpec{{
			Name:  CommandClientBenchStart,
			Class: operator.ClassLive,
			Help:  "Benchmark one idle phone against the server on settled inputs: push ruling-7 jobs to its realtime poll and compare results.",
			Fields: []operator.Field{
				operator.NewField("account_id", operator.FieldUUID, true, "account whose live realtime session receives the bench"),
				operator.NewField("per_mode", operator.FieldInt, false, "settled samples per mode").Bounded(1, d.BenchMaxPerMode).WithDefault(1),
				operator.NewField("modes", operator.FieldArray, false, "mode keys to sample; default is every server-resolved mode whose registration admits the bench"),
				operator.NewField("jit", operator.FieldBool, false, "run the phone engine with LuaJIT JIT on (experiment: the count hook skips compiled traces; compare MATCH/MISMATCH against the interpreted run)").WithDefault(false),
			},
			Handler: commands.startHandler,
		}},
		Reads: []operator.Read{
			{
				Name: ReadClientBenchStatus,
				Help: "Per-mode and overall client/server timings, sequential rates, the ratio and the MATCH/MISMATCH comparison of one process-local run.",
				Fields: []operator.Field{
					operator.NewField("bench_id", operator.FieldString, true, "run id the start command returned"),
				},
				Handler: commands.statusHandler,
			},
			{
				Name: ReadClientBenchEvidence,
				Help: "The persisted replay evidence of a bench's mismatched jobs: prepared input, seed, server report and the phone's full report (null when an older phone never uploaded one).",
				Fields: []operator.Field{
					operator.NewField("bench_id", operator.FieldString, true, "run id the start command returned"),
					operator.NewField("job", operator.FieldInt, false, "one job index; omit for every stored evidence record of the bench"),
				},
				Handler: commands.evidenceHandler,
			},
		},
	}
}

// Handlers registers the start command.
func (commands ClientBenchCommands) Handlers() map[string]operator.Handler {
	return map[string]operator.Handler{CommandClientBenchStart: commands.startHandler}
}

// Reads registers the status read.
func (commands ClientBenchCommands) Reads() map[string]operator.ReadHandler {
	return map[string]operator.ReadHandler{
		ReadClientBenchStatus:   commands.statusHandler,
		ReadClientBenchEvidence: commands.evidenceHandler,
	}
}

type benchStartPayload struct {
	AccountID string   `json:"account_id"`
	PerMode   *int     `json:"per_mode"`
	Modes     []string `json:"modes"`
	JIT       *bool    `json:"jit"`
}

// startHandler decodes the request, resolves the target's live realtime session
// and records the run. The session probe is one bounded loopback call: it is the
// admission check the command's reply depends on, so it cannot move after the
// commit like an OTA side effect.
func (commands ClientBenchCommands) startHandler(ctx context.Context, _ tx.Scope, command operator.Command) (any, error) {
	request, err := decodeBenchStart(command.Payload)
	if err != nil {
		return nil, operator.Refuse(CodeBenchInvalid, err.Error(), nil)
	}
	started, err := commands.Service.Start(ctx, request)
	switch {
	case errors.Is(err, d.ErrBenchOffline):
		return nil, operator.Refuse(CodeBenchOffline, "the account has no live realtime session; log the idle client in and retry", map[string]string{"account_id": request.AccountID})
	case errors.Is(err, d.ErrBenchUnavailable):
		return nil, operator.Refuse(CodeBenchUnavailable, "the client bench has no reference resolver or realtime delivery channel configured", nil)
	case errors.Is(err, d.ErrBenchInvalidRequest):
		return nil, operator.Refuse(CodeBenchInvalid, err.Error(), nil)
	case err != nil:
		return nil, err
	}
	return started, nil
}

// statusHandler answers one run's status.
func (commands ClientBenchCommands) statusHandler(_ context.Context, values url.Values) (any, error) {
	benchID := values.Get("bench_id")
	if benchID == "" {
		return nil, operator.Refuse(CodeBenchInvalid, "bench_id is required", nil)
	}
	status, err := commands.Service.Status(benchID)
	switch {
	case errors.Is(err, d.ErrBenchUnknownRun):
		return nil, operator.Refuse(CodeBenchUnknown, "no process-local run has that bench_id; a restart or a newer run beyond the four-run store clears it", map[string]string{"bench_id": benchID})
	case err != nil:
		return nil, err
	}
	return status, nil
}

// evidenceHandler answers the persisted evidence of one bench, or of one job
// when a job index is named. Evidence outlives the process-local run store.
func (commands ClientBenchCommands) evidenceHandler(_ context.Context, values url.Values) (any, error) {
	if !commands.Service.Evidence.Configured() {
		return nil, operator.Refuse(CodeBenchUnavailable, "the client bench evidence store is not configured", nil)
	}
	benchID := values.Get("bench_id")
	if !d.ValidBenchID(benchID) {
		return nil, operator.Refuse(CodeBenchInvalid, "bench_id must be the 32-digit lowercase hex run id", nil)
	}
	jobText := values.Get("job")
	if jobText == "" {
		evidences, err := commands.Service.Evidence.List(benchID)
		if err != nil {
			return nil, err
		}
		return map[string]any{"bench_id": benchID, "evidence": evidences}, nil
	}
	index, err := strconv.Atoi(jobText)
	if err != nil || index < 0 || index >= d.BenchMaxJobs {
		return nil, operator.Refuse(CodeBenchInvalid, "job must be a job index between 0 and 255", nil)
	}
	evidence, err := commands.Service.Evidence.Read(benchID, index)
	switch {
	case errors.Is(err, os.ErrNotExist):
		return nil, operator.Refuse(CodeBenchUnknown, "no evidence is stored for that bench and job", map[string]string{"bench_id": benchID, "job": jobText})
	case err != nil:
		return nil, err
	}
	return evidence, nil
}

// decodeBenchStart accepts only the declared fields and applies the factory
// defaults: one sample per mode and JIT off, the only state the runner runs.
func decodeBenchStart(raw json.RawMessage) (BenchStartRequest, error) {
	var payload benchStartPayload
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&payload); err != nil {
		return BenchStartRequest{}, errors.New("the payload must be {account_id, per_mode, modes, jit}")
	}
	request := BenchStartRequest{AccountID: payload.AccountID, PerMode: 1, JIT: d.BenchJITOff}
	if payload.PerMode != nil {
		request.PerMode = *payload.PerMode
	}
	if payload.JIT != nil && *payload.JIT {
		request.JIT = d.BenchJITOn
	}
	modes, err := BenchModeSelection(payload.Modes)
	if err != nil {
		return BenchStartRequest{}, err
	}
	request.Modes = modes
	if !validAccountID(request.AccountID) {
		return BenchStartRequest{}, errors.New("account_id must be the canonical UUID string")
	}
	if request.PerMode < 1 || request.PerMode > d.BenchMaxPerMode {
		return BenchStartRequest{}, errors.New("per_mode must be between 1 and 32")
	}
	if len(request.Modes)*request.PerMode > d.BenchMaxJobs && len(request.Modes) > 0 {
		return BenchStartRequest{}, errors.New("the run exceeds 256 jobs; lower per_mode or name fewer modes")
	}
	return request, nil
}
