-- GXB_CLIENT_ENGINE_V11 cooperative job runner (CLIENT_BATTLE_ROUTE_V3 ruling 8).
-- A job runs in a coroutine whose only yield point is the driver frame boundary
-- (combat_next_frame -> frame_done). The instruction hook checks the wall-time
-- budget and raises; it never yields. The hook and JIT switch exist only inside
-- each protected coroutine.resume slice: every yield, error and completion puts
-- the exact host hook and JIT state back, so unrelated host/UI code never runs
-- under the battle hook. The hook also trips only for the job's own coroutine.
local runnerModule = {}

runnerModule.EngineABI = "GXB_CLIENT_ENGINE_V11"

local defaultBudgetMS = 10000
-- Jobs run under the modal loading popup, so latency beats UI frame rate: each
-- yield costs one host frame of idle time, and 25 ms slices doubled a job's
-- wall clock (owner 12-08). 100 ms slices keep the popup alive at ~10 FPS.
local defaultSliceMS = 100
local defaultFrameYield = 2000
local defaultMemoryLimitKB = 524288
local hookInstructions = 10000
-- V6 Opt E: a single-job release runs one bounded incremental GC step; a full
-- collection waits for finishWave unless the heap grew this far past what the
-- last full collection left. V11: the phone's whole-game heap sits above any
-- fixed ceiling (~540 MB live, 12-08), so the old 460 MB ceiling full-collected
-- after every job for ~320 ms while freeing ~15 MB.
local releaseHeadroomKB = 65536

-- V6 Opt B2a: the parsed table-class instances of one corpus, built once in a
-- dedicated table-init environment and reused by every job of the same
-- (corpus_id, engine_abi). The loader invalidates its chunk cache on the same
-- key, so a corpus or ABI change drops both caches together.
local tableClassCache = { corpus_id = nil, engine_abi = nil, instances = {}, environment = nil }

local function tableCacheFor(corpusID, engineABI)
	if tableClassCache.corpus_id ~= corpusID or tableClassCache.engine_abi ~= engineABI then
		tableClassCache.corpus_id = corpusID
		tableClassCache.engine_abi = engineABI
		tableClassCache.instances = {}
		tableClassCache.environment = nil
	end
	return tableClassCache
end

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

-- The stock tables module materializes each xyd.tables.<name> lazily: the
-- entry it creates carries __instance once its metatable __index is the parsed
-- class instance. The dedicated table-init environment materializes them all
-- once, and this reads the instances it built.
local function collectTableInstances(environment)
	local instances = {}
	local xydTable = type(environment) == "table" and environment.xyd or nil
	local tables = type(xydTable) == "table" and xydTable.tables or nil
	if type(tables) ~= "table" then
		return instances
	end
	for name, proxy in pairs(tables) do
		if type(name) == "string" and type(proxy) == "table" and rawget(proxy, "__instance") then
			local metatable = getmetatable(proxy)
			local instance = type(metatable) == "table" and metatable.__index or nil
			if type(instance) == "table" then
				instances[name] = instance
			end
		end
	end
	return instances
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
	-- The job's label is the state it actually executed under, never the host
	-- state restored later. A JIT job (bench experiment) skips the count hook
	-- inside compiled traces; frame_done still enforces the budget.
	if self.jit_requested and jit and jit.on then
		local enabled = pcall(jit.on)
		self.jit_state = enabled and "on" or "unknown"
		return true
	end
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
	if jit and jit.on and jit.off then
		pcall(self.saved_jit_on and jit.on or jit.off)
	end
	self.saved_hook = nil
	self.saved_mask = nil
	self.saved_count = nil
	self.saved_jit_on = false
end

-- V6 Opt E: release no longer full-collects, so the heap can still hold the
-- previous jobs' garbage. The bound therefore tracks live growth: when the
-- collector frees earlier garbage mid-job the baseline follows the low-water
-- mark, so the job's own later allocations are still counted.
function handleMethods:sampleMemory()
	local current = collectgarbage("count")
	if current < self.started_memory then
		self.started_memory = current
	end
	local growth = current - self.started_memory
	if growth < 0 then
		growth = 0
	end
	if growth > self.peak_memory_kb then
		self.peak_memory_kb = growth
	end
	if growth > self.memory_limit_kb then
		self.flags.memory_exceeded = true
	end
	return growth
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
		-- The last slice can allocate the report and finish in one resume; the
		-- memory bound is still enforced before the job counts as uploaded.
		self:sampleMemory()
		if self.flags.memory_exceeded then
			self:finish(decline("MEMORY"))
			return false
		end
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
	local growth = self:sampleMemory()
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
		return decline("RUNTIME_ERROR", "combat_output missing")
	end
	local report = output.report
	local star = output.star
	local frames = output.frames
	if type(report) ~= "string" or #report == 0 or type(star) ~= "number" or type(frames) ~= "number" then
		return decline("RUNTIME_ERROR", string.format("combat_output report=%s star=%s frames=%s", type(report), tostring(star), tostring(frames)))
	end
	if type(output.timed_out) ~= "boolean" or type(output.report_error) ~= "boolean" then
		return decline("RUNTIME_ERROR", string.format("combat_output timed_out=%s report_error=%s", tostring(output.timed_out), tostring(output.report_error)))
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
		-- The complementary half, on the same monotonic clock: coroutine start
		-- through the end of prepare, right before the driver begins.
		setup_ms = math.floor(self.setup_ms or 0),
		memory_kb = math.floor(self.peak_memory_kb or 0),
	}
end

function handleMethods:finish(result)
	if result.jit == nil then
		result.jit = self.jit_state or "unknown"
	end
	-- A decline after bootstrap still reports the setup half it paid for.
	if result.setup_ms == nil and self.setup_ms ~= nil then
		result.setup_ms = math.floor(self.setup_ms)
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
	-- V6 Opt E: a stop-the-world collection here would walk the 50 MB live
	-- table graph once per job. One bounded step keeps release cheap;
	-- finishWave does the full collection at the end of the wave, and this
	-- guard still collects at once if the live heap passes the ceiling.
	pcall(collectgarbage, "step", 200)
	local counted, kilobytes = pcall(collectgarbage, "count")
	if not counted or type(kilobytes) ~= "number" then
		return
	end
	local engine = self.engine
	if engine.collected_kb == nil or kilobytes < engine.collected_kb then
		engine.collected_kb = kilobytes
		return
	end
	if kilobytes > engine.collected_kb + releaseHeadroomKB then
		pcall(collectgarbage, "collect")
		engine.collected_kb = collectgarbage("count")
	end
end

function handleMethods:result_value()
	return self.result
end

-- Declared before engineMethods so start can use it; keeping it local keeps
-- the declined-job helper off the live game VM.
local handleMethods_for_declined

local engineMethods = {}
engineMethods.__index = engineMethods

-- V6 T0081: the parsed table classes live in this dedicated environment, built
-- once per (corpus_id, engine_abi). It carries only what the stock table
-- classes read while parsing (isClient, ngx, xyd, the table parser preload and
-- the cocos class/import helpers): no combat input, models, fighters, RNG
-- stream or reports. Jobs reach it through read-only proxies, so a finished
-- job's sandbox is never reachable from the cache.
function engineMethods:buildTableEnvironment()
	local environment = self.env.create({ os_time = 0 })
	environment.isClient = false
	environment.ngx = { ctx = { battle = {} } }
	environment.xyd = { tables = {} }
	local loader = self.loader.new({
		environment = environment,
		modules = self.manifest.modules,
		engine_modules = engineModules(),
		corpus_id = self.manifest.corpus_id,
		engine_abi = self.manifest.engine_abi,
		read = self.read,
		read_stock = self.read_stock,
	})
	environment.require = loader.require
	local parser = {
		parse = function(name, callback)
			name = string.gsub(name, "%.lua$", "")
			self:parse_table(name, callback)
		end,
	}
	environment.package.preload["lib.battle.app.common.tables.TableParser"] = function() return parser end
	environment.package.preload["app.common.tables.TableParser"] = function() return parser end
	environment.package.preload["socket"] = function()
		return { gettime = function() return 0 end }
	end
	-- framework/functions.lua installs io.* helpers while loading; the table
	-- classes never call them.
	environment.io = {}
	environment.require("framework.functions")
	environment.io = nil
	environment.require("app.common.enums")
	environment.require("app.common.const")
	environment.require("app.common.utils")
	-- app.common.const sets isClient = true; the server-branch classes (hero,
	-- skill) need it false or they call the absent crypto module.
	environment.isClient = false
	local cocos = environment.require("lib.battle.framework.cocos")
	environment.class = cocos.class
	environment.import = cocos.import
	environment.require("app.common.tables.tables")
	-- The tables module fixes its lazy key -> class map on xyd.tables'
	-- metatable. Indexing proxies[key] only creates the empty lazy entry; reading
	-- a field through it is what constructs the class, so each class the corpus
	-- ships is built here once. A class that fails to build stays lazy.
	local proxies = environment.xyd.tables
	local classMap = getmetatable(proxies)
	if type(classMap) ~= "table" then
		return environment
	end
	local modules = self.manifest.modules or {}
	for key, moduleName in pairs(classMap) do
		if type(key) == "string" and type(moduleName) == "string" and modules[moduleName] then
			pcall(function() return proxies[key].__gxb_materialize end)
		end
	end
	return environment
end

function engineMethods:tableInstances()
	local cache = self.table_cache
	if cache.environment == nil then
		cache.environment = self:buildTableEnvironment()
		cache.instances = collectTableInstances(cache.environment)
	end
	return cache.instances
end

-- A job seeds a plain proxy per cached table name. Assignment does not reach
-- the stock __index metatable, and each method call resolves through the proxy
-- to the cached instance, so the job's own xyd.tables holds no shared state.
function engineMethods:seedJobTables(environment)
	local cached = self:tableInstances()
	local xydTable = type(environment) == "table" and environment.xyd or nil
	local tables = type(xydTable) == "table" and xydTable.tables or nil
	if type(tables) ~= "table" then
		return
	end
	for name, instance in pairs(cached) do
		tables[name] = setmetatable({ __instance = true }, { __index = instance })
	end
end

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
		-- bootstrap calls this once after the stock tables module installed
		-- the job's fresh xyd.tables. The first job builds the dedicated
		-- table-init environment here, inside its own budgeted slice.
		seed_tables = function() self:seedJobTables(environment) end,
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
		local setup_started = now(self.options)
		loader.execute_engine("gxb.battle.bootstrap", runtime)
		for _, id in ipairs(manifest.transforms or {}) do
			loader.execute_transform(id)
		end
		loader.execute_engine("gxb.battle.prepare")
		handle.setup_ms = now(self.options) - setup_started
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
		jit_requested = job.jit == "on",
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

-- V6 Opt E: the overlay calls this once when a batch wave ends (all jobs
-- uploaded, or the hold aborted), so the full collection runs once per wave
-- instead of once per job.
function engineMethods:finishWave()
	pcall(collectgarbage, "collect")
	self.collected_kb = collectgarbage("count")
	return true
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
	-- V6 Opt B1: corpus rows are immutable after decode (no table class writes
	-- them), so the parse callback reads the decoded row directly instead of a
	-- fresh shallow copy per row.
	for _, row in ipairs(table.rows) do
		if keys then
			callback(row, keys)
		else
			callback(row)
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

function runnerModule.clearTableCache()
	tableClassCache.corpus_id = nil
	tableClassCache.engine_abi = nil
	tableClassCache.instances = {}
	tableClassCache.environment = nil
end

function runnerModule.new(options)
	local manifest = assert(options.manifest, "runner manifest")
	-- V6 T0081: a manifest whose ABI is not this runner's must fail at
	-- construction, so a stale release cannot run slots under a drifted ABI.
	if manifest.engine_abi ~= runnerModule.EngineABI then
		error("GXB_BATTLE_LOAD_ERROR engine abi drift " .. tostring(manifest.engine_abi) .. " ~= " .. runnerModule.EngineABI, 0)
	end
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
		table_cache = tableCacheFor(manifest.corpus_id, manifest.engine_abi),
		live = setmetatable({}, { __mode = "v" }),
	}
	return setmetatable(self, engineMethods)
end

return runnerModule
