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

-- V6 T0081: the manifest pins one SHA-256 per shipped file. LuaJIT always
-- carries bit; if it is missing the corpus cannot be verified and the facade
-- stays off instead of trusting unverified bytes.
local okBit, bitLibrary = pcall(require, "bit")
local sha256Hex
if okBit and type(bitLibrary) == "table" and type(bitLibrary.bxor) == "function" then
	local band, bor, bxor, bnot = bitLibrary.band, bitLibrary.bor, bitLibrary.bxor, bitLibrary.bnot
	local rshift, lshift, tobit = bitLibrary.rshift, bitLibrary.lshift, bitLibrary.tobit
	local function rotr(value, places)
		return bor(rshift(value, places), lshift(value, 32 - places))
	end
	local constants = {
		0x428a2f98, 0x71374491, 0xb5c0fbcf, 0xe9b5dba5, 0x3956c25b, 0x59f111f1, 0x923f82a4, 0xab1c5ed5,
		0xd807aa98, 0x12835b01, 0x243185be, 0x550c7dc3, 0x72be5d74, 0x80deb1fe, 0x9bdc06a7, 0xc19bf174,
		0xe49b69c1, 0xefbe4786, 0x0fc19dc6, 0x240ca1cc, 0x2de92c6f, 0x4a7484aa, 0x5cb0a9dc, 0x76f988da,
		0x983e5152, 0xa831c66d, 0xb00327c8, 0xbf597fc7, 0xc6e00bf3, 0xd5a79147, 0x06ca6351, 0x14292967,
		0x27b70a85, 0x2e1b2138, 0x4d2c6dfc, 0x53380d13, 0x650a7354, 0x766a0abb, 0x81c2c92e, 0x92722c85,
		0xa2bfe8a1, 0xa81a664b, 0xc24b8b70, 0xc76c51a3, 0xd192e819, 0xd6990624, 0xf40e3585, 0x106aa070,
		0x19a4c116, 0x1e376c08, 0x2748774c, 0x34b0bcb5, 0x391c0cb3, 0x4ed8aa4a, 0x5b9cca4f, 0x682e6ff3,
		0x748f82ee, 0x78a5636f, 0x84c87814, 0x8cc70208, 0x90befffa, 0xa4506ceb, 0xbef9a3f7, 0xc67178f2,
	}
	sha256Hex = function(message)
		local length = #message
		local h0, h1, h2, h3 = 0x6a09e667, 0xbb67ae85, 0x3c6ef372, 0xa54ff53a
		local h4, h5, h6, h7 = 0x510e527f, 0x9b05688c, 0x1f83d9ab, 0x5be0cd19
		local schedule = {}
		local padding = 64 - ((length + 1) % 64)
		if padding < 8 then
			padding = padding + 64
		end
		local total = length + 1 + padding
		local bitLength = length * 8
		local high = math.floor(bitLength / 4294967296)
		local low = bitLength % 4294967296
		local padded = message .. string.char(0x80) .. string.rep(string.char(0), padding - 8)
			.. string.char(math.floor(high / 16777216) % 256, math.floor(high / 65536) % 256,
				math.floor(high / 256) % 256, high % 256, math.floor(low / 16777216) % 256,
				math.floor(low / 65536) % 256, math.floor(low / 256) % 256, low % 256)
		for chunkStart = 1, total, 64 do
			for index = 0, 15 do
				local offset = chunkStart + index * 4
				schedule[index] = bor(lshift(string.byte(padded, offset), 24),
					lshift(string.byte(padded, offset + 1), 16),
					lshift(string.byte(padded, offset + 2), 8),
					string.byte(padded, offset + 3))
			end
			for index = 16, 63 do
				local previous, recent = schedule[index - 15], schedule[index - 2]
				local first = bxor(rotr(previous, 7), rotr(previous, 18), rshift(previous, 3))
				local second = bxor(rotr(recent, 17), rotr(recent, 19), rshift(recent, 10))
				schedule[index] = tobit(schedule[index - 16] + first + schedule[index - 7] + second)
			end
			local a, b, c, d, e, f, g, h = h0, h1, h2, h3, h4, h5, h6, h7
			for index = 0, 63 do
				local sum1 = bxor(rotr(e, 6), rotr(e, 11), rotr(e, 25))
				local choose = bxor(band(e, f), band(bnot(e), g))
				local temp1 = tobit(h + sum1 + choose + constants[index + 1] + schedule[index])
				local sum0 = bxor(rotr(a, 2), rotr(a, 13), rotr(a, 22))
				local majority = bxor(band(a, b), band(a, c), band(b, c))
				local temp2 = tobit(sum0 + majority)
				h, g, f, e, d, c, b, a = g, f, e, tobit(d + temp1), c, b, a, tobit(temp1 + temp2)
			end
			h0, h1, h2, h3 = tobit(h0 + a), tobit(h1 + b), tobit(h2 + c), tobit(h3 + d)
			h4, h5, h6, h7 = tobit(h4 + e), tobit(h5 + f), tobit(h6 + g), tobit(h7 + h)
		end
		local out = {}
		for index, word in ipairs({ h0, h1, h2, h3, h4, h5, h6, h7 }) do
			out[index] = string.format("%08x", word < 0 and word + 4294967296 or word)
		end
		return table.concat(out)
	end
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

-- V6: the manifest pins one hash per shipped file. The probe indexes them
-- once (a table lookup, never a hash) and each file is verified on its first
-- read, so the 55 MB corpus is never hashed on the login UI thread.
local expectedHashByPath
local verifiedPaths = {}

-- V6: every read verifies its pinned hash the first time. A corpus path with no
-- entry or a mismatched byte fails the read, which the loader or warmStep turns
-- into a clean LOAD_ERROR decline.
local function readVerifiedReleaseFile(path)
	local source = readReleaseFile(path)
	if source == nil then
		return nil
	end
	if isCompiledChunk(stripBom(source)) then
		error("GXB_BATTLE_LOAD_ERROR compiled " .. path, 0)
	end
	local expected = expectedHashByPath ~= nil and expectedHashByPath[path] or nil
	if expected == nil then
		if string.sub(path, 1, #corpusRoot) == corpusRoot then
			error("GXB_BATTLE_LOAD_ERROR corpus_hash_mismatch " .. path, 0)
		end
		return source
	end
	if verifiedPaths[path] then
		return source
	end
	if sha256Hex(source) ~= expected then
		error("GXB_BATTLE_LOAD_ERROR corpus_hash_mismatch " .. path, 0)
	end
	verifiedPaths[path] = true
	return source
end

function deviceModule.read(path)
	return readVerifiedReleaseFile(path)
end

-- read_stock answers the allowlisted corpus module source; the loader compiles
-- it once per process and loads the bytecode into each job's environment.
function deviceModule.read_stock(name)
	local path = moduleRoot .. modulePath(name)
	return readVerifiedReleaseFile(path)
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
	local source = readVerifiedReleaseFile(path)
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
	if sha256Hex == nil then
		return false, "corpus_hash_unavailable"
	end
	if type(manifest.files) ~= "table" then
		return false, "manifest files"
	end
	expectedHashByPath = {}
	verifiedPaths = {}
	local corpusFiles = 0
	for _, entry in ipairs(manifest.files) do
		if type(entry) == "table" and type(entry.path) == "string" and type(entry.sha256) == "string" then
			expectedHashByPath[entry.path] = entry.sha256
			if string.sub(entry.path, 1, #corpusRoot) == corpusRoot then
				corpusFiles = corpusFiles + 1
			end
		end
	end
	if corpusFiles == 0 then
		return false, "manifest corpus files"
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
	expectedHashByPath = nil
	verifiedPaths = {}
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
