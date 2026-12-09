package combatresolver

import (
	"encoding/json"
	"strconv"

	lua "github.com/yuin/gopher-lua"

	"gxb.local/backend/v2/internal/content/combatcorpus"
	"gxb.local/backend/v2/internal/domain/combat"
)

// PreparedRunner reuses one warmed VM for sequential harness references. The
// corpus tables and the prepared modules are attempt-independent (prepare), so
// one instance serves a whole bench run; every job still rebinds the input,
// the frozen instant and the seed exactly as bind does for an attempt. The
// stock client runs many battles in one VM, so the driver is re-runnable by
// design; the harness's MATCH check is the guard that a rebound job is clean.
type PreparedRunner struct {
	machine *machine
}

// NewPreparedRunner warms a VM for one corpus. The preparation cost (the 22 MB
// table decode) is paid once per run, outside any measured job.
func NewPreparedRunner(corpus *combatcorpus.Corpus) (*PreparedRunner, error) {
	if corpus == nil {
		return nil, deterministic("prepared runner needs a corpus")
	}
	m, err := prepare(corpus)
	if err != nil {
		return nil, err
	}
	return &PreparedRunner{machine: m}, nil
}

// Resolve runs one prepared job and returns the engine result. Nothing here
// touches an attempt or a clock.
func (r *PreparedRunner) Resolve(prepared json.RawMessage, seed [6]uint32) (Result, error) {
	return r.ResolveObserved(prepared, seed, nil)
}

// ResolveObserved runs one prepared job and brackets the engine run with the
// caller's observation hook. observe is invoked after the prepared input is
// bound and immediately before the engine runs; the function it returns runs
// once after the engine returns, including on error. A nil hook is safe and
// measures nothing.
func (r *PreparedRunner) ResolveObserved(prepared json.RawMessage, seed [6]uint32, observe func() func()) (Result, error) {
	if r == nil || r.machine == nil {
		return Result{}, deterministic("prepared runner is closed")
	}
	return r.machine.bindPrepared(prepared, seed, observe)
}

// Close drops the VM and everything it loaded.
func (r *PreparedRunner) Close() {
	if r == nil || r.machine == nil {
		return
	}
	r.machine.state.Close()
	r.machine = nil
}

// ResolvePrepared runs one fight from the exact canonical prepared input a
// client battle job carries and the MRG32K3A_CLIENT_V1 seed frozen beside it
// (CLIENT_BATTLE_ROUTE_V3 ruling 7). Resolve stays the only attempt path; this
// entry point is the harness's single-shot reference runner.
func ResolvePrepared(corpus *combatcorpus.Corpus, prepared json.RawMessage, seed [6]uint32) (Result, error) {
	runner, err := NewPreparedRunner(corpus)
	if err != nil {
		return Result{}, err
	}
	defer runner.Close()
	return runner.Resolve(prepared, seed)
}

// bindPrepared replaces the machine's input, instant and stream with one job's
// and runs the driver. It is bind for a prepared input: no snapshot, no root.
func (m *machine) bindPrepared(prepared json.RawMessage, seed [6]uint32, observe func() func()) (Result, error) {
	if len(prepared) == 0 {
		return Result{}, deterministic("prepared input is empty")
	}
	value, err := fromJSON(m.state, prepared)
	if err != nil {
		return Result{}, deterministic("prepared input decode: %v", err)
	}
	input, ok := value.(*lua.LTable)
	if !ok {
		return Result{}, deterministic("prepared input is not an object")
	}
	osTime, ok := preparedOSTime(input.RawGetString("os_time"))
	if !ok {
		return Result{}, deterministic("prepared input os_time")
	}
	if err := normalizePreparedPlayers(m.state, input); err != nil {
		return Result{}, err
	}
	target := m.state.GetGlobal("combat_input").(*lua.LTable)
	m.state.SetMetatable(target, lua.LNil)
	// One warmed runner keeps one captured input table across jobs. A member a
	// previous job carried (a battle transform) must not survive into this one,
	// so the table is emptied first; its identity stays because the prepared
	// modules close over it.
	clearTable(target)
	input.ForEach(func(key, value lua.LValue) { target.RawSet(key, value) })
	m.clientStream = combat.NewClientStreamFromSeed(seed)
	m.stream = nil
	m.osTime = osTime
	// The binding above and the corpus warm-up stay outside the caller's
	// observation window, which brackets the engine run alone.
	var complete func()
	if observe != nil {
		complete = observe()
	}
	result, err := m.resolve()
	if complete != nil {
		complete()
	}
	if err != nil {
		return Result{}, err
	}
	return result, nil
}

// clearTable drops every member of a table while keeping its identity. The
// keys are collected first: setting a member to nil during ForEach would skip
// entries of the same table.
func clearTable(table *lua.LTable) {
	keys := make([]lua.LValue, 0, table.MaxN())
	table.ForEach(func(key, _ lua.LValue) { keys = append(keys, key) })
	for _, key := range keys {
		table.RawSet(key, lua.LNil)
	}
}

// normalizePreparedPlayers restores the numeric keys inputTable builds: the
// canonical JSON carries players and their exclusive books as objects with
// string keys, while the source adapters index them by number. It is the
// server half of the client bootstrap's tonumber pass (app/gxb/battle/bootstrap.lua).
func normalizePreparedPlayers(state *lua.LState, input *lua.LTable) error {
	players, ok := input.RawGetString("players").(*lua.LTable)
	if !ok {
		return nil
	}
	numbered, err := numericKeys(state, players, "player")
	if err != nil {
		return err
	}
	var bookErr error
	numbered.ForEach(func(_, value lua.LValue) {
		row, isTable := value.(*lua.LTable)
		if !isTable || bookErr != nil {
			return
		}
		books, hasBooks := row.RawGetString("books").(*lua.LTable)
		if !hasBooks {
			return
		}
		var renumbered *lua.LTable
		renumbered, bookErr = numericKeys(state, books, "exclusive book")
		row.RawSetString("books", renumbered)
	})
	if bookErr != nil {
		return bookErr
	}
	input.RawSetString("players", numbered)
	return nil
}

func numericKeys(state *lua.LState, table *lua.LTable, what string) (*lua.LTable, error) {
	out := state.NewTable()
	var failure error
	table.ForEach(func(key, value lua.LValue) {
		number, ok := key.(lua.LNumber)
		if !ok {
			parsed, err := strconv.ParseFloat(key.String(), 64)
			if err != nil {
				failure = deterministic("prepared input %s key %q", what, key.String())
				return
			}
			number = lua.LNumber(parsed)
		}
		out.RawSet(number, value)
	})
	return out, failure
}

// preparedOSTime reads the frozen decision instant the prepared input pins;
// the same instant the server path freezes, never the wall clock.
func preparedOSTime(value lua.LValue) (int64, bool) {
	number, ok := value.(lua.LNumber)
	if !ok {
		return 0, false
	}
	exact := int64(number)
	if float64(exact) != float64(number) {
		return 0, false
	}
	return exact, true
}
