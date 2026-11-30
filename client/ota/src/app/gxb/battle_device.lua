-- CLIENT_BATTLE_ROUTE_V3 ruling 8: the device host facade (T0071).
-- The Backend hook calls app.gxb.battle.runner.run(job) and reads
-- app.gxb.battle.selftest.capability. This module installs both on the shipped
-- engine, built from device primitives only: the game's own module files and
-- data tables read through cc.FileUtils, and the game's wall clock.
--
-- The loader compiles source chunks; the corpus pins the decompiled source
-- bytes of the same release. A stock APK serves src_32/src_64 as LuaJIT
-- bytecode (base.apk assets/src_64/framework/functions.lua starts with
-- "\27LJ"), which the loader must not accept as corpus source: the capability
-- probe below turns it off before any header is sent, and run() declines
-- LOAD_ERROR instead of guessing.

local deviceModule = {}

local manifestPath = "app/gxb/battle/manifest.lua"
local tableRoot = "data/tables/"
local byteOrderMark = string.char(239, 187, 191)
local compiledChunkByte = string.char(27)

-- Stock TableParser dispatch (app/common/tables/TableParser.lua:2-11).
local indexedTables = {
	monster = true,
	partner = true,
	super_partner = true,
	activity_partner = true,
	pet = true,
}
local textTables = {
	item = true,
	model_points = true,
	battle_config = true,
	skill = true,
	buff = true,
}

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
local lastClock
local tableCache = {}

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

-- The game loads modules through package.path (UpdateScene_64.lua:1414 sets
-- "<writable>src_64/;src_64/"), so the opener follows the same search order
-- instead of a private prefix list.
local function readPath(path)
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

function deviceModule.read(path)
	local source = readPath(path)
	return source
end

function deviceModule.open(name)
	local path = modulePath(name)
	local source = readPath(path)
	if source == nil then
		return nil
	end
	return compileSource(source, "@" .. path)
end

local alphabet = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/"
local decodeValues = {}
for index = 1, #alphabet do
	decodeValues[string.sub(alphabet, index, index)] = index - 1
end

local function decodeBase64(encoded)
	encoded = string.gsub(encoded, "[^%w%+/%=]", "")
	local out = {}
	local buffer, bits = 0, 0
	for index = 1, #encoded do
		local character = string.sub(encoded, index, index)
		if character == "=" then
			break
		end
		local value = decodeValues[character]
		if value == nil then
			error("GXB_BATTLE_LOAD_ERROR base64 character", 0)
		end
		buffer = buffer * 64 + value
		bits = bits + 6
		if bits >= 8 then
			bits = bits - 8
			local byte = math.floor(buffer / 2 ^ bits)
			buffer = buffer - byte * 2 ^ bits
			out[#out + 1] = string.char(byte)
		end
	end
	return table.concat(out)
end

local function dataEnvironment()
	local environment = {
		assert = assert,
		error = error,
		ipairs = ipairs,
		next = next,
		pairs = pairs,
		pcall = pcall,
		select = select,
		tonumber = tonumber,
		tostring = tostring,
		type = type,
		unpack = unpack,
		math = math,
		string = string,
		table = table,
	}
	environment._G = environment
	return environment
end

local function loadDataChunk(source, name)
	local chunk = compileSource(stripBom(source), "@" .. name)
	setfenv(chunk, dataEnvironment())
	local loaded, value = pcall(chunk)
	if not loaded then
		error("GXB_BATTLE_LOAD_ERROR " .. name .. ": " .. tostring(value), 0)
	end
	return value
end

local function loadTableSource(name)
	local path = tableRoot .. name .. ".lua"
	local source = readPath(path)
	if source == nil then
		error("GXB_BATTLE_LOAD_ERROR missing " .. path, 0)
	end
	return loadDataChunk(source, path)
end

local function trimLine(line)
	return (string.gsub(line, "^%s*(.-)%s*$", "%1"))
end

-- Stock TableParser.decryptParse: line 1 is the display header, line 2 the
-- field names and line 3 onwards the rows; fields split on tabs, "::" is a
-- newline. The row tables are what the corpus records as NAMED rows.
local function parseTextTable(name)
	local encoded = loadTableSource(name)
	if type(encoded) ~= "string" then
		error("GXB_BATTLE_LOAD_ERROR text table " .. name .. " is not a base64 string", 0)
	end
	local text = decodeBase64(encoded)
	local number, keys, rows = 0, nil, {}
	for line in string.gmatch(text, "([^\r\n]*)[\r\n]+") do
		number = number + 1
		line = trimLine(line)
		local fields = {}
		for field in string.gmatch(line .. "\t", "([^\t]*)\t") do
			fields[#fields + 1] = field
		end
		if number == 2 then
			keys = fields
		elseif number > 2 then
			if keys == nil or #fields > #keys then
				error("GXB_BATTLE_LOAD_ERROR text table " .. name .. " row " .. (number - 2), 0)
			end
			local row = {}
			for index, value in ipairs(fields) do
				row[keys[index]] = string.gsub(value, "::", "\n")
			end
			rows[#rows + 1] = row
		end
	end
	if keys == nil then
		error("GXB_BATTLE_LOAD_ERROR text table " .. name .. " has no header", 0)
	end
	return { kind = "NAMED", rows = rows }
end

-- Stock TableParser.decryptSaveMemoryParsed: the data file returns base64 of a
-- chunk holding table.keys and table.rows keyed by row id.
local function parseIndexedTable(name)
	local encoded = loadTableSource(name)
	if type(encoded) ~= "string" then
		error("GXB_BATTLE_LOAD_ERROR indexed table " .. name .. " is not a base64 string", 0)
	end
	local data = loadDataChunk(decodeBase64(encoded), tableRoot .. name .. ".payload")
	if type(data) ~= "table" or type(data.keys) ~= "table" or type(data.rows) ~= "table" then
		error("GXB_BATTLE_LOAD_ERROR indexed table " .. name .. " shape", 0)
	end
	local keys = {}
	for field, index in pairs(data.keys) do
		keys[field] = index
	end
	local ids = {}
	for id in pairs(data.rows) do
		ids[#ids + 1] = id
	end
	table.sort(ids)
	local rows = {}
	for _, id in ipairs(ids) do
		local row = data.rows[id]
		-- monster.lua keeps every row as a quoted "return {...}" chunk.
		if type(row) == "string" then
			row = loadDataChunk(row, tableRoot .. name .. ".row")
		end
		if type(row) ~= "table" then
			error("GXB_BATTLE_LOAD_ERROR indexed table " .. name .. " row", 0)
		end
		rows[#rows + 1] = row
	end
	return { kind = "INDEXED", keys = keys, rows = rows }
end

-- Stock TableParser's generated branch: return { keys = {...}, rows = {...} }
-- with "::" meaning a newline.
local function parseNamedTable(name)
	local data = loadTableSource(name)
	if type(data) ~= "table" or type(data.keys) ~= "table" or type(data.rows) ~= "table" then
		error("GXB_BATTLE_LOAD_ERROR named table " .. name .. " shape", 0)
	end
	local rows = {}
	for _, values in ipairs(data.rows) do
		local row = {}
		for index, field in ipairs(data.keys) do
			local value = values[index]
			if type(value) ~= "string" then
				error("GXB_BATTLE_LOAD_ERROR named table " .. name .. " value", 0)
			end
			row[field] = string.gsub(value, "::", "\n")
		end
		rows[#rows + 1] = row
	end
	return { kind = "NAMED", rows = rows }
end

local function parseTable(name)
	if indexedTables[name] then
		return parseIndexedTable(name)
	end
	if textTables[name] then
		return parseTextTable(name)
	end
	return parseNamedTable(name)
end

function deviceModule.tables(name)
	name = (string.gsub(name, "%.lua$", ""))
	local cached = tableCache[name]
	if cached == nil then
		cached = parseTable(name)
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
		open = deviceModule.open,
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

local function probeSources()
	for _, name in ipairs(readinessModules) do
		local path = modulePath(name)
		local source = readPath(path)
		if source == nil then
			return false, "missing " .. path
		end
		if isCompiledChunk(source) then
			return false, "compiled " .. path
		end
	end
	return true
end

-- warmTables parses every data table the corpus manifest lists, with host JIT
-- on, so a job builds its own table classes from the cached raw rows instead of
-- paying the 22 MB monster decode inside the job budget.
local function warmTables(manifest)
	if type(manifest.tables) ~= "table" then
		return true
	end
	for _, name in ipairs(manifest.tables) do
		if type(name) == "string" then
			local loaded = pcall(deviceModule.tables, name)
			if not loaded then
				return false, "table " .. name
			end
		end
	end
	return true
end

-- True only when the default engine is complete and the MRG32K3A known-answer
-- self-test passes on this device. Everything else, including a tree that
-- serves compiled stock chunks, keeps the header off.
function deviceModule.capability()
	if capabilityState ~= nil then
		return capabilityState
	end
	capabilityState = false
	local loaded, engine = pcall(defaultEngine)
	if not loaded then
		return false
	end
	local sources, _ = probeSources()
	if not sources then
		return false
	end
	local warmed, _ = warmTables(engine.manifest)
	if not warmed then
		return false
	end
	local checked, passed = pcall(engine.capability, engine)
	if not checked then
		return false
	end
	capabilityState = passed == true
	return capabilityState
end

-- run is the module-level entry the Backend hook calls. The wire job carries
-- prepared_input; the runner reads job.input, so only this wrapper is new and
-- the caller's table is never copied (the job environment deep-copies).
function deviceModule.run(job)
	if type(job) ~= "table" then
		return declined("LOAD_ERROR", "job")
	end
	local loaded, engine = pcall(defaultEngine)
	if not loaded then
		return declined("LOAD_ERROR", tostring(engine))
	end
	local prepared = {
		attempt_id = job.attempt_id,
		mode = job.mode,
		engine_abi = job.engine_abi,
		corpus_id = job.corpus_id,
		transform_id = job.transform_id,
		snapshot_hash = job.snapshot_hash,
		prepared_input_hash = job.prepared_input_hash,
		deadline_unix = job.deadline_unix,
		stream = job.stream,
		input = job.prepared_input,
	}
	local called, result = pcall(engine.run, engine, prepared)
	if not called then
		return declined("RUNTIME_ERROR", tostring(result))
	end
	if type(result) ~= "table" then
		return declined("RUNTIME_ERROR", "engine returned no result")
	end
	return result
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
	if type(runner) == "table" and rawget(runner, "run") == nil then
		runner.run = deviceModule.run
	end
	if type(selftest) == "table" and rawget(selftest, "capability") == nil then
		setmetatable(selftest, { __index = capabilityIndex })
	end
end

return deviceModule
