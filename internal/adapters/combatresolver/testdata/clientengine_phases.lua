-- T0082 phase split for the shipped client battle engine. It drives the exact
-- device facade the phone runs (fake cc.FileUtils over the materialized OTA
-- release, app.gxb.battle_device, one runner) and wraps only the host side:
-- environment creation, input deepCopy, source reads, loadstring compiles and
-- table decodes are timed around their real calls.
-- usage: luajit clientengine_phases.lua <engine root> <plan.lua> <out.json>
local engineRoot, planPath, outputPath = assert(arg[1]), assert(arg[2]), assert(arg[3])

local openFile, clock = io.open, os.clock

local function readFile(path)
	local file = openFile(path, "rb")
	if not file then
		return nil
	end
	local data = file:read("*a")
	file:close()
	return data
end

local function writeFile(path, data)
	local file = assert(openFile(path, "wb"))
	file:write(data)
	file:close()
end

local function resolvePath(path)
	if string.sub(path, 1, 1) == "/" then
		return path
	end
	return engineRoot .. "/" .. path
end

local fileUtils = {
	getStringFromFile = function(_, path)
		local data = readFile(resolvePath(path))
		if data == nil then
			return ""
		end
		return data
	end,
}

cc = {
	FileUtils = {
		getInstance = function()
			return fileUtils
		end,
	},
}

package.path = engineRoot .. "/?.lua;" .. package.path

local manifest = assert(loadfile(engineRoot .. "/app/gxb/battle/manifest.lua"))()
local plan = assert(loadfile(planPath))()
local environmentModule = require("app.gxb.battle.env")
local loaderModule = require("app.gxb.battle.loader")
local selftestModule = require("app.gxb.battle.selftest")
local runnerModule = require("app.gxb.battle.runner")
local device = require("app.gxb.battle_device")

local stats = {
	env_create_ms = 0, deep_copy_ms = 0, source_read_ms = 0, source_reads = 0,
	compile_ms = 0, compiles = 0, bytecode_load_ms = 0, bytecode_loads = 0,
	table_decode_ms = 0, table_calls = 0,
	modules = {},
}

local function addModule(name, elapsed)
	local entry = stats.modules[name]
	if entry == nil then
		entry = { compiles = 0, ms = 0, bytes = 0 }
		stats.modules[name] = entry
	end
	entry.compiles = entry.compiles + 1
	entry.ms = entry.ms + elapsed * 1000
end

local originalCreate = environmentModule.create
environmentModule.create = function(options)
	local started = clock()
	local environment = originalCreate(options)
	stats.env_create_ms = stats.env_create_ms + (clock() - started) * 1000
	environment.combat_bench = { now = clock }
	stats.last_bench = environment.combat_bench
	return environment
end

local originalDeepCopy = environmentModule.deepCopy
environmentModule.deepCopy = function(value)
	local started = clock()
	local copy = originalDeepCopy(value)
	stats.deep_copy_ms = stats.deep_copy_ms + (clock() - started) * 1000
	return copy
end

local originalRead = device.read
local function timedRead(path)
	local started = clock()
	local source = originalRead(path)
	stats.source_read_ms = stats.source_read_ms + (clock() - started) * 1000
	stats.source_reads = stats.source_reads + 1
	return source
end

local stockReader = device.read_stock or device.open
local function timedStock(name)
	local started = clock()
	local source = stockReader(name)
	stats.source_read_ms = stats.source_read_ms + (clock() - started) * 1000
	stats.source_reads = stats.source_reads + 1
	return source
end

local originalLoadstring = loadstring
_G.loadstring = function(source, name)
	local started = clock()
	local chunk, failure = originalLoadstring(source, name)
	local elapsed = clock() - started
	if chunk and string.sub(source, 1, 1) == string.char(27) then
		stats.bytecode_load_ms = stats.bytecode_load_ms + elapsed * 1000
		stats.bytecode_loads = stats.bytecode_loads + 1
	elseif chunk then
		stats.compile_ms = stats.compile_ms + elapsed * 1000
		stats.compiles = stats.compiles + 1
		addModule(name or "?", elapsed)
	end
	return chunk, failure
end

local originalTables = device.tables
local function timedTables(name)
	local started = clock()
	local result = originalTables(name)
	stats.table_decode_ms = stats.table_decode_ms + (clock() - started) * 1000
	stats.table_calls = stats.table_calls + 1
	return result
end

-- Report build + canonical encode split: the driver records the instant
-- battle:sendBattleResult starts; the runner's own engine_ms covers everything.
local driverInsert =
	"if combat_bench then\n" ..
	" local bench = combat_bench\n" ..
	" local originalSend = battle.sendBattleResult\n" ..
	" battle.sendBattleResult = function(self)\n" ..
	"  local reportStarted = bench.now()\n" ..
	"  originalSend(self)\n" ..
	"  bench.report_ms = (bench.now() - reportStarted) * 1000\n" ..
	" end\n" ..
	"end\n"
local function timedReadDriver(path)
	local source = timedRead(path)
	if source ~= nil and string.sub(path, -10) == "driver.lua" then
		local replaced
		source, replaced = string.gsub(source, "battle:run%(%)", driverInsert .. "battle:run()", 1)
		assert(replaced == 1, "phase harness could not instrument the driver")
	end
	return source
end

local engine = runnerModule.new({
	manifest = manifest,
	env = environmentModule,
	loader = loaderModule,
	selftest = selftestModule,
	read = timedReadDriver,
	open = timedStock,
	read_stock = timedStock,
	tables = timedTables,
	now_ms = function() return clock() * 1000 end,
	budget_ms = 60000,
})

-- What deviceModule.capability pays before the first job: the same warm-up of
-- every corpus table, with the host JIT on.
local warmStarted = clock()
local warmFailure
for _, name in ipairs(manifest.tables or {}) do
	local loaded, failure = pcall(device.tables, name)
	if not loaded then
		warmFailure = tostring(failure)
		break
	end
end
local warmTableMS = (clock() - warmStarted) * 1000

local function checksum(value)
	local hash, length = 5381, #value
	for index = 1, length do
		hash = (hash * 31 + string.byte(value, index)) % 4294967291
	end
	return string.format("%d:%d", hash, length)
end

local jobs = {}
for index, job in ipairs(plan.jobs) do
	local before = {
		env_create_ms = stats.env_create_ms, deep_copy_ms = stats.deep_copy_ms,
		source_read_ms = stats.source_read_ms, source_reads = stats.source_reads,
		compile_ms = stats.compile_ms, compiles = stats.compiles,
		bytecode_load_ms = stats.bytecode_load_ms, bytecode_loads = stats.bytecode_loads,
		table_decode_ms = stats.table_decode_ms, table_calls = stats.table_calls,
	}
	local started = clock()
	local handle = engine:start(job)
	local startMS = (clock() - started) * 1000
	local stepStarted = clock()
	while handle:step() do
	end
	local stepMS = (clock() - stepStarted) * 1000
	local result = handle:result_value()
	local reportMS = stats.last_bench and stats.last_bench.report_ms or 0
	jobs[#jobs + 1] = {
		name = job.name,
		result = tostring(result.result),
		decline_reason = tostring(result.decline_reason),
		engine_ms = tonumber(result.engine_ms) or 0,
		jit = tostring(result.jit),
		star = result.outcome and tonumber(result.outcome.star) or -1,
		frames = result.outcome and tonumber(result.outcome.frames) or -1,
		start_ms = startMS,
		step_ms = stepMS,
		report_ms = reportMS,
		report_checksum = result.report and checksum(result.report) or "",
		env_create_ms = stats.env_create_ms - before.env_create_ms,
		deep_copy_ms = stats.deep_copy_ms - before.deep_copy_ms,
		source_read_ms = stats.source_read_ms - before.source_read_ms,
		source_reads = stats.source_reads - before.source_reads,
		compile_ms = stats.compile_ms - before.compile_ms,
		compiles = stats.compiles - before.compiles,
		bytecode_load_ms = stats.bytecode_load_ms - before.bytecode_load_ms,
		bytecode_loads = stats.bytecode_loads - before.bytecode_loads,
		table_decode_ms = stats.table_decode_ms - before.table_decode_ms,
		table_calls = stats.table_calls - before.table_calls,
	}
end

-- Instruction-hook share of the same warm job: the runner installs a count hook
-- (every 10000 instructions) for each resume slice. Bracket one job with the
-- hook on, off and on again so host-load drift is visible; this is measurement
-- only, through the same runner and the warm compiled-chunk cache.

-- Boundary probe (T51 A-260): the harness clock jumps 10 s after the job is
-- prepared and before the first slice runs. engine_ms must measure the battle
-- run alone (prepared input bound, warm VM), so it cannot contain the jump; an
-- interval that starts before preparation reports at least the jump.
local boundary = { engine_ms = -1, start_ms = 0, step_ms = 0 }
do
	local offset = 0
	local boundaryEngine = runnerModule.new({
		manifest = manifest,
		env = environmentModule,
		loader = loaderModule,
		selftest = selftestModule,
		read = timedRead,
		open = timedStock,
		read_stock = timedStock,
		tables = timedTables,
		now_ms = function() return (clock() + offset) * 1000 end,
		budget_ms = 60000,
	})
	local started = clock()
	local handle = boundaryEngine:start(plan.jobs[1])
	boundary.start_ms = (clock() - started) * 1000
	offset = 10
	local stepStarted = clock()
	while handle:step() do end
	boundary.step_ms = (clock() - stepStarted) * 1000
	boundary.engine_ms = tonumber(handle:result_value().engine_ms) or -1
end

local hookJob = plan.jobs[2]
local realSetHook = debug.sethook
local hookDisabled = false
debug.sethook = function(...)
	local arguments = { ... }
	if hookDisabled and type(arguments[1]) == "thread" and arguments[2] ~= nil then
		return
	end
	return realSetHook(...)
end
local function runHookJob()
	local handle = engine:start(hookJob)
	while handle:step() do
	end
	return tonumber(handle:result_value().engine_ms) or 0
end
local hookOnFirst = runHookJob()
hookDisabled = true
local hookOff = runHookJob()
hookDisabled = false
local hookOnSecond = runHookJob()
debug.sethook = realSetHook
local hookReport = { on_first_ms = hookOnFirst, off_ms = hookOff, on_second_ms = hookOnSecond }

-- Compiled-chunk cache probes, after the timed jobs: the counters come from the
-- same loadstring wrapper. A hit loads bytecode instead of parsing source; a
-- corpus change drops the cache; a cached module still gets a fresh job
-- environment, so a global one environment wrote is invisible in the next.
local probeSource = "GXB_PROBE = (GXB_PROBE or 0) + 1\nreturn GXB_PROBE\n"
local function probeLoader(corpusID, environment, engineABI)
	return loaderModule.new({
		environment = environment,
		modules = { ["test.isolation"] = true },
		engine_modules = {},
		corpus_id = corpusID,
		engine_abi = engineABI or "GXB_CLIENT_ENGINE_TEST",
		read = function() return nil end,
		read_stock = function() return probeSource end,
	})
end
local compilesBeforeProbe = stats.compiles
local loadsBeforeProbe = stats.bytecode_loads
local environmentA = environmentModule.create({ os_time = 1 })
local environmentB = environmentModule.create({ os_time = 2 })
local environmentC = environmentModule.create({ os_time = 3 })
local valueA = probeLoader("corpus-one", environmentA).require("test.isolation")
local compilesAfterA = stats.compiles
local valueB = probeLoader("corpus-one", environmentB).require("test.isolation")
local compilesAfterB = stats.compiles
local valueC = probeLoader("corpus-two", environmentC).require("test.isolation")
local compilesAfterC = stats.compiles
local environmentD = environmentModule.create({ os_time = 4 })
probeLoader("corpus-two", environmentD, "GXB_CLIENT_ENGINE_OTHER").require("test.isolation")
local compilesAfterD = stats.compiles
local cacheReport = {
	first_compiles = compilesAfterA - compilesBeforeProbe,
	reuse_compiles = compilesAfterB - compilesAfterA,
	reuse_bytecode_loads = stats.bytecode_loads - loadsBeforeProbe,
	changed_corpus_compiles = compilesAfterC - compilesAfterB,
	changed_abi_compiles = compilesAfterD - compilesAfterC,
	first_value = valueA,
	reuse_value = valueB,
	changed_corpus_value = valueC,
	environment_isolated = environmentA.GXB_PROBE == 1 and environmentB.GXB_PROBE == 1 and
		environmentC.GXB_PROBE == 1 and environmentA ~= environmentB,
}

local modules = {}
for name, entry in pairs(stats.modules) do
	modules[#modules + 1] = { name = name, compiles = entry.compiles, ms = entry.ms }
end

local statsOutput = {
	cache_compiled = loaderModule.stats and loaderModule.stats().compiled or -1,
	cache_loaded = loaderModule.stats and loaderModule.stats().loaded or -1,
	compile_ms = stats.compile_ms,
	compiles = stats.compiles,
	bytecode_load_ms = stats.bytecode_load_ms,
	bytecode_loads = stats.bytecode_loads,
	source_read_ms = stats.source_read_ms,
	source_reads = stats.source_reads,
	env_create_ms = stats.env_create_ms,
	deep_copy_ms = stats.deep_copy_ms,
	table_decode_ms = stats.table_decode_ms,
	table_calls = stats.table_calls,
	warm_table_ms = warmTableMS,
	warm_failure = warmFailure,
}

local function quote(value)
	return '"' .. value:gsub('[%c"\\]', function(character)
		if character == '"' then return '\\"' end
		if character == "\\" then return "\\\\" end
		return string.format("\\u%04x", character:byte())
	end) .. '"'
end

local function encode(value, depth, out)
	if depth > 64 then
		error("harness nesting too deep")
	end
	local valueType = type(value)
	if valueType == "nil" then
		out[#out + 1] = "null"
		return
	end
	if valueType == "boolean" then
		out[#out + 1] = tostring(value)
		return
	end
	if valueType == "string" then
		out[#out + 1] = quote(value)
		return
	end
	if valueType == "number" then
		out[#out + 1] = string.format("%.17g", value)
		return
	end
	if valueType ~= "table" then
		error("harness value type " .. valueType)
	end
	local count, maximum, sequence = 0, 0, true
	for key in pairs(value) do
		count = count + 1
		if type(key) ~= "number" or key < 1 or key ~= math.floor(key) then
			sequence = false
		elseif key > maximum then
			maximum = key
		end
	end
	if sequence and count > 0 and maximum == count then
		out[#out + 1] = "["
		for index = 1, count do
			if index > 1 then
				out[#out + 1] = ","
			end
			encode(value[index], depth + 1, out)
		end
		out[#out + 1] = "]"
		return
	end
	out[#out + 1] = "{"
	local first = true
	for key, item in pairs(value) do
		if not first then
			out[#out + 1] = ","
		end
		first = false
		out[#out + 1] = quote(tostring(key)) .. ":"
		encode(item, depth + 1, out)
	end
	out[#out + 1] = "}"
end

local out = {}
encode({ jobs = jobs, modules = modules, stats = statsOutput, cache = cacheReport, hook = hookReport, boundary = boundary, jit = (jit and jit.status() or false) }, 0, out)
writeFile(outputPath, table.concat(out))
