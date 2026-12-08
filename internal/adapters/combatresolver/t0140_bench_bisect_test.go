package combatresolver

import (
	"encoding/json"
	"fmt"
	"os"
	"strconv"
	"strings"
	"testing"

	lua "github.com/yuin/gopher-lua"

	"gxb.local/backend/v2/internal/content/combatcorpus"
	"gxb.local/backend/v2/internal/domain/combat"
)

// T0140 bisect: when the PC device path reproduces the phone but not the
// server reference, both engines run the same instrumented driver (the shipped
// driver plus a per-frame state record and a math.random draw log). The trace
// rides on the report as an extra key so both engines return it the same way.
const t0140TraceMarker = `,"t0140_trace":`

const t0140TracePrelude = `
local t0140Draws = {}
local t0140Frames = {}
local t0140DrawCount = 0
local t0140MathRandom = math.random
local function t0140Count()
	local count = ngx.ctx.battle and ngx.ctx.battle.count
	if type(count) ~= "number" then
		return 0
	end
	return count
end
math.random = function(...)
	local argumentCount = select("#", ...)
	local result = t0140MathRandom(...)
	t0140DrawCount = t0140DrawCount + 1
	local entry = string.format("%.17g", t0140Count()) .. "@" .. string.format("%.17g", result)
	if argumentCount > 0 then
		entry = entry .. ":" .. string.format("%.17g", (select(1, ...)))
	end
	if argumentCount > 1 then
		entry = entry .. ":" .. string.format("%.17g", (select(2, ...)))
	end
	t0140Draws[#t0140Draws + 1] = entry
	return result
end
local t0140Events = {}
local function t0140Number(value)
	return string.format("%.17g", value)
end
local function t0140Tag(fighter)
	for index, candidate in ipairs(ngx.ctx.battle.teamA) do
		if candidate == fighter then
			return "A" .. index
		end
	end
	for index, candidate in ipairs(ngx.ctx.battle.teamB) do
		if candidate == fighter then
			return "B" .. index
		end
	end
	return "?"
end
local function t0140Event(unit, beforeDraws, shanbi, baoji, harm, cure, xixue, mp)
	t0140Events[#t0140Events + 1] = table.concat({
		t0140Number(t0140Count()),
		t0140Number(beforeDraws),
		t0140Number(t0140DrawCount),
		t0140Tag(unit.fighter),
		t0140Tag(unit.target),
		t0140Number(unit.skillID),
		t0140Number(unit.attackType),
		t0140Number(unit.basicHarm),
		shanbi and "1" or "0",
		baoji and "1" or "0",
		t0140Number(harm),
		t0140Number(cure),
		t0140Number(xixue),
		t0140Number(mp),
	}, "|")
end
local t0140BuffLog = {}
local t0140InBuffCount = false
local function t0140BuffEvent(kind, fighter, buff)
	local tableID = -1
	local leftCount = -1
	if buff then
		tableID = buff.tableID_ or -1
		leftCount = buff.leftCount_ or -1
	end
	t0140BuffLog[#t0140BuffLog + 1] = table.concat({
		t0140Number(t0140Count()),
		kind,
		t0140Tag(fighter),
		t0140Number(tableID),
		t0140Number(leftCount),
		t0140InBuffCount and "count" or "other",
	}, "|")
end
local t0140PurpleLog = {}
local function t0140InstallPurple()
	local Hetaihou = require("lib.battle.fighters.Hetaihou")
	local originalJudge = Hetaihou.purpleHeroJudge
	Hetaihou.purpleHeroJudge = function(self, ...)
		local counts = {}
		for tableID, count in pairs(self.purpleHeroAttackNum_ or {}) do
			counts[#counts + 1] = t0140Number(tableID) .. "=" .. t0140Number(count)
		end
		table.sort(counts)
		local mapping = {}
		for tableID, fighter in pairs(self.purpleHero_ or {}) do
			local state = "?"
			if fighter then
				state = t0140Tag(fighter) .. (fighter:isDeath() and "!" or "")
			end
			mapping[#mapping + 1] = t0140Number(tableID) .. "->" .. state
		end
		table.sort(mapping)
		local before = t0140Tag(self.currentPurpleTarget_ or {})
		local results = { originalJudge(self, ...) }
		t0140PurpleLog[#t0140PurpleLog + 1] = table.concat({
			t0140Number(t0140Count()),
			t0140Tag(self),
			table.concat(counts, "+"),
			table.concat(mapping, "+"),
			before,
			t0140Tag(self.currentPurpleTarget_ or {}),
		}, "|")
		return unpack(results)
	end
end
local function t0140InstallBuffs()
	local BaseFighter = require("lib.battle.BaseFighter")
	local originalUpdateBuffCount = BaseFighter.updateBuffCount
	BaseFighter.updateBuffCount = function(self, ...)
		t0140InBuffCount = true
		local results = { originalUpdateBuffCount(self, ...) }
		t0140InBuffCount = false
		return unpack(results)
	end
	local originalRemoveBuffs = BaseFighter.removeBuffs
	BaseFighter.removeBuffs = function(self, buff)
		t0140BuffEvent("remove", self, buff)
		return originalRemoveBuffs(self, buff)
	end
end
local function t0140InstallAttackUnit()
	local AttackUnit = ngx.ctx.battle.getRequire("AttackUnit")
	local originalCalculate = AttackUnit.calculate
	AttackUnit.calculate = function(self, ...)
		local beforeDraws = t0140DrawCount
		local shanbi, baoji, harm, cure, xixue, mp = originalCalculate(self, ...)
		t0140Event(self, beforeDraws, shanbi, baoji, harm, cure, xixue, mp)
		return shanbi, baoji, harm, cure, xixue, mp
	end
	local originalCalculateSpecial = AttackUnit.calculateWithSpecialData
	AttackUnit.calculateWithSpecialData = function(self, ...)
		local beforeDraws = t0140DrawCount
		local shanbi, baoji, harm, cure, xixue, mp = originalCalculateSpecial(self, ...)
		t0140Event(self, beforeDraws, shanbi, baoji, harm, cure, xixue, mp)
		return shanbi, baoji, harm, cure, xixue, mp
	end
end
local function t0140BuffTag(fighter)
	local ids = {}
	for _, buff in ipairs(fighter.buffs_ or {}) do
		ids[#ids + 1] = t0140Number(buff.tableID_ or 0) .. "x" .. t0140Number(buff.level_ or 0)
	end
	return table.concat(ids, "+")
end
local function t0140Record()
	local parts = { t0140Number(t0140Count()), t0140Number(t0140DrawCount) }
	for _, team in ipairs({ ngx.ctx.battle.teamA, ngx.ctx.battle.teamB }) do
		parts[#parts + 1] = "-1"
		for _, fighter in ipairs(team) do
			parts[#parts + 1] = t0140Number(fighter:getHp())
			parts[#parts + 1] = t0140Number(fighter:getHpLimit())
			parts[#parts + 1] = t0140Number(fighter:getEnergy())
			parts[#parts + 1] = t0140Number(fighter.harms or 0)
			parts[#parts + 1] = t0140Number(fighter:getAP())
			parts[#parts + 1] = t0140BuffTag(fighter)
		end
	end
	t0140Frames[#t0140Frames + 1] = table.concat(parts, ",")
end
-- end of one internal battle frame: mainLoop calls updateInfoListener last,
-- after every fighter's singleLoop.
local function t0140Install(battle)
	t0140InstallPurple()
	t0140InstallBuffs()
	t0140InstallAttackUnit()
	local original = battle.updateInfoListener
	battle.updateInfoListener = function(self, ...)
		local results = { original(self, ...) }
		t0140Record()
		return unpack(results)
	end
end
local function t0140Attach()
	local draws = {}
	for index, entry in ipairs(t0140Draws) do
		draws[index] = '"' .. entry .. '"'
	end
	local frames = {}
	for index, entry in ipairs(t0140Frames) do
		frames[index] = '"' .. entry .. '"'
	end
	local events = {}
	for index, entry in ipairs(t0140Events) do
		events[index] = '"' .. entry .. '"'
	end
	local buffEvents = {}
	for index, entry in ipairs(t0140BuffLog) do
		buffEvents[index] = '"' .. entry .. '"'
	end
	local purpleEvents = {}
	for index, entry in ipairs(t0140PurpleLog) do
		purpleEvents[index] = '"' .. entry .. '"'
	end
	local text = ',"t0140_trace":{"draws":[' .. table.concat(draws, ",") .. '],"frames":[' .. table.concat(frames, ",") .. '],"events":[' .. table.concat(events, ",") .. '],"buff_events":[' .. table.concat(buffEvents, ",") .. '],"purple_events":[' .. table.concat(purpleEvents, ",") .. ']}'
	combat_output.report = string.sub(combat_output.report, 1, #combat_output.report - 1) .. text .. "}"
end
`

// t0140TraceDriver is the shipped driver with the trace wrapped around it: the
// random wrapper goes in before the first combat call, one state record runs
// before the first frame and after every frame.
func t0140TraceDriver(t *testing.T) string {
	t.Helper()
	driver := strings.Replace(driverLua, "local MaxFrames = 1000000\n", "local MaxFrames = 1000000\n"+t0140TracePrelude, 1)
	driver = strings.Replace(driver, "local battle = Report.new(fight)\n", "local battle = Report.new(fight)\nt0140Install(battle)\nt0140Record()\n", 1)
	driver += "t0140Record()\nt0140Attach()\n"
	if !strings.Contains(driver, "t0140Install(battle)") {
		t.Fatal("trace injection did not match the shipped driver")
	}
	return driver
}

type t0140Trace struct {
	Draws        []string `json:"draws"`
	Frames       []string `json:"frames"`
	Events       []string `json:"events"`
	BuffEvents   []string `json:"buff_events"`
	PurpleEvents []string `json:"purple_events"`
}

// splitTraceReport returns the untouched canonical report and the trace the
// instrumented driver appended to it.
func splitTraceReport(t *testing.T, label, report string) (string, t0140Trace) {
	t.Helper()
	at := strings.LastIndex(report, t0140TraceMarker)
	if at < 0 {
		t.Fatalf("%s: report carries no trace (length %d, tail %q)", label, len(report), report[max(len(report)-120, 0):])
	}
	var wrapper struct {
		Trace t0140Trace `json:"t0140_trace"`
	}
	if err := json.Unmarshal([]byte("{"+strings.TrimPrefix(report[at:], ",")), &wrapper); err != nil {
		t.Fatalf("%s: decode trace: %v", label, err)
	}
	return report[:at] + "}", wrapper.Trace
}

// runServerTraceDriver binds one prepared input exactly as bindPrepared does,
// then runs the instrumented driver instead of the shipped one.
func runServerTraceDriver(t *testing.T, corpus *combatcorpus.Corpus, prepared json.RawMessage, seed [6]uint32) t0140Trace {
	t.Helper()
	machine, err := prepare(corpus)
	if err != nil {
		t.Fatal(err)
	}
	defer machine.state.Close()
	state := machine.state
	value, err := fromJSON(state, prepared)
	if err != nil {
		t.Fatalf("decode prepared input: %v", err)
	}
	input, ok := value.(*lua.LTable)
	if !ok {
		t.Fatal("prepared input is not an object")
	}
	osTime, ok := preparedOSTime(input.RawGetString("os_time"))
	if !ok {
		t.Fatal("prepared input os_time")
	}
	if err = normalizePreparedPlayers(state, input); err != nil {
		t.Fatal(err)
	}
	target := state.GetGlobal("combat_input").(*lua.LTable)
	state.SetMetatable(target, lua.LNil)
	clearTable(target)
	input.ForEach(func(key, value lua.LValue) { target.RawSet(key, value) })
	machine.clientStream = combat.NewClientStreamFromSeed(seed)
	machine.stream = nil
	machine.osTime = osTime
	if err = machine.run(t0140TraceDriver(t), "t0140 trace driver"); err != nil {
		t.Fatalf("server trace driver: %v", err)
	}
	output, ok := state.GetGlobal("combat_output").(*lua.LTable)
	if !ok {
		t.Fatal("server trace driver produced no output")
	}
	report, ok := output.RawGetString("report").(lua.LString)
	if !ok {
		t.Fatal("server trace driver produced no report")
	}
	if dump := os.Getenv("GXB_T0140_DUMP_REPORT"); dump != "" {
		if err := os.WriteFile(dump, []byte(report), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	_, trace := splitTraceReport(t, "server trace", string(report))
	return trace
}

// runDeviceTraceDriver materializes the release engine, replaces its driver
// with the same instrumented text and runs it through the shipped device
// facade with jit off.
func runDeviceTraceDriver(t *testing.T, luajit string, corpus *combatcorpus.Corpus, prepared json.RawMessage, seed [6]uint32) t0140Trace {
	t.Helper()
	state := lua.NewState(lua.Options{SkipOpenLibs: true})
	defer state.Close()
	decoded, err := fromJSON(state, prepared)
	if err != nil {
		t.Fatalf("decode prepared input: %v", err)
	}
	input, ok := decoded.(*lua.LTable)
	if !ok {
		t.Fatal("prepared input is not an object")
	}
	planPath := t.TempDir() + "/plan.lua"
	writePlan(t, planPath, corpus.ID(), []enginePlanJob{{name: "t0140 trace job", input: input, seed: seed}})
	root := deviceRoot(t)
	writeFile(t, root+"/app/gxb/battle/driver.lua", []byte(t0140TraceDriver(t)))
	output := runDeviceHarnessJIT(t, luajit, root, planPath, "source", true)
	if output.Thrown != "" {
		t.Fatalf("device trace harness threw: %s", output.Thrown)
	}
	if output.Result == nil || output.Result.Result != "UPLOADED" {
		t.Fatalf("device trace harness declined: %+v", output.Result)
	}
	_, trace := splitTraceReport(t, "device trace", output.Result.Report)
	return trace
}

type t0140FrameField struct {
	team    string
	fighter int
	field   string
}

// frameLayout maps each comma-separated position of a trace frame line to the
// value it carries, so a differing position has a name.
func frameLayout(parts []string) map[int]t0140FrameField {
	labels := map[int]t0140FrameField{0: {field: "frame"}, 1: {field: "draws"}}
	team := "A"
	fighter := -1
	slot := 0
	fields := []string{"hp", "hp_limit", "energy", "harms", "ap", "buffs"}
	for index := 2; index < len(parts); index++ {
		if parts[index] == "-1" {
			if fighter >= 0 {
				team = "B"
			}
			fighter = -1
			continue
		}
		if fighter < 0 {
			fighter = 0
		}
		labels[index] = t0140FrameField{team: team, fighter: fighter + 1, field: fields[slot]}
		slot = (slot + 1) % len(fields)
		if slot == 0 {
			fighter++
		}
	}
	return labels
}

func describeFrameDifference(t *testing.T, serverLine, deviceLine string) string {
	t.Helper()
	serverParts := strings.Split(serverLine, ",")
	deviceParts := strings.Split(deviceLine, ",")
	limit := min(len(serverParts), len(deviceParts))
	labels := frameLayout(serverParts)
	for index := 0; index < limit; index++ {
		if serverParts[index] == deviceParts[index] {
			continue
		}
		label, ok := labels[index]
		if !ok || label.field == "frame" || label.field == "draws" {
			return fmt.Sprintf("position %d: server %s device %s", index, serverParts[index], deviceParts[index])
		}
		return fmt.Sprintf("team %s fighter %d %s: server %s device %s", label.team, label.fighter, label.field, serverParts[index], deviceParts[index])
	}
	return fmt.Sprintf("frame line length server %d device %d", len(serverParts), len(deviceParts))
}

func firstTraceFrameDifference(t *testing.T, server, device t0140Trace) string {
	t.Helper()
	limit := min(len(server.Frames), len(device.Frames))
	for index := 0; index < limit; index++ {
		if server.Frames[index] != device.Frames[index] {
			return fmt.Sprintf("frame %d: %s", index, describeFrameDifference(t, server.Frames[index], device.Frames[index]))
		}
	}
	if len(server.Frames) != len(device.Frames) {
		return fmt.Sprintf("frame %d: server has %d frames, device has %d", limit, len(server.Frames), len(device.Frames))
	}
	return ""
}

// eventField names the columns of one AttackUnit.calculate trace line.
var eventField = []string{"frame", "draws_before", "draws_after", "attacker", "target", "skill", "attack_type", "basic_harm", "shanbi", "baoji", "harm", "cure", "xixue", "mp"}

func firstTraceEventDifference(server, device t0140Trace) string {
	limit := min(len(server.Events), len(device.Events))
	for index := 0; index < limit; index++ {
		if server.Events[index] == device.Events[index] {
			continue
		}
		serverParts := strings.Split(server.Events[index], "|")
		deviceParts := strings.Split(device.Events[index], "|")
		for field := 0; field < min(len(serverParts), len(deviceParts)); field++ {
			if serverParts[field] == deviceParts[field] {
				continue
			}
			name := "field_" + strconv.Itoa(field)
			if field < len(eventField) {
				name = eventField[field]
			}
			return fmt.Sprintf("event %d %s: server %s device %s (server %s, device %s)",
				index, name, serverParts[field], deviceParts[field], server.Events[index], device.Events[index])
		}
		return fmt.Sprintf("event %d: server %s device %s", index, server.Events[index], device.Events[index])
	}
	if len(server.Events) != len(device.Events) {
		return fmt.Sprintf("event %d: server logged %d, device logged %d", limit, len(server.Events), len(device.Events))
	}
	return ""
}

func firstTraceDrawDifference(server, device t0140Trace) string {
	limit := min(len(server.Draws), len(device.Draws))
	for index := 0; index < limit; index++ {
		if server.Draws[index] != device.Draws[index] {
			return fmt.Sprintf("draw %d: server %s device %s", index+1, server.Draws[index], device.Draws[index])
		}
	}
	if len(server.Draws) != len(device.Draws) {
		return fmt.Sprintf("draw %d: server took %d draws, device took %d", limit+1, len(server.Draws), len(device.Draws))
	}
	return ""
}

// TestBenchDivergenceBisectLuaJIT bisects the first divergent frame and RNG
// draw when the PC device path reproduces the phone and not the server.
func TestBenchDivergenceBisectLuaJIT(t *testing.T) {
	luajit := luajitBinary(t)
	evidencePath := os.Getenv("GXB_BENCH_EVIDENCE")
	if evidencePath == "" {
		t.Skip("GXB_BENCH_EVIDENCE unset: no bench evidence file to bisect")
	}
	rawEvidence, err := os.ReadFile(evidencePath)
	if err != nil {
		t.Fatalf("read evidence: %v", err)
	}
	var evidence benchReplayEvidence
	if err := json.Unmarshal(rawEvidence, &evidence); err != nil {
		t.Fatalf("decode evidence: %v", err)
	}
	if evidence.PhoneReport == nil {
		t.Skip("evidence has no phone report")
	}
	if evidence.ServerReportSHA256 == evidence.PhoneReportSHA256 {
		t.Skip("both evidence reports are identical; nothing to bisect")
	}
	corpus, err := combatcorpus.Load()
	if err != nil {
		t.Fatal(err)
	}

	serverTrace := runServerTraceDriver(t, corpus, evidence.PreparedInput, evidence.Seed)
	deviceTrace := runDeviceTraceDriver(t, luajit, corpus, evidence.PreparedInput, evidence.Seed)
	if len(serverTrace.Frames) == 0 || len(deviceTrace.Frames) == 0 {
		t.Fatal("no frames recorded")
	}
	if uint64(len(serverTrace.Draws)) != evidence.ServerDraws || uint64(len(deviceTrace.Draws)) != evidence.ClientDraws {
		t.Fatalf("trace changed the draw counts: server %d/%d device %d/%d",
			len(serverTrace.Draws), evidence.ServerDraws, len(deviceTrace.Draws), evidence.ClientDraws)
	}
	if dump := os.Getenv("GXB_T0140_DUMP_TRACES"); dump != "" {
		for name, trace := range map[string]t0140Trace{"server": serverTrace, "device": deviceTrace} {
			raw, err := json.Marshal(trace)
			if err != nil {
				t.Fatal(err)
			}
			if err = os.WriteFile(dump+"."+name+".json", raw, 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}
	t.Logf("traces: server %d frames/%d draws, device %d frames/%d draws",
		len(serverTrace.Frames), len(serverTrace.Draws), len(deviceTrace.Frames), len(deviceTrace.Draws))
	if difference := firstTraceFrameDifference(t, serverTrace, deviceTrace); difference != "" {
		t.Logf("first frame divergence: %s", difference)
	} else {
		t.Log("frame traces are identical")
	}
	if difference := firstTraceDrawDifference(serverTrace, deviceTrace); difference != "" {
		t.Logf("first draw divergence: %s", difference)
	} else {
		t.Log("draw sequences are identical")
	}
	limitPurple := min(len(serverTrace.PurpleEvents), len(deviceTrace.PurpleEvents))
	for index := 0; index < limitPurple; index++ {
		if serverTrace.PurpleEvents[index] != deviceTrace.PurpleEvents[index] {
			t.Logf("first purple judge divergence: event %d server %s device %s", index, serverTrace.PurpleEvents[index], deviceTrace.PurpleEvents[index])
			break
		}
	}
	if difference := firstTraceEventDifference(serverTrace, deviceTrace); difference != "" {
		t.Logf("first AttackUnit.calculate divergence: %s", difference)
	} else {
		t.Log("AttackUnit.calculate traces are identical")
	}
	limitBuff := min(len(serverTrace.BuffEvents), len(deviceTrace.BuffEvents))
	for index := 0; index < limitBuff; index++ {
		if serverTrace.BuffEvents[index] != deviceTrace.BuffEvents[index] {
			t.Logf("first buff event divergence: event %d server %s device %s", index, serverTrace.BuffEvents[index], deviceTrace.BuffEvents[index])
			break
		}
	}
}
