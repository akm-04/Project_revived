-- T0072 A248: hook scope and JIT restoration around each controlled slice.
-- The runner must install its timeout count hook only while its own coroutine
-- runs, restore the exact host hook/JIT state at every yield, error and
-- completion, and never let unrelated host code receive GXB_BATTLE_TIMEOUT.
-- usage: luajit [-joff] clientengine_hook_scope.lua <runner.lua> <env.lua> <out.json> <jit-on|jit-off> [host-hook]
local runnerPath, envPath, outputPath, mode, hostHookMode = arg[1], arg[2], arg[3], arg[4], arg[5]
-- env.lua requires its sibling detmath module by client path.
package.path = (envPath:match("^(.*)/app/gxb/battle/[^/]*$") or ".") .. "/?.lua;" .. package.path

local function write(path, data)
	local file = assert(io.open(path, "wb"))
	file:write(data)
	file:close()
end

local runnerModule = assert(loadfile(runnerPath))()
local environmentModule = assert(loadfile(envPath))()

local clockMS = 0
local loader = {
	new = function()
		return {
			require = function() return {} end,
			execute_engine = function(name)
				if name == "gxb.battle.stream" then
					return { new = function() return { draws = 0, reseeds = 0 } end }
				end
				return nil
			end,
			execute_transform = function() end,
			load_engine = function()
				return function()
					while true do
						coroutine.yield("frame")
					end
				end
			end,
		}
	end,
}

local engine = runnerModule.new({
	manifest = { engine_abi = runnerModule.EngineABI, corpus_id = string.rep("a", 64), modules = {}, transforms = {} },
	env = environmentModule,
	loader = loader,
	selftest = { run = function() return true end },
	read = function() return "" end,
	read_stock = function() return nil end,
	tables = function() return { kind = "NAMED", rows = {} } end,
	now_ms = function() return clockMS end,
	budget_ms = 100,
	slice_ms = 0,
	frame_yield = 1,
})

local hostHook, hostMask, hostCount = nil, nil, nil
if hostHookMode == "host-hook" then
	hostHook = function() end
	hostMask, hostCount = "", 1000
	debug.sethook(hostHook, hostMask, hostCount)
end

local function hostStateMatches(hook, mask, count)
	local currentHook, currentMask, currentCount = debug.gethook()
	if hook == nil then
		return currentHook == nil
	end
	return currentHook == hook and currentMask == mask and currentCount == count
end

local jitBefore = jit and jit.status() or false
local hookBefore = hostHook ~= nil

local handle = engine:start({
	engine_abi = runnerModule.EngineABI,
	corpus_id = string.rep("a", 64),
	input = { os_time = 123 },
	stream = { seed = { 1, 1, 1, 1, 1, 1 } },
})
local started = handle:step()
local hookAfterStart = hostStateMatches(hostHook, hostMask, hostCount)
local jitAfterStart = jit and jit.status() or false

clockMS = 101
local hostCodeOK, hostFailure = xpcall(function()
	local total = 0
	for index = 1, 200000 do
		total = total + index
	end
	return total
end, function(message)
	return tostring(message)
end)
local hookAfterHostCode = hostStateMatches(hostHook, hostMask, hostCount)
local jitAfterHostCode = jit and jit.status() or false
if not hookAfterHostCode then
	if hostHook == nil then
		debug.sethook()
	else
		debug.sethook(hostHook, hostMask, hostCount)
	end
end

local stepped = handle:step()
local result = handle:result_value() or {}
local hookAfterFinish = hostStateMatches(hostHook, hostMask, hostCount)
local jitAfterFinish = jit and jit.status() or false
handle:abort("probe cleanup")

local function encodeString(value)
	return '"' .. string.gsub(tostring(value), '[%c"\\]', function(character)
		if character == '"' then return '\\"' end
		if character == "\\" then return "\\\\" end
		return string.format("\\u%04x", character:byte())
	end) .. '"'
end

write(outputPath, table.concat({
	"{",
	'"started": ' .. tostring(started) .. ",",
	'"hook_before": ' .. tostring(hookBefore) .. ",",
	'"hook_restored_after_start": ' .. tostring(hookAfterStart) .. ",",
	'"jit_same_after_start": ' .. tostring(jitAfterStart == jitBefore) .. ",",
	'"host_code_ok": ' .. tostring(hostCodeOK) .. ",",
	'"host_failure": ' .. encodeString(hostFailure or "") .. ",",
	'"hook_after_host_code": ' .. tostring(hookAfterHostCode) .. ",",
	'"jit_same_after_host_code": ' .. tostring(jitAfterHostCode == jitBefore) .. ",",
	'"stepped": ' .. tostring(stepped) .. ",",
	'"decline_reason": ' .. encodeString(result.decline_reason or "") .. ",",
	'"hook_restored_after_finish": ' .. tostring(hookAfterFinish) .. ",",
	'"jit_same_after_finish": ' .. tostring(jitAfterFinish == jitBefore) .. ",",
	'"mode": ' .. encodeString(mode),
	"}",
}, "\n"))
