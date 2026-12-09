// Package combatresolver executes the pinned source battle engine for one frozen
// snapshot inside the isolated worker process. It has no database, network,
// filesystem, subprocess or wall-clock access: os.time is the frozen decision
// instant and math.random is the attempt entropy stream.
package combatresolver

import (
	"bytes"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math"
	"slices"
	"strconv"
	"strings"

	lua "github.com/yuin/gopher-lua"

	"gxb.local/backend/v2/internal/content/combatcorpus"
	"gxb.local/backend/v2/internal/domain/combat"
)

//go:embed bootstrap.lua
var bootstrapLua string

//go:embed driver.lua
var driverLua string

//go:embed prepare.lua
var prepareLua string

// Each transforms/<ID>.lua returns the function(fight, input) a battle context
// names; adding a mode adds a module and never edits the driver (I8-2C).
//
//go:embed transforms/*.lua
var transformFiles embed.FS

var transformsLua, transformIDs = transformRegistry()

// schema1Transforms are the driver's inline branches before I8-2C, frozen for
// schema 1 snapshots stored earlier; new modes name their transform in the context.
var schema1Transforms = map[int64]string{45: "REGION_ARENA_SEASON_AWARDS_V1", 65: "SUPER_ARENA_ROUND_V1"}

// transformRegistry compiles the embedded modules into one chunk defining
// combat_transforms, in file-name order.
func transformRegistry() (string, map[string]bool) {
	entries, err := transformFiles.ReadDir("transforms")
	if err != nil {
		panic(err)
	}
	var chunk strings.Builder
	ids := map[string]bool{}
	chunk.WriteString("combat_transforms = {}\n")
	for _, entry := range entries {
		id := strings.TrimSuffix(entry.Name(), ".lua")
		source, err := transformFiles.ReadFile("transforms/" + entry.Name())
		if err != nil {
			panic(err)
		}
		fmt.Fprintf(&chunk, "combat_transforms[%q] = (function()\n%s\nend)()\n", id, source)
		ids[id] = true
	}
	return chunk.String(), ids
}

// RegisteredTransformIDs is the embedded transform set the composition root
// passes to combat.FreezeModes, so domain mode validation checks a mode's
// transform against the same modules the resolver runs (EVENT_BATTLE_BRIDGE_V1
// B2/B6).
func RegisteredTransformIDs() map[string]bool {
	ids := make(map[string]bool, len(transformIDs))
	for id := range transformIDs {
		ids[id] = true
	}
	return ids
}

// SparseArrayLimit is the qualified VM profile for sparse numeric source IDs.
const SparseArrayLimit = 65536

// CollectionAttrTypes is the attr-type range of NormalHero.getWhiteAlbumForce's #albumAttr loop.
const CollectionAttrTypes = 49

// ErrDeterministic marks failures that rerunning identical inputs reproduces.
var ErrDeterministic = errors.New("combat resolver: deterministic failure")

type Result struct {
	Outcome        combat.Outcome
	Report         []byte
	EntropyDraws   uint64
	EntropyReseeds uint64
}

type machine struct {
	state        *lua.LState
	corpus       *combatcorpus.Corpus
	stream       *combat.Stream
	clientStream *combat.ClientStream
	osTime       int64
}

func deterministic(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrDeterministic, fmt.Sprintf(format, args...))
}

// Resolve runs one fight. Every returned error wraps ErrDeterministic; a crash,
// timeout or resource kill never returns and is classified by the launcher.
func Resolve(corpus *combatcorpus.Corpus, snapshot combat.Snapshot, root [32]byte) (Result, error) {
	m, err := newMachine(corpus, snapshot, root)
	if err != nil {
		return Result{}, err
	}
	defer m.state.Close()
	return m.resolve()
}

// PrepareInput rebuilds exactly the canonical transformed input resolve()
// hands the source engine, without running the battle: the same inputTable
// (transform id, frozen os_time and parameters) serialized through the same
// cjson seam and hashed with sha256. It is the server-side half of
// CLIENT_BATTLE_ROUTE_V3 ruling 7: the job pins the hash, the client runs the
// input, and a redeploy that changes the builder changes the hash instead of
// silently re-issuing a different fight.
func PrepareInput(snapshot combat.Snapshot) (combat.PreparedInput, error) {
	if err := snapshot.Validate(); err != nil {
		return combat.PreparedInput{}, deterministic("prepared input snapshot: %v", err)
	}
	transform, _, err := contextTransform(snapshot)
	if err != nil {
		return combat.PreparedInput{}, err
	}
	state := lua.NewState(lua.Options{SkipOpenLibs: true})
	defer state.Close()
	table, err := inputTable(state, snapshot)
	if err != nil {
		return combat.PreparedInput{}, err
	}
	value, err := toJSON(table, 0)
	if err != nil {
		return combat.PreparedInput{}, err
	}
	canonical, err := combat.CanonicalJSON(value)
	if err != nil {
		return combat.PreparedInput{}, deterministic("prepared input encoding: %v", err)
	}
	sum := sha256.Sum256(canonical)
	if transform == "" {
		transform = combat.NoBattleTransform
	}
	return combat.PreparedInput{TransformID: transform, Canonical: canonical, Hash: hex.EncodeToString(sum[:])}, nil
}

func (m *machine) resolve() (Result, error) {
	if err := m.run(driverLua, "combat driver"); err != nil {
		return Result{}, err
	}
	output, ok := m.state.GetGlobal("combat_output").(*lua.LTable)
	if !ok {
		return Result{}, deterministic("battle produced no output")
	}
	report, ok := output.RawGetString("report").(lua.LString)
	star, okStar := output.RawGetString("star").(lua.LNumber)
	frames, okFrames := output.RawGetString("frames").(lua.LNumber)
	if !ok || !okStar || !okFrames || len(report) == 0 {
		return Result{}, deterministic("battle output shape")
	}
	return Result{
		Outcome:        combat.Outcome{Star: int64(star), Frames: int64(frames), TimedOut: lua.LVAsBool(output.RawGetString("timed_out")), ReportError: lua.LVAsBool(output.RawGetString("report_error"))},
		Report:         []byte(report),
		EntropyDraws:   m.entropyDraws(),
		EntropyReseeds: m.entropyReseeds(),
	}, nil
}

// EvaluateActors returns each actor's VM battle totals (getBattleAttr for attr
// types 1..49) after setupBattleAttrInfo, for the 3B differential oracle.
func EvaluateActors(corpus *combatcorpus.Corpus, snapshot combat.Snapshot) ([]map[int]float64, error) {
	m, err := newMachine(corpus, snapshot, [32]byte{1})
	if err != nil {
		return nil, err
	}
	defer m.state.Close()
	if err = m.run(`combat_totals=combat_evaluate_actors()`, "combat totals"); err != nil {
		return nil, err
	}
	rows, ok := m.state.GetGlobal("combat_totals").(*lua.LTable)
	if !ok {
		return nil, deterministic("totals shape")
	}
	out := []map[int]float64{}
	for i := 1; i <= rows.Len(); i++ {
		row := map[int]float64{}
		rows.RawGetInt(i).(*lua.LTable).ForEach(func(k, v lua.LValue) { row[int(k.(lua.LNumber))] = float64(v.(lua.LNumber)) })
		out = append(out, row)
	}
	return out, nil
}

func (m *machine) run(code, name string) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = deterministic("%s panic: %v", name, r)
		}
	}()
	fn, err := m.state.Load(strings.NewReader(code), name)
	if err != nil {
		return deterministic("%s load: %v", name, err)
	}
	m.state.Push(fn)
	if err = m.state.PCall(0, 0, nil); err != nil {
		return deterministic("%s: %v", name, err)
	}
	return nil
}

func newMachine(corpus *combatcorpus.Corpus, snapshot combat.Snapshot, root [32]byte) (*machine, error) {
	m, err := prepare(corpus)
	if err != nil {
		return nil, err
	}
	if err = m.bind(snapshot, root); err != nil {
		m.state.Close()
		return nil, err
	}
	return m, nil
}

// prepare builds the attempt-independent VM, including the source tables the
// battle would otherwise construct on first use (I8-2B). It reads no attempt
// data: entropy, clock and combat_input fail closed until bind.
func prepare(corpus *combatcorpus.Corpus) (*machine, error) {
	lua.MaxArrayIndex = SparseArrayLimit
	state := lua.NewState(lua.Options{SkipOpenLibs: true})
	m := &machine{state: state, corpus: corpus}
	for _, lib := range []struct {
		name string
		open lua.LGFunction
	}{{lua.LoadLibName, lua.OpenPackage}, {lua.BaseLibName, lua.OpenBase}, {lua.TabLibName, lua.OpenTable}, {lua.StringLibName, lua.OpenString}, {lua.MathLibName, lua.OpenMath}, {lua.CoroutineLibName, lua.OpenCoroutine}} {
		state.Push(state.NewFunction(lib.open))
		state.Push(lua.LString(lib.name))
		state.Call(1, 0)
	}
	state.SetField(state.GetGlobal("table"), "sort", state.NewFunction(sortTable))
	if err := installLibm(state); err != nil {
		state.Close()
		return nil, err
	}
	pkg := state.GetGlobal("package").(*lua.LTable)
	loaders := state.GetField(pkg, "loaders").(*lua.LTable)
	for i := loaders.Len(); i >= 2; i-- {
		loaders.RawSetInt(i, lua.LNil)
	}
	preload := state.GetField(pkg, "preload").(*lua.LTable)
	for _, record := range corpus.Manifest().Modules {
		name := record.Name
		state.SetField(preload, name, state.NewFunction(func(l *lua.LState) int {
			source, _ := corpus.Module(name)
			fn, err := l.Load(strings.NewReader(strings.TrimPrefix(source, "\ufeff")), name)
			if err != nil {
				l.RaiseError("%s", err)
				return 0
			}
			l.Push(fn)
			l.Call(0, 1)
			return 1
		}))
	}
	parser := state.NewTable()
	state.SetField(parser, "parse", state.NewFunction(m.parseTable))
	parserModule := state.NewFunction(func(l *lua.LState) int { l.Push(parser); return 1 })
	state.SetField(preload, "lib.battle.app.common.tables.TableParser", parserModule)
	state.SetField(preload, "app.common.tables.TableParser", parserModule)
	m.installEntropy()
	state.SetGlobal("combat_json_encode", state.NewFunction(func(l *lua.LState) int {
		v, err := toJSON(l.CheckAny(1), 0)
		if err != nil {
			l.RaiseError("%s", err)
			return 0
		}
		raw, err := json.Marshal(v)
		if err != nil {
			l.RaiseError("%s", err)
			return 0
		}
		l.Push(lua.LString(raw))
		return 1
	}))
	input := state.NewTable()
	state.SetMetatable(input, unbound(state, "COMBAT_PREPARE_INPUT_UNBOUND"))
	state.SetGlobal("combat_input", input)
	for _, chunk := range []struct{ code, name string }{{bootstrapLua, "combat bootstrap"}, {transformsLua, "combat transforms"}, {prepareLua, "combat prepare"}} {
		if err := m.run(chunk.code, chunk.name); err != nil {
			state.Close()
			return nil, err
		}
	}
	return m, nil
}

// bind attaches the single attempt a machine ever resolves: its snapshot
// input, entropy stream and frozen decision instant.
func (m *machine) bind(snapshot combat.Snapshot, root [32]byte) error {
	if m.stream != nil {
		return deterministic("machine is already bound to an attempt")
	}
	if snapshot.CorpusID != m.corpus.ID() || snapshot.SourceArchiveSHA256 != m.corpus.SourceArchiveSHA256() || snapshot.Validate() != nil {
		return deterministic("snapshot does not match the embedded corpus")
	}
	// D23f: the stock server engine never walks to a next wave (its
	// FighterModel keeps no header view and updateWalk2Next has no caller), so a
	// multi-wave fight is client-run and attested, never resolved here.
	if len(snapshot.Battle.WavesB) > 1 {
		return deterministic("multi-wave battle is not server-resolvable")
	}
	input, err := inputTable(m.state, snapshot)
	if err != nil {
		return err
	}
	target := m.state.GetGlobal("combat_input").(*lua.LTable)
	m.state.SetMetatable(target, lua.LNil)
	input.ForEach(func(key, value lua.LValue) { target.RawSet(key, value) })
	switch snapshot.EntropyPolicy {
	case combat.EntropyPolicyVersion:
		m.stream = combat.NewStream(root)
	case combat.ClientEntropyPolicyVersion:
		m.clientStream = combat.NewClientStream(root)
	default:
		return deterministic("unknown entropy policy %q", snapshot.EntropyPolicy)
	}
	m.osTime = snapshot.OSTime()
	return nil
}

func unbound(l *lua.LState, reason string) *lua.LTable {
	guard := l.NewTable()
	l.SetField(guard, "__index", l.NewFunction(func(l *lua.LState) int {
		l.RaiseError("%s", reason)
		return 0
	}))
	return guard
}

func (m *machine) installEntropy() {
	state := m.state
	math := state.GetGlobal("math").(*lua.LTable)
	state.SetField(math, "random", state.NewFunction(m.random))
	state.SetField(math, "randomseed", state.NewFunction(m.randomseed))
	clock := state.NewTable()
	state.SetField(clock, "time", state.NewFunction(func(l *lua.LState) int {
		if !m.bound() {
			l.RaiseError("COMBAT_PREPARE_CLOCK_UNBOUND")
			return 0
		}
		if l.GetTop() != 0 {
			l.RaiseError("COMBAT_ADAPTER_OS_TIME_ARGUMENTS_UNSUPPORTED")
			return 0
		}
		l.Push(lua.LNumber(m.osTime))
		return 1
	}))
	// Virtual CPU clock: the only source use reseeds a fighter-local stream.
	state.SetField(clock, "clock", state.NewFunction(func(l *lua.LState) int {
		if !m.bound() {
			l.RaiseError("COMBAT_PREPARE_CLOCK_UNBOUND")
			return 0
		}
		l.Push(lua.LNumber(0))
		return 1
	}))
	state.SetGlobal("combat_os", clock)
}

func (m *machine) bound() bool { return m.stream != nil || m.clientStream != nil }

func (m *machine) entropyDraws() uint64 {
	if m.clientStream != nil {
		return m.clientStream.Draws
	}
	if m.stream != nil {
		return m.stream.Draws
	}
	return 0
}

func (m *machine) entropyReseeds() uint64 {
	if m.clientStream != nil {
		return m.clientStream.Reseeds
	}
	if m.stream != nil {
		return m.stream.Reseeds
	}
	return 0
}

// random is the stock math.random adapter. The legacy policy keeps its exact
// validation; the client policy differs only in its generator and its bounds.
func (m *machine) random(l *lua.LState) int {
	if !m.bound() {
		l.RaiseError("COMBAT_PREPARE_ENTROPY_UNBOUND")
		return 0
	}
	if m.clientStream != nil {
		return m.clientRandom(l)
	}
	var value int64
	var err error
	switch l.GetTop() {
	case 0:
		l.Push(lua.LNumber(m.stream.Float()))
		return 1
	case 1:
		value, err = m.stream.Between(1, float64(l.CheckNumber(1)))
	case 2:
		value, err = m.stream.Between(float64(l.CheckNumber(1)), float64(l.CheckNumber(2)))
	default:
		err = combat.ErrRandomRange
	}
	if err != nil {
		l.RaiseError("%s", err)
		return 0
	}
	l.Push(lua.LNumber(value))
	return 1
}

func (m *machine) clientRandom(l *lua.LState) int {
	var value int64
	var err error
	switch l.GetTop() {
	case 0:
		l.Push(lua.LNumber(m.clientStream.Float()))
		return 1
	case 1:
		value, err = m.clientStream.Random(float64(l.CheckNumber(1)))
	case 2:
		value, err = m.clientStream.Range(float64(l.CheckNumber(1)), float64(l.CheckNumber(2)))
	default:
		err = combat.ErrStreamArgument
	}
	if err != nil {
		l.RaiseError("%s", err)
		return 0
	}
	l.Push(lua.LNumber(value))
	return 1
}

func (m *machine) randomseed(l *lua.LState) int {
	if !m.bound() {
		l.RaiseError("COMBAT_PREPARE_ENTROPY_UNBOUND")
		return 0
	}
	if m.clientStream != nil {
		if err := m.clientStream.Reseed(float64(l.CheckNumber(1))); err != nil {
			l.RaiseError("%s", err)
		}
		return 0
	}
	if err := m.stream.Reseed(float64(l.CheckNumber(1))); err != nil {
		l.RaiseError("%s", err)
	}
	return 0
}

// sortTable is the Lua 5.1 / LuaJIT auxsort, so equal elements end in the
// order the source engine gives them; GopherLua's own sort differs on ties.
func sortTable(l *lua.LState) int {
	t := l.CheckTable(1)
	comparator := l.OptFunction(2, nil)
	less := func(a, b lua.LValue) bool {
		if comparator == nil {
			return l.LessThan(a, b)
		}
		l.CallByParam(lua.P{Fn: comparator, NRet: 1}, a, b)
		result := l.Get(-1)
		l.Pop(1)
		return lua.LVAsBool(result)
	}
	auxsort(l, t, less, 1, t.Len())
	return 0
}

func auxsort(l *lua.LState, t *lua.LTable, less func(a, b lua.LValue) bool, low, up int) {
	swap := func(i, j int) {
		a, b := t.RawGetInt(i), t.RawGetInt(j)
		t.RawSetInt(i, b)
		t.RawSetInt(j, a)
	}
	for low < up {
		if less(t.RawGetInt(up), t.RawGetInt(low)) {
			swap(low, up)
		}
		if up-low == 1 {
			return
		}
		i := (low + up) / 2
		if less(t.RawGetInt(i), t.RawGetInt(low)) {
			swap(i, low)
		} else if less(t.RawGetInt(up), t.RawGetInt(i)) {
			swap(i, up)
		}
		if up-low == 2 {
			return
		}
		pivot := t.RawGetInt(i)
		swap(i, up-1)
		i, j := low, up-1
		for {
			for i++; less(t.RawGetInt(i), pivot); i++ {
				if i > up {
					l.RaiseError("invalid order function for sorting")
				}
			}
			for j--; less(pivot, t.RawGetInt(j)); j-- {
				if j < low {
					l.RaiseError("invalid order function for sorting")
				}
			}
			if j < i {
				break
			}
			swap(i, j)
		}
		swap(up-1, i)
		if i-low < up-i {
			j, i, low = low, i-1, i+1
		} else {
			j, i, up = i+1, up, i-1
		}
		auxsort(l, t, less, j, i)
	}
}

// parseTable is the server TableParser seam: INDEXED rows go to the callback
// with their keys in ascending row-ID order, NAMED rows alone in source order.
// Go map keys enter Lua tables sorted so pairs order is pinned (I8-2A F21).
func (m *machine) parseTable(l *lua.LState) int {
	name := strings.TrimSuffix(l.CheckString(1), ".lua")
	callback := l.CheckFunction(2)
	table, err := m.corpus.Table(name)
	if err != nil {
		l.RaiseError("%s", err)
		return 0
	}
	var keys lua.LValue = lua.LNil
	if table.Kind == "INDEXED" {
		k := l.NewTable()
		for _, field := range slices.Sorted(maps.Keys(table.Keys)) {
			k.RawSetString(field, lua.LNumber(table.Keys[field]))
		}
		keys = k
	}
	for _, raw := range table.Rows {
		row, err := decodeRow(l, table.Kind, raw)
		if err != nil {
			l.RaiseError("table %s: %s", name, err)
			return 0
		}
		l.Push(callback)
		l.Push(row)
		args := 1
		if table.Kind == "INDEXED" {
			l.Push(keys)
			args = 2
		}
		l.Call(args, 0)
	}
	return 0
}

func decodeRow(l *lua.LState, kind string, raw json.RawMessage) (*lua.LTable, error) {
	t := l.NewTable()
	if kind == "INDEXED" {
		var values []string
		if err := json.Unmarshal(raw, &values); err != nil {
			return nil, err
		}
		for i, v := range values {
			t.RawSetInt(i+1, lua.LString(v))
		}
		return t, nil
	}
	var fields map[string]string
	if err := json.Unmarshal(raw, &fields); err != nil {
		return nil, err
	}
	for _, k := range slices.Sorted(maps.Keys(fields)) {
		t.RawSetString(k, lua.LString(fields[k]))
	}
	return t, nil
}

func fromJSON(l *lua.LState, raw json.RawMessage) (lua.LValue, error) {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	var v any
	if err := decoder.Decode(&v); err != nil {
		return nil, err
	}
	return luaValue(l, v)
}

func luaValue(l *lua.LState, v any) (lua.LValue, error) {
	switch x := v.(type) {
	case nil:
		return lua.LNil, nil
	case bool:
		return lua.LBool(x), nil
	case string:
		return lua.LString(x), nil
	case json.Number:
		f, err := strconv.ParseFloat(string(x), 64)
		return lua.LNumber(f), err
	case []any:
		t := l.NewTable()
		for i, item := range x {
			value, err := luaValue(l, item)
			if err != nil {
				return nil, err
			}
			t.RawSetInt(i+1, value)
		}
		return t, nil
	case map[string]any:
		t := l.NewTable()
		for _, k := range slices.Sorted(maps.Keys(x)) {
			value, err := luaValue(l, x[k])
			if err != nil {
				return nil, err
			}
			t.RawSetString(k, value)
		}
		return t, nil
	}
	return nil, deterministic("unsupported params value %T", v)
}

// actorList binds each actor's transform parameters; a schema 1 actor's are its
// params, where the pre-I8-2C driver read them.
func actorList(l *lua.LState, actors []combat.Actor, legacy bool) (*lua.LTable, error) {
	list := l.NewTable()
	for _, a := range actors {
		params, err := fromJSON(l, a.Params)
		if err != nil {
			return nil, deterministic("actor params: %v", err)
		}
		transform, err := parameters(l, a.Transform)
		if err != nil {
			return nil, deterministic("actor transform: %v", err)
		}
		if legacy {
			transform = params
		}
		row := l.NewTable()
		row.RawSetString("kind", lua.LString(a.Kind))
		row.RawSetString("player", lua.LNumber(a.Player))
		row.RawSetString("params", params)
		row.RawSetString("table_shaped", lua.LBool(combat.TableShaped(a.Params)))
		row.RawSetString("transform", transform)
		list.Append(row)
	}
	return list, nil
}

func parameters(l *lua.LState, raw json.RawMessage) (lua.LValue, error) {
	if len(raw) == 0 {
		return l.NewTable(), nil
	}
	return fromJSON(l, raw)
}

// contextTransform names the registered transform a snapshot applies, if any.
func contextTransform(s combat.Snapshot) (string, json.RawMessage, error) {
	if s.Schema == combat.LegacySnapshotSchema {
		return schema1Transforms[s.Battle.CampaignType], nil, nil
	}
	if s.Battle.Context == nil {
		return "", nil, nil
	}
	if !transformIDs[s.Battle.Context.Transform] {
		return "", nil, deterministic("unregistered battle transform %q", s.Battle.Context.Transform)
	}
	return s.Battle.Context.Transform, s.Battle.Context.Parameters, nil
}

func inputTable(l *lua.LState, s combat.Snapshot) (*lua.LTable, error) {
	in := l.NewTable()
	in.RawSetString("os_time", lua.LNumber(s.OSTime()))
	in.RawSetString("campaign_type", lua.LNumber(s.Battle.CampaignType))
	in.RawSetString("battle_id", lua.LNumber(s.Battle.BattleID))
	transform, transformParameters, err := contextTransform(s)
	if err != nil {
		return nil, err
	}
	if transform != "" {
		in.RawSetString("transform", lua.LString(transform))
	}
	battleParameters, err := parameters(l, transformParameters)
	if err != nil {
		return nil, deterministic("battle transform parameters: %v", err)
	}
	in.RawSetString("parameters", battleParameters)
	legacy := s.Schema == combat.LegacySnapshotSchema
	scenePlayer := int64(0)
	for _, a := range s.Battle.TeamA {
		if a.Player > 0 {
			scenePlayer = a.Player
			break
		}
	}
	in.RawSetString("scene_player", lua.LNumber(scenePlayer))
	for _, side := range []struct {
		name   string
		actors []combat.Actor
	}{{"team_a", s.Battle.TeamA}, {"pets_a", s.Battle.PetsA}, {"pets_b", s.Battle.PetsB}} {
		list, err := actorList(l, side.actors, legacy)
		if err != nil {
			return nil, err
		}
		in.RawSetString(side.name, list)
	}
	waves := l.NewTable()
	for _, wave := range s.Battle.WavesB {
		list, err := actorList(l, wave, legacy)
		if err != nil {
			return nil, err
		}
		waves.Append(list)
	}
	in.RawSetString("waves_b", waves)
	players := l.NewTable()
	for _, p := range s.Players {
		album := l.NewTable()
		for attr := 1; attr <= CollectionAttrTypes; attr++ {
			album.RawSetInt(attr, lua.LNumber(0))
		}
		for _, k := range slices.Sorted(maps.Keys(p.CollectionHundredths)) {
			v := p.CollectionHundredths[k]
			attr, err := strconv.Atoi(k)
			if err != nil || attr < 1 || attr > CollectionAttrTypes {
				return nil, deterministic("collection attr type %q", k)
			}
			album.RawSetInt(attr, lua.LNumber(float64(v)/100))
		}
		books := l.NewTable()
		for _, k := range slices.Sorted(maps.Keys(p.ExclusiveBooks)) {
			v := p.ExclusiveBooks[k]
			id, err := strconv.ParseInt(k, 10, 64)
			if err != nil {
				return nil, deterministic("exclusive book %q", k)
			}
			// String keys: gopher-lua fills its array part up to an integer key, so a
			// book id in the millions cost seconds and hundreds of MB per battle.
			books.RawSetString(strconv.FormatInt(id, 10), lua.LNumber(v))
		}
		row := l.NewTable()
		row.RawSetString("album", album)
		row.RawSetString("books", books)
		players.RawSetInt(int(p.Player), row)
	}
	in.RawSetString("players", players)
	return in, nil
}

// toJSON is the cjson.encode seam: sequences become arrays, other tables
// objects with stringified keys; non-finite numbers and functions are refused.
func toJSON(v lua.LValue, depth int) (any, error) {
	if depth > 64 {
		return nil, deterministic("report nesting too deep")
	}
	switch x := v.(type) {
	case *lua.LNilType:
		return nil, nil
	case lua.LBool:
		return bool(x), nil
	case lua.LString:
		return string(x), nil
	case lua.LNumber:
		f := float64(x)
		if math.IsNaN(f) || math.IsInf(f, 0) {
			return nil, deterministic("non-finite report number")
		}
		return f, nil
	case *lua.LTable:
		count, maxIndex, sequence := 0, 0, true
		x.ForEach(func(k, _ lua.LValue) {
			count++
			n, ok := k.(lua.LNumber)
			if !ok || n < 1 || float64(n) != math.Trunc(float64(n)) {
				sequence = false
				return
			}
			if int(n) > maxIndex {
				maxIndex = int(n)
			}
		})
		if sequence && count > 0 && maxIndex == count {
			out := make([]any, count)
			for i := 1; i <= count; i++ {
				item, err := toJSON(x.RawGetInt(i), depth+1)
				if err != nil {
					return nil, err
				}
				out[i-1] = item
			}
			return out, nil
		}
		out := map[string]any{}
		var failure error
		x.ForEach(func(k, item lua.LValue) {
			if failure != nil {
				return
			}
			key := k.String()
			if _, duplicate := out[key]; duplicate {
				failure = deterministic("report key collision %q", key)
				return
			}
			value, err := toJSON(item, depth+1)
			if err != nil {
				failure = err
				return
			}
			out[key] = value
		})
		return out, failure
	}
	return nil, deterministic("report value type %s", v.Type())
}
