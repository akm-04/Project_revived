-- GXB_CLIENT_ENGINE_V3 cooperative job runner (CLIENT_BATTLE_ROUTE_V3 ruling 8).
-- A job runs in a coroutine whose only yield point is the driver frame boundary
-- (combat_next_frame -> frame_done). The instruction hook checks the wall-time
-- budget and raises; it never yields. The hook and JIT switch exist only inside
-- each protected coroutine.resume slice: every yield, error and completion puts
-- the exact host hook and JIT state back, so unrelated host/UI code never runs
-- under the battle hook. The hook also trips only for the job's own coroutine.
local runnerModule = {}

runnerModule.EngineABI = "GXB_CLIENT_ENGINE_V3"

local defaultBudgetMS = 10000
local defaultSliceMS = 8
local defaultFrameYield = 30
local defaultMemoryLimitKB = 524288
local hookInstructions = 10000

local function now(options)
	return options.now_ms()
end

local function engineModules()
	local modules = {
		["gxb.battle.bootstrap"] = "app/gxb/battle/bootstrap.lua",
		["gxb.battle.driver"] = "app/gxb/battle/driver.lua",
		["gxb.battle.prepare"] = "app/gxb/battle/prepare.lua",
		["gxb.battle.stream"] = "app/gxb/battle/stream_mrg32k3a.lua",
	}
	return modules
end

local function decline(reason, detail)
	return { result = "DECLINED", decline_reason = reason, detail = detail }
end

local function classify(failure, flags)
	local message = tostring(failure)
	if string.find(message, "COMBAT_STREAM_ARGUMENT", 1, true) then
		return "STREAM_ARGUMENT"
	end
	if flags.timed_out or string.find(message, "GXB_BATTLE_TIMEOUT", 1, true) then
		return "TIMEOUT"
	end
	if flags.memory_exceeded or string.find(message, "GXB_BATTLE_MEMORY", 1, true) then
		return "MEMORY"
	end
	if string.find(message, "GXB_BATTLE_LOAD_ERROR", 1, true) then
		return "LOAD_ERROR"
	end
	return "RUNTIME_ERROR"
end

local handleMethods = {}
handleMethods.__index = handleMethods

function handleMethods:status()
	return self.state
end

function handleMethods:enterSlice()
	local hook, mask, count = debug.gethook()
	self.saved_hook, self.saved_mask, self.saved_count = hook, mask, count
	self.saved_jit_on = jit and jit.status and jit.status() or false
	local own = self.coroutine
	local options = self.options
	local started = self.started
	local budget = self.budget_ms
	local flags = self.flags
	local function sliceHook()
		if coroutine.running() ~= own then
			return
		end
		if now(options) - started > budget then
			flags.timed_out = true
			error("GXB_BATTLE_TIMEOUT", 0)
		end
	end
	local installed, failure = pcall(debug.sethook, own, sliceHook, "", hookInstructions)
	if not installed then
		self.slice_hook_installed = true
		self:restoreHost()
		return false, "GXB_BATTLE_LOAD_ERROR instruction hook " .. tostring(failure)
	end
	self.slice_hook_installed = true
	-- Every slice runs interpreted for hook safety, so the job's own label is
	-- the state it actually executed under, never the host state restored later.
	self.jit_state = "off"
	if self.saved_jit_on then
		local disabled = pcall(jit.off)
		self.jit_state = disabled and "off" or "unknown"
	end
	return true
end

function handleMethods:restoreHost()
	if not self.slice_hook_installed then
		return
	end
	self.slice_hook_installed = false
	pcall(debug.sethook, self.coroutine)
	if self.saved_hook ~= nil then
		pcall(debug.sethook, self.saved_hook, self.saved_mask, self.saved_count)
	else
		pcall(debug.sethook)
	end
	if self.saved_jit_on and jit and jit.on then
		pcall(jit.on)
	end
	self.saved_hook = nil
	self.saved_mask = nil
	self.saved_count = nil
	self.saved_jit_on = false
end

function handleMethods:step()
	if self.state ~= "READY" and self.state ~= "RUNNING" then
		return false
	end
	self.state = "RUNNING"
	local entered, hookFailure = self:enterSlice()
	if not entered then
		self:finish(decline("LOAD_ERROR", hookFailure))
		return false
	end
	local ok, failure = coroutine.resume(self.coroutine)
	self:restoreHost()
	if not ok then
		self:finish(decline(classify(failure, self.flags), tostring(failure)))
		return false
	end
	if coroutine.status(self.coroutine) == "dead" then
		self:finish(self:collect())
		return false
	end
	if self.flags.timed_out then
		self:finish(decline("TIMEOUT"))
		return false
	end
	if self.flags.memory_exceeded then
		self:finish(decline("MEMORY"))
		return false
	end
	local growth = collectgarbage("count") - self.started_memory
	if growth > self.peak_memory_kb then
		self.peak_memory_kb = growth
	end
	if growth > self.memory_limit_kb then
		self:finish(decline("MEMORY", "GXB_BATTLE_MEMORY"))
		return false
	end
	if now(self.options) - self.started > self.budget_ms then
		self:finish(decline("TIMEOUT"))
		return false
	end
	return true
end

function handleMethods:collect()
	local output = self.environment.combat_output
	if type(output) ~= "table" then
		return decline("RUNTIME_ERROR")
	end
	local report = output.report
	local star = output.star
	local frames = output.frames
	if type(report) ~= "string" or #report == 0 or type(star) ~= "number" or type(frames) ~= "number" then
		return decline("RUNTIME_ERROR")
	end
	if type(output.timed_out) ~= "boolean" or type(output.report_error) ~= "boolean" then
		return decline("RUNTIME_ERROR")
	end
	local stream = self.stream
	return {
		result = "UPLOADED",
		outcome = {
			star = math.floor(star),
			timed_out = output.timed_out,
			frames = math.floor(frames),
			report_error = output.report_error,
		},
		report = report,
		draws = stream.draws,
		reseeds = stream.reseeds,
		-- The run phase only: the prepared input is bound and the VM warm, so
		-- the bootstrap, transforms and per-job preparation are excluded, the
		-- same boundary the server reference measures.
		engine_ms = math.floor(now(self.options) - (self.run_started or self.started)),
		memory_kb = math.floor(self.peak_memory_kb or 0),
	}
end

function handleMethods:finish(result)
	if result.jit == nil then
		result.jit = self.jit_state or "unknown"
	end
	self.result = result
	self.state = "DONE"
	self:release()
end

function handleMethods:abort(reason)
	if self.state == "DONE" or self.state == "CANCELLED" then
		return self.result
	end
	self.cancel_reason = reason or "CANCELLED"
	self.state = "CANCELLED"
	self.result = { result = "CANCELLED", cancel_reason = self.cancel_reason }
	self:release()
	return self.result
end

function handleMethods:release()
	self:restoreHost()
	self.engine.live[self.environment] = nil
	self.environment = nil
	self.loader = nil
	self.stream = nil
	self.coroutine = nil
	-- The job shared the live heap; one full collection keeps the next job's
	-- growth measurement honest and the phone's memory bounded.
	pcall(collectgarbage, "collect")
end

function handleMethods:result_value()
	return self.result
end

-- Declared before engineMethods so start can use it; keeping it local keeps
-- the declined-job helper off the live game VM.
local handleMethods_for_declined

local engineMethods = {}
engineMethods.__index = engineMethods

function engineMethods:capability()
	if self.selftest_state ~= nil then
		return self.selftest_state
	end
	local ran, success, reason = pcall(self.selftest.run, { env = self.env, read = self.read })
	if not ran then
		success, reason = false, tostring(success)
	end
	self.selftest_state = success and true or false
	self.selftest_reason = reason
	return self.selftest_state
end

function engineMethods:start(job)
	if not self:capability() then
		return handleMethods_for_declined(self, decline("SELF_TEST"))
	end
	local manifest = self.manifest
	if type(job) ~= "table" or type(job.input) ~= "table" or type(job.stream) ~= "table" then
		return handleMethods_for_declined(self, decline("LOAD_ERROR"))
	end
	if job.engine_abi ~= manifest.engine_abi or job.corpus_id ~= manifest.corpus_id then
		return handleMethods_for_declined(self, decline("LOAD_ERROR"))
	end
	local started = now(self.options)
	local okay, prepared = pcall(function()
		return self:prepare(job, started)
	end)
	if not okay then
		return handleMethods_for_declined(self, decline(classify(prepared, { timed_out = false, memory_exceeded = false }), tostring(prepared)))
	end
	return prepared
end

function engineMethods:prepare(job, started)
	local manifest = self.manifest
	local environment = self.env.create({ os_time = job.input.os_time })
	environment.combat_input = self.env.deepCopy(job.input)
	environment.combat_os = environment.os
	environment.combat_transforms = {}
	local loader = self.loader.new({
		environment = environment,
		modules = manifest.modules,
		engine_modules = engineModules(),
		corpus_id = manifest.corpus_id,
		engine_abi = manifest.engine_abi,
		read = self.read,
		read_stock = self.read_stock,
	})
	environment.require = loader.require
	local stream_module = loader.execute_engine("gxb.battle.stream")
	local stream = stream_module.new(job.stream.seed)
	local flags = { timed_out = false, memory_exceeded = false }
	local frames = 0
	local started_memory = collectgarbage("count")
	local last_yield = started
	local runtime = {
		stream = stream,
		stream_module = stream_module,
		parse_table = function(name, callback) self:parse_table(name, callback) end,
		frame_done = function()
			frames = frames + 1
			local current = now(self.options)
			if current - started > self.budget_ms then
				flags.timed_out = true
				error("GXB_BATTLE_TIMEOUT", 0)
			end
			local growth = collectgarbage("count") - started_memory
			if growth > self.memory_limit_kb then
				flags.memory_exceeded = true
				error("GXB_BATTLE_MEMORY", 0)
			end
			if frames % self.frame_yield == 0 or current - last_yield >= self.slice_ms then
				last_yield = current
				coroutine.yield("frame")
			end
		end,
	}
	local driver = loader.load_engine("gxb.battle.driver")
	local handle
	local coroutine_body = function()
		loader.execute_engine("gxb.battle.bootstrap", runtime)
		for _, id in ipairs(manifest.transforms or {}) do
			loader.execute_transform(id)
		end
		loader.execute_engine("gxb.battle.prepare")
		handle.run_started = now(self.options)
		driver()
	end
	handle = setmetatable({
		engine = self,
		options = self.options,
		environment = environment,
		loader = loader,
		stream = stream,
		flags = flags,
		started = started,
		started_memory = started_memory,
		peak_memory_kb = 0,
		budget_ms = self.budget_ms,
		memory_limit_kb = self.memory_limit_kb,
		frame_yield = self.frame_yield,
		slice_ms = self.slice_ms,
		state = "READY",
		coroutine = coroutine.create(coroutine_body),
	}, handleMethods)
	self.live[environment] = true
	return handle
end

function engineMethods:run(job)
	local handle = self:start(job)
	while handle:step() do
	end
	return handle:result_value()
end

function engineMethods:parse_table(name, callback)
	local table = self.tables(name)
	local keys
	if table.kind == "INDEXED" then
		keys = {}
		for field, index in pairs(table.keys or {}) do
			keys[field] = index
		end
	end
	for _, row in ipairs(table.rows) do
		local copy = {}
		for key, value in pairs(row) do
			copy[key] = value
		end
		if keys then
			callback(copy, keys)
		else
			callback(copy)
		end
	end
end

function engineMethods:live_environments()
	local count = 0
	for _ in pairs(self.live) do
		count = count + 1
	end
	return count
end

function handleMethods_for_declined(engine, result)
	local methods = {
		status = function(self) return self.state end,
		step = function(self) return false end,
		result_value = function(self) return self.result end,
		abort = function(self) return self.result end,
	}
	methods.__index = methods
	result.jit = result.jit or "unknown"
	return setmetatable({
		engine = engine,
		state = "DONE",
		result = result,
	}, methods)
end

function runnerModule.new(options)
	local manifest = assert(options.manifest, "runner manifest")
	local self = {
		options = options,
		env = assert(options.env, "runner env module"),
		loader = assert(options.loader, "runner loader module"),
		selftest = assert(options.selftest, "runner selftest module"),
		read = assert(options.read, "runner engine reader"),
		read_stock = assert(options.read_stock, "runner stock module reader"),
		tables = assert(options.tables, "runner table provider"),
		manifest = manifest,
		budget_ms = options.budget_ms or defaultBudgetMS,
		slice_ms = options.slice_ms or defaultSliceMS,
		frame_yield = options.frame_yield or defaultFrameYield,
		memory_limit_kb = options.memory_limit_kb or defaultMemoryLimitKB,
		live = setmetatable({}, { __mode = "v" }),
	}
	return setmetatable(self, engineMethods)
end

return runnerModule
