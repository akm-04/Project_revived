-- T0067 client battle engine harness: runs the release engine under LuaJIT
-- with the exported combat corpus, so the Go differential test compares the
-- client result with the server resolver's. It is test data: it supplies the
-- host side (module bytes, decoded stock tables, a clock) exactly where the OTA
-- Backend hook will.
-- usage: luajit [-joff] clientengine_harness.lua <engine root> <corpus root> <plan.lua> <out.json> <jit-on|jit-off>
local engineRoot, corpusRoot, planPath, outputPath, mode = assert(arg[1]), assert(arg[2]), assert(arg[3]), assert(arg[4]), assert(arg[5])
-- env.lua requires its sibling detmath module by client path.
package.path = engineRoot .. "/?.lua;" .. package.path
local open, exit = io.open, os.exit

local function read(path)
	local file = assert(open(path, "rb"), path)
	local data = file:read("*a")
	file:close()
	return data
end

local function write(path, data)
	local file = assert(open(path, "wb"))
	file:write(data)
	file:close()
end

local function tokens(data)
	local position = 1
	return function()
		local colon = data:find(":", position, true)
		if not colon then
			return nil
		end
		local length = tonumber(data:sub(position, colon - 1))
		local value = data:sub(colon + 1, colon + length)
		position = colon + length + 1
		return value
	end
end

local tableCache = {}
local function tableRows(name)
	if tableCache[name] then
		return tableCache[name]
	end
	name = name:gsub("%.lua$", "")
	local file = open(corpusRoot .. "/tables/" .. name .. ".tbl", "rb")
	if not file then
		error("combat corpus: table " .. name .. " is not in the pinned corpus")
	end
	local next_token = tokens(file:read("*a"))
	file:close()
	local kind = next_token()
	local keys = nil
	if kind == "INDEXED" then
		keys = {}
		for _ = 1, tonumber(next_token()) do
			local field = next_token()
			keys[field] = tonumber(next_token())
		end
	end
	local rows = {}
	for _ = 1, tonumber(next_token()) do
		local row, fields = {}, tonumber(next_token())
		for index = 1, fields do
			if kind == "INDEXED" then
				row[index] = next_token()
			else
				local field = next_token()
				row[field] = next_token()
			end
		end
		rows[#rows + 1] = row
	end
	tableCache[name] = { kind = kind, keys = keys, rows = rows }
	return tableCache[name]
end

local manifest = assert(loadfile(engineRoot .. "/app/gxb/battle/manifest.lua"))()
local envModule = assert(loadfile(engineRoot .. "/app/gxb/battle/env.lua"))()
local loaderModule = assert(loadfile(engineRoot .. "/app/gxb/battle/loader.lua"))()
local runnerModule = assert(loadfile(engineRoot .. "/app/gxb/battle/runner.lua"))()
local selftestModule = assert(loadfile(engineRoot .. "/app/gxb/battle/selftest.lua"))()

local plan = assert(loadfile(planPath))()
local current_job

-- readStock answers the module source; the loader compiles it once per
-- (corpus, ABI, module) and loads the bytecode into each job's environment.
local function readStock(name)
	if current_job.fail_module == name then
		return nil
	end
	if current_job.spinner == name then
		return "local total = 0\nfor index = 1, 2000000000 do total = total + index end\nreturn { total = total }\n"
	end
	return read(corpusRoot .. "/modules/" .. name .. ".lua")
end

local function engineRunner(loader)
	return runnerModule.new({
		manifest = manifest,
		env = envModule,
		loader = loader,
		selftest = selftestModule,
		read = function(path) return read(engineRoot .. "/" .. path) end,
		read_stock = readStock,
		tables = tableRows,
		now_ms = function() return os.clock() * 1000 end,
		budget_ms = 60000,
	})
end

local engine = engineRunner(loaderModule)
-- A module that cannot be read can only decline on its first use: a warm cache
-- already holds its compiled bytecode, which is what the cache is for. The
-- fail_module job therefore runs on an engine with its own cold loader.
local failEngine = engineRunner(assert(loadfile(engineRoot .. "/app/gxb/battle/loader.lua"))())

-- Simulate the canonical-JSON prepared input: a non-sequence table's numeric
-- keys arrive as strings, sequences stay arrays.
local function jsonShape(value)
	if type(value) ~= "table" then
		return value
	end
	local count, maximum = 0, 0
	for key in pairs(value) do
		count = count + 1
		if type(key) == "number" and key > maximum then
			maximum = key
		end
	end
	local sequence = count > 0 and maximum == count
	local shaped = {}
	for key, item in pairs(value) do
		local shapedKey = key
		if not sequence and type(key) == "number" then
			shapedKey = string.format("%d", key)
		end
		shaped[shapedKey] = jsonShape(item)
	end
	return shaped
end

local function quote(value)
	return '"' .. value:gsub('[%c"\\]', function(character)
		if character == '"' then return '\\"' end
		if character == "\\" then return "\\\\" end
		return string.format("\\u%04x", character:byte())
	end) .. '"'
end

local function encode(value, depth, out)
	if depth > 64 then
		error("harness nesting too deep")
	end
	local valueType = type(value)
	if valueType == "nil" then
		out[#out + 1] = "null"
		return
	end
	if valueType == "boolean" then
		out[#out + 1] = tostring(value)
		return
	end
	if valueType == "string" then
		out[#out + 1] = quote(value)
		return
	end
	if valueType == "number" then
		out[#out + 1] = string.format("%.17g", value)
		return
	end
	if valueType ~= "table" then
		error("harness value type " .. valueType)
	end
	local count, maximum, sequence = 0, 0, true
	for key in pairs(value) do
		count = count + 1
		if type(key) ~= "number" or key < 1 or key ~= math.floor(key) then
			sequence = false
		elseif key > maximum then
			maximum = key
		end
	end
	if sequence and count > 0 and maximum == count then
		out[#out + 1] = "["
		for index = 1, count do
			if index > 1 then
				out[#out + 1] = ","
			end
			encode(value[index], depth + 1, out)
		end
		out[#out + 1] = "]"
		return
	end
	local seen, first = {}, true
	out[#out + 1] = "{"
	for key, item in pairs(value) do
		local text = tostring(key)
		if seen[text] then
			error("harness key collision " .. text)
		end
		seen[text] = true
		if not first then
			out[#out + 1] = ","
		end
		first = false
		out[#out + 1] = quote(text) .. ":"
		encode(item, depth + 1, out)
	end
	out[#out + 1] = "}"
end

local function encodeJSON(value)
	local out = {}
	encode(value, 0, out)
	return table.concat(out)
end

_G.__GXB_T0067_SENTINEL = "live"
local globalsBefore = {}
for key in pairs(_G) do
	globalsBefore[key] = true
end
package.loaded["app.common.const"] = { sentinel = true }
local loadedBefore = {}
for key in pairs(package.loaded) do
	loadedBefore[key] = true
end
local hookBefore, maskBefore, countBefore = debug.gethook()
local jitBefore = jit and jit.status()

local results = {}
-- V6 T0081: job 1's sandbox must be collectable once the job is released. A
-- weak-value slot keeps no reference of its own; the table classes live in the
-- runner's dedicated table-init environment, not in a battle job.
local weakJobEnvironments = setmetatable({}, { __mode = "v" })
local job1EnvironmentCaptured = false
for index, job in ipairs(plan.jobs) do
	current_job = job
	if job.json_input then
		job.input = jsonShape(job.input)
	end
	if job.engine_abi == nil then
		job.engine_abi = manifest.engine_abi
	end
	if job.corpus_id == nil then
		job.corpus_id = manifest.corpus_id
	end
	if job.budget_ms then
		engine.budget_ms = job.budget_ms
	end
	if job.memory_limit_kb then
		engine.memory_limit_kb = job.memory_limit_kb
	end
	if job.cancel_after then
		engine.frame_yield = 1
		engine.slice_ms = 0
	end
	local active = engine
	if job.fail_module then
		active = failEngine
	end
	local result
	local jobStarted = os.clock()
	if index == 1 then
		local handle = active:start(job)
		job1EnvironmentCaptured = type(handle.environment) == "table"
		weakJobEnvironments[1] = handle.environment
		while handle:step() do
		end
		result = handle:result_value()
	elseif job.cancel_after then
		local handle = active:start(job)
		local steps = 0
		while steps < job.cancel_after and handle:step() do
			steps = steps + 1
		end
		result = handle:abort("test-cancel")
	elseif job.jit_on and mode == "jit-on" then
		local handle = active:start(job)
		jit.on()
		while handle:step() do
		end
		result = handle:result_value()
	else
		result = active:run(job)
	end
	if job.cancel_after then
		engine.frame_yield = 30
		engine.slice_ms = 8
	end
	if job.budget_ms then
		engine.budget_ms = 60000
	end
	if job.memory_limit_kb then
		engine.memory_limit_kb = 524288
	end
	result.name = job.name
	result.index = index
	result.wall_ms = math.floor((os.clock() - jobStarted) * 1000)
	if result.wall_ms < 0 then
		result.wall_ms = 0
	end
	result.heap_kb = math.floor(collectgarbage("count"))
	results[#results + 1] = result
end

-- V6 Opt E: one full collection at the end of the wave, with the live heap
-- sampled before and after, so the release test proves the deferred GC both
-- keeps the peak bounded and returns the memory.
local waveMemoryBefore = math.floor(collectgarbage("count"))
if type(engine.finishWave) == "function" then
	engine:finishWave()
end
local waveMemoryAfter = math.floor(collectgarbage("count"))
collectgarbage("collect")
collectgarbage("collect")
local job1EnvironmentCollected = weakJobEnvironments[1] == nil

local globalsSame = true
local globalsAdded, globalsRemoved = {}, {}
for key in pairs(_G) do
	if not globalsBefore[key] then
		globalsSame = false
		globalsAdded[#globalsAdded + 1] = tostring(key)
	end
end
for key in pairs(globalsBefore) do
	if _G[key] == nil then
		globalsSame = false
		globalsRemoved[#globalsRemoved + 1] = tostring(key)
	end
end
local loadedSame = true
for key in pairs(package.loaded) do
	if not loadedBefore[key] then
		loadedSame = false
	end
end
for key in pairs(loadedBefore) do
	if package.loaded[key] == nil then
		loadedSame = false
	end
end
-- A249: a job must not see or mutate the live string library through
-- getmetatable(""). The environment may answer nil or a per-job proxy; either
-- way a write from job A is invisible to job B and to live host code.
local metatableA = envModule.create({ os_time = 1 })
local metatableB = envModule.create({ os_time = 2 })
local stringMetatable = metatableA.getmetatable("")
local stringMetatableLive = false
local stringAliasObserved = nil
local liveAliasObserved = nil
if type(stringMetatable) == "table" then
	local target = stringMetatable.__index
	stringMetatableLive = stringMetatable == getmetatable("") or target == string
	if type(target) == "table" then
		local previous = target.__gxb_t0067_marker
		target.__gxb_t0067_marker = "from job A"
		local chunk = assert(loadstring('return ("value").__gxb_t0067_marker'))
		setfenv(chunk, metatableB)
		local read, observed = pcall(chunk)
		if read then
			stringAliasObserved = observed
		end
		liveAliasObserved = ("value").__gxb_t0067_marker
		target.__gxb_t0067_marker = previous
	end
end

-- A changed generator must fail the engine-start self-test and turn the
-- capability off before any job runs.
local selftestFailure
do
	local corrupt = function(path)
		local source = read(engineRoot .. "/" .. path)
		if path == "app/gxb/battle/stream_mrg32k3a.lua" then
			source = source:gsub("local firstModulus = 4294967087", "local firstModulus = 4294967089")
		end
		return source
	end
	local badEngine = runnerModule.new({
		manifest = manifest,
		env = envModule,
		loader = loaderModule,
		selftest = selftestModule,
		read = corrupt,
		read_stock = function() return nil end,
		tables = tableRows,
		now_ms = function() return os.clock() * 1000 end,
	})
	local badResult = badEngine:run(plan.jobs[1])
	selftestFailure = tostring(badResult.result) .. ":" .. tostring(badResult.decline_reason)
end
local hookAfter, maskAfter, countAfter = debug.gethook()
local jitAfter = jit and jit.status()
local sentinel = {
	globals_same = globalsSame,
	globals_added = table.concat(globalsAdded, ","),
	globals_removed = table.concat(globalsRemoved, ","),
	sentinel_value = tostring(_G.__GXB_T0067_SENTINEL),
	loaded_same = loadedSame,
	sentinel_module = tostring(package.loaded["app.common.const"] and package.loaded["app.common.const"].sentinel),
	hook_same = hookBefore == hookAfter and maskBefore == maskAfter and countBefore == countAfter,
	jit_same = jitBefore == jitAfter,
	live_environments = engine:live_environments(),
	selftest_failure = selftestFailure,
	string_metatable_live = stringMetatableLive,
	string_alias_isolated = stringAliasObserved == nil,
	live_alias_absent = liveAliasObserved == nil,
	job_string_copies_private = metatableA.string ~= string and metatableA.string ~= metatableB.string,
	wave_memory_kb_before = waveMemoryBefore,
	wave_memory_kb_after = waveMemoryAfter,
	job1_environment_captured = job1EnvironmentCaptured,
	job1_environment_collected = job1EnvironmentCollected,
	mode = mode,
}
write(outputPath, encodeJSON({ results = results, sentinel = sentinel }))
