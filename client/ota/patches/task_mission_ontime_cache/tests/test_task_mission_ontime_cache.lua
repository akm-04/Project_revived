-- SIMULATED host test: applies task_mission_ontime_cache to the stock Task.lua, fires
-- UPDATE_MISSION_ONTIME the way SelfPlayer.onUpdateSysTime_ does (an event table), and checks that no
-- TASK_LOAD_BY_TYPE request is sent and the load cache is dropped. The stock binding sends the event
-- table as mission_type (payload=nil on the wire).

local STOCK_PATH = assert(os.getenv("GXB_STOCK_TASK"), "GXB_STOCK_TASK required")
local PATCH_DIRECTORY = assert(os.getenv("GXB_TASK_ONTIME_PATCH"), "GXB_TASK_ONTIME_PATCH required")

local function readFile(path)
	local handle = assert(io.open(path, "rb"))
	local text = handle:read("*a")
	handle:close()
	if string.sub(text, 1, 3) == string.char(239, 187, 191) then
		text = string.sub(text, 4)
	end
	return (string.gsub(text, "\r\n", "\n"))
end

local function applyExact(source)
	local definition = cjson.decode(readFile(PATCH_DIRECTORY .. "/patch.json"))
	local anchor = definition.anchor
	local first, last = string.find(source, anchor, 1, true)
	assert(first, "anchor missing in stock Task.lua")
	assert(string.find(source, anchor, last + 1, true) == nil, "anchor not unique in stock Task.lua")
	return string.sub(source, 1, first - 1) .. readFile(PATCH_DIRECTORY .. "/" .. definition.insert) .. string.sub(source, last + 1)
end

local requests = {}
local listeners = {}
handler = function(target, method)
	return function(...)
		return method(target, ...)
	end
end
class = function(name, super)
	local created = setmetatable({ __cname = name }, { __index = super })
	created.__index = created
	return created
end
import = function()
	local base = {}
	function base:registerEvent(name, callback)
		listeners[name] = callback
	end
	return base
end
xyd = {
	tables = { mission = {} },
	TaskType = { DAILY = 1, CHALLENGE = 9 },
	event = { UPDATE_MISSION_ONTIME = "__update_mission_ontime__" },
	error = { OK = 0 },
	mid = { TASK_LOAD_BY_TYPE = 1001 },
	Backend = { get = function()
		return { request = function(_, mid, payload)
			requests[#requests + 1] = { mid = mid, payload = payload }
		end }
	end },
}

local function run(source)
	requests, listeners = {}, {}
	local Task = assert(loadstring(source, "Task.lua"))()
	local model = setmetatable({}, Task)
	model:ctor()
	model.taskLoadCache[1] = 1
	model:onRegister()
	listeners[xyd.event.UPDATE_MISSION_ONTIME]({ name = xyd.event.UPDATE_MISSION_ONTIME, target = {} })
	return model
end

local stock = readFile(STOCK_PATH)
run(stock)
assert(#requests == 1 and type(requests[1].payload.mission_type) == "table", "stock must send the event table as mission_type")
print("PASS stock sends the event table as mission_type")

local model = run(applyExact(stock))
assert(#requests == 0, "patched listener must not send a request")
assert(next(model.taskLoadCache) == nil, "patched listener must drop the load cache")
print("PASS patched listener sends nothing and drops the load cache")

model:loadTaskByType()
assert(#requests == 1 and requests[1].payload.mission_type == xyd.TaskType.DAILY, "next load must request DAILY")
print("PASS next load requests mission_type DAILY")
