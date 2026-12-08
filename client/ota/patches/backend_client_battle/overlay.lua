-- CLIENT_BATTLE_ROUTE_V3 ruling 8: the Backend.lua client-battle hook.
-- A 39901 reply holds its stock request, runs every job in app/gxb/battle/runner,
-- uploads each result by MID 9901 (ruling 14), then re-sends the held request.

local GXB_BATTLE_UPLOAD_MID = 9901
local GXB_BATTLE_REQUIRED_CODE = 39901
local GXB_BATTLE_UPLOAD_RETRY_LIMIT = 2
local GXB_BATTLE_MAX_JOBS_PER_REPLY = 8
local GXB_BATTLE_HEADER_NAME = "X-GXB-Battle"
local GXB_BATTLE_HEADER_MAX_BYTES = 96
local GXB_BATTLE_ENGINE_PREFIX = "GXB_CLIENT_ENGINE_V"
local GXB_BATTLE_MAX_ENGINE_MS = 600000
local GXB_BATTLE_MAX_COUNT = 2147483647
local GXB_BATTLE_DUPLICATE_MIN_WAIT_SECONDS = 1
local GXB_BATTLE_DUPLICATE_MAX_WAIT_SECONDS = 65
local GXB_BATTLE_DUPLICATE_GRACE_SECONDS = 2
local GXB_BATTLE_DUPLICATE_RESEND_LIMIT = 3
-- T0137 delivery-throughput bench: no held gameplay request exists, so the
-- outbox pump retries a failed chunk on its own after this delay, at most this
-- many times before the harness reports the run as failed.
local GXB_BATTLE_DELIVERY_RETRY_MS = 20
local GXB_BATTLE_DELIVERY_RETRY_LIMIT = 60
local GXB_BATTLE_DELIVERY_MAX_JOBS = 100
-- CLIENT_BENCH_V2: the one end-of-run summary the phone sends on MID 9903.
local GXB_BATTLE_BENCH_SUMMARY_MID = 9903

-- CLIENT_BATTLE_DELIVERY_V1 ruling 1: MID 9901 takes the stock zlib multipart
-- path, every other MID keeps the stock answer.
local gxbBattleStockSendAsFormData = var_0_1.sendAsFormData_

function var_0_1.sendAsFormData_(backend, mid)
	if mid == GXB_BATTLE_UPLOAD_MID then
		return true
	end
	return gxbBattleStockSendAsFormData(backend, mid)
end

local gxbBattleHolds = {}
-- gxbBattleDeliveries holds the T0137 delivery-bench runs, keyed by bench id.
-- They share the runner and outbox but have no held gameplay request.
local gxbBattleDeliveries = {}
local gxbBattleCapabilityHeader = nil

local gxbBattleDeclineReasons = {
	TIMEOUT = true,
	MEMORY = true,
	SELF_TEST = true,
	LOAD_ERROR = true,
	RUNTIME_ERROR = true,
	STREAM_ARGUMENT = true,
}

local gxbBattleSessionErrorCodes = {
	[20001] = true,
	[20002] = true,
	[20003] = true,
	[20004] = true,
}

local function gxbBattleDeepCopy(value, seen)
	if type(value) ~= "table" then
		return value
	end
	seen = seen or {}
	if seen[value] ~= nil then
		return seen[value]
	end
	local copy = {}
	seen[value] = copy
	for key, item in pairs(value) do
		copy[gxbBattleDeepCopy(key, seen)] = gxbBattleDeepCopy(item, seen)
	end
	return copy
end

local function gxbBattleIsSessionError(body)
	if type(body) ~= "table" then
		return false
	end
	return gxbBattleSessionErrorCodes[tonumber(body.error_code)] == true
end

-- The duplicate control reply waits on the game scheduler Backend.lua itself
-- uses (Backend.lua:1, :148), never on a busy loop.
local function gxbBattleScheduler()
	local loaded, scheduler = pcall(function()
		return import("framework.scheduler")
	end)
	if not loaded or type(scheduler) ~= "table" or type(scheduler.performWithDelayGlobal) ~= "function" then
		return nil
	end
	return scheduler
end

local function gxbBattleCancelWait(hold)
	if hold.waitTimer == nil then
		return
	end
	local scheduler = hold.scheduler
	local timer = hold.waitTimer
	hold.waitTimer = nil
	hold.scheduler = nil
	if scheduler ~= nil and type(scheduler.unscheduleGlobal) == "function" then
		pcall(scheduler.unscheduleGlobal, timer)
	end
end

local function gxbBattleCancelFrame(hold)
	if hold.frameTimer == nil then
		return
	end
	local scheduler = hold.frameScheduler
	local timer = hold.frameTimer
	hold.frameTimer = nil
	hold.framePending = false
	hold.frameScheduler = nil
	if scheduler ~= nil and type(scheduler.unscheduleGlobal) == "function" then
		pcall(scheduler.unscheduleGlobal, timer)
	end
end

-- The job deadline is server time; use the synced game clock when the model
-- has it, else the device wall clock.
local function gxbBattleNow()
	local loaded, serverTime = pcall(function()
		return xyd.ServerTime.get():getServerTime()
	end)
	if loaded and type(serverTime) == "number" then
		return serverTime
	end
	return os.time()
end

-- V6: the wave's end-of-wave collection. The device facade installs
-- runner.finishWave; a host without it (the simulated overlay test) is a
-- no-op.
local function gxbBattleFinishWave()
	local loaded, runner = pcall(require, "app.gxb.battle.runner")
	if loaded and type(runner) == "table" and type(runner.finishWave) == "function" then
		pcall(runner.finishWave)
		return
	end
	local loadedDevice, device = pcall(require, "app.gxb.battle_device")
	if loadedDevice and type(device) == "table" and type(device.finishWave) == "function" then
		pcall(device.finishWave)
	end
end

-- V6: a job whose deadline already passed is not simulated; the server has
-- expired it and the held request must go back for the server's real reply.
local function gxbBattleDeadlinePassed(job)
	local deadline = tonumber(job.deadline_unix)
	if deadline == nil then
		return false
	end
	return gxbBattleNow() >= deadline
end

-- The device facade answers the same monotonic wall clock it feeds engine_ms,
-- so wall_ms and setup_ms share one time base. A host without the facade (the
-- simulated overlay test) falls back to os.clock.
local function gxbBattleDeviceModule()
	local loaded, device = pcall(require, "app.gxb.battle_device")
	if loaded and type(device) == "table" then
		return device
	end
	return nil
end

local function gxbBattleClockMs()
	local device = gxbBattleDeviceModule()
	local nowMs = device ~= nil and (device.now_ms or device.nowMs) or nil
	if type(nowMs) == "function" then
		local called, value = pcall(nowMs)
		if called and type(value) == "number" then
			return value
		end
	end
	return os.clock() * 1000
end

-- Owner 2026-12-08: the phone's battle phases as GXB_TIMING lines, so a slow
-- first battle shows whether setup (corpus warm), the jobs or the wave's round
-- trips took the time. Timing only; absent without the zz_client_timing overlay.
local function gxbBattleTiming(event, startedAt)
	local timing = type(xyd) == "table" and xyd.__gxbTiming or nil
	if type(timing) ~= "table" or type(timing.emit) ~= "function" or type(startedAt) ~= "number" then
		return
	end
	pcall(timing.emit, timing, event, gxbBattleClockMs() - startedAt)
end

-- gxbBattleTimingMark emits a line whose values are already encoded in the
-- event text (the delivery bench's absolute timestamps), so the timing sink
-- only prefixes it.
local function gxbBattleTimingMark(event)
	local timing = type(xyd) == "table" and xyd.__gxbTiming or nil
	if type(timing) ~= "table" or type(timing.emit) ~= "function" then
		return
	end
	pcall(timing.emit, timing, event, 0)
end

-- V6: the corpus tables warm one bounded slice per frame before the first job,
-- so the 45-table decode never blocks the UI. A host without the facade warms
-- inside device.start as before.
local function gxbBattleWarmStep()
	local device = gxbBattleDeviceModule()
	if device == nil or type(device.warmStep) ~= "function" then
		return true
	end
	local called, done = pcall(device.warmStep, 8)
	if not called then
		return true
	end
	return done == true
end

-- T0084: once the capability is live on the first stock request, the lobby
-- warms the corpus one 8 ms idle slice per frame and then builds the parsed
-- table environment once. The first battle after an OTA relog therefore finds
-- both ready instead of paying the decode on its own clock. Any real hold, a
-- session drop or backgrounding cancels the loop at once.
local gxbBattlePrewarmTimer = nil
local gxbBattlePrewarmScheduler = nil

local function gxbBattleStopPrewarm()
	if gxbBattlePrewarmTimer == nil then
		return
	end
	local scheduler = gxbBattlePrewarmScheduler
	local timer = gxbBattlePrewarmTimer
	gxbBattlePrewarmTimer = nil
	gxbBattlePrewarmScheduler = nil
	if scheduler ~= nil and type(scheduler.unscheduleGlobal) == "function" then
		pcall(scheduler.unscheduleGlobal, timer)
	end
end

local function gxbBattlePrewarmActive()
	for _ in pairs(gxbBattleHolds) do
		return true
	end
	return false
end

local gxbBattlePrewarmTableEnv

local function gxbBattleSchedulePrewarm(step)
	if gxbBattlePrewarmTimer ~= nil or gxbBattlePrewarmActive() then
		return
	end
	local scheduler = gxbBattleScheduler()
	if scheduler == nil then
		return
	end
	gxbBattlePrewarmScheduler = scheduler
	gxbBattlePrewarmTimer = scheduler.performWithDelayGlobal(function()
		gxbBattlePrewarmTimer = nil
		gxbBattlePrewarmScheduler = nil
		pcall(step)
	end, 0)
end

local function gxbBattlePrewarmFrame()
	if gxbBattlePrewarmActive() then
		return
	end
	local device = gxbBattleDeviceModule()
	if device == nil or type(device.warmStep) ~= "function" then
		return
	end
	local called, done = pcall(device.warmStep, 8)
	if not called then
		return
	end
	if done ~= true then
		gxbBattleSchedulePrewarm(gxbBattlePrewarmFrame)
		return
	end
	gxbBattleSchedulePrewarm(gxbBattlePrewarmTableEnv)
end

gxbBattlePrewarmTableEnv = function()
	if gxbBattlePrewarmActive() then
		return
	end
	local device = gxbBattleDeviceModule()
	if device == nil or type(device.warmTableEnv) ~= "function" then
		return
	end
	pcall(device.warmTableEnv)
end

local function gxbBattleStartPrewarm()
	if gxbBattlePrewarmTimer ~= nil or gxbBattlePrewarmActive() then
		return
	end
	gxbBattleSchedulePrewarm(gxbBattlePrewarmFrame)
end

-- One bounded wait, measured against the job deadline the server issued. After
-- the deadline the server falls back to SERVER and answers with the stock reply.
local function gxbBattleDuplicateWait(deadlineUnix)
	local wait
	if type(deadlineUnix) == "number" then
		wait = deadlineUnix - gxbBattleNow() + GXB_BATTLE_DUPLICATE_GRACE_SECONDS
	else
		wait = GXB_BATTLE_DUPLICATE_MIN_WAIT_SECONDS
	end
	if wait < GXB_BATTLE_DUPLICATE_MIN_WAIT_SECONDS then
		wait = GXB_BATTLE_DUPLICATE_MIN_WAIT_SECONDS
	end
	if wait > GXB_BATTLE_DUPLICATE_MAX_WAIT_SECONDS then
		wait = GXB_BATTLE_DUPLICATE_MAX_WAIT_SECONDS
	end
	return wait
end

local function gxbBattleRemoveLoading(showLoading)
	if not showLoading then
		return
	end
	if xyd == nil or xyd.LoadingProxy == nil then
		return
	end
	pcall(function()
		xyd.LoadingProxy.get():removeLoading()
	end)
end

-- T0084: a client-routed battle (showLoading false) takes one LoadingProxy
-- lock for the silent simulation, so touches are swallowed while the engine
-- runs. Every exit releases the same single lock; the guard makes a second
-- release a no-op, so no path can unbalance the proxy counter.
local function gxbBattleAcquireLoadingLock(hold)
	if hold.ownsLoadingLock or hold.showLoading then
		return
	end
	hold.ownsLoadingLock = true
	pcall(function()
		if xyd == nil or xyd.LoadingProxy == nil then
			return
		end
		xyd.LoadingProxy.get():addLoading()
	end)
end

local function gxbBattleReleaseLoadingLock(hold)
	if not hold.ownsLoadingLock then
		return
	end
	hold.ownsLoadingLock = false
	pcall(function()
		local proxyModule = xyd ~= nil and xyd.LoadingProxy or nil
		local proxy = proxyModule ~= nil and proxyModule.get and proxyModule.get() or nil
		if proxy ~= nil and proxy.removeLoading ~= nil then
			proxy:removeLoading()
		end
	end)
end

-- Owner 2026-12-08: one climb per hold. A bench run's jobs arrive in several
-- pushes, so the denominator is the run's announced total, the value never
-- falls, and 100 waits until the last result is acknowledged.
local function gxbBattleProgressPercent(hold)
	local total = math.max(#(hold.jobs or {}), hold.expectedJobs or 0, 1)
	local percent = math.floor(hold.finishedJobs * 100 / total)
	if percent >= 100 and hold.outbox ~= nil and next(hold.outbox) ~= nil then
		percent = 99
	end
	if percent < (hold.shownPercent or 0) then
		percent = hold.shownPercent
	end
	hold.shownPercent = percent
	return percent
end

local function gxbBattleSetLoadingPercent(hold, percent)
	if not hold.ownsLoadingLock then
		return
	end
	local proxyModule = xyd ~= nil and xyd.LoadingProxy or nil
	local proxy = proxyModule ~= nil and proxyModule.get and proxyModule.get() or nil
	if proxy == nil or type(proxy.setLoadingPercent) ~= "function" then
		return
	end
	pcall(proxy.setLoadingPercent, proxy, percent)
end

local function gxbBattleForget(hold)
	gxbBattleCancelWait(hold)
	if hold.signature ~= nil and gxbBattleHolds[hold.signature] == hold then
		gxbBattleHolds[hold.signature] = nil
	end
	-- T0080: a timing overlay may wrap the caller's callback; the hold's own
	-- re-send must pass its terminal callback unwrapped so callback identity
	-- still finds this hold (duplicate 39901 handling).
	if type(xyd) == "table" and type(xyd.__gxbBattleHoldCallbacks) == "table" and hold.terminalCallback ~= nil then
		xyd.__gxbBattleHoldCallbacks[hold.terminalCallback] = nil
	end
	hold.jobs = nil
	hold.jobsByAttempt = nil
	hold.outbox = nil
	hold.outboxOrder = nil
	hold.params = nil
end

local function gxbBattleAbandon(hold)
	if hold == nil or hold.finished then
		return
	end
	hold.finished = true
	hold.abandoned = true
	gxbBattleCancelFrame(hold)
	if hold.handle ~= nil then
		local handle = hold.handle
		hold.handle = nil
		if type(handle.abort) == "function" then
			pcall(handle.abort, handle, "abandoned")
		end
	end
	gxbBattleForget(hold)
	if not hold.waveFinished then
		hold.waveFinished = true
		gxbBattleFinishWave()
	end
	if hold.resetLoading ~= nil then
		hold.resetLoading()
	end
	gxbBattleReleaseLoadingLock(hold)
end

local function gxbBattleDropAllHolds()
	gxbBattleStopPrewarm()
	local holds = gxbBattleHolds
	gxbBattleHolds = {}
	for _, hold in pairs(holds) do
		gxbBattleAbandon(hold)
	end
	local deliveries = gxbBattleDeliveries
	gxbBattleDeliveries = {}
	for _, hold in pairs(deliveries) do
		gxbBattleAbandon(hold)
	end
end

local function gxbBattleManifestHeader()
	local loaded, manifest = pcall(require, "app.gxb.battle.manifest")
	if not loaded or type(manifest) ~= "table" then
		return nil
	end
	local engineABI = manifest.engine_abi
	local corpusID = manifest.corpus_id
	if type(engineABI) ~= "string" or type(corpusID) ~= "string" then
		return nil
	end
	if string.sub(engineABI, 1, #GXB_BATTLE_ENGINE_PREFIX) ~= GXB_BATTLE_ENGINE_PREFIX then
		return nil
	end
	local abiNumber = string.sub(engineABI, #GXB_BATTLE_ENGINE_PREFIX + 1)
	if #abiNumber < 1 or #abiNumber > 4 or string.match(abiNumber, "^%d+$") == nil then
		return nil
	end
	if #corpusID ~= 64 or string.match(corpusID, "^[0-9a-f]+$") == nil then
		return nil
	end
	local header = engineABI .. ";" .. corpusID
	if #header > GXB_BATTLE_HEADER_MAX_BYTES then
		return nil
	end
	return header
end

-- T0071: the device facade installs runner.run and selftest.capability on the
-- modules this hook loads. A tree without the facade keeps both absent, so the
-- hook behaves exactly as before (no header, LOAD_ERROR) instead of guessing.
local function gxbBattleInstallDevice(runner, selftest)
	local loaded, device = pcall(require, "app.gxb.battle_device")
	if not loaded or type(device) ~= "table" or type(device.install) ~= "function" then
		return
	end
	pcall(device.install, runner, selftest)
end

local function gxbBattleCapability()
	if gxbBattleCapabilityHeader ~= nil then
		return gxbBattleCapabilityHeader
	end
	local loaded, selftest = pcall(require, "app.gxb.battle.selftest")
	if not loaded or type(selftest) ~= "table" then
		return nil
	end
	gxbBattleInstallDevice(nil, selftest)
	if selftest.capability ~= true then
		return nil
	end
	gxbBattleCapabilityHeader = gxbBattleManifestHeader()
	if gxbBattleCapabilityHeader ~= nil then
		gxbBattleStartPrewarm()
	end
	return gxbBattleCapabilityHeader
end

local function gxbBattleAddHeader(request)
	local value = gxbBattleCapability()
	if value == nil or request == nil then
		return false
	end
	local header = GXB_BATTLE_HEADER_NAME .. ": " .. value
	if pcall(function()
		request:addRequestHeader(header)
	end) then
		return true
	end
	if pcall(function()
		request:addRequestHeader(GXB_BATTLE_HEADER_NAME, value)
	end) then
		return true
	end
	return pcall(function()
		request:setHeaders({ header })
	end)
end

-- T0080: the capability probe runs under this call on the first stock request.
-- Report its own duration to the harness timing overlay when it is installed;
-- a cached capability stays under the floor and logs nothing.
local gxbBattleHeaderFloorMS = 5

local function gxbBattleAddTimedHeader(request)
	local timing = xyd ~= nil and xyd.__gxbTiming or nil
	if type(timing) ~= "table" or type(timing.start) ~= "function" or type(timing.emit) ~= "function" then
		gxbBattleAddHeader(request)
		return
	end
	local startedAt = timing:start()
	gxbBattleAddHeader(request)
	local elapsed = timing:finish(startedAt)
	if elapsed >= gxbBattleHeaderFloorMS then
		timing:emit("hook battle_header", elapsed)
	end
end

local function gxbBattleValidInteger(value, minimum, maximum)
	local number = tonumber(value)
	if number == nil or number < minimum or number > maximum or number % 1 ~= 0 then
		return nil
	end
	return number
end

-- T0084: the runner's decline text is diagnostic, never protocol identity.
-- Control bytes are stripped and the body is bounded to 256 bytes.
local function gxbBattleSanitizeDetail(detail)
	if type(detail) ~= "string" or detail == "" then
		return nil
	end
	detail = string.gsub(detail, "%c", "")
	if #detail > 256 then
		detail = string.sub(detail, 1, 256)
	end
	if detail == "" then
		return nil
	end
	return detail
end

local function gxbBattleDeclined(reason, engineMS, setupMS, detail)
	return {
		result = "DECLINED",
		decline_reason = reason,
		engine_ms = engineMS,
		setup_ms = setupMS or 0,
		detail = gxbBattleSanitizeDetail(detail),
	}
end

-- One runner result checked into the ruling-14 body shape. fallbackEngineMS is
-- the measured wall time when the engine did not report its own engine_ms.
local function gxbBattleAcceptResult(produced, fallbackEngineMS)
	if type(produced) ~= "table" then
		return gxbBattleDeclined("RUNTIME_ERROR", fallbackEngineMS or 0)
	end
	local engineMS = gxbBattleValidInteger(produced.engine_ms, 0, GXB_BATTLE_MAX_ENGINE_MS)
	if engineMS == nil then
		engineMS = fallbackEngineMS or 0
	end
	if engineMS < 0 then
		engineMS = 0
	end
	if engineMS > GXB_BATTLE_MAX_ENGINE_MS then
		engineMS = GXB_BATTLE_MAX_ENGINE_MS
	end
	-- The runner measures bootstrap + transforms + prepare on the same clock.
	local setupMS = gxbBattleValidInteger(produced.setup_ms, 0, GXB_BATTLE_MAX_ENGINE_MS) or 0
	if produced.result == "DECLINED" then
		local detail = gxbBattleSanitizeDetail(produced.detail)
		if detail ~= nil then
			print(string.format("GXB battle declined (%s): %s", tostring(produced.decline_reason), detail))
		end
		if produced.decline_reason ~= nil and gxbBattleDeclineReasons[produced.decline_reason] then
			return gxbBattleDeclined(produced.decline_reason, engineMS, setupMS, detail)
		end
		return gxbBattleDeclined("RUNTIME_ERROR", engineMS, setupMS, detail)
	end
	if produced.result ~= "UPLOADED" then
		return gxbBattleDeclined("RUNTIME_ERROR", engineMS, setupMS)
	end
	local outcome = produced.outcome
	local star = type(outcome) == "table" and gxbBattleValidInteger(outcome.star, 0, 3) or nil
	local frames = type(outcome) == "table" and gxbBattleValidInteger(outcome.frames, 0, GXB_BATTLE_MAX_COUNT) or nil
	if star == nil or frames == nil or type(outcome.timed_out) ~= "boolean" or type(outcome.report_error) ~= "boolean" then
		return gxbBattleDeclined("RUNTIME_ERROR", engineMS, setupMS)
	end
	local draws = gxbBattleValidInteger(produced.draws, 0, GXB_BATTLE_MAX_COUNT)
	local reseeds = gxbBattleValidInteger(produced.reseeds, 0, GXB_BATTLE_MAX_COUNT)
	if draws == nil or reseeds == nil or type(produced.report) ~= "string" then
		return gxbBattleDeclined("RUNTIME_ERROR", engineMS, setupMS)
	end
	return {
		result = "UPLOADED",
		outcome = {
			star = star,
			timed_out = outcome.timed_out,
			frames = frames,
			report_error = outcome.report_error,
		},
		report = produced.report,
		draws = draws,
		reseeds = reseeds,
		engine_ms = engineMS,
		setup_ms = setupMS,
	}
end

local function gxbBattleRunJob(job)
	local loaded, runner = pcall(require, "app.gxb.battle.runner")
	if not loaded or type(runner) ~= "table" then
		return gxbBattleDeclined("LOAD_ERROR", 0)
	end
	gxbBattleInstallDevice(runner)
	if type(runner.run) ~= "function" then
		return gxbBattleDeclined("LOAD_ERROR", 0)
	end
	local started = gxbBattleClockMs()
	local called, produced = pcall(runner.run, job)
	if not called then
		return gxbBattleDeclined("RUNTIME_ERROR", 0)
	end
	return gxbBattleAcceptResult(produced, math.floor(gxbBattleClockMs() - started))
end

-- A refusal finished handle keeps the cooperative path single-shaped.
local function gxbBattleFinishedHandle(result)
	return {
		step = function() return false end,
		result_value = function() return result end,
		status = function() return "DONE" end,
		abort = function() return result end,
	}
end

-- LQ-43 measurement: the runner's job-end release (a GC step, or a full
-- collection once the heap passes its ceiling) runs inside the last step.
local function gxbBattleProbeRelease(handle)
	local release = handle.release
	if type(release) ~= "function" then
		return
	end
	handle.release = function(self, ...)
		local heapBefore = collectgarbage("count")
		local startedAt = gxbBattleClockMs()
		release(self, ...)
		gxbBattleTimingMark(string.format("battle_release ms=%d heap_kb=%d after_kb=%d",
			math.floor(gxbBattleClockMs() - startedAt), math.floor(heapBefore), math.floor(collectgarbage("count"))))
	end
end

local function gxbBattleBegin(job)
	local loaded, runner = pcall(require, "app.gxb.battle.runner")
	if not loaded or type(runner) ~= "table" then
		return gxbBattleFinishedHandle(gxbBattleDeclined("LOAD_ERROR", 0))
	end
	gxbBattleInstallDevice(runner)
	if type(runner.start) == "function" then
		local called, handle = pcall(runner.start, job)
		if called and type(handle) == "table" and type(handle.step) == "function" then
			gxbBattleProbeRelease(handle)
			return handle
		end
		return gxbBattleFinishedHandle(gxbBattleDeclined(called and "RUNTIME_ERROR" or "LOAD_ERROR", 0))
	end
	-- A tree whose runner has no start still runs, blocking, in one slice.
	return gxbBattleFinishedHandle(gxbBattleRunJob(job))
end

-- V6 telemetry: wall_ms covers the whole job (setup + stepping), setup_ms the
-- bootstrap/transforms/prepare half. Both are optional on the server.
local function gxbBattleUploadBody(job, result, timings)
	local body = {
		attempt_id = job.attempt_id,
		engine_abi = job.engine_abi,
		corpus_id = job.corpus_id,
		engine_ms = result.engine_ms or 0,
		wall_ms = timings ~= nil and timings.wall_ms or 0,
		setup_ms = timings ~= nil and timings.setup_ms or 0,
		result = result.result,
	}
	if result.result == "UPLOADED" then
		body.outcome = result.outcome
		body.report = result.report
		body.draws = result.draws
		body.reseeds = result.reseeds
	else
		body.decline_reason = result.decline_reason
		if type(result.detail) == "string" and result.detail ~= "" then
			body.decline_detail = result.detail
		end
	end
	return body
end

local gxbBattleMaybeResend
local gxbBattleProcessNext
local gxbBattleHoldDuplicate
local gxbBattleFrame
local gxbBattleSchedule
local gxbBattleFinishJob
local gxbBattleBeginNext
local gxbBattleAdvance

-- A body that is not an error payload. MID 9901 answers { state = ... }, and a
-- stock success may add error_code = 0; anything else (35028, a 4xx/5xx body)
-- is a refusal even when the HTTP status is 200.
local function gxbBattleIsSuccessBody(response)
	if response == nil then
		return true
	end
	if type(response) ~= "table" then
		return false
	end
	local code = tonumber(response.error_code)
	return code == nil or code == 0
end

local function gxbBattleAddJobs(hold, jobs)
	local added = 0
	for _, job in ipairs(jobs) do
		if added >= GXB_BATTLE_MAX_JOBS_PER_REPLY then
			break
		end
		if type(job) == "table" and type(job.attempt_id) == "string" and job.attempt_id ~= "" and not hold.jobsByAttempt[job.attempt_id] then
			hold.jobsByAttempt[job.attempt_id] = true
			hold.jobs[#hold.jobs + 1] = job
			local deadline = tonumber(job.deadline_unix)
			if deadline ~= nil and (hold.deadline_unix == nil or deadline < hold.deadline_unix) then
				hold.deadline_unix = deadline
			end
			added = added + 1
		end
	end
	return added
end

-- CLIENT_BATTLE_DELIVERY_V1 rulings 1 and 6: chunk on the JSON envelope's own
-- byte length with at most eight results, and send one request at a time. The
-- edge caps the compressed part at 1 MiB and deflate can barely shrink dense
-- input, so the raw budget stays under that cap rather than the 3 MiB envelope.
local GXB_BATTLE_BATCH_UPLOAD_MAX_BYTES = 1024 * 1024 - 64 * 1024

local function gxbBattleEnvelopeBytes(entry)
	local encoded, text = pcall(json.encode, entry)
	if encoded and type(text) == "string" then
		return #text
	end
	local reportBytes = type(entry.report) == "string" and #entry.report or 0
	return reportBytes * 2 + 1024
end

local function gxbBattleBatchChunks(uploads)
	local chunks = {}
	local current = {}
	local currentBytes = 1024
	for _, entry in ipairs(uploads) do
		local entryBytes = gxbBattleEnvelopeBytes(entry)
		local overBytes = currentBytes + entryBytes > GXB_BATTLE_BATCH_UPLOAD_MAX_BYTES
		local overCount = #current >= GXB_BATTLE_MAX_JOBS_PER_REPLY
		if #current > 0 and (overBytes or overCount) then
			chunks[#chunks + 1] = current
			current = {}
			currentBytes = 1024
		end
		current[#current + 1] = entry
		currentBytes = currentBytes + entryBytes
	end
	if #current > 0 then
		chunks[#chunks + 1] = current
	end
	return chunks
end

local function gxbBattleChunkBody(chunk)
	if #chunk == 1 then
		return chunk[1]
	end
	return { uploads = chunk }
end

local function gxbBattleOutboxEntries(hold)
	local entries = {}
	for _, attemptID in ipairs(hold.outboxOrder) do
		local body = hold.outbox[attemptID]
		if body ~= nil then
			entries[#entries + 1] = body
		end
	end
	return entries
end

local function gxbBattleOutboxEmpty(hold)
	for _ in pairs(hold.outbox) do
		return false
	end
	return true
end

local function gxbBattleSavedResultsFor(hold, jobs)
	for _, job in ipairs(jobs) do
		if type(job) == "table" and type(job.attempt_id) == "string" and hold.outbox[job.attempt_id] ~= nil then
			return true
		end
	end
	return false
end

-- One GXB_TIMING line per delivered bench job: the engine's own duration, when
-- it was queued, when its chunk was sent and when the server acknowledged it,
-- plus the number of times the runner executed the attempt.
local function gxbBattleDeliveryAcknowledged(hold, entry)
	local id = entry.attempt_id
	local engineMS = type(entry.engine_ms) == "number" and entry.engine_ms or 0
	local queuedAt = hold.deliveryQueuedAt[id] or 0
	local uploadedAt = hold.deliverySentAt[id] or 0
	local acknowledgedAt = math.floor(gxbBattleClockMs())
	local runs = hold.deliveryRuns[id] or 0
	gxbBattleTimingMark(string.format("delivery %s engine_ms=%d queued_at=%d uploaded_at=%d ack_at=%d runs=%d",
		tostring(entry.mode or "unknown"), engineMS, queuedAt, uploadedAt, acknowledgedAt, runs))
end

-- CLIENT_BATTLE_DELIVERY_V1 ruling 3: a 200 reply carries one acknowledgement
-- per entry sent (STORED, IDEMPOTENT, DECLINED or REFUSED); none of those
-- states is retried. A single-entry reply may carry only the legacy state.
-- Returns false when some entry got no acknowledgement, so it stays saved.
local function gxbBattleAcknowledge(hold, chunk, response)
	local acknowledged = {}
	local results = type(response) == "table" and response.results
	if type(results) == "table" then
		for _, result in ipairs(results) do
			if type(result) == "table" and type(result.attempt_id) == "string" and type(result.state) == "string" then
				acknowledged[result.attempt_id] = true
			end
		end
	end
	local legacySingle = #chunk == 1 and type(response) == "table" and type(response.state) == "string"
	local complete = true
	for _, entry in ipairs(chunk) do
		local id = entry.attempt_id
		if type(id) == "string" and (acknowledged[id] or legacySingle) then
			if hold.delivery then
				gxbBattleDeliveryAcknowledged(hold, entry)
			end
			hold.outbox[id] = nil
			if hold.deliveryOutboxDepth ~= nil and hold.deliveryOutboxDepth > 0 then
				hold.deliveryOutboxDepth = hold.deliveryOutboxDepth - 1
			end
		else
			complete = false
		end
	end
	for index = #hold.outboxOrder, 1, -1 do
		if hold.outbox[hold.outboxOrder[index]] == nil then
			table.remove(hold.outboxOrder, index)
		end
	end
	return complete
end

-- A settled request starts the next one with every result still unacknowledged.
-- A whole-request refusal or a spent retry budget hands the held stock request
-- back with its bodies saved; the redelivery uploads those bodies, never a
-- rerun. A REFUSED acknowledgement only drops its own attempt.
local function gxbBattleUpload(hold)
	if hold.abandoned or hold.finished or hold.uploadInFlight then
		return
	end
	local entries = gxbBattleOutboxEntries(hold)
	if #entries == 0 then
		gxbBattleMaybeResend(hold)
		return
	end
	local chunk = gxbBattleBatchChunks(entries)[1]
	local body = gxbBattleChunkBody(chunk)
	if hold.delivery then
		local sentAt = math.floor(gxbBattleClockMs())
		for _, entry in ipairs(chunk) do
			local id = entry.attempt_id
			if type(id) == "string" and hold.deliverySentAt[id] == nil then
				hold.deliverySentAt[id] = sentAt
			end
		end
	end
	hold.uploadInFlight = true
	local attempts = 0
	local function settle()
		hold.uploadInFlight = false
	end
	-- A failed request keeps every body saved and lets the wave run on; the
	-- held stock request's redelivery uploads them again.
	local function stopForResend()
		hold.uploadFailed = true
		gxbBattleMaybeResend(hold)
	end
	local function send()
		if hold.abandoned or hold.finished then
			settle()
			return
		end
		local syncStartedAt = gxbBattleClockMs()
		local issued = pcall(function()
			hold.backend:webRequest_(GXB_BATTLE_UPLOAD_MID, body, function(errorCode, response)
				if hold.abandoned or hold.finished then
					settle()
					return
				end
				if gxbBattleIsSessionError(response) then
					settle()
					gxbBattleDropAllHolds()
					return
				end
				if errorCode == xyd.error.OK and gxbBattleIsSuccessBody(response) then
					settle()
					if gxbBattleAcknowledge(hold, chunk, response) then
						gxbBattleSetLoadingPercent(hold, gxbBattleProgressPercent(hold))
						gxbBattleMaybeResend(hold)
					else
						stopForResend()
					end
					return
				end
				if errorCode ~= xyd.error.OK and response == nil and attempts < GXB_BATTLE_UPLOAD_RETRY_LIMIT then
					attempts = attempts + 1
					send()
					return
				end
				-- The outbox resends this failure itself; without this the stock
				-- completion toasts the code (35033 "server is busy") after we return.
				if type(response) == "table" then
					response.error_code = nil
				end
				settle()
				stopForResend()
			end, nil, true, false)
		end)
		gxbBattleTimingMark(string.format("upload_sync results=%d ms=%d", #chunk, math.floor(gxbBattleClockMs() - syncStartedAt)))
		if not issued then
			settle()
			stopForResend()
		end
	end
	send()
end

gxbBattleFinishJob = function(hold)
	if hold.abandoned or hold.finished or hold.handle == nil then
		return
	end
	local handle = hold.handle
	local job = hold.currentJob
	hold.handle = nil
	hold.currentJob = nil
	local read, produced = pcall(handle.result_value, handle)
	if not read then
		produced = nil
	end
	local result = gxbBattleAcceptResult(produced, 0)
	local wallMS = 0
	if hold.jobStartedAt ~= nil then
		wallMS = math.floor(gxbBattleClockMs() - hold.jobStartedAt)
	end
	if wallMS < 0 then
		wallMS = 0
	end
	if wallMS > GXB_BATTLE_MAX_ENGINE_MS then
		wallMS = GXB_BATTLE_MAX_ENGINE_MS
	end
	gxbBattleTiming("battle_job " .. tostring(type(job) == "table" and job.mode or "unknown"), hold.jobStartedAt)
	local bodyStartedAt = gxbBattleClockMs()
	local body = gxbBattleUploadBody(job, result, { wall_ms = wallMS, setup_ms = result.setup_ms or 0 })
	local finishedAt = gxbBattleClockMs()
	-- LQ-43 measurement: where a job's wall time goes besides the engine.
	-- begin: runner.start (sync); steps: time inside handle.step; the rest of
	-- wall is frames the game spent between steps.
	gxbBattleTimingMark(string.format("battle_phase mode=%s wall=%d setup=%d engine=%d body=%d begin=%d steps=%d in_steps=%d max_step=%d",
		tostring(type(job) == "table" and job.mode or "unknown"), wallMS, result.setup_ms or 0, result.engine_ms or 0,
		math.floor(finishedAt - bodyStartedAt), math.floor(hold.jobBeginMS or 0), hold.jobSteps or 0,
		math.floor(hold.jobStepMS or 0), math.floor(hold.jobMaxStepMS or 0)))
	hold.lastFinishedAt = finishedAt
	local attemptID = body.attempt_id
	if type(attemptID) == "string" and hold.outbox[attemptID] == nil then
		hold.outbox[attemptID] = body
		hold.outboxOrder[#hold.outboxOrder + 1] = attemptID
		if hold.delivery then
			hold.deliveryQueuedAt[attemptID] = math.floor(gxbBattleClockMs())
			hold.deliveryOutboxDepth = (hold.deliveryOutboxDepth or 0) + 1
			if hold.deliveryOutboxDepth > (hold.deliveryMaxOutbox or 0) then
				hold.deliveryMaxOutbox = hold.deliveryOutboxDepth
			end
		end
	end
	hold.finishedJobs = hold.finishedJobs + 1
	gxbBattleSetLoadingPercent(hold, gxbBattleProgressPercent(hold))
	gxbBattleUpload(hold)
	gxbBattleAdvance(hold)
end

local function gxbBattleExpireJob(hold)
	hold.currentJob = nil
	hold.nextJob = #hold.jobs + 1
	hold.stopJobs = true
	gxbBattleMaybeResend(hold)
end

gxbBattleBeginNext = function(hold)
	if hold.abandoned or hold.finished then
		return
	end
	local job = hold.currentJob
	if job == nil then
		job = hold.jobs[hold.nextJob]
		if job == nil then
			gxbBattleMaybeResend(hold)
			return
		end
		if gxbBattleDeadlinePassed(job) then
			-- Expired before it started: never simulate it. The server already
			-- expired the job, so the rest of the batch is dropped and the held
			-- request goes back once for the server's real reply.
			gxbBattleExpireJob(hold)
			return
		end
		hold.nextJob = hold.nextJob + 1
		hold.currentJob = job
		hold.jobStartedAt = gxbBattleClockMs()
		if hold.lastFinishedAt ~= nil then
			gxbBattleTimingMark(string.format("battle_gap ms=%d", math.floor(hold.jobStartedAt - hold.lastFinishedAt)))
		end
		if hold.delivery and type(job.attempt_id) == "string" then
			hold.deliveryRuns[job.attempt_id] = (hold.deliveryRuns[job.attempt_id] or 0) + 1
		end
	end
	-- Warm the corpus one frame slice at a time; the job's wall clock already
	-- runs, and an expired or abandoned hold stops before any engine start.
	if not gxbBattleWarmStep() then
		if hold.abandoned or hold.finished then
			return
		end
		if gxbBattleDeadlinePassed(job) then
			gxbBattleExpireJob(hold)
			return
		end
		gxbBattleSchedule(hold)
		return
	end
	gxbBattleTiming("battle_setup", hold.jobStartedAt)
	local beginStartedAt = gxbBattleClockMs()
	hold.handle = gxbBattleBegin(job)
	hold.jobBeginMS = gxbBattleClockMs() - beginStartedAt
	hold.jobStepMS = 0
	hold.jobSteps = 0
	hold.jobMaxStepMS = 0
	gxbBattleSchedule(hold)
end

gxbBattleFrame = function(hold)
	if hold.abandoned or hold.finished then
		return
	end
	hold.framePending = false
	hold.frameTimer = nil
	if hold.handle == nil then
		gxbBattleBeginNext(hold)
		return
	end
	local stepStartedAt = gxbBattleClockMs()
	local stepped, more = pcall(hold.handle.step, hold.handle)
	local stepMS = gxbBattleClockMs() - stepStartedAt
	hold.jobStepMS = (hold.jobStepMS or 0) + stepMS
	hold.jobSteps = (hold.jobSteps or 0) + 1
	if stepMS > (hold.jobMaxStepMS or 0) then
		hold.jobMaxStepMS = stepMS
	end
	if not stepped then
		hold.handle = gxbBattleFinishedHandle(gxbBattleDeclined("RUNTIME_ERROR", 0, 0, tostring(more)))
		more = false
	end
	if hold.abandoned or hold.finished then
		return
	end
	if more then
		gxbBattleSchedule(hold)
		return
	end
	gxbBattleFinishJob(hold)
end

gxbBattleSchedule = function(hold)
	if hold.abandoned or hold.finished or hold.framePending then
		return
	end
	local scheduler = gxbBattleScheduler()
	if scheduler == nil then
		-- Headless host: step to the job boundary without a frame source.
		if hold.handle == nil then
			gxbBattleBeginNext(hold)
			return
		end
		while not hold.abandoned and not hold.finished and hold.handle ~= nil do
			local stepped, more = pcall(hold.handle.step, hold.handle)
			if not stepped then
				hold.handle = gxbBattleFinishedHandle(gxbBattleDeclined("RUNTIME_ERROR", 0))
				more = false
			end
			if not more then
				gxbBattleFinishJob(hold)
				return
			end
		end
		return
	end
	hold.frameScheduler = scheduler
	hold.framePending = true
	local timer = scheduler.performWithDelayGlobal(function()
		hold.framePending = false
		hold.frameTimer = nil
		gxbBattleFrame(hold)
	end, 0)
	hold.frameTimer = timer
end

gxbBattleAdvance = function(hold)
	if hold.abandoned or hold.finished then
		return
	end
	if hold.stopJobs or hold.nextJob > #hold.jobs then
		gxbBattleMaybeResend(hold)
		return
	end
	gxbBattleSchedule(hold)
end

gxbBattleProcessNext = function(hold)
	if hold.abandoned or hold.finished then
		return
	end
	if hold.stopJobs then
		gxbBattleMaybeResend(hold)
		return
	end
	if hold.handle ~= nil or hold.framePending then
		return
	end
	gxbBattleSchedule(hold)
end

-- gxbBattleDeliveryRetry reschedules the outbox pump of a delivery hold. A
-- harness run has no held gameplay request to hand a failed chunk back to, so
-- the pump retries the saved bodies itself, bounded by the retry limit.
local function gxbBattleDeliveryRetry(hold)
	if hold.abandoned or hold.finished or hold.deliveryRetryPending then
		return
	end
	hold.deliveryRetries = (hold.deliveryRetries or 0) + 1
	if hold.deliveryRetries > GXB_BATTLE_DELIVERY_RETRY_LIMIT then
		gxbBattleTimingMark(string.format("delivery_failed bench=%s retries=%d", tostring(hold.benchID), hold.deliveryRetries))
		gxbBattleAbandon(hold)
		return
	end
	local scheduler = gxbBattleScheduler()
	if scheduler == nil then
		hold.uploadFailed = false
		gxbBattleUpload(hold)
		return
	end
	hold.deliveryRetryPending = true
	hold.deliveryRetryScheduler = scheduler
	hold.deliveryRetryTimer = scheduler.performWithDelayGlobal(function()
		hold.deliveryRetryPending = false
		hold.deliveryRetryTimer = nil
		hold.deliveryRetryScheduler = nil
		if hold.abandoned or hold.finished then
			return
		end
		hold.uploadFailed = false
		hold.resending = false
		gxbBattleMaybeResend(hold)
	end, GXB_BATTLE_DELIVERY_RETRY_MS)
end

-- gxbBattleSendBenchSummary reports the phone's own figures once the outbox is
-- empty: the deepest it grew and how many times the runner executed each
-- attempt. A failed summary is diagnostic only and never stalls the run.
local function gxbBattleSendBenchSummary(hold)
	if hold.backend == nil or type(hold.backend.webRequest_) ~= "function" then
		return
	end
	local runs = {}
	for attemptID, count in pairs(hold.deliveryRuns or {}) do
		if type(attemptID) == "string" and type(count) == "number" then
			runs[#runs + 1] = { attempt_id = attemptID, runs = count }
		end
	end
	local body = {
		bench_id = hold.benchID,
		result = "SUMMARY",
		max_outbox_depth = hold.deliveryMaxOutbox or 0,
		runs = runs,
	}
	local issued = pcall(function()
		hold.backend:webRequest_(GXB_BATTLE_BENCH_SUMMARY_MID, body, function(errorCode)
			if errorCode ~= xyd.error.OK then
				gxbBattleTimingMark(string.format("delivery_summary_failed bench=%s", tostring(hold.benchID)))
			end
		end, nil, true, false)
	end)
	if not issued then
		gxbBattleTimingMark(string.format("delivery_summary_failed bench=%s", tostring(hold.benchID)))
	end
end

-- gxbBattleDeliveryDone closes a delivery hold once its outbox is empty. It
-- reports the phone's max outbox depth and the run's job count, sends the run
-- summary, then drops the hold without ever re-sending a gameplay request.
local function gxbBattleDeliveryDone(hold)
	if hold.finished then
		return
	end
	hold.finished = true
	gxbBattleTimingMark(string.format("delivery_done bench=%s jobs=%d max_outbox=%d", tostring(hold.benchID), #hold.jobs, hold.deliveryMaxOutbox or 0))
	gxbBattleSendBenchSummary(hold)
	gxbBattleForget(hold)
	if hold.resetLoading ~= nil then
		hold.resetLoading()
	end
	gxbBattleReleaseLoadingLock(hold)
end

gxbBattleMaybeResend = function(hold)
	if hold.abandoned or hold.finished or hold.resending then
		return
	end
	if hold.uploadInFlight then
		return
	end
	-- CLIENT_BATTLE_DELIVERY_V1 ruling 6: pump every finished, unacknowledged
	-- result while the wave still runs; a failed request waits for the held
	-- stock request's redelivery before its saved bodies go again.
	if not gxbBattleOutboxEmpty(hold) and not hold.uploadFailed then
		gxbBattleUpload(hold)
		return
	end
	if not hold.stopJobs and (hold.handle ~= nil or hold.currentJob ~= nil or hold.framePending) then
		return
	end
	if not hold.stopJobs and hold.nextJob <= #hold.jobs then
		return
	end
	if hold.delivery then
		if not gxbBattleOutboxEmpty(hold) then
			gxbBattleDeliveryRetry(hold)
			return
		end
		if (hold.expectedJobs or 0) > #hold.jobs then
			return
		end
		if not hold.waveFinished then
			hold.waveFinished = true
			gxbBattleFinishWave()
		end
		gxbBattleDeliveryDone(hold)
		return
	end
	if not hold.waveFinished then
		hold.waveFinished = true
		gxbBattleFinishWave()
	end
	hold.resending = true
	gxbBattleTiming("battle_wave " .. tostring(hold.mid), hold.startedAt)
	if hold.resetLoading ~= nil then
		hold.resetLoading()
	end
	local params = gxbBattleDeepCopy(hold.params) or {}
	params.mid = nil
	params.token = nil
	params.region = nil
	local issued = pcall(function()
		hold.backend:webRequest_(hold.mid, params, hold.terminalCallback, hold.userdata, hold.skipRetryPromptOnFailure, hold.showLoading)
	end)
	if not issued then
		hold.resending = false
		hold.terminalCallback(xyd.error.ERROR, nil, hold.userdata)
	end
end

-- A duplicate 39901 for a still-ISSUED job means the server accepted nothing
-- new yet: the set is deduplicated, so the hold keeps waiting instead of
-- handing the control code to the stock callback. The wait is bounded, ends at
-- the job deadline the server issued, and re-sends once per wait; no job is
-- re-run and no upload is added.
gxbBattleHoldDuplicate = function(hold)
	if hold.abandoned or hold.finished then
		return
	end
	if hold.uploadInFlight or hold.nextJob <= #hold.jobs then
		return
	end
	if not gxbBattleOutboxEmpty(hold) then
		hold.uploadFailed = false
		gxbBattleUpload(hold)
		return
	end
	gxbBattleCancelWait(hold)
	hold.duplicateResends = hold.duplicateResends + 1
	if hold.duplicateResends > GXB_BATTLE_DUPLICATE_RESEND_LIMIT then
		gxbBattleAbandon(hold)
		return
	end
	local scheduler = gxbBattleScheduler()
	if scheduler == nil then
		gxbBattleAbandon(hold)
		return
	end
	local wait = gxbBattleDuplicateWait(hold.deadline_unix)
	hold.scheduler = scheduler
	hold.waitTimer = scheduler.performWithDelayGlobal(function()
		hold.waitTimer = nil
		hold.scheduler = nil
		if hold.abandoned or hold.finished then
			return
		end
		hold.resending = false
		gxbBattleMaybeResend(hold)
	end, wait)
end

local function gxbBattleStartHold(backend, mid, params, callback, userdata, skipRetryPromptOnFailure, showLoading, resetLoading, jobs)
	local signatureParts = {}
	for _, job in ipairs(jobs) do
		if type(job) == "table" and type(job.attempt_id) == "string" and job.attempt_id ~= "" then
			signatureParts[#signatureParts + 1] = job.attempt_id
		end
	end
	if #signatureParts == 0 then
		return false
	end
	table.sort(signatureParts)
	local signature = table.concat(signatureParts, ",")
	local existing = gxbBattleHolds[signature]
	if existing ~= nil and not existing.finished then
		gxbBattleRemoveLoading(showLoading)
		return true
	end
	gxbBattleStopPrewarm()
	local hold = {
		signature = signature,
		backend = backend,
		mid = mid,
		params = gxbBattleDeepCopy(params),
		callback = callback,
		userdata = userdata,
		skipRetryPromptOnFailure = skipRetryPromptOnFailure,
		showLoading = showLoading,
		resetLoading = resetLoading,
		jobs = {},
		jobsByAttempt = {},
		startedAt = gxbBattleClockMs(),
		outbox = {},
		outboxOrder = {},
		finishedJobs = 0,
		ownsLoadingLock = false,
		uploadInFlight = false,
		uploadFailed = false,
		nextJob = 1,
		resending = false,
		duplicateResends = 0,
		waitTimer = nil,
		scheduler = nil,
		handle = nil,
		currentJob = nil,
		jobStartedAt = nil,
		frameTimer = nil,
		frameScheduler = nil,
		framePending = false,
		stopJobs = false,
		waveFinished = false,
		finished = false,
		abandoned = false,
	}
	hold.terminalCallback = function(errorCode, response, responseUserdata)
		if hold.finished then
			return
		end
		hold.finished = true
		gxbBattleForget(hold)
		gxbBattleReleaseLoadingLock(hold)
		if hold.callback ~= nil then
			hold.callback(errorCode, response, responseUserdata)
		end
	end
	if type(xyd) == "table" then
		if type(xyd.__gxbBattleHoldCallbacks) ~= "table" then
			xyd.__gxbBattleHoldCallbacks = {}
		end
		xyd.__gxbBattleHoldCallbacks[hold.terminalCallback] = true
	end
	gxbBattleHolds[signature] = hold
	gxbBattleAcquireLoadingLock(hold)
	gxbBattleAddJobs(hold, jobs)
	gxbBattleProcessNext(hold)
	return true
end

local function gxbBattleHoldForCallback(callback)
	if callback == nil then
		return nil
	end
	for _, hold in pairs(gxbBattleHolds) do
		if hold.terminalCallback == callback then
			return hold
		end
	end
	return nil
end

local function gxbBattleIntercept(backend, mid, body, params, callback, userdata, skipRetryPromptOnFailure, showLoading, resetLoading)
	if mid == GXB_BATTLE_UPLOAD_MID then
		return false
	end
	if gxbBattleIsSessionError(body) then
		gxbBattleDropAllHolds()
		return false
	end
	if type(body) ~= "table" or tonumber(body.error_code) ~= GXB_BATTLE_REQUIRED_CODE then
		return false
	end
	local jobs = body.jobs
	if type(jobs) ~= "table" or #jobs == 0 then
		return false
	end
	local hold = gxbBattleHoldForCallback(callback)
	if hold == nil then
		return gxbBattleStartHold(backend, mid, params, callback, userdata, skipRetryPromptOnFailure, showLoading, resetLoading, jobs)
	end
	hold.resending = false
	if hold.abandoned or hold.finished then
		return true
	end
	-- CLIENT_BATTLE_DELIVERY_V1 ruling 5: a redelivery retries the saved bodies.
	hold.uploadFailed = false
	local added = gxbBattleAddJobs(hold, jobs)
	if added == 0 then
		if gxbBattleSavedResultsFor(hold, jobs) then
			gxbBattleAcquireLoadingLock(hold)
			gxbBattleMaybeResend(hold)
			return true
		end
		gxbBattleHoldDuplicate(hold)
		return true
	end
	hold.duplicateResends = 0
	hold.stopJobs = false
	hold.waveFinished = false
	hold.finishedJobs = 0
	-- an upload refusal released the lock before this resend; the new wave takes it again
	gxbBattleAcquireLoadingLock(hold)
	gxbBattleProcessNext(hold)
	gxbBattleMaybeResend(hold)
	return true
end

-- gxbBattleDeliveryJobValid is the smallest check the delivery bench needs:
-- the runner gets prepared_input and stream as tables and uploads need the
-- attempt id and the engine identity.
local function gxbBattleDeliveryJobValid(job)
	return type(job) == "table" and type(job.attempt_id) == "string" and job.attempt_id ~= "" and
		type(job.engine_abi) == "string" and type(job.corpus_id) == "string" and
		type(job.prepared_input) == "table" and type(job.stream) == "table"
end

-- gxbBattleAddDeliveryJobs appends one 9902 push batch to the bench run. The
-- server pushes at most eight jobs per frame, so the run grows across frames.
local function gxbBattleAddDeliveryJobs(hold, jobs)
	local added = 0
	for _, job in ipairs(jobs) do
		if #hold.jobs >= GXB_BATTLE_DELIVERY_MAX_JOBS then
			break
		end
		if gxbBattleDeliveryJobValid(job) and not hold.jobsByAttempt[job.attempt_id] then
			hold.jobsByAttempt[job.attempt_id] = true
			hold.jobs[#hold.jobs + 1] = job
			local deadline = tonumber(job.deadline_unix)
			if deadline ~= nil and (hold.deadline_unix == nil or deadline < hold.deadline_unix) then
				hold.deadline_unix = deadline
			end
			added = added + 1
		end
	end
	return added
end

-- gxbBattleStartDelivery is the smallest entry point the bench overlay calls:
-- it runs the pushed jobs through the shipped runner and MID 9901 outbox with
-- no held gameplay request to re-send at the end.
local function gxbBattleStartDelivery(backend, benchID, jobs, totalJobs)
	if type(backend) ~= "table" or type(backend.webRequest_) ~= "function" then
		return false
	end
	if type(benchID) ~= "string" or #benchID ~= 32 or string.match(benchID, "^[0-9a-f]+$") == nil then
		return false
	end
	if type(jobs) ~= "table" or #jobs == 0 then
		return false
	end
	local hold = gxbBattleDeliveries[benchID]
	if hold == nil or hold.finished or hold.abandoned then
		hold = {
			signature = "delivery:" .. benchID,
			backend = backend,
			benchID = benchID,
			mid = nil,
			params = nil,
			callback = nil,
			userdata = nil,
			skipRetryPromptOnFailure = true,
			showLoading = false,
			resetLoading = nil,
			jobs = {},
			jobsByAttempt = {},
			startedAt = gxbBattleClockMs(),
			outbox = {},
			outboxOrder = {},
			finishedJobs = 0,
			ownsLoadingLock = false,
			uploadInFlight = false,
			uploadFailed = false,
			nextJob = 1,
			resending = false,
			duplicateResends = 0,
			waitTimer = nil,
			scheduler = nil,
			handle = nil,
			currentJob = nil,
			jobStartedAt = nil,
			frameTimer = nil,
			frameScheduler = nil,
			framePending = false,
			stopJobs = false,
			waveFinished = false,
			finished = false,
			abandoned = false,
			delivery = true,
			expectedJobs = tonumber(totalJobs) or 0,
			deliveryQueuedAt = {},
			deliverySentAt = {},
			deliveryRuns = {},
			deliveryOutboxDepth = 0,
			deliveryMaxOutbox = 0,
			deliveryRetries = 0,
			deliveryRetryPending = false,
		}
		gxbBattleDeliveries[benchID] = hold
	else
		local expected = tonumber(totalJobs) or 0
		if expected > (hold.expectedJobs or 0) then
			hold.expectedJobs = expected
		end
	end
	gxbBattleAcquireLoadingLock(hold)
	if gxbBattleAddDeliveryJobs(hold, jobs) == 0 then
		gxbBattleReleaseLoadingLock(hold)
		return false
	end
	gxbBattleProcessNext(hold)
	return true
end

if type(xyd) == "table" then
	xyd.__gxbBattleDeliveryBench = function(backend, data)
		if type(data) ~= "table" then
			return false
		end
		return gxbBattleStartDelivery(backend, data.bench_id, data.jobs, data.total_jobs)
	end
end

local function gxbBattleRegisterBackgroundListener()
	if type(cc) ~= "table" or cc.mvc == nil or cc.mvc.AppBase == nil then
		return
	end
	if xyd == nil or xyd.EventDispatcher == nil then
		return
	end
	pcall(function()
		xyd.EventDispatcher.get():addEventListener(cc.mvc.AppBase.APP_ENTER_BACKGROUND_EVENT, function()
			gxbBattleDropAllHolds()
		end)
	end)
end

gxbBattleRegisterBackgroundListener()

function var_0_1.webRequest_(arg_23_0, arg_23_1, arg_23_2, arg_23_3, arg_23_4, arg_23_5, arg_23_6)
	if arg_23_5 == nil then
		arg_23_5 = false
	end

	if arg_23_6 == nil then
		arg_23_6 = true
	end

	if xyd ~= nil and xyd.mid ~= nil and arg_23_1 == xyd.mid.RETRIEVE_TOKEN then
		gxbBattleDropAllHolds()
	end

	local var_23_0 = arg_23_0.mid2EventNames_[arg_23_1]

	local function var_23_1()
		if arg_23_6 then
			xyd.LoadingProxy.get():reset()
		end
	end

	local function var_23_2(arg_25_0, arg_25_1)
		if arg_23_0.needsRestart_ then
			var_23_1()

			return
		end

		if arg_25_1 == xyd.error.OK then
			if gxbBattleIntercept(arg_23_0, arg_23_1, arg_25_0, arg_23_2, arg_23_3, arg_23_4, arg_23_5, arg_23_6, var_23_1) then
				return
			end

			arg_23_0:extraWebResponseCheck_(arg_25_0)

			if arg_23_0.needsRestart_ then
				var_23_1()

				return
			end

			if var_23_0 ~= nil then
				xyd.EventDispatcher.get():dispatchEvent({
					name = var_23_0,
					params = arg_25_0,
					userdata = arg_23_4
				})
			end
		end

		if arg_23_6 then
			xyd.LoadingProxy.get():removeLoading()
		end

		if arg_23_3 ~= nil then
			arg_23_3(arg_25_1, arg_25_0, arg_23_4)

			if arg_25_0 and arg_25_0.error_code then
				local var_25_0 = arg_25_0.error_code

				if arg_25_0.error_msg == "" or not arg_25_0.error_msg then
					local var_25_1 = xyd.tables.message:getContent(var_25_0)

					if var_25_1 and var_25_1 ~= "" then
						xyd.WindowManager.get():openWindow("toast", {
							message = var_25_1
						})
					end
				elseif arg_25_0.error_msg ~= nil then
					xyd.CommonAlertWindow.open(xyd.CommonAlertType.ONE_BTN, arg_25_0.error_msg, function()
						if restart_game then
							restart_game()
						else
							xyd.exitProgram()
						end
					end)
				end
			end
		end
	end

	local var_23_3

	if arg_23_1 == xyd.mid.RETRIEVE_TOKEN then
		function var_23_3(arg_27_0, arg_27_1)
			if arg_27_1 == xyd.error.OK then
				arg_23_0.token_ = arg_27_0.token
				arg_23_0.region_ = arg_27_0.region
				arg_23_0.logURL_ = arg_27_0.log_url

				var_23_2(arg_27_0, arg_27_1)
			else
				var_23_2(arg_27_0, arg_27_1)
			end
		end
	else
		var_23_3 = var_23_2
	end

	local function var_23_4(arg_28_0, arg_28_1)
		if arg_23_0.needsRestart_ then
			var_23_1()

			return
		end

		print(string.format("Web request failed, mid = %d, params = %s", arg_23_1, json.encode(arg_23_2) or ""))

		if arg_23_5 then
			return var_23_3(arg_28_0, arg_28_1)
		end

		if arg_23_6 then
			xyd.LoadingProxy.get():removeLoading()
		end

		local var_28_0 = xyd.tables.translation:translation("RETRY_PROMPT_ON_REQUEST_FAILURE")

		if not arg_23_0.pendingRequests then
			arg_23_0.pendingRequests = {}
		end

		local var_28_1 = {
			mid = arg_23_1,
			params = arg_23_2,
			callback = arg_23_3,
			userdata = arg_23_4,
			skipRetryPromptOnFailure = arg_23_5,
			showLoading = arg_23_6,
			response = arg_28_0,
			err = arg_28_1,
			complete = var_23_3
		}

		table.insert(arg_23_0.pendingRequests, var_28_1)

		local var_28_2 = {
			rightName = var_0_2:translation("RETRY_PROMPT"),
			lcallback = function()
				for iter_29_0, iter_29_1 in ipairs(arg_23_0.pendingRequests) do
					iter_29_1.complete(iter_29_1.response, iter_29_1.err)
				end

				arg_23_0.pendingRequests = {}
			end
		}

		xyd.CommonAlertWindow.open(xyd.CommonAlertType.TWO_BTN, var_28_0, function()
			for iter_30_0, iter_30_1 in ipairs(arg_23_0.pendingRequests) do
				arg_23_0:webRequest_(iter_30_1.mid, iter_30_1.params, iter_30_1.callback, iter_30_1.userdata, iter_30_1.skipRetryPromptOnFailure, iter_30_1.showLoading)
			end

			arg_23_0.pendingRequests = {}
		end, var_28_2)
	end

	local var_23_5 = arg_23_0:nextRequestHandle_()

	local function var_23_6(arg_31_0)
		if arg_23_0.needsRestart_ then
			var_23_1()

			return
		end

		if arg_31_0.name ~= "completed" and arg_31_0.name ~= "failed" then
			return
		end

		arg_23_0:destoryRequest_(var_23_5)

		if arg_31_0.name ~= "completed" then
			if arg_23_0:shouldRetry_(arg_23_1) then
				return var_23_4(nil, xyd.error.ERROR)
			else
				return var_23_3(nil, xyd.error.ERROR)
			end
		end

		local var_31_0 = arg_31_0.request:getResponseString()
		local var_31_1 = arg_31_0.request:getResponseStatusCode()
		local var_31_2

		if #var_31_0 > 8192 then
			var_31_2 = string.sub(var_31_0, 0, 8192)
		else
			var_31_2 = var_31_0
		end

		print(string.format("Received from web code(%d) -- %s", var_31_1, string.sub(var_31_2, 0, 3000)))

		local var_31_3 = json.decode(var_31_0)

		if var_31_1 ~= 200 then
			if gxbBattleIntercept(arg_23_0, arg_23_1, var_31_3, arg_23_2, arg_23_3, arg_23_4, arg_23_5, arg_23_6, var_23_1) then
				return
			end

			return var_23_3(var_31_3, xyd.error.ERROR)
		end

		if gxbBattleIntercept(arg_23_0, arg_23_1, var_31_3, arg_23_2, arg_23_3, arg_23_4, arg_23_5, arg_23_6, var_23_1) then
			return
		end

		var_23_3(var_31_3, xyd.error.OK)
	end

	if arg_23_6 then
		xyd.LoadingProxy.get():addLoading(var_0_6)
	end

	local var_23_7 = arg_23_0:createRequest_(var_23_5, var_23_6, arg_23_0:getWebAPIURL_(), "POST")

	gxbBattleAddTimedHeader(var_23_7)

	arg_23_2 = arg_23_2 or {}
	arg_23_2.mid = arg_23_1
	arg_23_2.token = arg_23_0.token_

	if not arg_23_2.region then
		arg_23_2.region = arg_23_0.region_
	end

	arg_23_2.v_ = xyd.version()
	arg_23_2.app_v = xyd.getVersionName()
	arg_23_2.platform = cc.Application:getInstance():getTargetPlatform()

	local var_23_8 = json.encode(arg_23_2)
	local var_23_9 = 0
	local var_23_10 = true

	if arg_23_0:sendAsFormData_(arg_23_1) then
		local var_23_11 = require("zlib").deflate()(var_23_8, "finish")

		var_23_9 = #var_23_11

		var_23_7:addFormContents("payload", var_23_11, #var_23_11)
	elseif arg_23_0:isUpload(arg_23_1) then
		if not arg_23_2.form_name or not arg_23_2.file_path or not arg_23_2.file_name then
			return
		end

		local var_23_12 = arg_23_2.file_path
		local var_23_13, var_23_14 = io.open(var_23_12, "r")

		if not var_23_13 then
			print("File path is not exists. filePath = ", var_23_12)

			return
		end

		var_23_13:close()
		var_23_7:addFormFile(arg_23_2.form_name, var_23_12)

		for iter_23_0, iter_23_1 in pairs(arg_23_2) do
			var_23_7:addFormContents(iter_23_0, iter_23_1, 0)
		end

		var_23_7:addFormContents("mid", arg_23_1, 0)
		var_23_7:addFormContents("token", arg_23_0.token_, 0)
		var_23_7:addFormContents("region", arg_23_0.region_, 0)
		var_23_7:addFormContents("v_", xyd.version(), 0)
	else
		local var_23_15 = string.urlencode(var_23_8)

		var_23_9 = #var_23_15

		var_23_7:addPOSTValue("payload", var_23_15)

		var_23_10 = false
	end

	local var_23_16

	if var_23_8 and #var_23_8 > 8192 then
		var_23_16 = string.sub(var_23_8, 0, 8192)
	else
		var_23_16 = var_23_8 or ""
	end

	print(string.format("Sent to web 0x%04x (payload length: %d) -- %s", arg_23_1, var_23_9, var_23_16))
	var_23_7:setAcceptEncoding(cc.kCCHTTPRequestAcceptEncodingGzip)

	local var_23_17 = var_23_10 and 30 or 20

	var_23_7:setTimeout(var_23_17)
	var_23_7:start()
