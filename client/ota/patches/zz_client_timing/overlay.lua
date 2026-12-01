-- T0080 harness timing overlay. It is inserted last so it wraps the Backend
-- composition (client battle, bench, http poll) and reports each stock request
-- start -> reply, the watched window open -> shown, and the battle capability
-- header hook. Lines go through app.gxb.timing to client_log_rows; nothing here
-- changes a request, a window or a battle.

local gxbTimingLoaded, gxbTimingModule = pcall(require, "app.gxb.timing")
local gxbTiming = nil

if gxbTimingLoaded and type(gxbTimingModule) == "table" and type(gxbTimingModule.new) == "function" then
	gxbTiming = gxbTimingModule.new()
end

if gxbTiming ~= nil then
	if type(xyd) == "table" then
		xyd.__gxbTiming = gxbTiming
	end

	local gxbTimingStockWebRequest = var_0_1.webRequest_

	function var_0_1.webRequest_(self, mid, params, callback, userdata, skipRetryPromptOnFailure, showLoading)
		local startedAt = gxbTiming:start()
		-- The client-battle hook re-sends a held request with its own terminal
		-- callback and finds the hold by callback identity. Never wrap that one:
		-- it would start a second hold or lose the duplicate 39901 answer.
		local holdTerminal = type(xyd) == "table" and type(xyd.__gxbBattleHoldCallbacks) == "table" and xyd.__gxbBattleHoldCallbacks[callback] == true
		if callback == nil or holdTerminal then
			local result = gxbTimingStockWebRequest(self, mid, params, callback, userdata, skipRetryPromptOnFailure, showLoading)
			gxbTiming:emit("request_sync " .. tostring(mid), gxbTiming:finish(startedAt))
			return result
		end
		local function gxbTimingCallback(errorCode, response, responseUserdata)
			gxbTiming:emit("request " .. tostring(mid), gxbTiming:finish(startedAt))
			return callback(errorCode, response, responseUserdata)
		end
		return gxbTimingStockWebRequest(self, mid, params, gxbTimingCallback, userdata, skipRetryPromptOnFailure, showLoading)
	end

	-- The stock openWindow returns before the window is shown: the assets load
	-- and the open animation run in callbacks. "window <name>" therefore starts
	-- at the open request and ends in the instance's own didOpen.
	local gxbTimingWatchedWindows = {
		region = true,
		main_scene_left = true,
		main_scene_middle = true,
		main_scene_bottom = true,
		main_scene_top = true,
		main_scene_touch = true,
		sub_arena = true,
		arena = true,
	}
	local gxbTimingWindowHooked = false

	local function gxbTimingInstallWindowHook()
		if gxbTimingWindowHooked then
			return
		end
		local managerClass = type(xyd) == "table" and xyd.WindowManager or nil
		if type(managerClass) ~= "table" or type(managerClass.openWindow) ~= "function" then
			return
		end
		gxbTimingWindowHooked = true
		local gxbTimingStockOpenWindow = managerClass.openWindow
		function managerClass.openWindow(manager, name, ...)
			if gxbTimingWatchedWindows[name] ~= true then
				return gxbTimingStockOpenWindow(manager, name, ...)
			end
			local startedAt = gxbTiming:start()
			local window = gxbTimingStockOpenWindow(manager, name, ...)
			gxbTiming:emit("window_call " .. name, gxbTiming:finish(startedAt))
			if type(window) == "table" and not window.__gxbTimingHooked then
				window.__gxbTimingHooked = true
				window.__gxbTimingOpen = startedAt
				local gxbTimingStockDidOpen = window.didOpen
				window.didOpen = function(instance, ...)
					local openedAt = instance.__gxbTimingOpen or startedAt
					instance.__gxbTimingOpen = nil
					gxbTiming:emit("window " .. name, gxbTiming:finish(openedAt))
					if gxbTimingStockDidOpen ~= nil then
						return gxbTimingStockDidOpen(instance, ...)
					end
				end
			end
			return window
		end
	end

	-- Backend.lua loads before xyd.WindowManager is imported (xinyoudi.lua:33
	-- vs :41), so the first install attempt happens on the next scheduler tick.
	gxbTimingInstallWindowHook()
	local schedulerLoaded, scheduler = pcall(require, "framework.scheduler")
	if schedulerLoaded and type(scheduler) == "table" and type(scheduler.performWithDelayGlobal) == "function" then
		pcall(scheduler.performWithDelayGlobal, function()
			gxbTimingInstallWindowHook()
		end, 0)
	end
end
