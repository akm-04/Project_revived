-- CLIENT_BATTLE_ROUTE_V3 ruling 8: the device host facade (T0071).
-- GXB_CLIENT_ENGINE_V3 ships the compiled-chunk loader.
-- The Backend hook calls app.gxb.battle.runner.run(job) and reads
-- app.gxb.battle.selftest.capability. This module installs both on the shipped
-- engine, built from release files read through cc.FileUtils plus the game's
-- wall clock.
--
-- The loader compiles source chunks. A stock APK serves src_32/src_64 as
-- LuaJIT bytecode (base.apk assets/src_64/framework/functions.lua starts with
-- "\27LJ"), so the OTA release ships the exact corpus bytes the server
-- resolver runs under app/gxb/battle_corpus/: every module source text and
-- every canonical table payload. read, open and tables use that path only; a
-- compiled chunk or a missing file turns the capability off before any header
-- is sent, and run() declines LOAD_ERROR instead of reading the APK.

local deviceModule = {}

local manifestPath = "app/gxb/battle/manifest.lua"
local corpusRoot = "app/gxb/battle_corpus/"
local moduleRoot = corpusRoot .. "modules/"
local tableRoot = corpusRoot .. "tables/"
local byteOrderMark = string.char(239, 187, 191)
local compiledChunkByte = string.char(27)

-- bootstrap.lua's fixed requires plus driver.lua's report module: the modules
-- every job loads before it can run. A tree that serves them as compiled
-- chunks cannot supply the corpus source the manifest's corpus_id pins.
local readinessModules = {
	"framework.functions",
	"app.common.enums",
	"app.common.const",
	"app.common.utils",
	"lib.battle.framework.cocos",
	"app.common.tables.tables",
	"lib.battle.battleConfig",
	"app.model.Item",
	"lib.battle.BattleBaseNode",
	"app.model.Hero",
	"app.model.Pet",
	"app.common.list",
	"app.scenes.BattleCreateReport",
}

local cachedEngine
local capabilityState
local corpusReady
local lastClock
local tableCache = {}
local probeStats = { ms = 0, files = 0 }

-- V6 Opt A: the phone ships C cjson, so the canonical corpus payload decodes
-- there instead of in the pure-Lua parser. A host without cjson (the
-- luajit-gc64 tests, a stripped build) keeps the pure decoder.
local cjsonModule
do
	local loaded, module = pcall(require, "cjson")
	if not loaded then
		loaded, module = pcall(require, "cjson.safe")
	end
	if loaded and type(module) == "table" and type(module.decode) == "function" then
		cjsonModule = module
	end
end

local cjsonNull = cjsonModule and cjsonModule.null or nil

local function sanitizeCjsonNulls(value)
	local kind = type(value)
	if kind ~= "table" then
		if cjsonNull ~= nil and value == cjsonNull then
			return nil
		end
		return value
	end
	for key, item in pairs(value) do
		local itemKind = type(item)
		if itemKind == "table" then
			sanitizeCjsonNulls(item)
		elseif cjsonNull ~= nil and item == cjsonNull then
			value[key] = nil
		end
	end
	return value
end

local function declined(reason, detail)
	return { result = "DECLINED", decline_reason = reason, detail = detail }
end

local function stripBom(source)
	if string.sub(source, 1, #byteOrderMark) == byteOrderMark then
		return string.sub(source, #byteOrderMark + 1)
	end
	return source
end

local function isCompiledChunk(source)
	return string.sub(source, 1, 1) == compiledChunkByte
end

local function compileSource(source, name)
	source = stripBom(source)
	if isCompiledChunk(source) then
		error("GXB_BATTLE_LOAD_ERROR compiled chunk " .. name, 0)
	end
	local chunk, failure = loadstring(source, name)
	if not chunk then
		error("GXB_BATTLE_LOAD_ERROR " .. name .. ": " .. tostring(failure), 0)
	end
	return chunk
end

local function fileUtils()
	if cc == nil or cc.FileUtils == nil then
		return nil
	end
	local loaded, instance = pcall(function()
		return cc.FileUtils:getInstance()
	end)
	if not loaded then
		return nil
	end
	return instance
end

local function readDeviceFile(path)
	local instance = fileUtils()
	if instance == nil then
		return nil
	end
	local loaded, source = pcall(function()
		return instance:getStringFromFile(path)
	end)
	if not loaded or type(source) ~= "string" or #source == 0 then
		return nil
	end
	return source
end

-- The game loads files through package.path (UpdateScene_64.lua:1414 sets
-- "<writable>src_64/;src_64/"), so a release file follows the same search
-- order. Corpus files add their app/gxb/battle_corpus/ prefix, so this search
-- can never resolve a stock APK module path.
local function readReleaseFile(path)
	local source = readDeviceFile(path)
	if source ~= nil then
		return source, path
	end
	local searchPath = package.path or ""
	for entry in string.gmatch(searchPath, "[^;]+") do
		local candidate
		if string.find(entry, "?", 1, true) then
			candidate = string.gsub(entry, "%?", function()
				return path
			end)
		else
			candidate = entry .. path
		end
		source = readDeviceFile(candidate)
		if source ~= nil then
			return source, candidate
		end
	end
	return nil, nil
end

local function modulePath(name)
	return (string.gsub(name, "%.", "/")) .. ".lua"
end

local function wallSeconds()
	local loaded, socketModule = pcall(require, "socket")
	if loaded and type(socketModule) == "table" and type(socketModule.gettime) == "function" then
		return socketModule.gettime()
	end
	return os.clock()
end

local function monotonicNow()
	local current = wallSeconds()
	if lastClock ~= nil and current < lastClock then
		current = lastClock
	end
	lastClock = current
	return current
end

function deviceModule.now_ms()
	return monotonicNow() * 1000
end

-- Corpus files are read as shipped: the phone is not a trust boundary, so a
-- hash check only cost setup time (the 55 MB pure-Lua SHA-256 froze the first
-- battle). The server checks corpus_id and replays results.
local function readCorpusFile(path)
	local source = readReleaseFile(path)
	if source == nil then
		return nil
	end
	if isCompiledChunk(stripBom(source)) then
		error("GXB_BATTLE_LOAD_ERROR compiled " .. path, 0)
	end
	return source
end

function deviceModule.read(path)
	return readCorpusFile(path)
end

-- read_stock answers the allowlisted corpus module source; the loader compiles
-- it once per process and loads the bytecode into each job's environment.
function deviceModule.read_stock(name)
	local path = moduleRoot .. modulePath(name)
	return readCorpusFile(path)
end

local jsonEscapes = {
	['"'] = '"',
	["\\"] = "\\",
	["/"] = "/",
	b = "\b",
	f = "\f",
	n = "\n",
	r = "\r",
	t = "\t",
}

local function utf8Encode(codePoint)
	if codePoint < 0x80 then
		return string.char(codePoint)
	end
	if codePoint < 0x800 then
		return string.char(0xC0 + math.floor(codePoint / 0x40), 0x80 + codePoint % 0x40)
	end
	return string.char(
		0xE0 + math.floor(codePoint / 0x1000),
		0x80 + math.floor(codePoint / 0x40) % 0x40,
		0x80 + codePoint % 0x40)
end

-- The corpus tables ship as the server's canonical JSON payload (the bytes
-- combatcorpus.Table decodes), so the device decodes the same restricted JSON:
-- objects, arrays, strings, numbers, booleans and null. The payload is built
-- from source strings, so the escape set is small and "\uXXXX" is handled for
-- completeness. A malformed payload fails closed.
local function decodeTableJSON(text)
	local length = #text
	local position = 1
	local parseValue

	local function fail(message)
		error("GXB_BATTLE_LOAD_ERROR table json: " .. message, 0)
	end

	local function skip()
		while position <= length do
			local code = string.byte(text, position)
			if code == 32 or code == 9 or code == 10 or code == 13 then
				position = position + 1
			else
				return
			end
		end
	end

	local function parseString()
		position = position + 1
		local parts, segmentStart = {}, position
		while true do
			local at = string.find(text, '["\\]', position)
			if at == nil then
				fail("unterminated string")
			end
			if string.byte(text, at) == 34 then
				parts[#parts + 1] = string.sub(text, segmentStart, at - 1)
				position = at + 1
				if #parts == 1 then
					return parts[1]
				end
				return table.concat(parts)
			end
			parts[#parts + 1] = string.sub(text, segmentStart, at - 1)
			local escaped = string.sub(text, at + 1, at + 1)
			if escaped == "u" then
				local hex = string.sub(text, at + 2, at + 5)
				if #hex ~= 4 or string.match(hex, "^%x%x%x%x$") == nil then
					fail("unicode escape")
				end
				parts[#parts + 1] = utf8Encode(tonumber(hex, 16))
				position = at + 6
			else
				local decoded = jsonEscapes[escaped]
				if decoded == nil then
					fail("escape " .. escaped)
				end
				parts[#parts + 1] = decoded
				position = at + 2
			end
			segmentStart = position
		end
	end

	local function parseArray(depth)
		position = position + 1
		local out = {}
		skip()
		if string.sub(text, position, position) == "]" then
			position = position + 1
			return out
		end
		while true do
			out[#out + 1] = parseValue(depth + 1)
			skip()
			local separator = string.sub(text, position, position)
			position = position + 1
			if separator == "]" then
				return out
			end
			if separator ~= "," then
				fail("array separator")
			end
		end
	end

	local function parseObject(depth)
		position = position + 1
		local out = {}
		skip()
		if string.sub(text, position, position) == "}" then
			position = position + 1
			return out
		end
		while true do
			skip()
			if string.sub(text, position, position) ~= '"' then
				fail("object key")
			end
			local key = parseString()
			skip()
			if string.sub(text, position, position) ~= ":" then
				fail("object colon")
			end
			position = position + 1
			out[key] = parseValue(depth + 1)
			skip()
			local separator = string.sub(text, position, position)
			position = position + 1
			if separator == "}" then
				return out
			end
			if separator ~= "," then
				fail("object separator")
			end
		end
	end

	parseValue = function(depth)
		if depth > 64 then
			fail("nesting")
		end
		skip()
		local character = string.sub(text, position, position)
		if character == '"' then
			return parseString()
		end
		if character == "{" then
			return parseObject(depth)
		end
		if character == "[" then
			return parseArray(depth)
		end
		if character == "t" then
			position = position + 4
			return true
		end
		if character == "f" then
			position = position + 5
			return false
		end
		if character == "n" then
			position = position + 4
			return nil
		end
		local start = position
		local stop = string.find(text, "[^%-%+0-9%.eE]", position)
		if stop == nil then
			stop = length + 1
		end
		position = stop
		local number = tonumber(string.sub(text, start, stop - 1))
		if number == nil then
			fail("number")
		end
		return number
	end

	return parseValue(0)
end

-- V6 Opt A: prefer the C decoder when the host has one; the pure decoder is
-- the fallback (and still the authority on the payload's shape below).
local function decodeTablePayload(text)
	if cjsonModule ~= nil then
		local loaded, decoded = pcall(cjsonModule.decode, text)
		if loaded and type(decoded) == "table" then
			return sanitizeCjsonNulls(decoded)
		end
	end
	return decodeTableJSON(text)
end

-- The corpus payload already carries the decoded rows: {kind, keys, rows}.
-- NAMED rows are field->string maps; INDEXED rows are string arrays.
local function decodeTable(name)
	local path = tableRoot .. name .. ".json"
	local source = readCorpusFile(path)
	if source == nil then
		error("GXB_BATTLE_LOAD_ERROR missing " .. path, 0)
	end
	local decoded = decodeTablePayload(source)
	if type(decoded) ~= "table" or type(decoded.rows) ~= "table" then
		error("GXB_BATTLE_LOAD_ERROR table " .. name .. " shape", 0)
	end
	if decoded.kind ~= "INDEXED" and decoded.kind ~= "NAMED" then
		error("GXB_BATTLE_LOAD_ERROR table " .. name .. " kind", 0)
	end
	if decoded.kind == "INDEXED" and type(decoded.keys) ~= "table" then
		error("GXB_BATTLE_LOAD_ERROR table " .. name .. " keys", 0)
	end
	local rows = decoded.rows
	for index = 1, #rows do
		if type(rows[index]) ~= "table" then
			error("GXB_BATTLE_LOAD_ERROR table " .. name .. " row " .. index, 0)
		end
	end
	return { kind = decoded.kind, keys = decoded.keys, rows = rows }
end

function deviceModule.tables(name)
	name = (string.gsub(name, "%.lua$", ""))
	local cached = tableCache[name]
	if cached == nil then
		cached = decodeTable(name)
		tableCache[name] = cached
	end
	local keys
	if cached.keys ~= nil then
		keys = {}
		for field, index in pairs(cached.keys) do
			keys[field] = index
		end
	end
	return { kind = cached.kind, keys = keys, rows = cached.rows }
end

local function buildDefaultEngine()
	local environment = require("app.gxb.battle.env")
	local loader = require("app.gxb.battle.loader")
	local selftest = require("app.gxb.battle.selftest")
	local runner = require("app.gxb.battle.runner")
	local source = deviceModule.read(manifestPath)
	if source == nil then
		error("GXB_BATTLE_LOAD_ERROR missing " .. manifestPath, 0)
	end
	local chunk = compileSource(source, "@" .. manifestPath)
	local loaded, manifest = pcall(chunk)
	if not loaded or type(manifest) ~= "table" then
		error("GXB_BATTLE_LOAD_ERROR manifest: " .. tostring(manifest), 0)
	end
	if type(manifest.engine_abi) ~= "string" or type(manifest.corpus_id) ~= "string" or type(manifest.modules) ~= "table" then
		error("GXB_BATTLE_LOAD_ERROR manifest fields", 0)
	end
	return runner.new({
		manifest = manifest,
		env = environment,
		loader = loader,
		selftest = selftest,
		read = deviceModule.read,
		read_stock = deviceModule.read_stock,
		tables = deviceModule.tables,
		now_ms = deviceModule.now_ms,
	})
end

local function defaultEngine()
	if cachedEngine ~= nil then
		return cachedEngine
	end
	cachedEngine = buildDefaultEngine()
	return cachedEngine
end

-- The corpus is the only pinned input the device reads: the runner's own files
-- are covered by the build digest and the self-test vectors.
local function probeCorpus(manifest)
	if corpusReady then
		return true
	end
	local started = os.clock()
	for _, name in ipairs(readinessModules) do
		local path = moduleRoot .. modulePath(name)
		local source = readReleaseFile(path)
		if source == nil then
			return false, "missing " .. path
		end
		if isCompiledChunk(stripBom(source)) then
			return false, "compiled " .. path
		end
	end
	if type(manifest.tables) ~= "table" then
		return false, "manifest tables"
	end
	for _, name in ipairs(manifest.tables) do
		if type(name) ~= "string" then
			return false, "manifest table name"
		end
		local path = tableRoot .. name .. ".json"
		local source = readReleaseFile(path)
		if source == nil then
			return false, "missing " .. path
		end
		if isCompiledChunk(stripBom(source)) then
			return false, "compiled " .. path
		end
	end
	probeStats.ms = math.floor((os.clock() - started) * 1000)
	probeStats.files = 0
	corpusReady = true
	return true
end

-- The login probe cost: the probe checks presence and headers only, so the
-- hashed file count stays zero and the duration must stay inside the budget.
function deviceModule.probeMetrics()
	return { ms = probeStats.ms, files = probeStats.files }
end

-- warmTables parses every data table the corpus manifest lists, with host JIT
-- on, so a job builds its own table classes from the cached raw rows instead of
-- paying the 22 MB monster decode inside the job budget. It runs only when a
-- job arrives: the same decode on the capability probe blocked the UI thread for
-- seconds on the first stock request (T0080, the login -> server-select freeze).
--
-- V6: the overlay warms the corpus a frame slice at a time before the first job,
-- so the 45-table decode never blocks one frame. warmStep decodes pending tables
-- within budgetMS (at least one per call) and reports completion; warmTables
-- keeps the blocking contract for callers that drive the facade directly.
local warmState = { manifest = nil, next = 1, failure = nil }

local function warmStep(budgetMS)
	local loaded, engine = pcall(defaultEngine)
	local manifest = loaded and type(engine.manifest) == "table" and engine.manifest or nil
	local tables = type(manifest) == "table" and manifest.tables or nil
	if type(tables) ~= "table" then
		return true
	end
	if warmState.manifest ~= manifest then
		warmState.manifest = manifest
		warmState.next = 1
		warmState.failure = nil
	end
	local budget = tonumber(budgetMS) or 0
	if budget < 0 then
		budget = 0
	end
	local started = monotonicNow() * 1000
	while warmState.next <= #tables do
		local name = tables[warmState.next]
		if type(name) == "string" and warmState.failure == nil then
			local decoded, failure = pcall(deviceModule.tables, name)
			if not decoded then
				warmState.failure = tostring(failure)
			end
		end
		warmState.next = warmState.next + 1
		if monotonicNow() * 1000 - started >= budget then
			break
		end
	end
	return warmState.next > #tables
end

function deviceModule.warmStep(budgetMS)
	return warmStep(budgetMS)
end

-- T0084: the idle pre-warm loop builds the parsed table-class environment
-- once the corpus is warm, so the first battle never pays
-- buildTableEnvironment() on its setup clock. Idempotent: tableInstances
-- caches the environment it builds.
function deviceModule.warmTableEnv()
	local loaded, engine = pcall(defaultEngine)
	if not loaded or type(engine) ~= "table" or type(engine.tableInstances) ~= "function" then
		return false
	end
	local called = pcall(engine.tableInstances, engine)
	return called
end

local function warmTables(manifest)
	if type(manifest.tables) ~= "table" then
		return true
	end
	while not warmStep(nil) do
	end
	if warmState.failure ~= nil then
		return false, warmState.failure
	end
	return true
end

-- True only when the default engine is complete and the MRG32K3A known-answer
-- self-test passes on this device. Everything else, including a tree that
-- serves compiled stock chunks, keeps the header off. The table payloads are
-- checked for presence here and decoded at the first job (run), never on this
-- probe: the probe runs on the UI thread for the first stock request.
function deviceModule.capability()
	if capabilityState ~= nil then
		return capabilityState
	end
	capabilityState = false
	local loaded, engine = pcall(defaultEngine)
	if not loaded then
		return false
	end
	local sources, _ = probeCorpus(engine.manifest)
	if not sources then
		return false
	end
	local checked, passed = pcall(engine.capability, engine)
	if not checked then
		return false
	end
	capabilityState = passed == true
	return capabilityState
end

-- The wire job carries prepared_input; the runner reads job.input, so only
-- this wrapper is new and the caller's table is never copied (the job
-- environment deep-copies).
local function prepareWireJob(job)
	return {
		attempt_id = job.attempt_id,
		mode = job.mode,
		engine_abi = job.engine_abi,
		corpus_id = job.corpus_id,
		transform_id = job.transform_id,
		snapshot_hash = job.snapshot_hash,
		prepared_input_hash = job.prepared_input_hash,
		deadline_unix = job.deadline_unix,
		stream = job.stream,
		jit = job.jit,
		input = job.prepared_input,
	}
end

local function declinedHandle(result)
	return {
		step = function() return false end,
		result_value = function() return result end,
		status = function() return "DONE" end,
		abort = function() return result end,
	}
end

local function prepareEngine(engine)
	-- A tree that cannot serve the corpus must never run a job, even when the
	-- caller skipped the capability probe.
	local ready, readinessDetail = probeCorpus(engine.manifest)
	if not ready then
		return false, tostring(readinessDetail)
	end
	local warmed, warmDetail = warmTables(engine.manifest)
	if not warmed then
		return false, tostring(warmDetail)
	end
	return true
end

-- start is the cooperative entry: it returns the runner handle the overlay
-- steps one frame at a time. Every refusal is a finished handle so the caller
-- keeps one code path.
function deviceModule.start(job)
	if type(job) ~= "table" then
		return declinedHandle(declined("LOAD_ERROR", "job"))
	end
	local loaded, engine = pcall(defaultEngine)
	if not loaded then
		return declinedHandle(declined("LOAD_ERROR", tostring(engine)))
	end
	local ready, readinessDetail = prepareEngine(engine)
	if not ready then
		return declinedHandle(declined("LOAD_ERROR", readinessDetail))
	end
	local called, handle = pcall(engine.start, engine, prepareWireJob(job))
	if not called then
		return declinedHandle(declined("RUNTIME_ERROR", tostring(handle)))
	end
	if type(handle) ~= "table" or type(handle.step) ~= "function" then
		return declinedHandle(declined("RUNTIME_ERROR", "engine returned no handle"))
	end
	return handle
end

-- run is the blocking entry: kept for callers that do not drive a handle.
function deviceModule.run(job)
	local handle = deviceModule.start(job)
	while handle:step() do
	end
	local result = handle:result_value()
	if type(result) ~= "table" then
		return declined("RUNTIME_ERROR", "engine returned no result")
	end
	return result
end

-- finishWave runs the one full collection of a batch wave (V6 Opt E); the
-- overlay calls it when every job is uploaded or the hold aborts.
function deviceModule.finishWave()
	if cachedEngine == nil or type(cachedEngine.finishWave) ~= "function" then
		return false
	end
	return pcall(cachedEngine.finishWave, cachedEngine)
end

-- clearTableCache drops the decoded corpus rows and the runners' parsed table
-- instances; a test or a corpus switch uses it instead of restarting.
function deviceModule.clearTableCache()
	tableCache = {}
	corpusReady = nil
	probeStats = { ms = 0, files = 0 }
	warmState.manifest = nil
	warmState.next = 1
	warmState.failure = nil
	local loaded, runner = pcall(require, "app.gxb.battle.runner")
	if loaded and type(runner) == "table" and type(runner.clearTableCache) == "function" then
		pcall(runner.clearTableCache)
	end
end

local function capabilityIndex(_, key)
	if key == "capability" then
		return deviceModule.capability()
	end
	return nil
end

-- install attaches the facade to the modules the hook loaded. A module that
-- already answers run/capability (a test host) keeps its own definition.
function deviceModule.install(runner, selftest)
	if type(runner) == "table" then
		if rawget(runner, "run") == nil then
			runner.run = deviceModule.run
		end
		if rawget(runner, "start") == nil then
			runner.start = deviceModule.start
		end
		if rawget(runner, "finishWave") == nil then
			runner.finishWave = deviceModule.finishWave
		end
	end
	if type(selftest) == "table" and rawget(selftest, "capability") == nil then
		setmetatable(selftest, { __index = capabilityIndex })
	end
end

return deviceModule
