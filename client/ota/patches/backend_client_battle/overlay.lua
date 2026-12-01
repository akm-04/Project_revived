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

local gxbBattleHolds = {}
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
	hold.params = nil
end

local function gxbBattleAbandon(hold)
	if hold == nil or hold.finished then
		return
	end
	hold.finished = true
	hold.abandoned = true
	gxbBattleForget(hold)
	if hold.resetLoading ~= nil then
		hold.resetLoading()
	end
end

local function gxbBattleDropAllHolds()
	local holds = gxbBattleHolds
	gxbBattleHolds = {}
	for _, hold in pairs(holds) do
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

local function gxbBattleDeclined(reason, engineMS)
	return { result = "DECLINED", decline_reason = reason, engine_ms = engineMS }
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
	local started = os.clock()
	local called, produced = pcall(runner.run, job)
	local engineMS = math.floor((os.clock() - started) * 1000)
	if engineMS < 0 then
		engineMS = 0
	end
	if engineMS > GXB_BATTLE_MAX_ENGINE_MS then
		engineMS = GXB_BATTLE_MAX_ENGINE_MS
	end
	if not called or type(produced) ~= "table" then
		return gxbBattleDeclined("RUNTIME_ERROR", engineMS)
	end
	local reported = gxbBattleValidInteger(produced.engine_ms, 0, GXB_BATTLE_MAX_ENGINE_MS)
	if reported ~= nil then
		engineMS = reported
	end
	if produced.result == "DECLINED" then
		if produced.decline_reason ~= nil and gxbBattleDeclineReasons[produced.decline_reason] then
			return gxbBattleDeclined(produced.decline_reason, engineMS)
		end
		return gxbBattleDeclined("RUNTIME_ERROR", engineMS)
	end
	if produced.result ~= "UPLOADED" then
		return gxbBattleDeclined("RUNTIME_ERROR", engineMS)
	end
	local outcome = produced.outcome
	local star = type(outcome) == "table" and gxbBattleValidInteger(outcome.star, 0, 3) or nil
	local frames = type(outcome) == "table" and gxbBattleValidInteger(outcome.frames, 0, GXB_BATTLE_MAX_COUNT) or nil
	if star == nil or frames == nil or type(outcome.timed_out) ~= "boolean" or type(outcome.report_error) ~= "boolean" then
		return gxbBattleDeclined("RUNTIME_ERROR", engineMS)
	end
	local draws = gxbBattleValidInteger(produced.draws, 0, GXB_BATTLE_MAX_COUNT)
	local reseeds = gxbBattleValidInteger(produced.reseeds, 0, GXB_BATTLE_MAX_COUNT)
	if draws == nil or reseeds == nil or type(produced.report) ~= "string" then
		return gxbBattleDeclined("RUNTIME_ERROR", engineMS)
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
	}
end

local function gxbBattleUploadBody(job, result)
	local body = {
		attempt_id = job.attempt_id,
		engine_abi = job.engine_abi,
		corpus_id = job.corpus_id,
		engine_ms = result.engine_ms or 0,
		result = result.result,
	}
	if result.result == "UPLOADED" then
		body.outcome = result.outcome
		body.report = result.report
		body.draws = result.draws
		body.reseeds = result.reseeds
	else
		body.decline_reason = result.decline_reason
	end
	return body
end

local gxbBattleMaybeResend
local gxbBattleProcessNext
local gxbBattleHoldDuplicate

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

local function gxbBattleUpload(hold, job, result)
	local attempts = 0
	hold.uploadsPending = hold.uploadsPending + 1
	local function send()
		if hold.abandoned or hold.finished then
			hold.uploadsPending = hold.uploadsPending - 1
			return
		end
		local body = gxbBattleUploadBody(job, result)
		hold.backend:webRequest_(GXB_BATTLE_UPLOAD_MID, body, function(errorCode, response)
			if hold.abandoned or hold.finished then
				hold.uploadsPending = hold.uploadsPending - 1
				return
			end
			if gxbBattleIsSessionError(response) then
				hold.uploadsPending = hold.uploadsPending - 1
				gxbBattleDropAllHolds()
				return
			end
			if errorCode == xyd.error.OK or response ~= nil then
				hold.uploadsPending = hold.uploadsPending - 1
				gxbBattleMaybeResend(hold)
				return
			end
			if attempts < GXB_BATTLE_UPLOAD_RETRY_LIMIT then
				attempts = attempts + 1
				send()
				return
			end
			hold.uploadsPending = hold.uploadsPending - 1
			gxbBattleMaybeResend(hold)
		end, nil, true, false)
	end
	send()
end

gxbBattleProcessNext = function(hold)
	if hold.abandoned or hold.finished then
		return
	end
	local job = hold.jobs[hold.nextJob]
	if job == nil then
		gxbBattleMaybeResend(hold)
		return
	end
	hold.nextJob = hold.nextJob + 1
	local result = gxbBattleRunJob(job)
	gxbBattleUpload(hold, job, result)
	gxbBattleProcessNext(hold)
end

gxbBattleMaybeResend = function(hold)
	if hold.abandoned or hold.finished or hold.resending then
		return
	end
	if hold.uploadsPending > 0 or hold.nextJob <= #hold.jobs then
		return
	end
	hold.resending = true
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
	if hold.uploadsPending > 0 or hold.nextJob <= #hold.jobs then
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
		uploadsPending = 0,
		nextJob = 1,
		resending = false,
		duplicateResends = 0,
		waitTimer = nil,
		scheduler = nil,
		finished = false,
		abandoned = false,
	}
	hold.terminalCallback = function(errorCode, response, responseUserdata)
		if hold.finished then
			return
		end
		hold.finished = true
		gxbBattleForget(hold)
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
	local added = gxbBattleAddJobs(hold, jobs)
	if added == 0 then
		gxbBattleHoldDuplicate(hold)
		return true
	end
	hold.duplicateResends = 0
	gxbBattleProcessNext(hold)
	return true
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
