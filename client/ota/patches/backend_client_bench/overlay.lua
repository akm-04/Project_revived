-- The block scope keeps this overlay's locals out of Backend.lua's main chunk,
-- which LuaJIT caps at 200 active locals (OTA 1.631.108 build failed without it).
do
-- CLIENT_BENCH_V2 (owner requirement 2026-12-08). One bench: a MID 9902 push
-- carries real client battle jobs, which the backend_client_battle overlay's
-- shipped runner and MID 9901 outbox run and deliver. This overlay only routes
-- the push there; it no longer runs a timing job, hashes a report or answers a
-- per-job MID 9903 result. Anything that is not a bench push reaches the stock
-- dispatcher untouched.

local GXB_BENCH_PUSH_MID = 9902
local GXB_BENCH_MAX_JOBS = 256

local GXB_BENCH_LOG_PREFIX = "GXB_BENCH "
local GXB_BENCH_MAX_LOG_BYTES = 512

-- gxbBenchReport writes one harness line through the client's own error-log
-- upload (client_log_rows). print() only reaches logcat, so a refused push
-- stayed invisible on the server. The message carries ids and reasons only:
-- never the bearer token or a prepared input.
local function gxbBenchReport(message)
	if type(message) ~= "string" or message == "" then
		return
	end
	if #message > GXB_BENCH_MAX_LOG_BYTES then
		message = string.sub(message, 1, GXB_BENCH_MAX_LOG_BYTES)
	end
	local database = xyd ~= nil and xyd.db or nil
	local errorLog = database ~= nil and database.errorLog or nil
	if type(errorLog) ~= "table" or type(errorLog.add) ~= "function" then
		return
	end
	pcall(errorLog.add, errorLog, GXB_BENCH_LOG_PREFIX .. message)
end

local function gxbBenchValidJob(job, benchID)
	if type(job) ~= "table" then
		return false
	end
	local index = tonumber(job.job_index)
	if index == nil or index < 0 or index >= GXB_BENCH_MAX_JOBS or index % 1 ~= 0 or job.bench_id ~= benchID then
		return false
	end
	return type(job.attempt_id) == "string" and job.attempt_id ~= "" and
		type(job.stream) == "table" and type(job.prepared_input) == "table"
end

-- gxbBenchAccept hands one push batch to the battle overlay's delivery entry
-- point. An absent battle overlay refuses the push visibly instead of dropping
-- it.
local function gxbBenchAccept(backend, data)
	if type(data) ~= "table" or type(data.bench_id) ~= "string" or #data.bench_id ~= 32 or
		string.match(data.bench_id, "^[0-9a-f]+$") == nil or type(data.jobs) ~= "table" or #data.jobs == 0 then
		return false
	end
	for _, job in ipairs(data.jobs) do
		if not gxbBenchValidJob(job, data.bench_id) then
			return false
		end
	end
	local hook = type(xyd) == "table" and xyd.__gxbBattleDeliveryBench or nil
	if type(hook) ~= "function" then
		gxbBenchReport("push refused bench=" .. data.bench_id .. " error=client_battle_overlay_absent")
		return false
	end
	local called, accepted = pcall(hook, backend, data)
	if not called or accepted ~= true then
		gxbBenchReport("push failed bench=" .. data.bench_id .. " error=" .. tostring(accepted))
		return false
	end
	return true
end

local gxbBenchStockOnSocketMessage = var_0_1.onSocketMessage_

function var_0_1.onSocketMessage_(self, socket, mid, data)
	if mid == GXB_BENCH_PUSH_MID then
		local benchID = type(data) == "table" and type(data.bench_id) == "string" and data.bench_id or "?"
		local accepted, handled = pcall(gxbBenchAccept, self, data)
		if not accepted then
			gxbBenchReport("push failed bench=" .. benchID .. " error=" .. tostring(handled))
		elseif handled ~= true then
			gxbBenchReport("push refused bench=" .. benchID)
		end
		return
	end
	return gxbBenchStockOnSocketMessage(self, socket, mid, data)
end
end
