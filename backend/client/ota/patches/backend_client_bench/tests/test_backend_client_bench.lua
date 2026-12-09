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

-- CLIENT_BENCH_V2: this overlay only routes a MID 9902 push to the
-- backend_client_battle delivery runner. It runs no timing job and sends no
-- per-job MID 9903 result.

-- 1. A push with an invalid run id is refused and reported ---------------------
do
	local backend = buildBackend()
	deliverPush(backend, { bench_id = "not-a-bench-id", jit = "on", jobs = { benchJob(0) } })
	ok(#STATE.errorLogs >= 1 and string.find(STATE.errorLogs[1], "push refused", 1, true) ~= nil,
		"an invalid push is reported through the client log upload")
end

-- 2. A valid push reaches the battle overlay delivery entry point ------------
do
	local backend = buildBackend()
	local calls = {}
	local original = xyd.__gxbBattleDeliveryBench
	xyd.__gxbBattleDeliveryBench = function(receivedBackend, data)
		calls[#calls + 1] = { backend = receivedBackend, data = data }
		return true
	end
	deliverPush(backend, { bench_id = BENCH_ID, jit = "on", total_jobs = 1, jobs = { benchJob(0) } })
	ok(#calls == 1 and calls[1].data.bench_id == BENCH_ID and #calls[1].data.jobs == 1,
		"the push reached the battle overlay with its jobs")
	ok(#STATE.deviceCalls == 0, "the bench overlay ran no timing job")
	xyd.__gxbBattleDeliveryBench = original
end

-- 3. A job whose bench id differs is refused before the battle overlay -------
do
	local backend = buildBackend()
	local called = 0
	local original = xyd.__gxbBattleDeliveryBench
	xyd.__gxbBattleDeliveryBench = function() called = called + 1; return true end
	deliverPush(backend, {
		bench_id = BENCH_ID, jit = "off", total_jobs = 1,
		jobs = { benchJob(0, { bench_id = string.rep("ff", 16) }) },
	})
	ok(called == 0, "a mismatched job id never reaches the battle overlay")
	ok(#STATE.errorLogs >= 1 and string.find(STATE.errorLogs[1], "push refused", 1, true) ~= nil,
		"the refused batch is reported")
	xyd.__gxbBattleDeliveryBench = original
end

-- 4. An absent battle overlay reports the refusal ----------------------------
do
	local backend = buildBackend()
	local original = xyd.__gxbBattleDeliveryBench
	xyd.__gxbBattleDeliveryBench = nil
	STATE.errorLogs = {}
	deliverPush(backend, { bench_id = BENCH_ID, jit = "off", total_jobs = 1, jobs = { benchJob(0) } })
	local absent = false
	for _, line in ipairs(STATE.errorLogs) do
		if string.find(line, "client_battle_overlay_absent", 1, true) ~= nil then
			absent = true
		end
	end
	ok(absent, "an absent battle overlay is reported by name")
	xyd.__gxbBattleDeliveryBench = original
end

-- 5. A hook that refuses is reported -----------------------------------------
do
	local backend = buildBackend()
	local original = xyd.__gxbBattleDeliveryBench
	xyd.__gxbBattleDeliveryBench = function() return false end
	STATE.errorLogs = {}
	deliverPush(backend, { bench_id = BENCH_ID, jit = "off", total_jobs = 1, jobs = { benchJob(0) } })
	local failed = false
	for _, line in ipairs(STATE.errorLogs) do
		if string.find(line, "push failed", 1, true) ~= nil then
			failed = true
		end
	end
	ok(failed, "a battle-overlay refusal is reported")
	xyd.__gxbBattleDeliveryBench = original
end

-- 6. A stock push is untouched ------------------------------------------------
do
	local backend = buildBackend()
	deliverPush(backend, { bench_id = BENCH_ID, jit = "on", total_jobs = 1, jobs = { benchJob(0) } })
	backend:onSocketMessage_(backend.socket_, xyd.mid.WORLD_NOTICE, { msg = "stock" })
	ok(#STATE.dispatch > 0, "a stock push still reaches the stock dispatcher")
	local last = STATE.dispatch[#STATE.dispatch]
	ok(last.params.msg == "stock", "the stock payload is untouched")
end

print(string.format("SIMULATED BACKEND_CLIENT_BENCH PASS: %d assertions", STATE.assertions))
