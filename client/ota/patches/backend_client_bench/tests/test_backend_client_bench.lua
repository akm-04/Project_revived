-- SIMULATED host test for the L2 phase-timing harness patch (T0074): compose
-- stock Backend.lua with backend_client_battle, backend_client_bench and
-- backend_http_poll, deliver MID 9902 pushes, and prove one-at-a-time execution,
-- exact MID 9903 bodies, stock-push transparency, the absent-module decline and
-- the logout/background abandonment.

local STOCK_PATH = assert(os.getenv("GXB_STOCK_BACKEND"), "GXB_STOCK_BACKEND required")
local PATCH_ROOT = os.getenv("GXB_BACKEND_PATCH_ROOT") or "client/ota/patches"
local BENCH_PATCH = os.getenv("GXB_BACKEND_CLIENT_BENCH_PATCH") or (PATCH_ROOT .. "/backend_client_bench")

local STATE = {
	assertions = 0,
	device = nil,
	deviceCalls = {},
	deviceCallsAt = {},
	dispatch = {},
	errorLogs = {},
}

local function ok(condition, message)
	if not condition then
		error("FAIL: " .. message, 2)
	end
	STATE.assertions = STATE.assertions + 1
	print("PASS " .. message)
end

local function readFile(path)
	local handle = assert(io.open(path, "rb"), "cannot read " .. tostring(path))
	local text = handle:read("*a")
	handle:close()
	if string.sub(text, 1, 3) == string.char(239, 187, 191) then
		text = string.sub(text, 4)
	end
	return text
end

local function normalize(text)
	return (string.gsub(string.gsub(text, "\r\n", "\n"), "\r", "\n"))
end

local function replacePlain(text, needle, replacement)
	local first, last = string.find(text, needle, 1, true)
	if first == nil then
		return text
	end
	return string.sub(text, 1, first - 1) .. replacement .. string.sub(text, last + 1)
end

-- Mirrors internal/application/otabuild/patches.go for the registered kinds.
local function applyPatch(source, directory)
	local definition = cjson.decode(readFile(directory .. "/patch.json"))
	ok(definition.target == "app/common/network/Backend.lua", directory .. " targets Backend.lua")
	local overlay = normalize(readFile(directory .. "/" .. definition.insert))
	for placeholder, replacement in pairs(definition.substitutions or {}) do
		overlay = replacePlain(overlay, placeholder, replacement)
	end
	if definition.kind == "replace_exact" then
		local anchor = normalize(definition.anchor)
		local first, last = string.find(source, anchor, 1, true)
		assert(first, "anchor missing in " .. directory)
		assert(string.find(source, anchor, last + 1, true) == nil, "anchor not unique in " .. directory)
		return string.sub(source, 1, first - 1) .. overlay .. string.sub(source, last + 1)
	end
	if definition.kind == "insert_before_final_return" then
		local anchor = normalize(definition.anchor)
		local prefix, suffix = string.match(source, "^(.*)\n" .. anchor .. "(.-)$")
		assert(prefix, "final anchor missing in " .. directory)
		local inserted = string.gsub(overlay, "\n+$", "")
		return prefix .. "\n" .. inserted .. "\n\n" .. anchor .. suffix
	end
	error("unknown patch kind " .. tostring(definition.kind) .. " in " .. directory)
end

local BACKEND_PATCH_NAMES = {
	"backend_client_battle",
	"backend_client_bench",
	"backend_http_poll",
}

local function patchedStockSource()
	table.sort(BACKEND_PATCH_NAMES)
	local source = normalize(readFile(STOCK_PATH))
	for _, name in ipairs(BACKEND_PATCH_NAMES) do
		local directory = PATCH_ROOT .. "/" .. name
		if name == "backend_client_bench" then
			directory = BENCH_PATCH
		end
		source = applyPatch(source, directory)
	end
	return source
end

local PATCHED_SOURCE = patchedStockSource()
ok(string.find(PATCHED_SOURCE, "gxbBenchAccept", 1, true) ~= nil, "client bench overlay is composed")
ok(string.find(PATCHED_SOURCE, "gxbBattleIntercept", 1, true) ~= nil, "client-battle hook is composed before the bench overlay")

-- Host -----------------------------------------------------------------------
local scheduler = { now = 0, nextId = 1, tasks = {} }
function scheduler.performWithDelayGlobal(callback, delay)
	local id = scheduler.nextId
	scheduler.nextId = id + 1
	scheduler.tasks[id] = { at = scheduler.now + delay, callback = callback }
	return id
end
function scheduler.unscheduleGlobal(id)
	scheduler.tasks[id] = nil
end
function scheduler.advance(seconds)
	local target = scheduler.now + (seconds or 0)
	while true do
		local chosen, chosenID
		for id, task in pairs(scheduler.tasks) do
			if task.at <= target and (chosen == nil or task.at < chosen.at or (task.at == chosen.at and id < chosenID)) then
				chosen, chosenID = task, id
			end
		end
		if chosen == nil then
			break
		end
		scheduler.tasks[chosenID] = nil
		scheduler.now = chosen.at
		chosen.callback()
	end
	scheduler.now = target
end

import = function()
	return scheduler
end

class = function(name)
	local created = { __cname = name }
	created.__index = created
	function created.new(...)
		local instance = setmetatable({}, created)
		if instance.ctor then
			instance:ctor(...)
		end
		return instance
	end
	return created
end

handler = function(target, callback)
	return function(...)
		return callback(target, ...)
	end
end

local nextMid = 90000
local eventListeners = {}
local eventDispatcher = {
	dispatchEvent = function(_, event)
		STATE.dispatch[#STATE.dispatch + 1] = event
	end,
	addEventListener = function(_, name, callback)
		eventListeners[name] = eventListeners[name] or {}
		table.insert(eventListeners[name], callback)
	end,
}

local function fireBackground()
	for _, callback in ipairs(eventListeners.APP_ENTER_BACKGROUND or {}) do
		callback()
	end
end

local RETRIEVE_MID

xyd = {
	tables = {
		translation = { translation = function(_, key) return tostring(key) end },
		misc = { webAPIURL = "http://fallback.example:1234/engine" },
		message = { getContent = function() return nil end },
	},
	mid = setmetatable({}, { __index = function(table, key)
		nextMid = nextMid + 1
		rawset(table, key, nextMid)
		return nextMid
	end }),
	event = setmetatable({}, { __index = function(table, key)
		local value = "EVENT:" .. tostring(key)
		rawset(table, key, value)
		return value
	end }),
	error = { OK = 0, ERROR = 1 },
	EventDispatcher = { get = function() return eventDispatcher end },
	serverUrl = "https://engine.example/engine",
	getVersionName = function() return "1.631.0" end,
	version = function() return "1.631.0" end,
	isChatRoomMessage = function() return false end,
	isGMOperation = function() return false end,
}
local modelProxy = setmetatable({}, { __index = function() return function() end end })
xyd.ModelType = setmetatable({}, { __index = function(table, key)
	rawset(table, key, key)
	return key
end })
xyd.ModelManager = { get = function()
	return { loadModel = function() return modelProxy end }
end }
xyd.ServerTime = { get = function()
	return { resetServerTime = function() end }
end }
xyd.FunctionID = setmetatable({}, { __index = function(table, key)
	rawset(table, key, key)
	return key
end })
xyd.CommonAlertType = { ONE_BTN = 1, TWO_BTN = 2 }
xyd.CommonAlertWindow = { open = function() end }
xyd.exitProgram = function() end
xyd.LoadingProxy = { get = function()
	return {
		addLoading = function() end,
		removeLoading = function() end,
		reset = function() end,
	}
end }
xyd.db = { errorLog = { add = function(_, message)
	STATE.errorLogs[#STATE.errorLogs + 1] = message
end } }
restart_game = function() end

RETRIEVE_MID = xyd.mid.RETRIEVE_TOKEN

json = { encode = cjson.encode, decode = cjson.decode }
device = { platform = "android" }

local URL_ENCODE_BYTES = {}
local URL_DECODE_BYTES = {}
for byte = 0, 255 do
	URL_ENCODE_BYTES[string.char(byte)] = string.format("%%%02X", byte)
	URL_DECODE_BYTES[string.format("%02X", byte)] = string.char(byte)
	URL_DECODE_BYTES[string.format("%02x", byte)] = string.char(byte)
end
function string.urlencode(text)
	text = string.gsub(tostring(text), "\n", "\r\n")
	text = string.gsub(text, "([^%w%.%- ])", URL_ENCODE_BYTES)
	return (string.gsub(text, " ", "+"))
end
function string.urldecode(text)
	text = string.gsub(text, "+", " ")
	text = string.gsub(text, "%%(%x%x)", URL_DECODE_BYTES)
	return (string.gsub(text, "\r\n", "\n"))
end

cc = {
	Application = { getInstance = function() return { getTargetPlatform = function() return 0 end } end },
	kCCHTTPRequestAcceptEncodingGzip = 1,
	mvc = { AppBase = { APP_ENTER_BACKGROUND_EVENT = "APP_ENTER_BACKGROUND" } },
}

local httpRequests = {}
local function newRequest(callback, url, method)
	local request = { callback = callback, url = url, method = method, postValues = {}, headers = {} }
	function request:retain() end
	function request:release() end
	function request:addPOSTValue(name, value)
		self.postValues[name] = value
	end
	function request:addRequestHeader(header)
		self.headers[#self.headers + 1] = header
	end
	function request:setHeaders(headers)
		for _, header in ipairs(headers) do
			self.headers[#self.headers + 1] = header
		end
	end
	function request:setAcceptEncoding(encoding)
		self.acceptEncoding = encoding
	end
	function request:setTimeout(seconds)
		self.timeout = seconds
	end
	function request:start()
		self.started = true
	end
	function request:getResponseStatusCode()
		return self.status
	end
	function request:getResponseString()
		return self.response
	end
	function request:complete(response, status)
		self.response = cjson.encode(response or {})
		self.status = status or 200
		self.done = true
		self.callback({ name = "completed", request = self })
	end
	function request:fail()
		self.done = true
		self.callback({ name = "failed", request = self })
	end
	httpRequests[#httpRequests + 1] = request
	return request
end
network = {
	createHTTPRequest = function(callback, url, method)
		return newRequest(callback, url, method)
	end,
}

local function requestPayload(request)
	local encoded = request.postValues.payload
	assert(type(encoded) == "string", "request has no payload")
	return cjson.decode(string.urldecode(encoded))
end

local function findUploads(startIndex, benchID)
	local uploads = {}
	for index = startIndex + 1, #httpRequests do
		local payload = requestPayload(httpRequests[index])
		if payload.mid == 9903 and (benchID == nil or payload.bench_id == benchID) then
			uploads[#uploads + 1] = { request = httpRequests[index], body = payload }
		end
	end
	return uploads
end

-- Bench fixtures --------------------------------------------------------------
local CORPUS = string.rep("ab", 32)
local BENCH_ID = string.rep("cd", 16)

local function benchJob(index, overrides)
	local job = {
		attempt_id = string.format("11111111-1111-4111-8111-%012d", index),
		mode = "TOP_FLOOR",
		engine_abi = "GXB_CLIENT_ENGINE_V1",
		corpus_id = CORPUS,
		transform_id = "NONE",
		snapshot_hash = string.rep("ab", 32),
		prepared_input_hash = string.rep("ef", 32),
		prepared_input = { os_time = 1700000000, team_a = {}, waves_b = {} },
		stream = { policy = "MRG32K3A_CLIENT_V1", seed = { 1, 2, 3, 4, 5, 6 } },
		deadline_unix = 1800000000,
		bench_id = BENCH_ID,
		job_index = index,
	}
	for key, value in pairs(overrides or {}) do
		job[key] = value
	end
	return job
end

local function installDevice(present)
	package.loaded["app.gxb.battle_device"] = nil
	package.preload["app.gxb.battle_device"] = nil
	if not present then
		return
	end
	package.preload["app.gxb.battle_device"] = function()
		return {
			run = function(job)
				STATE.deviceCalls[#STATE.deviceCalls + 1] = job.job_index
				STATE.deviceCallsAt[#STATE.deviceCallsAt + 1] = scheduler.now
				if STATE.device ~= nil then
					return STATE.device(job)
				end
				return {
					result = "UPLOADED",
					outcome = { star = 2, timed_out = false, frames = 300 + job.job_index, report_error = false },
					report = '{"job":' .. tostring(job.job_index) .. "}",
					draws = 10 + job.job_index,
					reseeds = job.job_index,
					engine_ms = 456,
				}
			end,
		}
	end
end

local function buildBackend(options)
	options = options or {}
	STATE.deviceCalls = {}
	STATE.deviceCallsAt = {}
	STATE.dispatch = {}
	STATE.errorLogs = {}
	installDevice(options.device ~= false)
	local chunk, loadError = loadstring(PATCHED_SOURCE, "@patched-Backend.lua")
	assert(chunk, tostring(loadError))
	local loaded, Backend = pcall(chunk)
	assert(loaded, tostring(Backend))
	local backend = Backend.new()
	backend.token_ = "token-1"
	backend.region_ = 1
	backend.socket_ = { tag = "main" }
	return backend
end

local function deliverPush(backend, data)
	backend:onSocketMessage_(backend.socket_, 9902, data)
end

local function completeUpload(upload)
	upload.request:complete({ state = "STORED" }, 200)
end

-- 1. One push runs its jobs strictly one at a time ---------------------------
do
	local backend = buildBackend()
	local before = #httpRequests
	deliverPush(backend, { bench_id = BENCH_ID, jit = "on", jobs = { benchJob(0), benchJob(1), benchJob(2) } })
	ok(#STATE.deviceCalls == 0, "a push does not run a job synchronously")
	scheduler.advance(0)
	ok(#STATE.deviceCalls == 1 and STATE.deviceCalls[1] == 0, "the first job runs on the first tick")
	local uploads = findUploads(before, BENCH_ID)
	ok(#uploads == 1 and uploads[1].body.job_index == 0, "the first result uploads before the second job runs")
	completeUpload(uploads[1])
	scheduler.advance(1)
	ok(#STATE.deviceCalls == 2 and STATE.deviceCalls[2] == 1, "the second job runs only after the first upload")
	uploads = findUploads(before, BENCH_ID)
	ok(#uploads == 2 and uploads[2].body.job_index == 1, "the second result uploads")
	completeUpload(uploads[2])
	scheduler.advance(1)
	ok(#STATE.deviceCalls == 3 and STATE.deviceCalls[3] == 2, "the third job runs third")
	uploads = findUploads(before, BENCH_ID)
	completeUpload(uploads[3])
	scheduler.advance(1)
	ok(#findUploads(before, BENCH_ID) == 3, "no extra upload follows the last job")
	ok(#STATE.deviceCalls == 3, "the queue is empty")
end

-- 2. The MID 9903 body is exact ---------------------------------------------
do
	local backend = buildBackend()
	local before = #httpRequests
	deliverPush(backend, { bench_id = BENCH_ID, jit = "off", jobs = { benchJob(1) } })
	scheduler.advance(0)
	local uploads = findUploads(before, BENCH_ID)
	ok(#uploads == 1, "one job one upload")
	local body = uploads[1].body
	ok(body.mid == 9903 and body.result == "UPLOADED", "the upload is an UPLOADED MID 9903 body")
	ok(body.bench_id == BENCH_ID and body.job_index == 1, "the upload names its run and index")
	ok(body.outcome.star == 2 and body.outcome.timed_out == false and body.outcome.frames == 301 and body.outcome.report_error == false, "the outcome is complete")
	ok(body.frames == 301, "the top-level frame count matches the outcome")
	ok(body.report_sha256 == "5215efa2ea7c0a019e97851bd2c5cd1fb1371560be56e833ebebea4292ceb32c", "the report hash is the canonical report's SHA-256")
	ok(body.draws == 11 and body.reseeds == 1, "draws and reseeds are carried")
	ok(body.engine_ms == 456, "the engine duration is carried")
	ok(type(body.wall_ms) == "number" and body.wall_ms >= 0, "the wall duration is carried")
	ok(type(body.memory_kb_before) == "number" and type(body.memory_kb_after) == "number", "memory before and after are carried")
	ok(body.jit == "unknown" and body.prefix == "src_32", "a device that reports no execution state is labelled unknown")
	ok(body.clock_source == "os.clock", "without a socket module the durations are labelled as os.clock")
	ok(body.jit_version == "" and body.arch == "", "a runtime without a jit table sends empty runtime labels")
	ok(body.device == "platform:0", "the device string falls back to the stock platform")
	ok(body.decline_reason == nil and body.report == nil, "the report never leaves the phone")
	ok(body.report_probe ~= nil and body.report_probe.bytes == 9 and body.report_probe.chunk == 512, "the report probe carries the report length and chunk size")
	ok(#body.report_probe.chunks == 1 and body.report_probe.chunks[1] == body.report_sha256, "one chunk hashes the whole short report")
	ok(body.report_probe.self_test == "41edece42d63e8d9bf515a9ba6932e1c20cbc9f5a5d134645adb5db1b9737ea3", "the probe self-test hashes the fixed 1000-byte vector")
end

-- 2a. A runtime with a jit table reports its real state and labels ----------
do
	jit = {
		status = function() return true end,
		version = "LuaJIT 2.1.0-beta3",
		arch = "arm64",
	}
	local backend = buildBackend()
	local before = #httpRequests
	deliverPush(backend, { bench_id = BENCH_ID, jit = "on", jobs = { benchJob(0) } })
	scheduler.advance(0)
	local body = findUploads(before, BENCH_ID)[1].body
	ok(body.jit ~= "on", "the restored host JIT state is not reported as the job's execution state")
	ok(body.jit_version == "LuaJIT 2.1.0-beta3", "the LuaJIT version is carried")
	ok(body.arch == "arm64" and body.prefix == "src_64", "the architecture is carried and selects the 64-bit prefix")
	jit = nil
end

-- 2b. A multi-block report hashes exactly ------------------------------------
do
	STATE.device = function()
		return {
			result = "UPLOADED",
			outcome = { star = 1, timed_out = false, frames = 10, report_error = false },
			report = string.rep("x", 200),
			draws = 1,
			reseeds = 0,
			engine_ms = 12,
		}
	end
	local backend = buildBackend()
	local before = #httpRequests
	deliverPush(backend, { bench_id = BENCH_ID, jit = "on", jobs = { benchJob(0) } })
	scheduler.advance(0)
	local body = findUploads(before, BENCH_ID)[1].body
	ok(body.report_sha256 == "aa20c23e3201834050679e1d88941b9a6fed0557c9a705cb2c315e2e63fd486d", "a multi-block report hashes to its SHA-256")
	STATE.device = nil
end

-- 2c. A multi-chunk report probe hashes every chunk in order -----------------
do
	STATE.device = function()
		return {
			result = "UPLOADED",
			outcome = { star = 1, timed_out = false, frames = 10, report_error = false },
			report = string.rep("y", 1200),
			draws = 1,
			reseeds = 0,
			engine_ms = 12,
		}
	end
	local backend = buildBackend()
	local before = #httpRequests
	deliverPush(backend, { bench_id = BENCH_ID, jit = "on", jobs = { benchJob(0) } })
	scheduler.advance(0)
	local body = findUploads(before, BENCH_ID)[1].body
	ok(body.report_sha256 == "7f5ece5f54f59c8e781ccd2cca65b73942c0e7db43447745f7087bc74bca977f", "the 1200-byte report hashes to its SHA-256")
	ok(body.report_probe.bytes == 1200 and body.report_probe.chunk == 512, "the probe carries the 1200-byte length and 512-byte chunks")
	ok(#body.report_probe.chunks == 3, "1200 bytes split into three chunk digests")
	ok(body.report_probe.chunks[1] == "77be3402a15772f0f72b8add6de2883bc25f25e3212da9765d038c7118c42624" and
		body.report_probe.chunks[2] == "77be3402a15772f0f72b8add6de2883bc25f25e3212da9765d038c7118c42624" and
		body.report_probe.chunks[3] == "e56551531bd4da8c29633e4e2c34481341ce7ce51c0b720ae17361989812000b",
		"each chunk digest matches its own bytes")
	STATE.device = nil
end

-- 3. A stock push is untouched ----------------------------------------------
do
	local backend = buildBackend()
	local before = #httpRequests
	deliverPush(backend, { bench_id = BENCH_ID, jit = "on", jobs = { benchJob(0) } })
	scheduler.advance(0)
	completeUpload(findUploads(before, BENCH_ID)[1])
	backend:onSocketMessage_(backend.socket_, xyd.mid.WORLD_NOTICE, { msg = "stock" })
	ok(#STATE.dispatch > 0, "a stock push still reaches the stock dispatcher")
	local last = STATE.dispatch[#STATE.dispatch]
	ok(last.params.msg == "stock", "the stock payload is untouched")
	ok(#STATE.deviceCalls == 1, "a stock push runs no bench job")
end

-- 4. An absent device module declines with LOAD_ERROR -----------------------
do
	local backend = buildBackend({ device = false })
	local before = #httpRequests
	deliverPush(backend, { bench_id = BENCH_ID, jit = "on", jobs = { benchJob(0) } })
	scheduler.advance(0)
	local uploads = findUploads(before, BENCH_ID)
	ok(#uploads == 1, "an absent module still answers")
	local body = uploads[1].body
	ok(body.result == "DECLINED" and body.decline_reason == "LOAD_ERROR", "an absent module declines LOAD_ERROR")
	ok(body.outcome == nil and body.report_sha256 == nil and body.draws == nil and body.reseeds == nil and body.report_probe == nil, "a decline carries no result fields")
end

-- 5. A logout drops the run --------------------------------------------------
do
	local backend = buildBackend()
	local before = #httpRequests
	deliverPush(backend, { bench_id = BENCH_ID, jit = "on", jobs = { benchJob(0), benchJob(1) } })
	scheduler.advance(0)
	ok(#STATE.deviceCalls == 1, "the first job started")
	local first = findUploads(before, BENCH_ID)[1]
	backend:webRequest_(RETRIEVE_MID, {}, function() end, nil, true, false)
	completeUpload(first)
	scheduler.advance(5)
	ok(#STATE.deviceCalls == 1, "a logout stops the remaining jobs")
	ok(#findUploads(before, BENCH_ID) == 1, "a logout uploads no stale result")
	local pending = httpRequests[#httpRequests]
	pending:complete({ token = "t", region = 1 }, 200)
	scheduler.advance(5)
	ok(#STATE.deviceCalls == 1, "the abandoned run stays abandoned")
end

-- 6. Backgrounding drops the run ---------------------------------------------
do
	local backend = buildBackend()
	local before = #httpRequests
	deliverPush(backend, { bench_id = BENCH_ID, jit = "on", jobs = { benchJob(0), benchJob(1) } })
	scheduler.advance(0)
	fireBackground()
	local first = findUploads(before, BENCH_ID)[1]
	completeUpload(first)
	scheduler.advance(5)
	ok(#STATE.deviceCalls == 1, "a background switch stops the remaining jobs")
end

-- 7. A second push for the same run appends without re-running ---------------
do
	local backend = buildBackend()
	local before = #httpRequests
	deliverPush(backend, { bench_id = BENCH_ID, jit = "on", jobs = { benchJob(0) } })
	scheduler.advance(0)
	deliverPush(backend, { bench_id = BENCH_ID, jit = "on", jobs = { benchJob(1), benchJob(0) } })
	completeUpload(findUploads(before, BENCH_ID)[1])
	scheduler.advance(1)
	completeUpload(findUploads(before, BENCH_ID)[2])
	scheduler.advance(1)
	ok(#STATE.deviceCalls == 2, "a duplicate index is not run twice")
	ok(STATE.deviceCalls[1] == 0 and STATE.deviceCalls[2] == 1, "the appended job runs in order")
end

-- 8. A refused push is reported through the client log upload ----------------
do
	local backend = buildBackend()
	deliverPush(backend, { bench_id = "not-a-bench-id" })
	ok(#STATE.errorLogs == 1 and string.find(STATE.errorLogs[1], "GXB_BENCH push refused", 1, true) ~= nil,
		"a refused push is reported through the client log upload")
end

-- 9. A declined job is reported with its reason ------------------------------
do
	STATE.device = function()
		return { result = "DECLINED", decline_reason = "LOAD_ERROR" }
	end
	local backend = buildBackend()
	local before = #httpRequests
	deliverPush(backend, { bench_id = BENCH_ID, jit = "on", jobs = { benchJob(0) } })
	scheduler.advance(0)
	ok(#findUploads(before, BENCH_ID) == 1, "a declined job still answers")
	ok(#STATE.errorLogs == 1 and string.find(STATE.errorLogs[1], "job declined", 1, true) ~= nil and
		string.find(STATE.errorLogs[1], "LOAD_ERROR", 1, true) ~= nil,
		"a declined job is reported with its reason")
	ok(string.find(STATE.errorLogs[1], "prepared", 1, true) == nil, "the report never carries a prepared input")
	STATE.device = nil
end

-- 10. A refused upload is reported -------------------------------------------
do
	local backend = buildBackend()
	local before = #httpRequests
	deliverPush(backend, { bench_id = BENCH_ID, jit = "on", jobs = { benchJob(0) } })
	scheduler.advance(0)
	local upload = findUploads(before, BENCH_ID)[1]
	upload.request:complete({ error_code = 35028 }, 400)
	scheduler.advance(1)
	ok(#STATE.errorLogs == 1 and string.find(STATE.errorLogs[1], "upload refused", 1, true) ~= nil,
		"a refused upload is reported through the client log upload")
end

-- 11. A job that throws never stalls the run ---------------------------------
do
	local backend = buildBackend()
	deliverPush(backend, { bench_id = BENCH_ID, jit = "on", jobs = { benchJob(0), benchJob(1) } })
	local stockWebRequest = backend.webRequest_
	function backend:webRequest_(mid, ...)
		if mid == 9903 then
			error("upload body exploded")
		end
		return stockWebRequest(self, mid, ...)
	end
	scheduler.advance(0)
	ok(#STATE.deviceCalls == 2, "a job that throws still lets the next job run")
	ok(#STATE.errorLogs == 2 and string.find(STATE.errorLogs[1], "job failed", 1, true) ~= nil,
		"a job that throws is reported")
	backend.webRequest_ = stockWebRequest
end

-- 2f. The execution state and clock label are the job's, not the host's or
-- the push's (T51 A-261, A-260). The shipped runner turns JIT off inside
-- every slice and reports that state; a push that asks for on does not change
-- what ran, and the runtime is restored afterwards.
do
	STATE.device = function()
		return {
			result = "UPLOADED",
			jit = "off",
			outcome = { star = 1, timed_out = false, frames = 10, report_error = false },
			report = "{}",
			draws = 1,
			reseeds = 0,
			engine_ms = 12,
		}
	end
	package.loaded["socket"] = nil
	package.preload["socket"] = function()
		return { gettime = function() return os.clock() end }
	end
	local backend = buildBackend()
	local before = #httpRequests
	deliverPush(backend, { bench_id = BENCH_ID, jit = "on", jobs = { benchJob(0) } })
	scheduler.advance(0)
	local body = findUploads(before, BENCH_ID)[1].body
	ok(body.jit == "off", "the result labels the state the job ran under, not the restored host state or the requested push")
	ok(body.clock_source == "socket.gettime", "with a socket module the durations are labelled as socket.gettime wall time")
	STATE.device = nil
	package.loaded["socket"] = nil
	package.preload["socket"] = nil
end

-- 12. A mismatch request uploads the retained full report, then the run goes on
do
	STATE.device = function()
		return {
			result = "UPLOADED",
			outcome = { star = 1, timed_out = false, frames = 10, report_error = false },
			report = "mismatch-report",
			draws = 1,
			reseeds = 0,
			engine_ms = 12,
		}
	end
	local backend = buildBackend()
	local before = #httpRequests
	deliverPush(backend, { bench_id = BENCH_ID, jit = "on", jobs = { benchJob(0), benchJob(1) } })
	scheduler.advance(0)
	local uploads = findUploads(before, BENCH_ID)
	ok(#uploads == 1 and uploads[1].body.result == "UPLOADED", "the result upload precedes the evidence request")
	local resultHash = uploads[1].body.report_sha256
	uploads[1].request:complete({ state = "STORED", report_requested = { 0 } }, 200)
	uploads = findUploads(before, BENCH_ID)
	ok(#uploads == 2, "a named mismatch uploads the full report")
	local evidence = uploads[2].body
	ok(evidence.result == "REPORT" and evidence.job_index == 0, "the evidence upload names its job")
	ok(evidence.report_bytes == #"mismatch-report" and evidence.report_data == "mismatch-report", "the evidence carries the full report")
	ok(evidence.report_sha256 == resultHash, "the evidence carries the same report hash as the result")
	ok(evidence.report_chunk_index == 0 and evidence.report_chunk_count == 1, "a short report is one chunk")
	completeUpload(uploads[2])
	scheduler.advance(1)
	ok(#STATE.deviceCalls == 2 and STATE.deviceCalls[2] == 1, "the next job runs after the evidence upload")
end

-- 13. No named job uploads no evidence and the bench still finishes
do
	local backend = buildBackend()
	local before = #httpRequests
	deliverPush(backend, { bench_id = BENCH_ID, jit = "on", jobs = { benchJob(0), benchJob(1) } })
	scheduler.advance(0)
	completeUpload(findUploads(before, BENCH_ID)[1])
	scheduler.advance(1)
	ok(#STATE.deviceCalls == 2, "a reply with no report_requested keeps the run going")
	ok(#findUploads(before, BENCH_ID) == 2, "no evidence upload follows an unrequested result")
	completeUpload(findUploads(before, BENCH_ID)[2])
	scheduler.advance(1)
	ok(#findUploads(before, BENCH_ID) == 2, "the run ends without evidence uploads")
end

-- 14. A long report is uploaded in fixed chunks in order
do
	local report = string.rep("m", 70000)
	STATE.device = function()
		return {
			result = "UPLOADED",
			outcome = { star = 1, timed_out = false, frames = 10, report_error = false },
			report = report,
			draws = 1,
			reseeds = 0,
			engine_ms = 12,
		}
	end
	local backend = buildBackend()
	local before = #httpRequests
	deliverPush(backend, { bench_id = BENCH_ID, jit = "on", jobs = { benchJob(0) } })
	scheduler.advance(0)
	local uploads = findUploads(before, BENCH_ID)
	uploads[1].request:complete({ state = "STORED", report_requested = { 0 } }, 200)
	uploads = findUploads(before, BENCH_ID)
	ok(#uploads == 2 and uploads[2].body.result == "REPORT", "the first evidence chunk is sent")
	ok(uploads[2].body.report_chunk_count == 3 and uploads[2].body.report_chunk_index == 0 and #uploads[2].body.report_data == 32768,
		"a 70000-byte report splits into three 32768-byte chunks")
	uploads[2].request:complete({ state = "STORED" }, 200)
	uploads = findUploads(before, BENCH_ID)
	ok(#uploads == 3 and uploads[3].body.report_chunk_index == 1 and #uploads[3].body.report_data == 32768,
		"the second chunk follows the first acknowledgement")
	uploads[3].request:complete({ state = "STORED" }, 200)
	uploads = findUploads(before, BENCH_ID)
	ok(#uploads == 4 and uploads[4].body.report_chunk_index == 2 and #uploads[4].body.report_data == 70000 - 2 * 32768,
		"the final chunk carries the remainder")
	uploads[4].request:complete({ state = "STORED" }, 200)
	scheduler.advance(1)
	ok(#findUploads(before, BENCH_ID) == 4, "no upload follows the last chunk")
	STATE.device = nil
end

-- T0137: a delivery-throughput push is handed to the backend_client_battle
-- overlay's runner/outbox and never to this timing bench's device facade or
-- MID 9903 wire. An absent battle overlay refuses the push visibly.
do
	local backend = buildBackend()
	ok(type(xyd.__gxbBattleDeliveryBench) == "function", "the battle overlay's delivery entry point is composed")
	local original = xyd.__gxbBattleDeliveryBench
	local calls = {}
	xyd.__gxbBattleDeliveryBench = function(receivedBackend, data)
		calls[#calls + 1] = { backend = receivedBackend, data = data }
		return true
	end
	local before = #httpRequests
	deliverPush(backend, { bench_id = BENCH_ID, jit = "off", kind = "delivery", total_jobs = 1, jobs = { benchJob(0) } })
	ok(#calls == 1 and calls[1].data.bench_id == BENCH_ID and calls[1].data.kind == "delivery",
		"the delivery push reached the battle overlay")
	ok(#STATE.deviceCalls == 0, "the timing bench did not run a delivery job")
	ok(#findUploads(before, BENCH_ID) == 0, "the timing bench sent no MID 9903 upload for a delivery push")

	xyd.__gxbBattleDeliveryBench = nil
	STATE.errorLogs = {}
	deliverPush(backend, { bench_id = BENCH_ID, jit = "off", kind = "delivery", total_jobs = 1, jobs = { benchJob(0) } })
	local absent = false
	for _, line in ipairs(STATE.errorLogs) do
		if string.find(line, "client_battle_overlay_absent", 1, true) ~= nil then
			absent = true
		end
	end
	ok(absent, "an absent battle overlay reports the refused delivery push")
	xyd.__gxbBattleDeliveryBench = original
end

print(string.format("SIMULATED BACKEND_CLIENT_BENCH PASS: %d assertions", STATE.assertions))
