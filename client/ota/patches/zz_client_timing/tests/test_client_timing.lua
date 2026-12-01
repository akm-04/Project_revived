-- T0080 timing helper and overlay test. Part 1 drives app/gxb/timing.lua with
-- an injected clock and sink. Part 2 loads the overlay body the OTA build
-- inserts at the end of Backend.lua against a fake Backend class and window
-- manager, and proves the request, window and passthrough behaviour.
local SRC = os.getenv("GXB_TIMING_SRC") or "client/ota/src"
local PATCH = os.getenv("GXB_CLIENT_TIMING_PATCH") or "client/ota/patches/zz_client_timing"

local STATE = { assertions = 0 }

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
	return text
end

package.path = SRC .. "/?.lua;" .. package.path
local timingModule = require("app.gxb.timing")

-- Part 1: the helper. --------------------------------------------------------
local lines = {}
local now = 1000
local timing = timingModule.new({
	now = function()
		return now
	end,
	sink = function(line)
		lines[#lines + 1] = line
	end,
})

now = 1000 + 12
timing:emit("window arena", timing:finish(1000))
ok(lines[#lines] == "GXB_TIMING window arena 12", "helper formats GXB_TIMING <event> <ms>")

now = 2000
timing:emit("request 272", -5)
ok(lines[#lines] == "GXB_TIMING request 272 0", "a negative duration is clamped to zero")

timing:emit("request 0/0", 0 / 0)
ok(lines[#lines] == "GXB_TIMING request 0/0 0", "a NaN duration is clamped to zero")

local bounded = timingModule.new({
	now = function()
		return 0
	end,
	sink = function(line)
		lines[#lines + 1] = line
	end,
	maxLines = 2,
})
bounded:emit("a", 1)
bounded:emit("b", 1)
bounded:emit("c", 1)
bounded:emit("d", 1)
ok(lines[#lines] == "GXB_TIMING capped 2", "the line budget emits one capped line and stops")
ok(lines[#lines - 1] == "GXB_TIMING b 1", "the budget keeps the first maxLines events")

local longEvent = string.rep("x", 500)
timing:emit(longEvent, 1)
ok(#lines[#lines] <= 160, "a long event is truncated to the line bound")
ok(string.sub(lines[#lines], 1, #timingModule.prefix) == timingModule.prefix, "the prefix survives truncation")

-- Part 2: the overlay body. --------------------------------------------------
local emitted = {}
local issued = {}
-- gopher-lua loses a scalar upvalue write inside a callback that the loadfile
-- overlay chunk invokes, so test counters live in a table.
local observed = { callbacks = 0 }

local fakeBackend = {}
local stubCalls = {}
function fakeBackend.webRequest_(self, mid, params, callback, userdata, skipRetryPromptOnFailure, showLoading)
	issued[#issued + 1] = mid
	stubCalls[#stubCalls + 1] = { mid = mid, callback = callback }
	if callback ~= nil then
		callback(0, { mid = mid }, userdata)
	end
	return "issued"
end

local fakeWindow = {}
function fakeWindow:didOpen()
	self.opened = true
end

local fakeManager = {}
function fakeManager.openWindow(self, name)
	if name == "arena" then
		return fakeWindow
	end
	return { name = name }
end

xyd = {
	WindowManager = fakeManager,
	db = { errorLog = {
		add = function(_, line)
			emitted[#emitted + 1] = line
		end,
	} },
}
var_0_1 = fakeBackend

local overlay = assert(loadfile(PATCH .. "/overlay.lua"))
overlay()

local function findLine(pattern)
	for _, line in ipairs(emitted) do
		if string.find(line, pattern) then
			return line
		end
	end
	return nil
end

ok(fakeBackend.webRequest_ ~= nil and fakeBackend.webRequest_ ~= fakeBackend and issued[1] == nil, "the overlay wraps webRequest_")

now = 3000
local result = fakeBackend.webRequest_({}, 272, {}, function(errorCode, response, userdata)
	observed.callbacks = observed.callbacks + 1
	return "callback"
end)
ok(result == "issued" and issued[1] == 272 and observed.callbacks == 1, "the request still issues and the callback still runs")
ok(findLine("^GXB_TIMING request 272 %d+$") ~= nil, "a replied request logs its mid and duration")

fakeBackend.webRequest_({}, 18)
ok(findLine("^GXB_TIMING request_sync 18 %d+$") ~= nil, "a callback-less request logs its synchronous cost")

local openedWindow = fakeManager.openWindow(fakeManager, "arena")
ok(findLine("^GXB_TIMING window_call arena %d+$") ~= nil, "openWindow logs its synchronous cost")
openedWindow:didOpen()
ok(findLine("^GXB_TIMING window arena %d+$") ~= nil, "didOpen logs the requested -> shown duration")
ok(openedWindow.opened == true, "the wrapped didOpen still runs the window's own didOpen")

local before = #emitted
fakeManager.openWindow(fakeManager, "shop")
ok(#emitted == before, "an unwatched window logs nothing")

-- A held client-battle re-send carries its own terminal callback; the overlay
-- must pass it through unwrapped so the hold lookup still matches.
local holdTerminal = function() end
xyd.__gxbBattleHoldCallbacks = { [holdTerminal] = true }
fakeBackend.webRequest_({}, 280, {}, holdTerminal)
ok(stubCalls[#stubCalls].callback == holdTerminal, "a held request's terminal callback is passed through by identity")
ok(findLine("^GXB_TIMING request_sync 280 %d+$") ~= nil, "a held request re-send logs its synchronous cost")

print(string.format("SIMULATED CLIENT_TIMING PASS: %d assertions", STATE.assertions))
