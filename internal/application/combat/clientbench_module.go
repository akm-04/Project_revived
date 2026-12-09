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

// Commands and reads of the client bench (CLIENT_BENCH_V2, owner requirement
// 2026-12-08). The command is ClassLive: the bench measures a live client, and
// it is a root-only operator surface.
const (
	CommandClientBenchStart   = "combat.client_bench.start"
	CommandClientBenchCleanup = "combat.client_bench.cleanup"
	CommandClientBenchDelete  = "combat.client_bench.delete"
	ReadClientBenchStatus     = "combat.client_bench.status"
	ReadClientBenchHistory    = "combat.client_bench.history"
	ReadClientBenchEvidence   = "combat.client_bench.evidence"
)

// Stable refusal codes of the harness surface.
const (
	CodeBenchInvalid     = "CLIENT_BENCH_INVALID"
	CodeBenchOffline     = "CLIENT_BENCH_OFFLINE"
	CodeBenchUnavailable = "CLIENT_BENCH_UNAVAILABLE"
	CodeBenchUnknown     = "CLIENT_BENCH_UNKNOWN"
	// CodeBenchSuperseded refuses the old phase-timing start shape.
	CodeBenchSuperseded = "CLIENT_BENCH_SUPERSEDED"
	// CodeBenchRunning refuses to delete a run that is not yet DONE, TIMED_OUT or READY.
	CodeBenchRunning = "CLIENT_BENCH_RUNNING"
)

// ClientBenchCommands groups the harness command and reads for the CLI and GUI.
type ClientBenchCommands struct {
	Service ClientBenchService
}

// Module is the combat harness module. Its command and reads share one
// process-local run store with the MID 9901 upload dispatcher.
func (commands ClientBenchCommands) Module() operator.Module {
	return operator.Module{
		ID:         "combat",
		Title:      "Client battle bench",
		Role:       operator.RoleRoot,
		LogChannel: "combat",
		Screen:     operator.Screen{Tab: "Combat", Columns: []string{"bench_id", "mode", "done", "matches", "diverged"}},
		Commands: []operator.CommandSpec{{
			Name:  CommandClientBenchStart,
			Class: operator.ClassLive,
			Help:  "Bench one idle player: run N real client battle jobs through the phone's shipped runner and the stock MID 9901 delivery path, compare every result with the server and keep the last 20 runs.",
			Fields: []operator.Field{
				operator.NewField("player_id", operator.FieldInt, false, "player the shared picker returned; use with server_id"),
				operator.NewField("server_id", operator.FieldInt, false, "the player's logical server; use with player_id"),
				operator.NewField("account_id", operator.FieldString, false, "account UUID, the alternative to a player selection"),
				operator.NewField("player_name", operator.FieldString, false, "display name the picker returned, shown in the history"),
				operator.NewField("battles", operator.FieldInt, false, "battles to run, 1..100 (default 20)").Bounded(1, d.BenchMaxBattles).WithDefault(d.BenchDefaultBattles),
				operator.NewField("modes", operator.FieldArray, false, "mode keys to cycle; default is every server-resolved mode whose registration admits the bench"),
				operator.NewField("faults", operator.FieldObject, false, "harness faults: {drop_reply_every, partial_ack_every, retryable_error_every}"),
				operator.NewField("jit", operator.FieldBool, false, "run the phone engine with LuaJIT JIT on (experiment: compare MATCH/DIVERGED against the interpreted run)").WithDefault(false),
			},
			Handler: commands.startHandler,
		}, {
			Name:  CommandClientBenchCleanup,
			Class: operator.ClassLive,
			Help:  "Drop a finished bench's process-local jobs so its synthetic attempt ids stop answering MID 9901.",
			Fields: []operator.Field{
				operator.NewField("bench_id", operator.FieldString, true, "run id the start command returned"),
			},
			Handler: commands.cleanupHandler,
		}, {
			Name:  CommandClientBenchDelete,
			Class: operator.ClassLive,
			Help:  "Delete one bench run and its stored job rows from the bench history. Only DONE, TIMED_OUT and READY runs can be deleted; no player data, settlement or route revision is touched.",
			Fields: []operator.Field{
				operator.NewField("bench_id", operator.FieldString, true, "run id to delete from the bench history"),
			},
			Handler: commands.deleteHandler,
		}},
		Reads: []operator.Read{
			{
				Name:    ReadClientBenchStatus,
				Help:    "Per-mode and overall engine timings, the MATCH/DIVERGED comparison, delivery measurements and the persisted evidence of one run (live or from history).",
				Fields:  []operator.Field{operator.NewField("bench_id", operator.FieldString, true, "run id the start command returned")},
				Handler: commands.statusHandler,
			},
			{
				Name:    ReadClientBenchHistory,
				Help:    "The last 20 finished benches, newest first: player, battle count, engine ABI, total time, mean engine ms, results per second and MATCH/DIVERGED counts.",
				Fields:  []operator.Field{},
				Handler: commands.historyHandler,
			},
			{
				Name: ReadClientBenchEvidence,
				Help: "The persisted replay evidence of a bench's diverged jobs: prepared input, seed, server report and the phone's report.",
				Fields: []operator.Field{
					operator.NewField("bench_id", operator.FieldString, true, "run id the start command returned"),
					operator.NewField("job", operator.FieldInt, false, "one job index; omit for every stored evidence record of the bench"),
				},
				Handler: commands.evidenceHandler,
			},
		},
	}
}

// Handlers registers the start and cleanup commands.
func (commands ClientBenchCommands) Handlers() map[string]operator.Handler {
	return map[string]operator.Handler{
		CommandClientBenchStart:   commands.startHandler,
		CommandClientBenchCleanup: commands.cleanupHandler,
		CommandClientBenchDelete:  commands.deleteHandler,
	}
}

// Reads registers the status, history and evidence reads.
func (commands ClientBenchCommands) Reads() map[string]operator.ReadHandler {
	return map[string]operator.ReadHandler{
		ReadClientBenchStatus:   commands.statusHandler,
		ReadClientBenchHistory:  commands.historyHandler,
		ReadClientBenchEvidence: commands.evidenceHandler,
	}
}

type benchStartPayload struct {
	AccountID  string         `json:"account_id"`
	PlayerID   *int64         `json:"player_id"`
	ServerID   *int64         `json:"server_id"`
	PlayerName string         `json:"player_name"`
	Battles    *int           `json:"battles"`
	Modes      []string       `json:"modes"`
	JIT        *bool          `json:"jit"`
	Faults     *d.BenchFaults `json:"faults"`
	// PerMode is only decoded so the old shape can be refused by name.
	PerMode *int `json:"per_mode"`
}

// startHandler decodes the request, resolves the target's live realtime session
// and records the run. The session probe is one bounded loopback call: it is the
// admission check the command's reply depends on, so it cannot move after the
// commit like an OTA side effect.
func (commands ClientBenchCommands) startHandler(ctx context.Context, _ tx.Scope, command operator.Command) (any, error) {
	request, err := decodeBenchStart(command.Payload)
	switch {
	case errors.Is(err, d.ErrBenchSuperseded):
		return nil, operator.Refuse(CodeBenchSuperseded, "the old client bench is superseded; pick a player and a battle count with the new bench", nil)
	case err != nil:
		return nil, operator.Refuse(CodeBenchInvalid, err.Error(), nil)
	}
	started, err := commands.Service.Start(ctx, request)
	switch {
	case errors.Is(err, d.ErrBenchOffline):
		return nil, operator.Refuse(CodeBenchOffline, "the player has no live realtime session; log the idle client in and retry", map[string]string{"player_id": strconv.FormatInt(request.PlayerID, 10)})
	case errors.Is(err, d.ErrBenchUnavailable):
		return nil, operator.Refuse(CodeBenchUnavailable, "the client bench has no reference resolver or realtime delivery channel configured", nil)
	case errors.Is(err, d.ErrBenchInvalidRequest):
		return nil, operator.Refuse(CodeBenchInvalid, err.Error(), nil)
	case err != nil:
		return nil, err
	}
	return started, nil
}

// cleanupHandler drops a run's process-local jobs. The run and its measurements
// stay readable; only the attempt-id index goes, so a later upload for those
// ids can no longer be acknowledged from the bench.
func (commands ClientBenchCommands) cleanupHandler(_ context.Context, _ tx.Scope, command operator.Command) (any, error) {
	var payload struct {
		BenchID string `json:"bench_id"`
	}
	decoder := json.NewDecoder(bytes.NewReader(command.Payload))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&payload); err != nil || !d.ValidBenchID(payload.BenchID) {
		return nil, operator.Refuse(CodeBenchInvalid, "the payload must be {bench_id}", nil)
	}
	if !commands.Service.Runs.CleanupDelivery(payload.BenchID) {
		return nil, operator.Refuse(CodeBenchUnknown, "no bench has that bench_id", map[string]string{"bench_id": payload.BenchID})
	}
	return map[string]any{"bench_id": payload.BenchID, "cleaned": true}, nil
}

// deleteHandler removes one persisted bench run and its job rows. The service
// checks the run's state before touching the history store, so a run that is
// still running keeps every row. The operator command bus writes the audit row.
func (commands ClientBenchCommands) deleteHandler(_ context.Context, _ tx.Scope, command operator.Command) (any, error) {
	var payload struct {
		BenchID string `json:"bench_id"`
	}
	decoder := json.NewDecoder(bytes.NewReader(command.Payload))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&payload); err != nil || !d.ValidBenchID(payload.BenchID) {
		return nil, operator.Refuse(CodeBenchInvalid, "the payload must be {bench_id}", nil)
	}
	err := commands.Service.Delete(payload.BenchID)
	switch {
	case errors.Is(err, d.ErrBenchUnknownRun):
		return nil, operator.Refuse(CodeBenchUnknown, "no bench has that bench_id", map[string]string{"bench_id": payload.BenchID})
	case errors.Is(err, errBenchStillRunning):
		return nil, operator.Refuse(CodeBenchRunning, "only DONE, TIMED_OUT or READY bench runs can be deleted", map[string]string{"bench_id": payload.BenchID})
	case errors.Is(err, errBenchHistoryUnavailable):
		return nil, operator.Refuse(CodeBenchUnavailable, "the client bench history store is not configured", nil)
	case err != nil:
		return nil, err
	}
	return map[string]any{"bench_id": payload.BenchID, "deleted": true}, nil
}

// statusHandler answers one run's status, live or from persisted history.
func (commands ClientBenchCommands) statusHandler(_ context.Context, values url.Values) (any, error) {
	benchID := values.Get("bench_id")
	if benchID == "" {
		return nil, operator.Refuse(CodeBenchInvalid, "bench_id is required", nil)
	}
	status, err := commands.Service.Status(benchID)
	switch {
	case errors.Is(err, d.ErrBenchUnknownRun):
		return nil, operator.Refuse(CodeBenchUnknown, "no run has that bench_id", map[string]string{"bench_id": benchID})
	case err != nil:
		return nil, err
	}
	return status, nil
}

// historyHandler lists the persisted runs newest first.
func (commands ClientBenchCommands) historyHandler(_ context.Context, _ url.Values) (any, error) {
	runs, err := commands.Service.History()
	if err != nil {
		return nil, err
	}
	return map[string]any{"runs": runs}, nil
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

// decodeBenchStart accepts only the declared fields. The absence of battles (or
// the presence of per_mode) is the old phase-timing shape, refused as
// superseded instead of being silently reinterpreted.
func decodeBenchStart(raw json.RawMessage) (BenchStartRequest, error) {
	var payload benchStartPayload
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&payload); err != nil {
		return BenchStartRequest{}, errors.New("the payload must be {player_id, server_id, battles, modes, faults, jit}")
	}
	if payload.PerMode != nil {
		return BenchStartRequest{}, d.ErrBenchSuperseded
	}
	if payload.Battles == nil {
		return BenchStartRequest{}, d.ErrBenchSuperseded
	}
	request := BenchStartRequest{AccountID: payload.AccountID, PlayerName: payload.PlayerName, Battles: *payload.Battles, JIT: d.BenchJITOff}
	if payload.PlayerID != nil {
		request.PlayerID = *payload.PlayerID
	}
	if payload.ServerID != nil {
		request.ServerID = *payload.ServerID
	}
	if payload.Faults != nil {
		request.Faults = *payload.Faults
	}
	if payload.JIT != nil && *payload.JIT {
		request.JIT = d.BenchJITOn
	}
	if request.Battles < 1 || request.Battles > d.BenchMaxBattles {
		return BenchStartRequest{}, errors.New("battles must be between 1 and 100")
	}
	if request.AccountID != "" {
		if !validAccountID(request.AccountID) {
			return BenchStartRequest{}, errors.New("account_id must be the account UUID")
		}
	} else if request.PlayerID <= 0 || request.ServerID <= 0 {
		return BenchStartRequest{}, errors.New("pick a player, or name account_id")
	}
	if len(request.PlayerName) > 128 {
		return BenchStartRequest{}, errors.New("player_name is too long")
	}
	modes, err := BenchModeSelection(payload.Modes)
	if err != nil {
		return BenchStartRequest{}, err
	}
	request.Modes = modes
	if request.Faults.Validate() != nil {
		return BenchStartRequest{}, errors.New("faults must name a positive period no larger than 256")
	}
	return request, nil
}
