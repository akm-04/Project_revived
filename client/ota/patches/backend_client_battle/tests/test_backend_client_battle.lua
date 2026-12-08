-- SIMULATED host test: composes stock Backend.lua with every Backend patch
-- (backend_client_battle first, then backend_http_poll and the two
-- league_room_stop_* patches), then drives the CLIENT_BATTLE_ROUTE_V3 ruling 8
-- hook: capability header, 39901 interception on both response paths, the
-- role of MID 9901, retries, deduplication, session abandonment and the
-- held request's single terminal callback.

local STOCK_PATH = assert(os.getenv("GXB_STOCK_BACKEND"), "GXB_STOCK_BACKEND required")
local PATCH_ROOT = os.getenv("GXB_BACKEND_PATCH_ROOT") or "client/ota/patches"
local BATTLE_PATCH = os.getenv("GXB_BACKEND_CLIENT_BATTLE_PATCH") or (PATCH_ROOT .. "/backend_client_battle")

local STATE = {
	assertions = 0,
	runnerCalls = {},
	loadingCalls = { add = 0, remove = 0, reset = 0 },
	alertCalls = {},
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

-- Mirrors internal/application/otabuild/patches.go for the two registered
-- kinds, including the placeholder substitution and the final-return anchor.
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

-- The shipped order is directory-name order. backend_client_battle sorts
-- before backend_http_poll and both league_room_stop_* patches.
local BACKEND_PATCH_NAMES = {
	"backend_client_battle",
	"backend_http_poll",
	"league_room_stop_close",
	"league_room_stop_retry",
}

local function patchedStockSource()
	table.sort(BACKEND_PATCH_NAMES)
	local source = normalize(readFile(STOCK_PATH))
	for _, name in ipairs(BACKEND_PATCH_NAMES) do
		local directory = PATCH_ROOT .. "/" .. name
		if name == "backend_client_battle" then
			directory = BATTLE_PATCH
		end
		source = applyPatch(source, directory)
	end
	return source
end

local PATCHED_SOURCE = patchedStockSource()
ok(string.find(PATCHED_SOURCE, "gxbBattleIntercept", 1, true) ~= nil, "client-battle hook is in the composed source")
ok(string.find(PATCHED_SOURCE, "GXB_HTTP_POLL", 1, true) ~= nil, "backend_http_poll overlay is composed after the hook")
ok(string.find(PATCHED_SOURCE, "arg_10_1.error_code ~= 35033", 1, true) ~= nil, "league retry patch is composed")

-- Host -----------------------------------------------------------------------
local scheduler = { now = 0, nextId = 1, tasks = {}, autoZero = true }
function scheduler.performWithDelayGlobal(callback, delay)
	-- A headless host has no frame loop: a next-frame (0 delay) slice runs at
	-- once, so the existing synchronous assertions still hold. The cooperative
	-- section clears autoZero to drive the slices by hand, one frame each.
	if scheduler.autoZero and delay == 0 then
		scheduler.now = scheduler.now + delay
		callback()
		return 0
	end
	local id = scheduler.nextId
	scheduler.nextId = id + 1
	scheduler.tasks[id] = { at = scheduler.now + delay, callback = callback }
	return id
end
function scheduler.unscheduleGlobal(id)
	scheduler.tasks[id] = nil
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
local calledEvents = {}
local eventDispatcher = {
	dispatchEvent = function(_, event)
		calledEvents[#calledEvents + 1] = event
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

local function countEvent(name)
	local count = 0
	for _, event in ipairs(calledEvents) do
		if event.name == name then
			count = count + 1
		end
	end
	return count
end

local BATTLE_MID
local BATTLE_EVENT
local RETRIEVE_MID

local restartCalls = 0
local exitProgramCalls = 0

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
xyd.CommonAlertWindow = { open = function(alertType, message, callback)
	STATE.alertCalls[#STATE.alertCalls + 1] = { alertType = alertType, message = message, callback = callback }
end }
xyd.exitProgram = function()
	exitProgramCalls = exitProgramCalls + 1
end
xyd.LoadingProxy = { get = function()
	return {
		addLoading = function() STATE.loadingCalls.add = STATE.loadingCalls.add + 1 end,
		removeLoading = function() STATE.loadingCalls.remove = STATE.loadingCalls.remove + 1 end,
		reset = function() STATE.loadingCalls.reset = STATE.loadingCalls.reset + 1 end,
	}
end }
restart_game = function()
	restartCalls = restartCalls + 1
end

BATTLE_MID = xyd.mid.END_BATTLE
BATTLE_EVENT = xyd.event.END_BATTLE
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
cc.mvc.AppBase.APP_ENTER_BACKGROUND_EVENT = "APP_ENTER_BACKGROUND"

local httpRequests = {}
local function newRequest(callback, url, method)
	local request = { callback = callback, url = url, method = method, postValues = {}, headers = {}, retainCalls = 0, releaseCalls = 0 }
	function request:retain()
		self.retainCalls = self.retainCalls + 1
	end
	function request:release()
		self.releaseCalls = self.releaseCalls + 1
	end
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
		self.response = response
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

local function lastRequest()
	return httpRequests[#httpRequests]
end

-- Client-battle fixtures ------------------------------------------------------
local CORPUS = string.rep("ab", 32)
local function makeJob(overrides)
	local job = {
		attempt_id = "11111111-1111-1111-1111-111111111111",
		mode = "TOP_FLOOR",
		engine_abi = "GXB_CLIENT_ENGINE_V1",
		corpus_id = CORPUS,
		transform_id = "topfloor/v1",
		snapshot_hash = string.rep("cd", 32),
		prepared_input_hash = string.rep("ef", 32),
		prepared_input = '{"heroes":[1,2,3]}',
		stream = { policy = "MRG32K3A_CLIENT_V1", seed = { 123, 456, 789, 11, 22, 33 } },
		deadline_unix = 1800000000,
	}
	for key, value in pairs(overrides or {}) do
		job[key] = value
	end
	return job
end

local function uploadedResult(job)
	local report = '{"winner":1,"log":[]}'
	if type(job.__report_size) == "number" then
		report = string.rep("x", job.__report_size)
	end
	if type(job.__report) == "string" then
		report = job.__report
	end
	return {
		result = "UPLOADED",
		outcome = { star = 2, timed_out = false, frames = 321, report_error = false },
		report = report,
		draws = 17,
		reseeds = 3,
		engine_ms = 456,
	}
end

local function installModules(options)
	for _, name in ipairs({ "app.gxb.battle.runner", "app.gxb.battle.manifest", "app.gxb.battle.selftest",
		"app.gxb.battle_device" }) do
		package.loaded[name] = nil
		package.preload[name] = nil
	end
	if options.runner ~= nil then
		package.preload["app.gxb.battle.runner"] = function()
			local runner = {
				run = function(job)
					STATE.runnerCalls[#STATE.runnerCalls + 1] = job
					return options.runner(job)
				end,
				-- V6 cooperative path: a handle that yields options.steps slices
				-- before it completes, so a frame-sliced host can be observed.
				start = function(job)
					STATE.runnerCalls[#STATE.runnerCalls + 1] = job
					local remaining = options.steps or 0
					local produced
					local function settle()
						if produced == nil then
							produced = options.runner(job)
						end
						return produced
					end
					return {
						step = function()
							if remaining > 0 then
								remaining = remaining - 1
								STATE.yieldedSlices = (STATE.yieldedSlices or 0) + 1
								return true
							end
							settle()
							return false
						end,
						result_value = function() return settle() end,
						status = function() return remaining > 0 and "RUNNING" or "DONE" end,
						abort = function()
							remaining = 0
							return settle()
						end,
					}
				end,
				finishWave = function()
					STATE.finishWaveCalls = (STATE.finishWaveCalls or 0) + 1
				end,
			}
			return runner
		end
	end
	if options.manifest ~= nil then
		package.preload["app.gxb.battle.manifest"] = function()
			return options.manifest
		end
	end
	if options.selftest ~= nil then
		package.preload["app.gxb.battle.selftest"] = function()
			return options.selftest
		end
	end
	if options.device ~= nil then
		package.preload["app.gxb.battle_device"] = function()
			return options.device
		end
	end
end

local function buildBackend(options)
	options = options or {}
	STATE.runnerCalls = {}
	STATE.loadingCalls = { add = 0, remove = 0, reset = 0 }
	STATE.alertCalls = {}
	STATE.yieldedSlices = 0
	STATE.finishWaveCalls = 0
	installModules(options)
	local chunk, loadError = loadstring(PATCHED_SOURCE, "@patched-Backend.lua")
	assert(chunk, tostring(loadError))
	local loaded, Backend = pcall(chunk)
	assert(loaded, tostring(Backend))
	assert(type(Backend) == "table", "Backend module did not return its class")
	local backend = Backend.new()
	backend.token_ = "token-1"
	backend.region_ = 1
	return backend, Backend
end

local CAPABLE = {
	manifest = { engine_abi = "GXB_CLIENT_ENGINE_V1", corpus_id = CORPUS },
	selftest = { capability = true },
	runner = uploadedResult,
}

local function sendBattle(backend, callback, parameters)
	backend:request(BATTLE_MID, parameters or { hero_id = 7 }, callback, "battle-userdata", false, true)
	return lastRequest()
end

-- A client-routed battle: showLoading false, so the stock request never touches
-- LoadingProxy and the hook owns the one lock.
local function sendBattleNoLoading(backend, callback, parameters)
	backend:request(BATTLE_MID, parameters or { hero_id = 7 }, callback, "battle-userdata", false, false)
	return lastRequest()
end

local function findUpload(startIndex)
	for index = startIndex + 1, #httpRequests do
		local request = httpRequests[index]
		local payload = requestPayload(request)
		if payload.mid == 9901 then
			return request
		end
	end
	return nil
end

local function findUploads(startIndex)
	local uploads = {}
	for index = startIndex + 1, #httpRequests do
		if requestPayload(httpRequests[index]).mid == 9901 then
			uploads[#uploads + 1] = httpRequests[index]
		end
	end
	return uploads
end

local function findResend(startIndex, originalMid)
	for index = startIndex + 1, #httpRequests do
		local request = httpRequests[index]
		local payload = requestPayload(request)
		if payload.mid == originalMid then
			return request
		end
	end
	return nil
end

local function failUploadTimes(upload, times)
	local current = upload
	for _ = 1, times do
		current:fail()
		current = lastRequest()
	end
	return current
end

local function countUploads(startIndex)
	local count = 0
	for index = startIndex + 1, #httpRequests do
		if requestPayload(httpRequests[index]).mid == 9901 then
			count = count + 1
		end
	end
	return count
end

-- The hook schedules the bounded duplicate wait on framework.scheduler
-- (Backend.lua:1, :148). The host runs it by hand so the test controls time.
local function scheduledTasks()
	local list = {}
	for id, task in pairs(scheduler.tasks) do
		list[#list + 1] = { id = id, at = task.at, callback = task.callback }
	end
	table.sort(list, function(left, right) return left.id < right.id end)
	return list
end

local function fireScheduled(task, clock)
	scheduler.tasks[task.id] = nil
	scheduler.now = task.at
	clock.value = task.at
	task.callback()
end

-- 1. No capability: stock requests carry no header ---------------------------
do
	local backend = buildBackend({ runner = uploadedResult })
	local received = { count = 0 }
	sendBattle(backend, function() received.count = received.count + 1 end)
	local request = lastRequest()
	ok(#request.headers == 0, "no selftest and no manifest add no X-GXB-Battle header")
	request:complete(cjson.encode({ error_code = 0 }), 200)
	ok(received.count == 1, "a stock reply still reaches the stock callback")
	ok(#request.headers == 0, "the stock reply did not add a header after the fact")
end

do
	local backend = buildBackend({
		manifest = { engine_abi = "GXB_CLIENT_ENGINE_V1", corpus_id = CORPUS },
		selftest = { capability = false },
		runner = uploadedResult,
	})
	sendBattle(backend, function() end)
	local request = lastRequest()
	ok(#request.headers == 0, "a false selftest capability adds no X-GXB-Battle header")
	request:complete(cjson.encode({ error_code = 0 }), 200)
end

-- 2. Capability: the exact header --------------------------------------------
do
	local backend = buildBackend(CAPABLE)
	sendBattle(backend, function() end)
	local request = lastRequest()
	ok(#request.headers == 1, "a capable engine adds exactly one header")
	ok(request.headers[1] == "X-GXB-Battle: GXB_CLIENT_ENGINE_V1;" .. CORPUS, "the header is <engine_abi>;<corpus_id>")
	request:complete(cjson.encode({ error_code = 0 }), 200)
end

-- 3. 39901 on the HTTP 200 success path --------------------------------------
do
	local backend = buildBackend(CAPABLE)
	local job = makeJob()
	local callbacks = {}
	local eventsBefore = countEvent(BATTLE_EVENT)
	local start = #httpRequests
	local held = sendBattle(backend, function(code, body, userdata)
		callbacks[#callbacks + 1] = { code = code, body = body, userdata = userdata }
	end)
	held:complete(cjson.encode({ error_code = 39901, jobs = { job } }), 200)
	ok(#STATE.runnerCalls == 1, "the 39901 success body ran the job once")
	ok(STATE.runnerCalls[1].attempt_id == job.attempt_id and STATE.runnerCalls[1].mode == job.mode, "the runner received the issued job")
	ok(countEvent(BATTLE_EVENT) == eventsBefore, "the 39901 body was intercepted before the success dispatch")
	local upload = findUpload(start)
	ok(upload ~= nil, "the result was uploaded by MID 9901")
	local body = requestPayload(upload)
	ok(body.mid == 9901 and body.result == "UPLOADED", "the upload is an UPLOADED MID 9901 body")
	ok(body.attempt_id == job.attempt_id, "the upload carries the common attempt_id")
	ok(body.engine_abi == job.engine_abi and body.corpus_id == job.corpus_id, "the upload carries the common engine_abi and corpus_id")
	ok(body.engine_ms == 456, "the upload carries the runner engine_ms")
	ok(type(body.wall_ms) == "number" and body.wall_ms >= 0 and body.wall_ms <= 600000,
		"the upload carries the job wall_ms telemetry")
	ok(type(body.setup_ms) == "number" and body.setup_ms >= 0 and body.setup_ms <= 600000,
		"the upload carries the job setup_ms telemetry")
	ok(body.outcome.star == 2 and body.outcome.timed_out == false and body.outcome.frames == 321 and body.outcome.report_error == false,
		"the upload carries the full domain outcome")
	ok(body.report == '{"winner":1,"log":[]}' and body.draws == 17 and body.reseeds == 3, "the upload carries report, draws and reseeds")
	ok(body.decline_reason == nil, "an UPLOADED body has no decline_reason")
	ok(#upload.headers == 1 and upload.headers[1] == "X-GXB-Battle: GXB_CLIENT_ENGINE_V1;" .. CORPUS,
		"the MID 9901 upload also declares the capability header")
	local requestsBeforeUpload = #httpRequests
	upload:complete(cjson.encode({ state = "STORED" }), 200)
	local resend = findResend(requestsBeforeUpload, BATTLE_MID)
	ok(resend ~= nil, "the held request was re-sent after the upload")
	local resendBody = requestPayload(resend)
	ok(resendBody.mid == BATTLE_MID and resendBody.hero_id == 7, "the re-send keeps the held mid and parameters")
	ok(resendBody.token == "token-1" and resendBody.region == 1, "the re-send re-injects the current token and region")
	ok(#resend.headers == 1 and resend.headers[1] == "X-GXB-Battle: GXB_CLIENT_ENGINE_V1;" .. CORPUS,
		"the re-sent stock request carries the capability header")
	resend:complete(cjson.encode({ error_code = 0, result = "ok" }), 200)
	ok(#callbacks == 1, "the held request's terminal callback fired exactly once")
	ok(callbacks[1].code == xyd.error.OK and callbacks[1].body.result == "ok", "the callback received the stock reply")
	ok(callbacks[1].userdata == "battle-userdata", "the callback kept its userdata")
	ok(countEvent(BATTLE_EVENT) == eventsBefore + 1, "the terminal reply dispatched the stock event once")
	resend:complete(cjson.encode({ error_code = 0, result = "again" }), 200)
	ok(#callbacks == 1, "a duplicate terminal completion does not fire the callback twice")
end

-- 3b. One reply with two jobs sends one batched MID 9901, then re-sends once
do
	local backend = buildBackend(CAPABLE)
	local firstJob = makeJob({ attempt_id = "12121212-1212-1212-1212-121212121212" })
	local secondJob = makeJob({ attempt_id = "13131313-1313-1313-1313-131313131313" })
	local callbacks = { count = 0 }
	local start = #httpRequests
	local held = sendBattle(backend, function() callbacks.count = callbacks.count + 1 end)
	held:complete(cjson.encode({ error_code = 39901, jobs = { firstJob, secondJob } }), 200)
	ok(#STATE.runnerCalls == 2, "both jobs ran before the wave upload")
	local uploads = findUploads(start)
	ok(#uploads == 1, "T0084: a two-job wave sent exactly one batched MID 9901")
	local body = requestPayload(uploads[1])
	ok(body.mid == 9901 and type(body.uploads) == "table" and #body.uploads == 2,
		"T0084: the batch body carries an uploads array of both jobs")
	ok(body.attempt_id == nil, "T0084: the batched envelope carries no single attempt_id")
	ok(body.uploads[1].attempt_id == firstJob.attempt_id and body.uploads[1].result == "UPLOADED",
		"T0084: the first batch entry is Job 1's uploaded body")
	ok(body.uploads[2].attempt_id == secondJob.attempt_id and body.uploads[2].result == "UPLOADED",
		"T0084: the second batch entry is Job 2's uploaded body")
	ok(body.uploads[1].engine_ms == 456 and body.uploads[2].engine_ms == 456,
		"T0084: each batch entry keeps its own timing telemetry")
	local requestsBefore = #httpRequests
	uploads[1]:complete(cjson.encode({ state = "STORED" }), 200)
	local resend = findResend(requestsBefore, BATTLE_MID)
	ok(resend ~= nil, "T0084: the held request is re-sent once after the batched upload")
	ok(STATE.finishWaveCalls == 1, "the wave ran one end-of-wave collection")
	resend:complete(cjson.encode({ error_code = 0, result = "both" }), 200)
	ok(callbacks.count == 1, "the two-job set fired its terminal callback once")
end

-- 4. 39901 on the non-200 branch ---------------------------------------------
do
	local backend = buildBackend(CAPABLE)
	local job = makeJob({ attempt_id = "22222222-2222-2222-2222-222222222222" })
	local callbacks = { count = 0 }
	local start = #httpRequests
	local held = sendBattle(backend, function() callbacks.count = callbacks.count + 1 end)
	held:complete(cjson.encode({ error_code = 39901, jobs = { job } }), 500)
	ok(#STATE.runnerCalls == 1, "the non-200 39901 body ran the job once")
	local upload = findUpload(start)
	ok(upload ~= nil, "the non-200 39901 path uploaded its result")
	upload:complete(cjson.encode({ state = "STORED" }), 200)
	local resend = findResend(#httpRequests - 1, BATTLE_MID)
	ok(resend ~= nil, "the non-200 39901 path re-sent the held request")
	resend:complete(cjson.encode({ error_code = 0, result = "non200" }), 200)
	ok(callbacks.count == 1, "the non-200 39901 path fired the terminal callback once")
end

-- 5. DECLINED and LOAD_ERROR bodies ------------------------------------------
do
	local backend = buildBackend({
		manifest = CAPABLE.manifest,
		selftest = CAPABLE.selftest,
		runner = function()
			return { result = "DECLINED", decline_reason = "TIMEOUT", engine_ms = 12 }
		end,
	})
	local job = makeJob({ attempt_id = "33333333-3333-3333-3333-333333333333" })
	local start = #httpRequests
	local held = sendBattle(backend, function() end)
	held:complete(cjson.encode({ error_code = 39901, jobs = { job } }), 200)
	local upload = findUpload(start)
	ok(upload ~= nil, "a declined job is still uploaded")
	local body = requestPayload(upload)
	ok(body.result == "DECLINED" and body.decline_reason == "TIMEOUT", "a DECLINED body carries only its decline_reason")
	ok(body.outcome == nil and body.report == nil and body.draws == nil and body.reseeds == nil, "a DECLINED body carries no outcome, report, draws or reseeds")
	ok(body.engine_ms == 12, "a DECLINED body still carries engine_ms")
	upload:complete(cjson.encode({ state = "DECLINED" }), 200)
	local resend = findResend(#httpRequests - 1, BATTLE_MID)
	resend:complete(cjson.encode({ error_code = 0 }), 200)
end

do
	local backend = buildBackend({ manifest = CAPABLE.manifest, selftest = CAPABLE.selftest, runner = nil })
	local job = makeJob({ attempt_id = "44444444-4444-4444-4444-444444444444" })
	local start = #httpRequests
	local held = sendBattle(backend, function() end)
	held:complete(cjson.encode({ error_code = 39901, jobs = { job } }), 200)
	local upload = findUpload(start)
	ok(upload ~= nil, "an absent runner still uploads a decline")
	local body = requestPayload(upload)
	ok(body.result == "DECLINED" and body.decline_reason == "LOAD_ERROR", "an absent runner declines LOAD_ERROR")
	upload:complete(cjson.encode({ state = "DECLINED" }), 200)
	findResend(#httpRequests - 1, BATTLE_MID):complete(cjson.encode({ error_code = 0 }), 200)
end

-- 6. Two upload transport errors retry twice, then the request is re-sent ----
do
	local backend = buildBackend(CAPABLE)
	local job = makeJob({ attempt_id = "55555555-5555-5555-5555-555555555555" })
	local start = #httpRequests
	local held = sendBattle(backend, function() end)
	held:complete(cjson.encode({ error_code = 39901, jobs = { job } }), 200)
	failUploadTimes(findUpload(start), 3)
	ok(countUploads(start) == 3, "two transport-error retries issued exactly three upload attempts in total")
	local resend = findResend(#httpRequests - 1, BATTLE_MID)
	ok(resend ~= nil, "after the retry budget the hook re-sends the stock request")
	ok(findUpload(#httpRequests - 1) == nil, "no upload follows the re-send")
	resend:complete(cjson.encode({ error_code = 0 }), 200)
end

-- 7. 20003 abandons the hold -------------------------------------------------
do
	local backend = buildBackend(CAPABLE)
	local job = makeJob({ attempt_id = "66666666-6666-6666-6666-666666666666" })
	local callbacks = { count = 0 }
	local start = #httpRequests
	local held = sendBattle(backend, function() callbacks.count = callbacks.count + 1 end)
	held:complete(cjson.encode({ error_code = 39901, jobs = { job } }), 200)
	local upload = findUpload(start)
	local requestsBefore = #httpRequests
	upload:complete(cjson.encode({ error_code = 20003, error_msg = "Unstable network,try to relogin!" }), 200)
	ok(#httpRequests == requestsBefore, "20003 during the hold issued no re-send")
	ok(callbacks.count == 0, "20003 abandoned the held request without a terminal callback")
	ok(STATE.loadingCalls.reset > 0, "20003 reset the stock loading overlay")
	ok(#STATE.alertCalls > 0 and STATE.alertCalls[#STATE.alertCalls].message == "Unstable network,try to relogin!",
		"20003 still reached the stock relog alert")
end

do
	local backend = buildBackend(CAPABLE)
	local job = makeJob({ attempt_id = "77777777-7777-7777-7777-777777777777" })
	local callbacks = { count = 0 }
	local start = #httpRequests
	local held = sendBattle(backend, function() callbacks.count = callbacks.count + 1 end)
	held:complete(cjson.encode({ error_code = 39901, jobs = { job } }), 200)
	findUpload(start):complete(cjson.encode({ state = "STORED" }), 200)
	local resend = findResend(#httpRequests - 1, BATTLE_MID)
	local requestsBefore = #httpRequests
	resend:complete(cjson.encode({ error_code = 20003, error_msg = "Unstable network,try to relogin!" }), 200)
	ok(#httpRequests == requestsBefore, "20003 on the re-send issued no further request")
	ok(callbacks.count == 0, "20003 on the re-send abandoned the terminal callback")
end

-- 8. Duplicate 39901 for an active attempt set is deduplicated ---------------
do
	local backend = buildBackend(CAPABLE)
	local job = makeJob({ attempt_id = "88888888-8888-8888-8888-888888888888" })
	local firstCallbacks = { count = 0 }
	local secondCallbacks = { count = 0 }
	local start = #httpRequests
	local held = sendBattle(backend, function() firstCallbacks.count = firstCallbacks.count + 1 end)
	held:complete(cjson.encode({ error_code = 39901, jobs = { job } }), 200)
	local upload = findUpload(start)
	ok(#STATE.runnerCalls == 1, "the first 39901 ran the job")
	local duplicateStart = #httpRequests
	local duplicate = sendBattle(backend, function() secondCallbacks.count = secondCallbacks.count + 1 end)
	duplicate:complete(cjson.encode({ error_code = 39901, jobs = { job } }), 200)
	ok(#STATE.runnerCalls == 1, "a duplicate 39901 did not run the same job again")
	ok(findUpload(duplicateStart) == nil, "a duplicate 39901 did not upload the same result again")
	ok(secondCallbacks.count == 0, "a duplicate 39901 left its duplicate request held without a second hold")
	upload:complete(cjson.encode({ state = "STORED" }), 200)
	local resend = findResend(#httpRequests - 1, BATTLE_MID)
	ok(resend ~= nil, "the original hold re-sent the stock request")
	resend:complete(cjson.encode({ error_code = 0 }), 200)
	ok(firstCallbacks.count == 1, "the original held request's callback fired once")
	ok(secondCallbacks.count == 0, "the duplicate request never fired a callback")
end

-- 9. Token and region are re-injected at re-send -----------------------------
do
	local backend = buildBackend(CAPABLE)
	local job = makeJob({ attempt_id = "99999999-9999-9999-9999-999999999999" })
	local start = #httpRequests
	local held = sendBattle(backend, function() end)
	held:complete(cjson.encode({ error_code = 39901, jobs = { job } }), 200)
	backend.token_ = "token-2"
	backend.region_ = 9
	findUpload(start):complete(cjson.encode({ state = "STORED" }), 200)
	local resend = findResend(#httpRequests - 1, BATTLE_MID)
	local body = requestPayload(resend)
	ok(body.token == "token-2" and body.region == 9, "the re-send carries the token and region current at re-send time")
	resend:complete(cjson.encode({ error_code = 0 }), 200)
end

-- 10. A MID 9901 reply is never intercepted ----------------------------------
do
	local backend = buildBackend(CAPABLE)
	local job = makeJob({ attempt_id = "aaaaaaaa-aaaa-aaaa-aaaa-aaaaaaaaaaaa" })
	local received = { count = 0, body = nil }
	backend:request(9901, { attempt_id = job.attempt_id, result = "UPLOADED" }, function(code, body)
		received.count = received.count + 1
		received.body = body
	end, nil, false, false)
	local request = lastRequest()
	ok(request ~= nil and requestPayload(request).mid == 9901, "the test sent a direct MID 9901 request")
	local requestsBefore = #httpRequests
	request:complete(cjson.encode({ error_code = 39901, jobs = { job } }), 200)
	ok(#STATE.runnerCalls == 0, "a 39901 reply to MID 9901 was not intercepted")
	ok(received.count == 1 and received.body.error_code == 39901, "a MID 9901 reply reached its stock callback unchanged")
	ok(#httpRequests == requestsBefore, "a MID 9901 reply started no upload")
end

-- 11. Worst-case escaped upload body stays under the 1 MiB edge limit --------
do
	local backend = buildBackend({
		manifest = CAPABLE.manifest,
		selftest = CAPABLE.selftest,
		runner = function(job)
			local unit = '{"a":"b"}'
			local entries = 25000
			local report = "[" .. string.rep(unit .. ",", entries - 1) .. unit .. "]"
			ok(#report <= 512 * 1024, "the dense canonical report is within the 512 KiB schema budget")
			local result = uploadedResult(job)
			result.report = report
			return result
		end,
	})
	local job = makeJob({ attempt_id = "bbbbbbbb-bbbb-bbbb-bbbb-bbbbbbbbbbbb" })
	local held = sendBattle(backend, function() end)
	held:complete(cjson.encode({ error_code = 39901, jobs = { job } }), 200)
	local upload = lastRequest()
	ok(upload ~= nil, "the near-limit report was uploaded")
	local wireBody = "payload=" .. upload.postValues.payload
	ok(#wireBody < 1024 * 1024, "the worst-case escaped form body is under the 1 MiB edge limit")
	ok(#wireBody > 900 * 1024, "the near-limit body actually exercised escaping")
	local rawJSON = string.urldecode(upload.postValues.payload)
	ok(#rawJSON < 1024 * 1024, "the decoded upload JSON is under the 1 MiB edge limit")
	local body = cjson.decode(rawJSON)
	ok(body.mid == 9901 and body.result == "UPLOADED", "the large upload kept its MID 9901 envelope")
	ok(type(body.report) == "string" and #body.report > 240 * 1024, "the large report survived encoding")
	upload:complete(cjson.encode({ state = "STORED" }), 200)
	lastRequest():complete(cjson.encode({ error_code = 0 }), 200)
end

-- 12. Background drops the hold ----------------------------------------------
do
	local backend = buildBackend(CAPABLE)
	local job = makeJob({ attempt_id = "cccccccc-cccc-cccc-cccc-cccccccccccc" })
	local callbacks = { count = 0 }
	local start = #httpRequests
	local held = sendBattle(backend, function() callbacks.count = callbacks.count + 1 end)
	held:complete(cjson.encode({ error_code = 39901, jobs = { job } }), 200)
	local upload = findUpload(start)
	ok(upload ~= nil, "the hold is active before backgrounding")
	local requestsBefore = #httpRequests
	fireBackground()
	ok(STATE.loadingCalls.reset > 0, "backgrounding reset the stock loading overlay")
	upload:complete(cjson.encode({ state = "STORED" }), 200)
	ok(#httpRequests == requestsBefore, "backgrounding dropped the hold and issued no re-send")
	ok(callbacks.count == 0, "backgrounding dropped the held request without a terminal callback")
end

-- 13. A token retrieval (login/logout boundary) drops the hold --------------
do
	local backend = buildBackend(CAPABLE)
	local job = makeJob({ attempt_id = "dddddddd-dddd-dddd-dddd-dddddddddddd" })
	local callbacks = { count = 0 }
	local start = #httpRequests
	local held = sendBattle(backend, function() callbacks.count = callbacks.count + 1 end)
	held:complete(cjson.encode({ error_code = 39901, jobs = { job } }), 200)
	local upload = findUpload(start)
	local requestsBefore = #httpRequests
	backend:request(RETRIEVE_MID, {}, function() end, nil, false, false)
	ok(#httpRequests == requestsBefore + 1, "the token retrieval request was issued")
	upload:complete(cjson.encode({ state = "STORED" }), 200)
	ok(#httpRequests == requestsBefore + 1, "a token retrieval dropped the hold and issued no re-send")
	ok(callbacks.count == 0, "a token retrieval dropped the held request without a terminal callback")
end

-- 14. A247: a repeated outstanding 39901 after the upload retry budget keeps
-- the hold and ends in the server's real reply, never in the control code.
do
	local realTime = os.time
	local clock = { value = 1000 }
	scheduler.now = clock.value
	os.time = function() return clock.value end
	local ran, failure = pcall(function()
		local backend = buildBackend(CAPABLE)
		local job = makeJob({ attempt_id = "edededed-eded-4ded-aded-edededededed", deadline_unix = clock.value + 30 })
		local callbacks = {}
		local start = #httpRequests
		local held = sendBattle(backend, function(code, body)
			callbacks[#callbacks + 1] = { code = code, body = body }
		end)
		held:complete(cjson.encode({ error_code = 39901, jobs = { job } }), 200)
		failUploadTimes(findUpload(start), 3)
		ok(countUploads(start) == 3, "A247: the upload retry budget issued exactly three attempts")
		local resend = assert(findResend(#httpRequests - 1, BATTLE_MID))
		resend:complete(cjson.encode({ error_code = 39901, jobs = { job } }), 200)
		ok(#callbacks == 0, "A247: a repeated outstanding 39901 never reaches the terminal stock callback")
		ok(#STATE.runnerCalls == 1, "A247: a repeated outstanding 39901 does not re-run the job")
		ok(countUploads(start) == 3, "A247: a repeated outstanding 39901 uploads nothing beyond the cap")
		local tasks = scheduledTasks()
		ok(#tasks == 1, "A247: the duplicate control reply schedules one bounded wait")
		local delay = tasks[1].at - clock.value
		ok(delay >= 1 and delay <= 65, "A247: the wait is bounded and never a spin")
		ok(delay >= 30, "A247: the wait is deadline aware and reaches the job deadline")
		fireScheduled(tasks[1], clock)
		local retry = findResend(#httpRequests - 1, BATTLE_MID)
		ok(retry ~= nil, "A247: the hold re-sends the stock request after the wait")
		ok(#scheduledTasks() == 0, "A247: the hold keeps one wait at a time")
		retry:complete(cjson.encode({ error_code = 0, result = "real" }), 200)
		ok(#callbacks == 1, "A247: the duplicate path ends in one terminal callback")
		ok(callbacks[1].code == xyd.error.OK and callbacks[1].body.result == "real",
			"A247: the terminal callback receives the server's real reply, not 39901")
		ok(countUploads(start) == 3, "A247: the wait and re-send add no upload")
	end)
	os.time = realTime
	if not ran then
		error(failure, 0)
	end
end

-- 15. A247: the duplicate wait/re-send budget is bounded. After it the hold is
-- dropped without a terminal control code and without a new request.
do
	local realTime = os.time
	local clock = { value = 2000 }
	scheduler.now = clock.value
	os.time = function() return clock.value end
	local ran, failure = pcall(function()
		local backend = buildBackend(CAPABLE)
		-- V6 checks the deadline before a job starts, so this budget test keeps a
		-- live deadline; the bounded wait still ends at it.
		local job = makeJob({ attempt_id = "fefefefe-fefe-4efe-afef-fefefefefefe", deadline_unix = clock.value + 30 })
		local callbacks = { count = 0 }
		local start = #httpRequests
		local held = sendBattle(backend, function() callbacks.count = callbacks.count + 1 end)
		held:complete(cjson.encode({ error_code = 39901, jobs = { job } }), 200)
		failUploadTimes(findUpload(start), 3)
		local current = assert(findResend(#httpRequests - 1, BATTLE_MID))
		local cycles = 0
		while cycles < 6 do
			local requestsBefore = #httpRequests
			current:complete(cjson.encode({ error_code = 39901, jobs = { job } }), 200)
			ok(#callbacks == 0, "A247: duplicate cycle " .. (cycles + 1) .. " never reaches the terminal callback")
			local tasks = scheduledTasks()
			if #tasks == 0 then
				ok(#httpRequests == requestsBefore, "A247: an exhausted hold issues no further request")
				break
			end
			local delay = tasks[1].at - clock.value
			ok(delay >= 1 and delay <= 65, "A247: duplicate cycle " .. (cycles + 1) .. " waits a bounded time")
			fireScheduled(tasks[1], clock)
			current = assert(findResend(#httpRequests - 1, BATTLE_MID))
			cycles = cycles + 1
		end
		ok(cycles == 3, "A247: the duplicate re-send budget is bounded to three waits")
		ok(#callbacks == 0, "A247: the exhausted hold never delivers the control code")
		ok(countUploads(start) == 3, "A247: the bounded duplicate path keeps the upload cap")
		ok(#scheduledTasks() == 0, "A247: an exhausted hold leaves no wait behind")
	end)
	os.time = realTime
	if not ran then
		error(failure, 0)
	end
end

-- 16. V6: the wave is frame-sliced, never one blocking run ---------------
do
	scheduler.autoZero = false
	local realTime = os.time
	local clock = { value = 4000 }
	scheduler.now = clock.value
	os.time = function() return clock.value end
	local ran, failure = pcall(function()
		local backend = buildBackend({ manifest = CAPABLE.manifest, selftest = CAPABLE.selftest,
			runner = uploadedResult, steps = 3 })
		local job = makeJob({ attempt_id = "16161616-1616-4161-8161-161616161616", deadline_unix = clock.value + 300 })
		local start = #httpRequests
		local held = sendBattle(backend, function() end)
		held:complete(cjson.encode({ error_code = 39901, jobs = { job } }), 200)
		ok(#STATE.runnerCalls == 0, "V6: no job runs synchronously when the scheduler queues the frame")
		local frames = 0
		while findUpload(start) == nil and frames < 16 do
			local tasks = scheduledTasks()
			ok(#tasks == 1, "V6: exactly one frame slice is outstanding")
			fireScheduled(tasks[1], clock)
			frames = frames + 1
		end
		ok(frames >= 3, "V6: the job yielded across frames instead of blocking (" .. frames .. " frames)")
		ok((STATE.yieldedSlices or 0) >= 3, "V6: the runner handle was stepped in separate slices")
		local upload = findUpload(start)
		ok(upload ~= nil, "V6: the sliced job still produced its upload")
		upload:complete(cjson.encode({ state = "STORED" }), 200)
		ok(findResend(#httpRequests - 1, BATTLE_MID) ~= nil, "V6: the sliced wave re-sent the held request")
		lastRequest():complete(cjson.encode({ error_code = 0 }), 200)
	end)
	scheduler.autoZero = true
	os.time = realTime
	if not ran then
		error(failure, 0)
	end
end

-- 17. T0084: an HTTP 409 refusal of the batched MID 9901 is terminal: the
-- wave stops, finishes once, and hands the held request back for the server's
-- real reply.
do
	scheduler.autoZero = false
	local realTime = os.time
	local clock = { value = 4500 }
	scheduler.now = clock.value
	os.time = function() return clock.value end
	local ran, failure = pcall(function()
		local backend = buildBackend({ manifest = CAPABLE.manifest, selftest = CAPABLE.selftest,
			runner = uploadedResult, steps = 1 })
		local firstJob = makeJob({ attempt_id = "17171717-1717-4171-8171-171717171717", deadline_unix = clock.value + 300 })
		local secondJob = makeJob({ attempt_id = "18181818-1818-4181-8181-181818181818", deadline_unix = clock.value + 300 })
		local callbacks = {}
		local start = #httpRequests
		local held = sendBattle(backend, function(code, body)
			callbacks[#callbacks + 1] = { code = code, body = body }
		end)
		held:complete(cjson.encode({ error_code = 39901, jobs = { firstJob, secondJob } }), 200)
		ok(#STATE.runnerCalls == 0, "T0084: no job runs synchronously when the scheduler queues the frame")
		local frames = 0
		while #findUploads(start) == 0 and frames < 24 do
			local tasks = scheduledTasks()
			ok(#tasks == 1, "T0084: exactly one frame slice is outstanding")
			fireScheduled(tasks[1], clock)
			frames = frames + 1
		end
		ok(#STATE.runnerCalls == 2, "T0084: both jobs simulated before the batched upload")
		local upload = assert(findUploads(start)[1])
		local body = requestPayload(upload)
		ok(#body.uploads == 2, "T0084: the refused batch carried both job bodies")
		local requestsBefore = #httpRequests
		upload:complete(cjson.encode({ error_code = 35028, error_msg = "invalid" }), 409)
		ok(#scheduledTasks() == 0, "T0084: a 409 refusal left no frame behind")
		ok(#STATE.runnerCalls == 2, "T0084: the refusal did not start a third job")
		ok(#findUploads(requestsBefore) == 0, "T0084: the refused batch uploaded nothing else")
		ok(STATE.finishWaveCalls == 1, "T0084: the refused wave ran its end-of-wave collection")
		local resend = findResend(requestsBefore, BATTLE_MID)
		ok(resend ~= nil, "T0084: the refused batch handed the held request back once")
		resend:complete(cjson.encode({ error_code = 0, result = "server" }), 200)
		ok(#callbacks == 1 and callbacks[1].code == xyd.error.OK and callbacks[1].body.result == "server",
			"T0084: the terminal callback receives the server's real reply")
	end)
	scheduler.autoZero = true
	os.time = realTime
	if not ran then
		error(failure, 0)
	end
end

-- 17b. T0084: the batched MID 9901 keeps the transport retry budget ----------
do
	local backend = buildBackend(CAPABLE)
	local firstJob = makeJob({ attempt_id = "17171717-1717-4171-8171-171717171719" })
	local secondJob = makeJob({ attempt_id = "18181818-1818-4181-8181-181818181819" })
	local callbacks = { count = 0 }
	local start = #httpRequests
	local held = sendBattle(backend, function() callbacks.count = callbacks.count + 1 end)
	held:complete(cjson.encode({ error_code = 39901, jobs = { firstJob, secondJob } }), 200)
	local uploads = findUploads(start)
	ok(#uploads == 1, "T0084: only one batched upload is in flight")
	failUploadTimes(uploads[1], 2)
	ok(countUploads(start) == 3, "T0084: the batch retried twice on transport errors")
	ok(findResend(#httpRequests - 1, BATTLE_MID) == nil, "T0084: a pending batch retry does not re-send yet")
	lastRequest():complete(cjson.encode({ state = "STORED" }), 200)
	local resend = findResend(#httpRequests - 1, BATTLE_MID)
	ok(resend ~= nil, "T0084: the retried batch settled and re-sent the held request")
	ok(callbacks.count == 0, "T0084: the batch retries never reached the terminal callback")
	resend:complete(cjson.encode({ error_code = 0, result = "retried" }), 200)
	ok(callbacks.count == 1, "T0084: the retried batch ended in one terminal callback")
end

-- 18. V6: a job past its deadline is never simulated -----------------------
do
	local realTime = os.time
	local clock = { value = 5000 }
	scheduler.now = clock.value
	os.time = function() return clock.value end
	local ran, failure = pcall(function()
		local backend = buildBackend(CAPABLE)
		local job = makeJob({ attempt_id = "19191919-1919-4191-8191-191919191919", deadline_unix = clock.value - 10 })
		local callbacks = {}
		local start = #httpRequests
		local held = sendBattle(backend, function(code, body)
			callbacks[#callbacks + 1] = { code = code, body = body }
		end)
		held:complete(cjson.encode({ error_code = 39901, jobs = { job } }), 200)
		ok(#STATE.runnerCalls == 0, "V6: an already-expired job was not simulated")
		ok(findUpload(start) == nil, "V6: an expired job uploaded nothing")
		local resend = findResend(#httpRequests - 1, BATTLE_MID)
		ok(resend ~= nil, "V6: the expired wave handed the held request back once")
		resend:complete(cjson.encode({ error_code = 0, result = "expired" }), 200)
		ok(#callbacks == 1 and callbacks[1].body.result == "expired", "V6: the expired wave ended in the server's reply")
		ok(STATE.finishWaveCalls == 1, "V6: an expired wave still ran its end-of-wave collection")
	end)
	os.time = realTime
	if not ran then
		error(failure, 0)
	end
end

-- 19. V6: the corpus warms across frames before Job 1 starts --------------
do
	scheduler.autoZero = false
	local realTime = os.time
	local clock = { value = 6000 }
	local monotonic = { value = 1000 }
	scheduler.now = clock.value
	os.time = function() return clock.value end
	local warmCalls = 0
	local deviceStub = {
		now_ms = function() return monotonic.value end,
		warmStep = function(budget)
			warmCalls = warmCalls + 1
			ok(budget == 8, "V6: a warm slice asks the device for 8 ms")
			ok(#STATE.runnerCalls == 0, "V6: warming runs before the engine starts")
			return warmCalls >= 3
		end,
	}
	local ran, failure = pcall(function()
		local backend = buildBackend({ manifest = CAPABLE.manifest, selftest = CAPABLE.selftest,
			runner = function(job)
				monotonic.value = 1500
				local produced = uploadedResult(job)
				produced.setup_ms = 120
				return produced
			end, steps = 1, device = deviceStub })
		local job = makeJob({ attempt_id = "1a1a1a1a-1a1a-4a1a-8a1a-1a1a1a1a1a1a", deadline_unix = clock.value + 300 })
		local start = #httpRequests
		local held = sendBattle(backend, function() end)
		held:complete(cjson.encode({ error_code = 39901, jobs = { job } }), 200)
		ok(warmCalls == 0, "V6: the reply callback does not warm the corpus inline")
		ok(#STATE.runnerCalls == 0, "V6: the job waits for the warm slices")
		local frames = 0
		while #STATE.runnerCalls == 0 and frames < 8 do
			local tasks = scheduledTasks()
			ok(#tasks == 1, "V6: one warm slice is outstanding per frame")
			fireScheduled(tasks[1], clock)
			frames = frames + 1
		end
		ok(frames >= 3, "V6: warming yielded across frames (" .. frames .. " frames)")
		ok(#STATE.runnerCalls == 1, "V6: the job started only after warming completed")
		while findUpload(start) == nil and frames < 16 do
			local tasks = scheduledTasks()
			ok(#tasks == 1, "V6: one job slice is outstanding per frame")
			fireScheduled(tasks[1], clock)
			frames = frames + 1
		end
		local upload = assert(findUpload(start))
		local body = requestPayload(upload)
		ok(body.wall_ms == 500, "V6: wall_ms spans warming and stepping on the device clock (" .. tostring(body.wall_ms) .. ")")
		ok(body.setup_ms == 120, "V6: setup_ms is the runner's measured setup")
		upload:complete(cjson.encode({ state = "STORED" }), 200)
		lastRequest():complete(cjson.encode({ error_code = 0 }), 200)
	end)
	scheduler.autoZero = true
	os.time = realTime
	if not ran then
		error(failure, 0)
	end
end

-- 20. V6: a deadline that passes while warming stops Job 1 ------------------
do
	scheduler.autoZero = false
	local realTime = os.time
	local clock = { value = 7000 }
	scheduler.now = clock.value
	os.time = function() return clock.value end
	local ran, failure = pcall(function()
		local backend = buildBackend({ manifest = CAPABLE.manifest, selftest = CAPABLE.selftest,
			runner = uploadedResult, device = {
				now_ms = function() return scheduler.now end,
				warmStep = function() return false end,
			} })
		local job = makeJob({ attempt_id = "1b1b1b1b-1b1b-4b1b-8b1b-1b1b1b1b1b1b", deadline_unix = clock.value + 30 })
		local start = #httpRequests
		local held = sendBattle(backend, function() end)
		held:complete(cjson.encode({ error_code = 39901, jobs = { job } }), 200)
		local task = scheduledTasks()[1]
		ok(task ~= nil, "V6: the first warm slice is scheduled")
		scheduler.tasks[task.id] = nil
		task.callback()
		ok(#STATE.runnerCalls == 0, "V6: no engine starts while the corpus is warming")
		-- The job deadline passes between two warm slices.
		clock.value = clock.value + 60
		scheduler.now = clock.value
		task = scheduledTasks()[1]
		ok(task ~= nil, "V6: another warm slice is scheduled before the deadline")
		scheduler.tasks[task.id] = nil
		task.callback()
		ok(#STATE.runnerCalls == 0, "V6: a job that expired while warming never starts")
		ok(findUpload(start) == nil, "V6: the expired job uploaded nothing")
		local resend = findResend(#httpRequests - 1, BATTLE_MID)
		ok(resend ~= nil, "V6: the expired warm handed the held request back once")
		resend:complete(cjson.encode({ error_code = 0, result = "expired" }), 200)
	end)
	scheduler.autoZero = true
	os.time = realTime
	if not ran then
		error(failure, 0)
	end
end

-- 21. V6: an abandoned hold stops warming before any engine start -----------
do
	scheduler.autoZero = false
	local realTime = os.time
	local clock = { value = 8000 }
	scheduler.now = clock.value
	os.time = function() return clock.value end
	local ran, failure = pcall(function()
		local backend = buildBackend({ manifest = CAPABLE.manifest, selftest = CAPABLE.selftest,
			runner = uploadedResult, device = {
				now_ms = function() return scheduler.now end,
				warmStep = function() return false end,
			} })
		local job = makeJob({ attempt_id = "1c1c1c1c-1c1c-4c1c-8c1c-1c1c1c1c1c1c", deadline_unix = clock.value + 300 })
		local held = sendBattle(backend, function() end)
		held:complete(cjson.encode({ error_code = 39901, jobs = { job } }), 200)
		local task = scheduledTasks()[1]
		ok(task ~= nil, "V6: the warm slice is scheduled before abandonment")
		scheduler.tasks[task.id] = nil
		task.callback()
		ok(#STATE.runnerCalls == 0, "V6: the job has not started while warming")
		fireBackground()
		ok(#scheduledTasks() == 0, "V6: abandoning the hold cancels the warm frame")
		ok(#STATE.runnerCalls == 0, "V6: an abandoned hold never starts the engine")
		ok(STATE.finishWaveCalls == 1, "V6: an abandoned warm still ran the end-of-wave collection")
	end)
	scheduler.autoZero = true
	os.time = realTime
	if not ran then
		error(failure, 0)
	end
end

-- 22. T0084: showLoading=false takes exactly one LoadingProxy lock for the
-- silent battle and releases it once, right before the terminal callback.
do
	local backend = buildBackend(CAPABLE)
	local job = makeJob({ attempt_id = "1d1d1d1d-1d1d-4d1d-8d1d-1d1d1d1d1d1d" })
	local callbacks = {}
	local start = #httpRequests
	local held = sendBattleNoLoading(backend, function(code, body)
		callbacks[#callbacks + 1] = { code = code, body = body, remove = STATE.loadingCalls.remove }
	end)
	ok(STATE.loadingCalls.add == 0, "T0084: a stock showLoading=false request takes no lock")
	ok(STATE.loadingCalls.reset == 0, "T0084: showLoading=false used no stock reset")
	held:complete(cjson.encode({ error_code = 39901, jobs = { job } }), 200)
	ok(STATE.loadingCalls.add == 1, "T0084: the 39901 hold took exactly one LoadingProxy lock")
	findUpload(start):complete(cjson.encode({ state = "STORED" }), 200)
	ok(STATE.loadingCalls.remove == 0, "T0084: the lock stays held until the terminal reply")
	findResend(#httpRequests - 1, BATTLE_MID):complete(cjson.encode({ error_code = 0, result = "ok" }), 200)
	ok(STATE.loadingCalls.remove == 1, "T0084: the terminal reply released the one lock")
	ok(#callbacks == 1 and callbacks[1].remove == 1, "T0084: the release ran before the terminal callback")
	ok(callbacks[1].code == xyd.error.OK and callbacks[1].body.result == "ok",
		"T0084: the callback still received the stock reply")
	fireBackground()
	ok(STATE.loadingCalls.remove == 1, "T0084: no later path released the lock a second time")
end

-- 23. T0084: every abandon path releases the one LoadingProxy lock once ------
do
	local cases = 0
	local function abandonedRelease(label, trigger)
		cases = cases + 1
		local backend = buildBackend(CAPABLE)
		local job = makeJob({ attempt_id = string.format("%08d-2323-4323-8323-232323232323", cases) })
		local start = #httpRequests
		local held = sendBattleNoLoading(backend, function() end)
		held:complete(cjson.encode({ error_code = 39901, jobs = { job } }), 200)
		trigger(backend, start)
		ok(STATE.loadingCalls.add == 1, label .. ": took one LoadingProxy lock")
		ok(STATE.loadingCalls.remove == 1, label .. ": released the lock exactly once")
		fireBackground()
		ok(STATE.loadingCalls.remove == 1, label .. ": no path released the lock twice")
		ok(STATE.loadingCalls.reset == 0, label .. ": showLoading=false used no stock reset")
	end
	abandonedRelease("session error", function(_, start)
		findUpload(start):complete(cjson.encode({ error_code = 20003, error_msg = "Unstable network,try to relogin!" }), 200)
	end)
	abandonedRelease("APP_ENTER_BACKGROUND", function()
		fireBackground()
	end)
	abandonedRelease("RETRIEVE_TOKEN", function(backend)
		backend:request(RETRIEVE_MID, {}, function() end, nil, false, false)
	end)
	abandonedRelease("terminal upload refusal", function(_, start)
		findUpload(start):complete(cjson.encode({ error_code = 35028, error_msg = "invalid" }), 409)
	end)
	abandonedRelease("re-send issue failure", function(backend, start)
		local original = backend.webRequest_
		backend.webRequest_ = function(self, mid, ...)
			if mid == BATTLE_MID then
				error("T0084 re-send issue failure", 0)
			end
			return original(self, mid, ...)
		end
		findUpload(start):complete(cjson.encode({ state = "STORED" }), 200)
	end)
end

-- 24. T0084: showLoading=true keeps its existing stock lock, undoubled --------
do
	local backend = buildBackend(CAPABLE)
	local job = makeJob({ attempt_id = "24242424-2424-4424-8424-242424242424" })
	local start = #httpRequests
	local callbacks = {}
	local held = sendBattle(backend, function(code, body)
		callbacks[#callbacks + 1] = { code = code, body = body, remove = STATE.loadingCalls.remove }
	end)
	ok(STATE.loadingCalls.add == 1, "T0084: showLoading=true keeps the stock addLoading")
	held:complete(cjson.encode({ error_code = 39901, jobs = { job } }), 200)
	ok(STATE.loadingCalls.add == 1, "T0084: showLoading=true took no extra hold lock")
	findUpload(start):complete(cjson.encode({ state = "STORED" }), 200)
	findResend(#httpRequests - 1, BATTLE_MID):complete(cjson.encode({ error_code = 0 }), 200)
	ok(STATE.loadingCalls.add == 2 and STATE.loadingCalls.reset == 1 and STATE.loadingCalls.remove == 1,
		"T0084: showLoading=true kept the stock add/reset/remove cycle, undoubled")
	ok(#callbacks == 1 and callbacks[1].remove == 1, "T0084: the stock release ran before the callback")
end

-- 25. T0084: a DECLINED upload carries a bounded, sanitized decline_detail ---
do
	local longDetail = string.rep("d", 300)
	local backend = buildBackend({
		manifest = CAPABLE.manifest,
		selftest = CAPABLE.selftest,
		runner = function()
			return {
				result = "DECLINED",
				decline_reason = "TIMEOUT",
				engine_ms = 12,
				detail = string.char(1) .. "bad" .. string.char(2) .. " detail " .. longDetail,
			}
		end,
	})
	local job = makeJob({ attempt_id = "25252525-2525-4525-8525-252525252525" })
	local start = #httpRequests
	local held = sendBattle(backend, function() end)
	held:complete(cjson.encode({ error_code = 39901, jobs = { job } }), 200)
	local upload = findUpload(start)
	local body = requestPayload(upload)
	ok(body.result == "DECLINED" and body.decline_reason == "TIMEOUT", "T0084: the DECLINED body keeps its reason")
	ok(type(body.decline_detail) == "string", "T0084: a DECLINED upload carries decline_detail")
	ok(#body.decline_detail == 256, "T0084: decline_detail is truncated to 256 bytes")
	ok(string.find(body.decline_detail, "%c") == nil, "T0084: decline_detail carries no control bytes")
	ok(string.find(body.decline_detail, "bad detail", 1, true) == 1, "T0084: the readable detail survives sanitizing")
	upload:complete(cjson.encode({ state = "DECLINED" }), 200)
	findResend(#httpRequests - 1, BATTLE_MID):complete(cjson.encode({ error_code = 0 }), 200)
end

-- 26. T0084: idle pre-warm runs frame by frame after capability and leaves the
-- corpus and table environment ready before Battle 1.
do
	scheduler.autoZero = false
	local realTime = os.time
	local clock = { value = 9000 }
	scheduler.now = clock.value
	os.time = function() return clock.value end
	local warm = { steps = 0, env = 0 }
	local deviceStub = {
		now_ms = function() return scheduler.now end,
		warmStep = function(budget)
			ok(budget == 8, "T0084: an idle warm slice asks for 8 ms")
			warm.steps = warm.steps + 1
			return warm.steps >= 3
		end,
		warmTableEnv = function()
			warm.env = warm.env + 1
			return true
		end,
	}
	local ran, failure = pcall(function()
		local backend = buildBackend({ manifest = CAPABLE.manifest, selftest = CAPABLE.selftest,
			runner = uploadedResult, device = deviceStub })
		backend:request(xyd.mid.LOBBY_INFO, { a = 1 }, function() end, nil, false, false)
		ok(#scheduledTasks() == 1, "T0084: the first live capability schedules one idle pre-warm frame")
		ok(warm.steps == 0, "T0084: no warm slice runs inside the stock request")
		local frames = 0
		while warm.env == 0 and frames < 8 do
			local tasks = scheduledTasks()
			ok(#tasks == 1, "T0084: one idle pre-warm step is outstanding per frame")
			fireScheduled(tasks[1], clock)
			frames = frames + 1
		end
		ok(warm.steps == 3, "T0084: the corpus warmed one 8 ms slice per idle frame")
		ok(warm.env == 1, "T0084: warmTableEnv ran once after the corpus warmed")
		ok(#scheduledTasks() == 0, "T0084: the pre-warm loop stopped when ready")
		local job = makeJob({ attempt_id = "26262626-2626-4262-8262-262626262626", deadline_unix = clock.value + 300 })
		local start = #httpRequests
		local held = sendBattle(backend, function() end)
		held:complete(cjson.encode({ error_code = 39901, jobs = { job } }), 200)
		local tasks = scheduledTasks()
		ok(#tasks == 1, "T0084: Battle 1 schedules one frame")
		fireScheduled(tasks[1], clock)
		ok(warm.env == 1, "T0084: Battle 1 found the table environment already built")
		ok(#STATE.runnerCalls == 1, "T0084: Battle 1 started without a table build")
		local battleFrames = 0
		while findUpload(start) == nil and battleFrames < 8 do
			fireScheduled(scheduledTasks()[1], clock)
			battleFrames = battleFrames + 1
		end
		local upload = findUpload(start)
		ok(upload ~= nil, "T0084: the pre-warmed Battle 1 uploaded its result")
		upload:complete(cjson.encode({ state = "STORED" }), 200)
		findResend(#httpRequests - 1, BATTLE_MID):complete(cjson.encode({ error_code = 0 }), 200)
	end)
	scheduler.autoZero = true
	os.time = realTime
	if not ran then
		error(failure, 0)
	end
end

-- 27. T0084: a real battle hold cancels the idle pre-warm immediately ---------
do
	scheduler.autoZero = false
	local realTime = os.time
	local clock = { value = 9500 }
	scheduler.now = clock.value
	os.time = function() return clock.value end
	local warm = { steps = 0, env = 0 }
	local deviceStub = {
		now_ms = function() return scheduler.now end,
		warmStep = function()
			warm.steps = warm.steps + 1
			return warm.steps > 2
		end,
		warmTableEnv = function()
			warm.env = warm.env + 1
			return true
		end,
	}
	local ran, failure = pcall(function()
		local backend = buildBackend({ manifest = CAPABLE.manifest, selftest = CAPABLE.selftest,
			runner = uploadedResult, device = deviceStub })
		backend:request(xyd.mid.LOBBY_INFO, {}, function() end, nil, false, false)
		local tasks = scheduledTasks()
		ok(#tasks == 1, "T0084: the idle pre-warm is pending")
		local prewarmID = tasks[1].id
		local start = #httpRequests
		local held = sendBattle(backend, function() end)
		held:complete(cjson.encode({ error_code = 39901, jobs = { makeJob({
			attempt_id = "27272727-2727-4727-8727-272727272727", deadline_unix = clock.value + 300 }) } }), 200)
		ok(scheduler.tasks[prewarmID] == nil, "T0084: a real hold cancelled the idle pre-warm frame")
		ok(warm.env == 0, "T0084: the cancelled idle pre-warm never built the table environment")
		local frames = 0
		while findUpload(start) == nil and frames < 16 do
			fireScheduled(scheduledTasks()[1], clock)
			frames = frames + 1
		end
		ok(findUpload(start) ~= nil, "T0084: the hold's own warm path still ran the job")
		findUpload(start):complete(cjson.encode({ state = "STORED" }), 200)
		findResend(#httpRequests - 1, BATTLE_MID):complete(cjson.encode({ error_code = 0 }), 200)
	end)
	scheduler.autoZero = true
	os.time = realTime
	if not ran then
		error(failure, 0)
	end
end

-- 28. T0084: APP_ENTER_BACKGROUND cancels the idle pre-warm immediately ------
do
	scheduler.autoZero = false
	local realTime = os.time
	local clock = { value = 9700 }
	scheduler.now = clock.value
	os.time = function() return clock.value end
	local warm = { steps = 0, env = 0 }
	local deviceStub = {
		now_ms = function() return scheduler.now end,
		warmStep = function()
			warm.steps = warm.steps + 1
			return false
		end,
		warmTableEnv = function()
			warm.env = warm.env + 1
			return true
		end,
	}
	local ran, failure = pcall(function()
		local backend = buildBackend({ manifest = CAPABLE.manifest, selftest = CAPABLE.selftest,
			runner = uploadedResult, device = deviceStub })
		backend:request(xyd.mid.LOBBY_INFO, {}, function() end, nil, false, false)
		local tasks = scheduledTasks()
		ok(#tasks == 1, "T0084: the idle pre-warm is pending")
		local prewarmID = tasks[1].id
		fireBackground()
		ok(scheduler.tasks[prewarmID] == nil, "T0084: backgrounding cancelled the idle pre-warm frame")
		ok(#scheduledTasks() == 0, "T0084: backgrounding left no pre-warm frame behind")
		ok(warm.steps == 0, "T0084: no warm slice ran before backgrounding")
		ok(warm.env == 0, "T0084: backgrounding never built the table environment")
	end)
	scheduler.autoZero = true
	os.time = realTime
	if not ran then
		error(failure, 0)
	end
end

-- 29. T0084: a wave that stops early uploads the results it already has ------
do
	local realTime = os.time
	local clock = { value = 10000 }
	scheduler.now = clock.value
	os.time = function() return clock.value end
	local ran, failure = pcall(function()
		local backend = buildBackend(CAPABLE)
		local firstJob = makeJob({ attempt_id = "29292929-2929-4929-8929-292929292929", deadline_unix = clock.value + 300 })
		local secondJob = makeJob({ attempt_id = "30303030-3030-4030-8030-303030303030", deadline_unix = clock.value - 10 })
		local start = #httpRequests
		local callbacks = { count = 0 }
		local held = sendBattle(backend, function() callbacks.count = callbacks.count + 1 end)
		held:complete(cjson.encode({ error_code = 39901, jobs = { firstJob, secondJob } }), 200)
		local uploads = findUploads(start)
		ok(#uploads == 1, "T0084: the early-stopped wave sent one batched upload")
		local body = requestPayload(uploads[1])
		ok(type(body.uploads) == "table" and #body.uploads == 1 and body.uploads[1].attempt_id == firstJob.attempt_id,
			"T0084: the batch carried only the finished job")
		uploads[1]:complete(cjson.encode({ state = "STORED" }), 200)
		local resend = findResend(#httpRequests - 1, BATTLE_MID)
		ok(resend ~= nil, "T0084: the early-stopped wave handed the held request back")
		resend:complete(cjson.encode({ error_code = 0, result = "expired" }), 200)
		ok(callbacks.count == 1, "T0084: the early-stopped wave ended in one terminal callback")
	end)
	os.time = realTime
	if not ran then
		error(failure, 0)
	end
end

-- 30. Kratos on device (2026-12-08): chunks are sized on the URL-encoded wire
-- body, and a refused chunk's jobs run again when the server redelivers them.
do
	local backend = buildBackend(CAPABLE)
	local denseReport = string.rep('{"a":"b"},', 15000)
	local jobs = {
		makeJob({ attempt_id = "31313131-3131-4131-8131-313131313131", __report = denseReport }),
		makeJob({ attempt_id = "32323232-3232-4232-8232-323232323232", __report = denseReport }),
		makeJob({ attempt_id = "33333333-3333-4333-8333-333333333333", __report = denseReport }),
	}
	ok(3 * #denseReport < 768 * 1024, "the dense wave is under the chunk budget in raw report bytes")
	local start = #httpRequests
	local callbacks = { count = 0 }
	local held = sendBattle(backend, function() callbacks.count = callbacks.count + 1 end)
	held:complete(cjson.encode({ error_code = 39901, jobs = jobs }), 200)
	local uploads = findUploads(start)
	ok(#uploads == 3, "a wave over the budget on the wire splits into one chunk per job")
	for _, upload in ipairs(uploads) do
		local wireBytes = #string.urlencode(cjson.encode(requestPayload(upload)))
		ok(wireBytes < 1024 * 1024, "every chunk stays under the edge's 1 MiB body limit on the wire")
	end
	local refusedID = requestPayload(uploads[1]).uploads[1].attempt_id
	uploads[1]:complete(cjson.encode({ error_code = 35028, error_msg = "", error = "request_too_large" }), 413)
	uploads[2]:complete(cjson.encode({ state = "STORED" }), 200)
	local requestsBefore = #httpRequests
	uploads[3]:complete(cjson.encode({ state = "STORED" }), 200)
	local resend = findResend(requestsBefore, BATTLE_MID)
	ok(resend ~= nil, "the wave with a refused chunk handed the held request back")
	local refusedJob
	for _, job in ipairs(jobs) do
		if job.attempt_id == refusedID then
			refusedJob = job
		end
	end
	local runsBefore = #STATE.runnerCalls
	requestsBefore = #httpRequests
	resend:complete(cjson.encode({ error_code = 39901, jobs = { refusedJob } }), 200)
	ok(#STATE.runnerCalls == runsBefore + 1, "the redelivered job of the refused chunk ran again")
	local rerunUploads = findUploads(requestsBefore)
	ok(#rerunUploads == 1 and requestPayload(rerunUploads[1]).uploads[1].attempt_id == refusedID,
		"the rerun uploaded the redelivered job")
	requestsBefore = #httpRequests
	rerunUploads[1]:complete(cjson.encode({ state = "STORED" }), 200)
	local finalResend = findResend(requestsBefore, BATTLE_MID)
	ok(finalResend ~= nil, "the rerun wave handed the held request back")
	finalResend:complete(cjson.encode({ error_code = 0, result = "ok" }), 200)
	ok(callbacks.count == 1, "the wave ended in one terminal callback")
end

print(string.format("SIMULATED BACKEND_CLIENT_BATTLE PASS: %d assertions", STATE.assertions))
