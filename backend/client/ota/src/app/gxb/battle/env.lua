-- GXB_CLIENT_ENGINE_V3 per-job environment (CLIENT_BATTLE_ROUTE_V3 ruling 8).
-- Every table here belongs to one job. The job's _G is this environment table;
-- no copy indexes the live _G, and no metatable points at it. Base functions
-- are value copies (functions are immutable), math/table/string/coroutine are
-- fresh tables, and os carries only the frozen time and clock adapters.
-- getmetatable is guarded for primitives: a string answers a per-job proxy
-- (never the live string library), and numbers, booleans and userdata answer
-- nil. The stock battle modules only call getmetatable on tables, and those
-- keep the host behaviour.
local environmentModule = {}

-- CLIENT_BATTLE_DETERMINISTIC_MATH_V1: the same pure-Lua libm the server
-- resolver embeds, so both runtimes compute identical battle arithmetic.
local detmath = require("app.gxb.battle.detmath")

-- getfenv/setfenv are deliberately absent: getfenv(0) answers the running
-- thread's global table, which on the host is the live _G, so a job could
-- read the game VM's io/debug. No stock battle module calls either.
local baseFunctions = {
	"assert", "collectgarbage", "error", "getmetatable", "gcinfo", "ipairs", "next",
	"pairs", "pcall", "print", "rawequal", "rawget", "rawset", "select",
	"setmetatable", "tonumber", "tostring", "type", "unpack", "xpcall",
}

local function copyAll(source)
	local copy = {}
	for key, value in pairs(source) do
		copy[key] = value
	end
	return copy
end

-- deepCopy builds the job's own copy of the prepared input. Only JSON-shaped
-- values cross the boundary; a function or userdata means the job payload is
-- not prepared input and fails closed.
local function deepCopy(value)
	local valueType = type(value)
	if valueType == "table" then
		local copy = {}
		for key, item in pairs(value) do
			local keyType = type(key)
			if keyType ~= "number" and keyType ~= "string" then
				error("GXB_BATTLE_INPUT_KEY " .. keyType)
			end
			copy[key] = deepCopy(item)
		end
		return copy
	end
	if valueType == "string" or valueType == "number" or valueType == "boolean" or valueType == "nil" then
		return value
	end
	error("GXB_BATTLE_INPUT_VALUE " .. valueType)
end

-- create builds one job environment. options.os_time is the frozen decision
-- instant the prepared input carries; os.clock stays the virtual 0 the server
-- branch exposes.
function environmentModule.create(options)
	local osTime = options.os_time
	local environment = {}
	for _, name in ipairs(baseFunctions) do
		environment[name] = _G[name]
	end
	local primitiveMetatables = {}
	environment.getmetatable = function(value)
		local valueType = type(value)
		if valueType == "table" then
			return getmetatable(value)
		end
		if valueType ~= "string" then
			return nil
		end
		local proxy = primitiveMetatables.string
		if proxy == nil then
			proxy = { __index = environment.string }
			primitiveMetatables.string = proxy
		end
		return proxy
	end
	environment._G = environment
	environment._VERSION = _VERSION
	environment.print = function() end
	-- BattleCreateReport's constructor full-collects (~0.3 s per fight); the
	-- runner's memory guard and wave-end collection already bound the heap.
	environment.collectgarbage = function(option, ...)
		if option == nil or option == "collect" then
			return 0
		end
		return collectgarbage(option, ...)
	end
	environment.math = copyAll(math)
	environment.math.pow = detmath.pow
	environment.math.log = detmath.log
	environment.math.atan2 = detmath.atan2
	-- LuaJIT's table.sort is the stock 5.1 auxsort the server's sortTable
	-- reproduces; the copy keeps the same tie order for equal elements.
	environment.table = copyAll(table)
	environment.string = copyAll(string)
	environment.coroutine = copyAll(coroutine)
	environment.os = {
		time = function(...)
			if select("#", ...) ~= 0 then
				error("COMBAT_ADAPTER_OS_TIME_ARGUMENTS_UNSUPPORTED")
			end
			return osTime
		end,
		clock = function() return 0 end,
	}
	environment.package = { path = "", cpath = "", loadlib = nil, loaded = {}, preload = {}, loaders = {} }
	return environment
end

environmentModule.deepCopy = deepCopy

return environmentModule
