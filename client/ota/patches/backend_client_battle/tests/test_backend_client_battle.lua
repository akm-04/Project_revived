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
	loadingPercents = {},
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
		setLoadingPercent = function(_, percent) STATE.loadingPercents[#STATE.loadingPercents + 1] = percent end,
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

-- The stock zlib branch is exercised as the identity transform: the harness
-- only needs a reversible payload that travels through the multipart field.
package.preload["zlib"] = function()
	return {
		deflate = function()
			return function(text)
				return text
			end
		end,
	}
end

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
	function request:addFormContents(name, value, length)
		self.formContents = self.formContents or {}
		self.formLengths = self.formLengths or {}
		self.formContents[name] = value
		self.formLengths[name] = length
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
	local form = request.formContents and request.formContents.payload
	if type(form) == "string" then
		return cjson.decode(form)
	end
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

-- 3b. CLIENT_BATTLE_DELIVERY_V1 rulings 5/6: one request in flight, per-attempt
-- acknowledgement, and the next request carries only the unacknowledged result.
do
	local backend = buildBackend(CAPABLE)
	local firstJob = makeJob({ attempt_id = "12121212-1212-1212-1212-121212121212" })
	local secondJob = makeJob({ attempt_id = "13131313-1313-1313-1313-131313131313" })
	local callbacks = { count = 0 }
	local start = #httpRequests
	local held = sendBattle(backend, function() callbacks.count = callbacks.count + 1 end)
	held:complete(cjson.encode({ error_code = 39901, jobs = { firstJob, secondJob } }), 200)
	ok(#STATE.runnerCalls == 2, "both jobs ran")
	local uploads = findUploads(start)
	ok(#uploads == 1, "exactly one MID 9901 request is in flight while two results are queued")
	local firstBody = requestPayload(uploads[1])
	ok(firstBody.mid == 9901 and firstBody.attempt_id == firstJob.attempt_id,
		"the in-flight request carries the first finished result")
	local requestsBefore = #httpRequests
	uploads[1]:complete(cjson.encode({ results = {
		{ attempt_id = firstJob.attempt_id, state = "STORED" },
	} }), 200)
	local secondUploads = findUploads(requestsBefore)
	ok(#secondUploads == 1, "the acknowledged attempt released the next request")
	local secondBody = requestPayload(secondUploads[1])
	ok(secondBody.attempt_id == secondJob.attempt_id,
		"the next request carries only the still-unacknowledged second result")
	ok(findResend(requestsBefore, BATTLE_MID) == nil, "no re-send while a result is unacknowledged")
	requestsBefore = #httpRequests
	secondUploads[1]:complete(cjson.encode({ results = {
		{ attempt_id = secondJob.attempt_id, state = "IDEMPOTENT" },
	} }), 200)
	local resend = findResend(requestsBefore, BATTLE_MID)
	ok(resend ~= nil, "the held request is re-sent once every result is acknowledged")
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

-- 7b. A failure the outbox resends itself raises no stock toast (LQ-43) -------
do
	local backend = buildBackend(CAPABLE)
	local job = makeJob({ attempt_id = "77777777-7777-7777-7777-77777777777b" })
	local start = #httpRequests
	local held = sendBattle(backend, function() end)
	held:complete(cjson.encode({ error_code = 39901, jobs = { job } }), 200)
	local toasted = {}
	local stockGetContent = xyd.tables.message.getContent
	xyd.tables.message.getContent = function(_, code)
		toasted[#toasted + 1] = code
		return nil
	end
	findUpload(start):complete(cjson.encode({ error_code = 35033, error_msg = "" }), 503)
	xyd.tables.message.getContent = stockGetContent
	ok(#toasted == 0, "a handled 35033 upload failure looked up no stock toast")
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

-- 11. CLIENT_BATTLE_DELIVERY_V1 ruling 1: MID 9901 takes the stock zlib
-- multipart path; every other MID keeps the stock URL-encoded path.
do
	local backend = buildBackend(CAPABLE)
	backend:request(xyd.mid.LOBBY_INFO, { a = 1 }, function() end, nil, false, false)
	local stock = lastRequest()
	ok(stock.formContents == nil and type(stock.postValues.payload) == "string",
		"another MID keeps the stock URL-encoded form")
	ok(stock.timeout == 20, "the stock URL-encoded path keeps its 20 s timeout")
	stock:complete(cjson.encode({ error_code = 0 }), 200)
	local job = makeJob({ attempt_id = "bbbbbbbb-bbbb-bbbb-bbbb-bbbbbbbbbbbb" })
	local held = sendBattle(backend, function() end)
	held:complete(cjson.encode({ error_code = 39901, jobs = { job } }), 200)
	local upload = lastRequest()
	ok(type(upload.formContents) == "table" and type(upload.formContents.payload) == "string",
		"MID 9901 leaves through the stock multipart payload field")
	ok(upload.postValues.payload == nil, "MID 9901 no longer URL-encodes its body")
	ok(upload.timeout == 30, "the zlib multipart path keeps its 30 s timeout")
	upload:complete(cjson.encode({ state = "STORED" }), 200)
	lastRequest():complete(cjson.encode({ error_code = 0 }), 200)
end

-- 11b. A near-limit report stays under the 3 MiB zlib envelope budget --------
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
	local job = makeJob({ attempt_id = "bbbbbbbb-bbbb-bbbb-bbbb-bbbbbbbbbbbc" })
	local held = sendBattle(backend, function() end)
	held:complete(cjson.encode({ error_code = 39901, jobs = { job } }), 200)
	local upload = lastRequest()
	ok(upload ~= nil, "the near-limit report was uploaded")
	local rawJSON = assert(upload.formContents and upload.formContents.payload, "the near-limit upload has a multipart payload")
	ok(#rawJSON < 3 * 1024 * 1024, "the near-limit envelope is under the 3 MiB request budget")
	ok(#rawJSON > 240 * 1024, "the near-limit body actually exercised escaping")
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

-- 13b. CLIENT_BATTLE_DELIVERY_V1 ruling 5: a logout/token drop clears the
-- outbox, so the saved body is not resent and a fresh hold runs the job again.
do
	local backend = buildBackend(CAPABLE)
	local job = makeJob({ attempt_id = "dededede-dede-4ede-8ede-dededededede" })
	local callbacks = { count = 0 }
	local start = #httpRequests
	local held = sendBattle(backend, function() callbacks.count = callbacks.count + 1 end)
	held:complete(cjson.encode({ error_code = 39901, jobs = { job } }), 200)
	local upload = findUpload(start)
	backend:request(RETRIEVE_MID, {}, function() end, nil, false, false)
	local requestsBefore = #httpRequests
	upload:complete(cjson.encode({ results = {
		{ attempt_id = job.attempt_id, state = "STORED" },
	} }), 200)
	ok(#httpRequests == requestsBefore, "a dropped hold never resends the saved body")
	local fresh = sendBattle(backend, function() end)
	fresh:complete(cjson.encode({ error_code = 39901, jobs = { job } }), 200)
	ok(#STATE.runnerCalls == 2, "the fresh hold ran the job again after logout cleared the outbox")
	local freshUpload = findUpload(#httpRequests - 1)
	ok(freshUpload ~= nil, "the fresh hold uploaded its own result")
	freshUpload:complete(cjson.encode({ state = "STORED" }), 200)
	lastRequest():complete(cjson.encode({ error_code = 0 }), 200)
end

-- 14. CLIENT_BATTLE_DELIVERY_V1 ruling 5: a spent retry budget hands the held
-- request back with the saved body; the redelivered job uploads that same body
-- instead of running again (the old stranded single-job case).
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
		local firstUpload = assert(findUpload(start))
		local savedPayload = firstUpload.formContents.payload
		local attempts = { firstUpload }
		for _ = 1, 2 do
			lastRequest():fail()
			attempts[#attempts + 1] = lastRequest()
		end
		lastRequest():fail()
		ok(countUploads(start) == 3, "the upload retry budget issued exactly three attempts")
		for _, attempt in ipairs(attempts) do
			ok(attempt.formContents.payload == savedPayload, "every retry resends the same saved bytes")
		end
		ok(#STATE.runnerCalls == 1, "delivery failures never re-simulate the job")
		local resend = assert(findResend(#httpRequests - 1, BATTLE_MID))
		resend:complete(cjson.encode({ error_code = 39901, jobs = { job } }), 200)
		ok(#STATE.runnerCalls == 1, "the redelivered job with a saved result was not run again")
		local resumed = findUpload(#httpRequests - 1)
		ok(resumed ~= nil and resumed.formContents.payload == savedPayload,
			"the redelivery uploaded the saved body")
		ok(#scheduledTasks() == 0, "a redelivery with a saved result never enters the duplicate wait")
		ok(countUploads(start) == 4, "the redelivery issued exactly one saved-body upload")
		resumed:complete(cjson.encode({ results = {
			{ attempt_id = job.attempt_id, state = "STORED" },
		} }), 200)
		local finalResend = assert(findResend(#httpRequests - 1, BATTLE_MID))
		finalResend:complete(cjson.encode({ error_code = 0, result = "real" }), 200)
		ok(#callbacks == 1, "the stranded wave ended in one terminal callback")
		ok(callbacks[1].code == xyd.error.OK and callbacks[1].body.result == "real",
			"the terminal callback received the server's real reply")
	end)
	os.time = realTime
	if not ran then
		error(failure, 0)
	end
end

-- 15. A247: a duplicate control reply for a job with no saved result still
-- waits a bounded time; after the budget the hold is dropped without a
-- terminal control code and without a new request.
do
	local realTime = os.time
	local clock = { value = 2000 }
	scheduler.now = clock.value
	os.time = function() return clock.value end
	local ran, failure = pcall(function()
		local backend = buildBackend(CAPABLE)
		-- An expired job is never simulated and uploads nothing, so the
		-- redelivery has no saved result to send.
		local job = makeJob({ attempt_id = "fefefefe-fefe-4efe-afef-fefefefefefe", deadline_unix = clock.value - 10 })
		local callbacks = { count = 0 }
		local start = #httpRequests
		local held = sendBattle(backend, function() callbacks.count = callbacks.count + 1 end)
		held:complete(cjson.encode({ error_code = 39901, jobs = { job } }), 200)
		ok(#STATE.runnerCalls == 0, "the expired job was not simulated")
		ok(countUploads(start) == 0, "the expired job uploaded nothing")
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
		ok(countUploads(start) == 0, "A247: the bounded duplicate path uploads nothing")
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

-- 17. CLIENT_BATTLE_DELIVERY_V1 ruling 6: the upload starts while the next job
-- still runs; a whole-request refusal keeps the body saved and lets the wave
-- run on, and the next request resends it. Nothing is simulated twice.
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
		ok(#STATE.runnerCalls == 0, "no job runs synchronously when the scheduler queues the frame")
		local frames = 0
		while #findUploads(start) == 0 and frames < 24 do
			local tasks = scheduledTasks()
			ok(#tasks == 1, "exactly one frame slice is outstanding")
			fireScheduled(tasks[1], clock)
			frames = frames + 1
		end
		local upload = assert(findUploads(start)[1])
		ok(#STATE.runnerCalls == 1, "the upload started while the second job was still queued")
		ok(requestPayload(upload).attempt_id == firstJob.attempt_id,
			"the in-flight upload carries the finished job's result")
		local requestsBefore = #httpRequests
		upload:complete(cjson.encode({ error_code = 35028, error_msg = "invalid" }), 409)
		ok(findResend(requestsBefore, BATTLE_MID) == nil, "a refused request does not end a wave that still runs")
		local moreFrames = 0
		while #findUploads(requestsBefore) == 0 and moreFrames < 24 do
			local tasks = scheduledTasks()
			ok(#tasks == 1, "the wave keeps exactly one frame slice after the refusal")
			fireScheduled(tasks[1], clock)
			moreFrames = moreFrames + 1
		end
		ok(#STATE.runnerCalls == 2, "the refusal did not stop the second job or rerun the first")
		local retry = assert(findUploads(requestsBefore)[1])
		local carried = requestPayload(retry).uploads
		ok(type(carried) == "table" and #carried == 2 and carried[1].attempt_id == firstJob.attempt_id
			and carried[2].attempt_id == secondJob.attempt_id,
			"the next request resends the saved first result with the second")
		local beforeAck = #httpRequests
		retry:complete(cjson.encode({ results = {
			{ attempt_id = firstJob.attempt_id, state = "STORED" },
			{ attempt_id = secondJob.attempt_id, state = "STORED" },
		} }), 200)
		ok(STATE.finishWaveCalls == 1, "the wave ran its end-of-wave collection once")
		local resend = findResend(beforeAck, BATTLE_MID)
		ok(resend ~= nil, "the acknowledged wave handed the held request back once")
		resend:complete(cjson.encode({ error_code = 0, result = "server" }), 200)
		ok(#callbacks == 1 and callbacks[1].code == xyd.error.OK and callbacks[1].body.result == "server",
			"the terminal callback receives the server's real reply")
	end)
	scheduler.autoZero = true
	os.time = realTime
	if not ran then
		error(failure, 0)
	end
end

-- 17b. CLIENT_BATTLE_DELIVERY_V1 ruling 6: the retry budget belongs to the one
-- request in flight; the queued result goes next, and an older-server reply
-- without "results" acknowledges the entries it received.
do
	local backend = buildBackend(CAPABLE)
	local firstJob = makeJob({ attempt_id = "17171717-1717-4171-8171-171717171719" })
	local secondJob = makeJob({ attempt_id = "18181818-1818-4181-8181-181818181819" })
	local callbacks = { count = 0 }
	local start = #httpRequests
	local held = sendBattle(backend, function() callbacks.count = callbacks.count + 1 end)
	held:complete(cjson.encode({ error_code = 39901, jobs = { firstJob, secondJob } }), 200)
	local uploads = findUploads(start)
	ok(#uploads == 1, "only one MID 9901 request is in flight for the wave")
	ok(requestPayload(uploads[1]).attempt_id == firstJob.attempt_id, "the in-flight request carries Job 1's result")
	failUploadTimes(uploads[1], 2)
	ok(countUploads(start) == 3, "the transport retried twice before settling")
	ok(findResend(#httpRequests - 1, BATTLE_MID) == nil, "a pending retry does not re-send yet")
	local beforeAck = #httpRequests
	lastRequest():complete(cjson.encode({ results = {
		{ attempt_id = firstJob.attempt_id, state = "STORED" },
	} }), 200)
	local secondUpload = findUpload(beforeAck)
	ok(secondUpload ~= nil, "the settled request released the queued second result")
	ok(requestPayload(secondUpload).attempt_id == secondJob.attempt_id,
		"the next request carries only the queued second result")
	local beforeSecondAck = #httpRequests
	secondUpload:complete(cjson.encode({ state = "STORED" }), 200)
	local resend = findResend(beforeSecondAck, BATTLE_MID)
	ok(resend ~= nil, "an older-server reply without results acknowledges the request's entries")
	ok(callbacks.count == 0, "the upload retries never reached the terminal callback")
	resend:complete(cjson.encode({ error_code = 0, result = "retried" }), 200)
	ok(callbacks.count == 1, "the retried wave ended in one terminal callback")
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

-- 22b. The loading percent climbs once and reaches 100 only after the last ack
do
	local backend = buildBackend(CAPABLE)
	local firstJob = makeJob({ attempt_id = "2b2b2b2b-2b2b-4b2b-8b2b-2b2b2b2b2b2b" })
	local secondJob = makeJob({ attempt_id = "2c2c2c2c-2c2c-4c2c-8c2c-2c2c2c2c2c2c" })
	STATE.loadingPercents = {}
	local start = #httpRequests
	local held = sendBattleNoLoading(backend, function() end)
	held:complete(cjson.encode({ error_code = 39901, jobs = { firstJob, secondJob } }), 200)
	local shown = STATE.loadingPercents
	ok(shown[#shown] == 99, "both battles done but results unacknowledged shows 99, not 100")
	local falls = false
	for index = 2, #shown do
		if shown[index] < shown[index - 1] then
			falls = true
		end
	end
	ok(not falls, "the loading percent never falls")
	findUploads(start)[1]:complete(cjson.encode({ results = {
		{ attempt_id = firstJob.attempt_id, state = "STORED" },
	} }), 200)
	ok(shown[#shown] == 99, "one result still unacknowledged keeps 99")
	local requestsBefore = #httpRequests
	findUploads(requestsBefore - 1)[1]:complete(cjson.encode({ results = {
		{ attempt_id = secondJob.attempt_id, state = "STORED" },
	} }), 200)
	ok(shown[#shown] == 100, "the last acknowledgement shows 100")
	findResend(requestsBefore, BATTLE_MID):complete(cjson.encode({ error_code = 0, result = "ok" }), 200)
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
		findResend(#httpRequests - 1, BATTLE_MID):complete(cjson.encode({ error_code = 0, result = "server" }), 200)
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
		ok(#uploads == 1, "the early-stopped wave sent its one finished result")
		local body = requestPayload(uploads[1])
		ok(body.attempt_id == firstJob.attempt_id, "the upload carried only the finished job")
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

-- 30. CLIENT_BATTLE_DELIVERY_V1 ruling 1: chunks are sized on the JSON envelope
-- (under the 1 MiB compressed edge cap, at most eight results); a REFUSED
-- acknowledgement is terminal for its attempt.
do
	local backend = buildBackend(CAPABLE)
	local jobs = {}
	for index = 1, 8 do
		jobs[index] = makeJob({
			attempt_id = string.format("%08d-3030-4030-8030-303030303030", index),
			__report_size = 200 * 1024,
		})
	end
	local start = #httpRequests
	local callbacks = { count = 0 }
	local held = sendBattle(backend, function() callbacks.count = callbacks.count + 1 end)
	held:complete(cjson.encode({ error_code = 39901, jobs = jobs }), 200)
	local firstUploads = findUploads(start)
	ok(#firstUploads == 1, "only the first finished result is in flight")
	ok(requestPayload(firstUploads[1]).attempt_id == jobs[1].attempt_id, "the first request carries Job 1")
	local beforeFirstAck = #httpRequests
	firstUploads[1]:complete(cjson.encode({ results = {
		{ attempt_id = jobs[1].attempt_id, state = "STORED" },
	} }), 200)
	local largeUploads = findUploads(beforeFirstAck)
	ok(#largeUploads == 1, "the settled request released the queued results as one request")
	local largeBody = requestPayload(largeUploads[1])
	ok(type(largeBody.uploads) == "table" and #largeBody.uploads == 4,
		"the seven queued results split into a four-result request under 1 MiB")
	local largeJSON = largeUploads[1].formContents.payload
	ok(#largeJSON < 1024 * 1024, "the chunked envelope stays under the 1 MiB compressed cap even uncompressed")
	local results = {}
	for _, entry in ipairs(largeBody.uploads) do
		results[#results + 1] = { attempt_id = entry.attempt_id, state = "STORED" }
	end
	results[#results].state = "REFUSED"
	results[#results].code = "CLIENT_BATTLE_EXPIRED"
	local refusedID = largeBody.uploads[#largeBody.uploads].attempt_id
	local beforeLargeAck = #httpRequests
	largeUploads[1]:complete(cjson.encode({ results = results }), 200)
	local lastUpload = findUpload(beforeLargeAck)
	ok(lastUpload ~= nil, "the remaining results went in the next request")
	local lastBody = requestPayload(lastUpload)
	ok(type(lastBody.uploads) == "table" and #lastBody.uploads == 3
		and lastBody.uploads[3].attempt_id == jobs[8].attempt_id, "the last request carries results six to eight")
	ok(#STATE.runnerCalls == 8, "no result was simulated again")
	local beforeLastAck = #httpRequests
	lastUpload:complete(cjson.encode({ results = {
		{ attempt_id = jobs[6].attempt_id, state = "STORED" },
		{ attempt_id = jobs[7].attempt_id, state = "STORED" },
		{ attempt_id = jobs[8].attempt_id, state = "STORED" },
	} }), 200)
	local resend = findResend(beforeLastAck, BATTLE_MID)
	ok(resend ~= nil, "the wave handed the held request back")
	ok(countUploads(beforeLastAck) == 0, "the REFUSED attempt was not uploaded again")
	ok(#STATE.runnerCalls == 8, "the REFUSED attempt was not run again")
	ok(refusedID ~= jobs[8].attempt_id, "the refused attempt was one of the earlier results")
	resend:complete(cjson.encode({ error_code = 0, result = "ok" }), 200)
	ok(callbacks.count == 1, "the wave ended in one terminal callback")
end

-- 31. CLIENT_BATTLE_DELIVERY_V1 ruling 3: a 200 reply without an acknowledgement
-- for the entry keeps the saved body; the redelivery uploads it again.
do
	local backend = buildBackend(CAPABLE)
	local job = makeJob({ attempt_id = "31313131-3131-4131-8131-313131313131" })
	local runsBefore = #STATE.runnerCalls
	local callbacks = { count = 0 }
	local start = #httpRequests
	local held = sendBattle(backend, function() callbacks.count = callbacks.count + 1 end)
	held:complete(cjson.encode({ error_code = 39901, jobs = { job } }), 200)
	local upload = assert(findUpload(start))
	local savedPayload = upload.formContents.payload
	upload:complete(cjson.encode({}), 200)
	local resend = assert(findResend(#httpRequests - 1, BATTLE_MID))
	resend:complete(cjson.encode({ error_code = 39901, jobs = { job } }), 200)
	local again = findUpload(#httpRequests - 1)
	ok(again ~= nil and again.formContents.payload == savedPayload,
		"an unacknowledged result was uploaded again from the outbox")
	ok(#STATE.runnerCalls == runsBefore + 1, "the unacknowledged result was not simulated again")
	again:complete(cjson.encode({ results = {
		{ attempt_id = job.attempt_id, state = "STORED" },
	} }), 200)
	lastRequest():complete(cjson.encode({ error_code = 0 }), 200)
	ok(callbacks.count == 1, "the unacknowledged wave ended in one terminal callback")
end

-- 32. T0137 delivery-throughput bench: N pushed jobs run through the shipped
-- runner and MID 9901 outbox with no held gameplay request, and the run ends
-- when every result is acknowledged.
do
	scheduler.tasks = {}
	local backend = buildBackend(CAPABLE)
	local jobs = {}
	for index = 1, 5 do
		jobs[index] = makeJob({
			attempt_id = string.format("%08d-0000-4000-8000-000000000000", index),
			prepared_input = { heroes = { 1, 2, 3 } },
		})
	end
	local start = #httpRequests
	ok(type(xyd.__gxbBattleDeliveryBench) == "function", "the delivery bench entry point is installed")
	local accepted = xyd.__gxbBattleDeliveryBench(backend, {
		bench_id = "abcdefabcdefabcdefabcdefabcdefab", kind = "delivery", total_jobs = 5, jobs = jobs,
	})
	ok(accepted == true, "the delivery bench accepted a five-job push")
	ok(#STATE.runnerCalls == 5, "every delivery job ran once")
	local acknowledged = 0
	local searchFrom = start
	while true do
		local upload = findUpload(searchFrom)
		if upload == nil then
			break
		end
		local body = requestPayload(upload)
		local entries = body.uploads or { body }
		local results = {}
		for _, entry in ipairs(entries) do
			results[#results + 1] = { attempt_id = entry.attempt_id, state = "STORED" }
			acknowledged = acknowledged + 1
		end
		searchFrom = #httpRequests
		upload:complete(cjson.encode({ results = results }), 200)
	end
	ok(acknowledged == 5, "every delivery result was uploaded by MID 9901 and acknowledged")
	ok(findResend(start, BATTLE_MID) == nil, "a delivery run never re-sends a held gameplay request")
	ok(#STATE.runnerCalls == 5, "no delivery job was simulated twice")
	ok(#scheduledTasks() == 0, "an acknowledged delivery run leaves no retry behind")
	-- CLIENT_BENCH_V2: one small summary on MID 9903 carries the phone's own
	-- figures after the outbox is empty.
	local summary = findResend(start, 9903)
	ok(summary ~= nil, "the delivery run sends one end-of-run summary on MID 9903")
	if summary ~= nil then
		local summaryBody = requestPayload(summary)
		ok(summaryBody.result == "SUMMARY" and summaryBody.bench_id == "abcdefabcdefabcdefabcdefabcdefab",
			"the summary names the run and its kind")
		ok(type(summaryBody.max_outbox_depth) == "number" and summaryBody.max_outbox_depth >= 0,
			"the summary reports the deepest outbox")
		local reportedRuns = 0
		for _, row in ipairs(summaryBody.runs or {}) do
			reportedRuns = reportedRuns + (tonumber(row.runs) or 0)
		end
		ok(reportedRuns == 5, "the summary reports five runner executions (got " .. tostring(reportedRuns) .. ")")
		summary:complete(cjson.encode({ state = "STORED" }), 200)
	end
end

-- 33. T0137: a failed delivery chunk is retried from the outbox, never
-- re-simulated, and the run ends once the saved body is acknowledged.
do
	scheduler.tasks = {}
	local backend = buildBackend(CAPABLE)
	local jobs = {
		makeJob({ attempt_id = "41414141-4141-4141-8141-414141414141", prepared_input = { heroes = { 1 } } }),
		makeJob({ attempt_id = "42424242-4242-4242-8242-424242424242", prepared_input = { heroes = { 2 } } }),
	}
	local start = #httpRequests
	ok(xyd.__gxbBattleDeliveryBench(backend, {
		bench_id = "bcbcbcbcbcbcbcbcbcbcbcbcbcbcbcbc", kind = "delivery", total_jobs = 2, jobs = jobs,
	}) == true, "the delivery bench accepted a two-job push")
	local first = findUpload(start)
	ok(first ~= nil, "the first delivery upload was issued")
	first:fail()
	local second = findUpload(start)
	ok(second ~= nil, "a transport failure retried the same chunk")
	second:fail()
	local third = findUpload(start)
	third:fail()
	ok(#scheduledTasks() > 0, "the spent transport budget scheduled an outbox retry")
	local task = scheduledTasks()[1]
	local beforeRetry = #httpRequests
	fireScheduled(task, { value = scheduler.now })
	local retried = findUpload(beforeRetry)
	ok(retried ~= nil, "the outbox retry uploaded the saved bodies")
	local retriedBody = requestPayload(retried)
	ok(retriedBody.attempt_id == jobs[1].attempt_id or #retriedBody.uploads == 2, "the retry re-sent the saved results")
	local results = {}
	for _, entry in ipairs(retriedBody.uploads or { retriedBody }) do
		results[#results + 1] = { attempt_id = entry.attempt_id, state = "IDEMPOTENT" }
	end
	retried:complete(cjson.encode({ results = results }), 200)
	ok(#STATE.runnerCalls == 2, "a delivery retry never simulated a job again")
	ok(countUploads(start) == 4, "the delivery run stopped after its acknowledgement (uploads=" .. tostring(countUploads(start)) .. ")")
	ok(#scheduledTasks() == 0, "the finished delivery run left no retry behind")
end

-- 34. T0137: a 100-job run pushed in eight-job frames drains its outbox under
-- partial acknowledgements and retryable whole-request failures. Every attempt
-- runs once and the run leaves no retry or saved result behind.
do
	scheduler.tasks = {}
	scheduler.autoZero = false
	local backend = buildBackend(CAPABLE)
	local benchID = string.rep("ef", 16)
	local jobs = {}
	for index = 1, 100 do
		jobs[index] = makeJob({
			attempt_id = string.format("%08x-0000-4000-8000-000000000000", index),
			prepared_input = { heroes = { index } },
		})
	end
	local start = #httpRequests
	for first = 1, 100, 8 do
		local batch = {}
		for index = first, math.min(first + 7, 100) do
			batch[#batch + 1] = jobs[index]
		end
		ok(xyd.__gxbBattleDeliveryBench(backend, {
			bench_id = benchID, kind = "delivery", total_jobs = 100, jobs = batch,
		}) == true, "an eight-job delivery frame was accepted")
	end
	local acknowledged = {}
	local uploadsSeen = 0
	local injectedFailures = 0
	local scanned = start
	while true do
		for _ = 1, 5000 do
			local tasks = scheduledTasks()
			if #tasks == 0 then
				break
			end
			table.sort(tasks, function(left, right)
				return left.at < right.at or (left.at == right.at and left.id < right.id)
			end)
			fireScheduled(tasks[1], { value = tasks[1].at })
		end
		local upload = findUpload(scanned)
		if upload == nil then
			break
		end
		scanned = #httpRequests
		uploadsSeen = uploadsSeen + 1
		local body = requestPayload(upload)
		local entries = body.uploads or { body }
		if uploadsSeen % 3 == 0 then
			injectedFailures = injectedFailures + 1
			upload:fail()
		elseif uploadsSeen % 5 == 0 and #entries > 1 then
			local results = {}
			for index = 1, math.floor(#entries / 2) do
				results[#results + 1] = { attempt_id = entries[index].attempt_id, state = "STORED" }
				acknowledged[entries[index].attempt_id] = true
			end
			upload:complete(cjson.encode({ results = results }), 200)
		else
			local results = {}
			for _, entry in ipairs(entries) do
				results[#results + 1] = { attempt_id = entry.attempt_id, state = "IDEMPOTENT" }
				acknowledged[entry.attempt_id] = true
			end
			upload:complete(cjson.encode({ results = results }), 200)
		end
	end
	local distinct = 0
	for _ in pairs(acknowledged) do
		distinct = distinct + 1
	end
	ok(distinct == 100, "every one of the 100 delivery results was acknowledged (got " .. tostring(distinct) .. ")")
	ok(uploadsSeen > 13, "the 100 results travelled in more than one MID 9901 request")
	ok(injectedFailures > 0, "the run injected a whole-request retryable failure")
	ok(#STATE.runnerCalls == 100, "every delivery attempt ran exactly once under the faults (runs=" .. tostring(#STATE.runnerCalls) .. ")")
	ok(#scheduledTasks() == 0, "the drained delivery run left no retry behind")
	ok(findResend(start, BATTLE_MID) == nil, "the delivery run never re-sent a held gameplay request")
	scheduler.autoZero = true
end

print(string.format("SIMULATED BACKEND_CLIENT_BATTLE PASS: %d assertions", STATE.assertions))
