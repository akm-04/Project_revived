-- The block scope keeps this overlay's locals out of Backend.lua's main chunk,
-- which LuaJIT caps at 200 active locals (OTA 1.631.108 build failed without it).
do
-- CLIENT_BATTLE_ROUTE_V3 L2 phase-timing harness (owner request 2026-12-01).
-- A MID 9902 push carries ruling-7 battle jobs; each runs through the shipped
-- device facade, one at a time on the scheduler, and answers MID 9903 with the
-- timings and the canonical report hash. The report itself never leaves the
-- phone. Nothing here touches the stock battle flow: any other MID goes to the
-- stock onSocketMessage_ untouched.

local GXB_BENCH_PUSH_MID = 9902
local GXB_BENCH_UPLOAD_MID = 9903
local GXB_BENCH_MAX_JOBS = 256
local GXB_BENCH_UPLOAD_RETRIES = 1
-- Full-report evidence chunks (CLIENT_BATTLE_DETERMINISTIC_MATH_V1 rule 5).
-- The size matches the server's BenchReportChunkBytes.
local GXB_BENCH_REPORT_CHUNK = 32768
local GXB_BENCH_MAX_ENGINE_MS = 600000
local GXB_BENCH_MAX_COUNT = 2147483647
-- jit.version and jit.arch are short labels; the bound matches the server's.
local GXB_BENCH_MAX_RUNTIME_LABEL = 64

local gxbBenchDeclineReasons = {
	TIMEOUT = true,
	MEMORY = true,
	SELF_TEST = true,
	LOAD_ERROR = true,
	RUNTIME_ERROR = true,
	STREAM_ARGUMENT = true,
}

-- Report diagnostic (T0078): one digest per report chunk plus a self-test of
-- the same overlay SHA-256, so the server can locate a report divergence to a
-- chunk without the report leaving the phone. 512 bytes keeps a normal
-- ~25 KiB report to ~50 digests, far inside the 1 MiB upload bound.
local GXB_BENCH_PROBE_CHUNK = 512
local GXB_BENCH_PROBE_SELF_TEST_VECTOR = string.rep("a", 1000)

local GXB_BENCH_LOG_PREFIX = "GXB_BENCH "
local GXB_BENCH_MAX_LOG_BYTES = 512

-- gxbBenchReport writes one harness line through the client's own error-log
-- upload (client_log_rows). print() only reaches logcat, so a refused push, a
-- declined job or a failed upload stayed invisible on the server. The message
-- carries ids and reasons only: never the bearer token or a prepared input.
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

local gxbBenchRun = nil
local gxbBenchHandle = nil

local function gxbBenchCeil(value)
	if value < 0 then
		return 0
	end
	if value > GXB_BENCH_MAX_COUNT then
		return GXB_BENCH_MAX_COUNT
	end
	return math.floor(value)
end

local function gxbBenchClockSeconds()
	local loaded, socketModule = pcall(require, "socket")
	if loaded and type(socketModule) == "table" and type(socketModule.gettime) == "function" then
		return socketModule.gettime()
	end
	return os.clock()
end

local function gxbBenchMemoryKB()
	local counted, kilobytes = pcall(collectgarbage, "count")
	if not counted or type(kilobytes) ~= "number" then
		return 0
	end
	return math.floor(kilobytes)
end

-- Pure Lua 5.1 SHA-256: the client ships no digest library and the phone must
-- hash the exact canonical report string the engine produced. Byte AND/XOR
-- tables are built on first use so module load stays cheap.
local gxbBenchXorByte, gxbBenchAndByte = nil, nil

local function gxbBenchBuildBitTables()
	gxbBenchXorByte, gxbBenchAndByte = {}, {}
	local function bitwise(a, b, operation)
		local result, place = 0, 1
		for _ = 1, 8 do
			local left, right = a % 2, b % 2
			if operation(left, right) then
				result = result + place
			end
			a, b, place = math.floor(a / 2), math.floor(b / 2), place * 2
		end
		return result
	end
	local function both(left, right)
		return left == 1 and right == 1
	end
	local function either(left, right)
		return left ~= right
	end
	for a = 0, 255 do
		local xorRow, andRow = {}, {}
		for b = 0, 255 do
			xorRow[b] = bitwise(a, b, either)
			andRow[b] = bitwise(a, b, both)
		end
		gxbBenchXorByte[a], gxbBenchAndByte[a] = xorRow, andRow
	end
end

local function gxbBenchByteAt(word, shift)
	return math.floor(word / 2 ^ shift) % 256
end

local function gxbBenchXor(left, right)
	local a, b = left % 4294967296, right % 4294967296
	return gxbBenchXorByte[gxbBenchByteAt(a, 24)][gxbBenchByteAt(b, 24)] * 16777216 +
		gxbBenchXorByte[gxbBenchByteAt(a, 16)][gxbBenchByteAt(b, 16)] * 65536 +
		gxbBenchXorByte[gxbBenchByteAt(a, 8)][gxbBenchByteAt(b, 8)] * 256 +
		gxbBenchXorByte[a % 256][b % 256]
end

local function gxbBenchAnd(left, right)
	local a, b = left % 4294967296, right % 4294967296
	return gxbBenchAndByte[gxbBenchByteAt(a, 24)][gxbBenchByteAt(b, 24)] * 16777216 +
		gxbBenchAndByte[gxbBenchByteAt(a, 16)][gxbBenchByteAt(b, 16)] * 65536 +
		gxbBenchAndByte[gxbBenchByteAt(a, 8)][gxbBenchByteAt(b, 8)] * 256 +
		gxbBenchAndByte[a % 256][b % 256]
end

local function gxbBenchXor3(first, second, third)
	return gxbBenchXor(gxbBenchXor(first, second), third)
end

local function gxbBenchNot(value)
	return 4294967295 - value % 4294967296
end

local function gxbBenchAdd(...)
	local total, count = 0, select("#", ...)
	for index = 1, count do
		total = total + select(index, ...)
	end
	return total % 4294967296
end

local function gxbBenchShr(value, places)
	return math.floor(value / 2 ^ places)
end

local function gxbBenchRotr(value, places)
	local low = value % 2 ^ places
	return math.floor(value / 2 ^ places) + low * 2 ^ (32 - places)
end

local gxbBenchConstants = {
	0x428a2f98, 0x71374491, 0xb5c0fbcf, 0xe9b5dba5, 0x3956c25b, 0x59f111f1, 0x923f82a4, 0xab1c5ed5,
	0xd807aa98, 0x12835b01, 0x243185be, 0x550c7dc3, 0x72be5d74, 0x80deb1fe, 0x9bdc06a7, 0xc19bf174,
	0xe49b69c1, 0xefbe4786, 0x0fc19dc6, 0x240ca1cc, 0x2de92c6f, 0x4a7484aa, 0x5cb0a9dc, 0x76f988da,
	0x983e5152, 0xa831c66d, 0xb00327c8, 0xbf597fc7, 0xc6e00bf3, 0xd5a79147, 0x06ca6351, 0x14292967,
	0x27b70a85, 0x2e1b2138, 0x4d2c6dfc, 0x53380d13, 0x650a7354, 0x766a0abb, 0x81c2c92e, 0x92722c85,
	0xa2bfe8a1, 0xa81a664b, 0xc24b8b70, 0xc76c51a3, 0xd192e819, 0xd6990624, 0xf40e3585, 0x106aa070,
	0x19a4c116, 0x1e376c08, 0x2748774c, 0x34b0bcb5, 0x391c0cb3, 0x4ed8aa4a, 0x5b9cca4f, 0x682e6ff3,
	0x748f82ee, 0x78a5636f, 0x84c87814, 0x8cc70208, 0x90befffa, 0xa4506ceb, 0xbef9a3f7, 0xc67178f2,
}

local gxbBenchHexDigits = "0123456789abcdef"

local function gxbBenchHexWord(word)
	local out = {}
	for index = 4, 1, -1 do
		local byte = math.floor(word / 2 ^ ((index - 1) * 8)) % 256
		out[5 - index] = string.sub(gxbBenchHexDigits, math.floor(byte / 16) + 1, math.floor(byte / 16) + 1) ..
			string.sub(gxbBenchHexDigits, byte % 16 + 1, byte % 16 + 1)
	end
	return table.concat(out)
end

local function gxbBenchPackLength(bits)
	local high = math.floor(bits / 4294967296)
	local low = bits % 4294967296
	local bytes = {}
	for index = 1, 4 do
		bytes[index] = math.floor(high / 2 ^ ((4 - index) * 8)) % 256
		bytes[index + 4] = math.floor(low / 2 ^ ((4 - index) * 8)) % 256
	end
	return string.char(bytes[1], bytes[2], bytes[3], bytes[4], bytes[5], bytes[6], bytes[7], bytes[8])
end

local function gxbBenchSha256(message)
	if gxbBenchXorByte == nil then
		gxbBenchBuildBitTables()
	end
	local length = #message * 8
	-- Negative modulo is not portable across Lua hosts, so the zero count is
	-- computed with an explicit wrap instead of (55 - #message) % 64.
	local zeros = 55 - #message % 64
	if zeros < 0 then
		zeros = zeros + 64
	end
	local padded = message .. "\128" .. string.rep("\0", zeros) .. gxbBenchPackLength(length)
	local h0, h1, h2, h3 = 0x6a09e667, 0xbb67ae85, 0x3c6ef372, 0xa54ff53a
	local h4, h5, h6, h7 = 0x510e527f, 0x9b05688c, 0x1f83d9ab, 0x5be0cd19
	for chunkStart = 1, #padded, 64 do
		local schedule = {}
		for index = 1, 16 do
			local a, b, c, d = string.byte(padded, chunkStart + (index - 1) * 4, chunkStart + (index - 1) * 4 + 3)
			schedule[index] = ((a * 256 + b) * 256 + c) * 256 + d
		end
		for index = 17, 64 do
			local previous, recent = schedule[index - 15], schedule[index - 2]
			local s0 = gxbBenchXor3(gxbBenchRotr(previous, 7), gxbBenchRotr(previous, 18), gxbBenchShr(previous, 3))
			local s1 = gxbBenchXor3(gxbBenchRotr(recent, 17), gxbBenchRotr(recent, 19), gxbBenchShr(recent, 10))
			schedule[index] = gxbBenchAdd(schedule[index - 16], s0, schedule[index - 7], s1)
		end
		local a, b, c, d, e, f, g, h = h0, h1, h2, h3, h4, h5, h6, h7
		for index = 1, 64 do
			local s1 = gxbBenchXor3(gxbBenchRotr(e, 6), gxbBenchRotr(e, 11), gxbBenchRotr(e, 25))
			local choose = gxbBenchXor(gxbBenchAnd(e, f), gxbBenchAnd(gxbBenchNot(e), g))
			local temp1 = gxbBenchAdd(h, s1, choose, gxbBenchConstants[index], schedule[index])
			local s0 = gxbBenchXor3(gxbBenchRotr(a, 2), gxbBenchRotr(a, 13), gxbBenchRotr(a, 22))
			local majority = gxbBenchXor3(gxbBenchAnd(a, b), gxbBenchAnd(a, c), gxbBenchAnd(b, c))
			local temp2 = gxbBenchAdd(s0, majority)
			h, g, f, e, d, c, b, a = g, f, e, gxbBenchAdd(d, temp1), c, b, a, gxbBenchAdd(temp1, temp2)
		end
		h0, h1, h2, h3 = gxbBenchAdd(h0, a), gxbBenchAdd(h1, b), gxbBenchAdd(h2, c), gxbBenchAdd(h3, d)
		h4, h5, h6, h7 = gxbBenchAdd(h4, e), gxbBenchAdd(h5, f), gxbBenchAdd(h6, g), gxbBenchAdd(h7, h)
	end
	return gxbBenchHexWord(h0) .. gxbBenchHexWord(h1) .. gxbBenchHexWord(h2) .. gxbBenchHexWord(h3) ..
		gxbBenchHexWord(h4) .. gxbBenchHexWord(h5) .. gxbBenchHexWord(h6) .. gxbBenchHexWord(h7)
end

local gxbBenchProbeSelfTest

local function gxbBenchReportProbe(report)
	local chunks = {}
	for start = 1, #report, GXB_BENCH_PROBE_CHUNK do
		chunks[#chunks + 1] = gxbBenchSha256(string.sub(report, start, start + GXB_BENCH_PROBE_CHUNK - 1))
	end
	if gxbBenchProbeSelfTest == nil then
		gxbBenchProbeSelfTest = gxbBenchSha256(GXB_BENCH_PROBE_SELF_TEST_VECTOR)
	end
	return {
		bytes = #report,
		chunk = GXB_BENCH_PROBE_CHUNK,
		chunks = chunks,
		self_test = gxbBenchProbeSelfTest,
	}
end

local function gxbBenchPrefix()
	local jitTable = rawget(_G, "jit")
	if type(jitTable) == "table" and type(jitTable.arch) == "string" then
		local architecture = jitTable.arch
		if architecture == "x64" or architecture == "arm64" or architecture == "mips64" or architecture == "ppc64" then
			return "src_64"
		end
		return "src_32"
	end
	if type(package) == "table" and type(package.path) == "string" and string.find(package.path, "src_64", 1, true) then
		return "src_64"
	end
	return "src_32"
end

-- gxbBenchExecutionJIT labels the state a job's slices actually ran under. The
-- runner turns JIT off inside every slice for timeout-hook safety and answers
-- that state itself; a facade that declined before any slice ran knows none.
-- The host state after the run is restored and says nothing about the job.
local function gxbBenchExecutionJIT(produced)
	if type(produced) ~= "table" then
		return "unknown"
	end
	local reported = produced.jit
	if reported == "on" or reported == "off" or reported == "unknown" then
		return reported
	end
	return "unknown"
end

-- gxbBenchClockSource names the clock gxbBenchClockSeconds and the device
-- facade use, so engine_ms and wall_ms are never read as the wrong clock.
local function gxbBenchClockSource()
	local loaded, socketModule = pcall(require, "socket")
	if loaded and type(socketModule) == "table" and type(socketModule.gettime) == "function" then
		return "socket.gettime"
	end
	return "os.clock"
end

-- gxbBenchJitLabel reads one optional string field of the jit table. An absent
-- jit table, a non-string field or a value over the bound answers "" so the
-- upload stays valid on a runtime that exposes no jit.
local function gxbBenchJitLabel(name)
	local jitTable = rawget(_G, "jit")
	if type(jitTable) ~= "table" then
		return ""
	end
	local value = jitTable[name]
	if type(value) ~= "string" then
		return ""
	end
	if #value > GXB_BENCH_MAX_RUNTIME_LABEL then
		return string.sub(value, 1, GXB_BENCH_MAX_RUNTIME_LABEL)
	end
	return value
end

local function gxbBenchDeviceName()
	if cc ~= nil and cc.Device ~= nil then
		local parts = {}
		for _, name in ipairs({ "getDeviceName", "getSystemVersion" }) do
			local probe = cc.Device[name]
			if type(probe) == "function" then
				local called, value = pcall(probe, cc.Device)
				if called and type(value) == "string" and value ~= "" then
					parts[#parts + 1] = value
				end
			end
		end
		if #parts > 0 then
			return table.concat(parts, " ")
		end
	end
	if cc ~= nil and cc.Application ~= nil and type(cc.Application.getInstance) == "function" then
		local called, platform = pcall(function()
			return cc.Application:getInstance():getTargetPlatform()
		end)
		if called and type(platform) == "number" then
			return "platform:" .. tostring(platform)
		end
	end
	return ""
end

local function gxbBenchValidInteger(value, minimum, maximum)
	local number = tonumber(value)
	if number == nil or number < minimum or number > maximum or number % 1 ~= 0 then
		return nil
	end
	return number
end

-- gxbBenchExecute runs one job through the device facade and shapes the result
-- the 9903 body needs; it never throws into the game.
local function gxbBenchExecute(job)
	local loaded, device = pcall(require, "app.gxb.battle_device")
	if not loaded or type(device) ~= "table" or type(device.run) ~= "function" then
		return { result = "DECLINED", decline_reason = "LOAD_ERROR", jit = "unknown" }, 0, 0, 0, 0
	end
	local before = gxbBenchMemoryKB()
	local started = gxbBenchClockSeconds()
	local called, produced = pcall(device.run, job)
	local wallMS = gxbBenchCeil((gxbBenchClockSeconds() - started) * 1000)
	local after = gxbBenchMemoryKB()
	local executedJIT = gxbBenchExecutionJIT(produced)
	if not called or type(produced) ~= "table" then
		return { result = "DECLINED", decline_reason = "RUNTIME_ERROR", jit = executedJIT }, wallMS, before, after, 0
	end
	local engineMS = gxbBenchValidInteger(produced.engine_ms, 0, GXB_BENCH_MAX_ENGINE_MS)
	if engineMS == nil then
		engineMS = wallMS
	end
	if engineMS > GXB_BENCH_MAX_ENGINE_MS then
		engineMS = GXB_BENCH_MAX_ENGINE_MS
	end
	if produced.result == "DECLINED" then
		local reason = produced.decline_reason
		if type(reason) ~= "string" or not gxbBenchDeclineReasons[reason] then
			reason = "RUNTIME_ERROR"
		end
		return { result = "DECLINED", decline_reason = reason, jit = executedJIT }, wallMS, before, after, engineMS
	end
	if produced.result ~= "UPLOADED" then
		return { result = "DECLINED", decline_reason = "RUNTIME_ERROR", jit = executedJIT }, wallMS, before, after, engineMS
	end
	local outcome = produced.outcome
	local star = type(outcome) == "table" and gxbBenchValidInteger(outcome.star, 0, 3) or nil
	local frames = type(outcome) == "table" and gxbBenchValidInteger(outcome.frames, 0, GXB_BENCH_MAX_COUNT) or nil
	if star == nil or frames == nil or type(outcome.timed_out) ~= "boolean" or type(outcome.report_error) ~= "boolean" then
		return { result = "DECLINED", decline_reason = "RUNTIME_ERROR", jit = executedJIT }, wallMS, before, after, engineMS
	end
	local draws = gxbBenchValidInteger(produced.draws, 0, GXB_BENCH_MAX_COUNT)
	local reseeds = gxbBenchValidInteger(produced.reseeds, 0, GXB_BENCH_MAX_COUNT)
	if draws == nil or reseeds == nil or type(produced.report) ~= "string" or #produced.report == 0 then
		return { result = "DECLINED", decline_reason = "RUNTIME_ERROR" }, wallMS, before, after, engineMS
	end
	return {
		result = "UPLOADED",
		jit = executedJIT,
		-- Kept in the run until the bench ends so a mismatch can upload it; it
		-- never travels in the normal 9903 body.
		report = produced.report,
		outcome = {
			star = star,
			timed_out = outcome.timed_out,
			frames = frames,
			report_error = outcome.report_error,
		},
		report_sha256 = gxbBenchSha256(produced.report),
		report_probe = gxbBenchReportProbe(produced.report),
		draws = draws,
		reseeds = reseeds,
	}, wallMS, before, after, engineMS
end

local gxbBenchStep

local function gxbBenchScheduleNext()
	if gxbBenchRun == nil then
		return
	end
	-- A stale handle (an upload that reported success and then threw) must not
	-- run the next job twice.
	if gxbBenchHandle ~= nil and type(var_0_0.unscheduleGlobal) == "function" then
		pcall(var_0_0.unscheduleGlobal, gxbBenchHandle)
	end
	gxbBenchHandle = var_0_0.performWithDelayGlobal(gxbBenchStep, 0)
end

local function gxbBenchUploadBody(run, job, result, wallMS, before, after, engineMS)
	local body = {
		bench_id = run.bench_id,
		job_index = job.job_index,
		result = result.result,
		engine_ms = engineMS,
		wall_ms = wallMS,
		frames = result.result == "UPLOADED" and result.outcome.frames or 0,
		memory_kb_before = before,
		memory_kb_after = after,
		clock_source = gxbBenchClockSource(),
		jit = result.jit or "unknown",
		jit_version = gxbBenchJitLabel("version"),
		arch = gxbBenchJitLabel("arch"),
		prefix = gxbBenchPrefix(),
		device = gxbBenchDeviceName(),
	}
	if result.result == "UPLOADED" then
		body.outcome = result.outcome
		body.report_sha256 = result.report_sha256
		body.report_probe = result.report_probe
		body.draws = result.draws
		body.reseeds = result.reseeds
	else
		body.decline_reason = result.decline_reason
	end
	return body
end

-- gxbBenchReportRequested reads the 9903 reply's report_requested list and
-- reports whether this job's full report is wanted.
local function gxbBenchReportRequested(response, jobIndex)
	if type(response) ~= "table" or type(response.report_requested) ~= "table" then
		return false
	end
	for _, requested in ipairs(response.report_requested) do
		if requested == jobIndex then
			return true
		end
	end
	return false
end

-- gxbBenchUploadEvidence uploads the job's retained full report in fixed
-- chunks after the server named it as a mismatch. A failure is reported and the
-- bench continues: the evidence is diagnostic, never a reason to stall the run.
local function gxbBenchUploadEvidence(run, job, onDone)
	local stored = run.reports[job.job_index]
	local report = type(stored) == "table" and stored.report or nil
	if type(report) ~= "string" or #report == 0 then
		onDone()
		return
	end
	local chunks = math.ceil(#report / GXB_BENCH_REPORT_CHUNK)
	local index = 0
	local function sendChunk()
		if gxbBenchRun ~= run or run.stopped then
			return
		end
		local start = index * GXB_BENCH_REPORT_CHUNK + 1
		local body = {
			bench_id = run.bench_id,
			job_index = job.job_index,
			result = "REPORT",
			report_bytes = #report,
			report_chunk_index = index,
			report_chunk_count = chunks,
			report_data = string.sub(report, start, start + GXB_BENCH_REPORT_CHUNK - 1),
			report_sha256 = stored.report_sha256,
		}
		run.backend:webRequest_(GXB_BENCH_UPLOAD_MID, body, function(errorCode)
			if gxbBenchRun ~= run or run.stopped then
				return
			end
			if errorCode ~= xyd.error.OK then
				gxbBenchReport("evidence upload failed bench=" .. run.bench_id .. " job=" .. tostring(job.job_index) ..
					" chunk=" .. tostring(index))
				onDone()
				return
			end
			index = index + 1
			if index >= chunks then
				onDone()
				return
			end
			sendChunk()
		end, nil, true, false)
	end
	sendChunk()
end

local function gxbBenchUpload(run, job, result, wallMS, before, after, engineMS)
	local attempts = 0
	local body = gxbBenchUploadBody(run, job, result, wallMS, before, after, engineMS)
	local function send()
		if gxbBenchRun ~= run or run.stopped then
			return
		end
		run.backend:webRequest_(GXB_BENCH_UPLOAD_MID, body, function(errorCode, response)
			if gxbBenchRun ~= run or run.stopped then
				return
			end
			if errorCode == xyd.error.OK then
				if gxbBenchReportRequested(response, job.job_index) then
					gxbBenchUploadEvidence(run, job, function()
						run.reports[job.job_index] = nil
						gxbBenchScheduleNext()
					end)
					return
				end
				-- a matching job's report is never requested; holding 256 of them costs ~50 MB on the phone
				run.reports[job.job_index] = nil
				gxbBenchScheduleNext()
				return
			end
			if response ~= nil then
				local code = type(response) == "table" and response.error_code or nil
				gxbBenchReport("upload refused bench=" .. run.bench_id .. " job=" .. tostring(job.job_index) ..
					" error=" .. tostring(code or "unknown"))
				gxbBenchScheduleNext()
				return
			end
			if attempts < GXB_BENCH_UPLOAD_RETRIES then
				attempts = attempts + 1
				send()
				return
			end
			gxbBenchReport("upload failed bench=" .. run.bench_id .. " job=" .. tostring(job.job_index) ..
				" attempts=" .. tostring(attempts + 1))
			gxbBenchScheduleNext()
		end, nil, true, false)
	end
	send()
end

gxbBenchStep = function()
	gxbBenchHandle = nil
	local run = gxbBenchRun
	if run == nil or run.stopped then
		return
	end
	local job = table.remove(run.queue, 1)
	if job == nil then
		gxbBenchRun = nil
		return
	end
	-- One job can never stall the run: a throw (the facade, the report hash, the
	-- upload body) is reported and the next queued job still runs.
	local completed, failure = pcall(function()
		local result, wallMS, before, after, engineMS = gxbBenchExecute(job)
		if result.report ~= nil then
			run.reports[job.job_index] = result
		end
		if result.result == "DECLINED" then
			gxbBenchReport("job declined bench=" .. run.bench_id .. " job=" .. tostring(job.job_index) ..
				" reason=" .. tostring(result.decline_reason))
		end
		gxbBenchUpload(run, job, result, wallMS, before, after, engineMS)
	end)
	if not completed then
		gxbBenchReport("job failed bench=" .. run.bench_id .. " job=" .. tostring(job.job_index) ..
			" error=" .. tostring(failure))
		gxbBenchScheduleNext()
	end
end

-- gxbBenchStop abandons the current run: a logout, a background switch or a
-- new bench replaces it, and no stale job result is uploaded for it.
local function gxbBenchStop()
	local run = gxbBenchRun
	gxbBenchRun = nil
	if run ~= nil then
		run.stopped = true
		run.queue = {}
		run.reports = {}
	end
	if gxbBenchHandle ~= nil and var_0_0 ~= nil and type(var_0_0.unscheduleGlobal) == "function" then
		pcall(var_0_0.unscheduleGlobal, gxbBenchHandle)
	end
	gxbBenchHandle = nil
end

local function gxbBenchValidJob(job, benchID)
	if type(job) ~= "table" then
		return nil
	end
	local index = gxbBenchValidInteger(job.job_index, 0, GXB_BENCH_MAX_JOBS - 1)
	if index == nil or job.bench_id ~= benchID then
		return nil
	end
	if type(job.attempt_id) ~= "string" or job.attempt_id == "" or type(job.stream) ~= "table" or type(job.prepared_input) ~= "table" then
		return nil
	end
	return index
end

-- gxbBenchAccept queues one push batch. A batch for the same run appends; a
-- different run replaces the current one.
local function gxbBenchAccept(backend, data)
	if type(data) ~= "table" or type(data.bench_id) ~= "string" or type(data.jobs) ~= "table" then
		return false
	end
	local benchID = data.bench_id
	if #benchID ~= 32 or string.match(benchID, "^[0-9a-f]+$") == nil then
		return false
	end
	-- T0137 delivery-throughput bench: the jobs are real MID 9901 jobs run and
	-- delivered by the backend_client_battle overlay's runner and outbox, not by
	-- this timing bench's device facade or MID 9903 wire.
	if data.kind == "delivery" then
		local hook = type(xyd) == "table" and xyd.__gxbBattleDeliveryBench or nil
		if type(hook) ~= "function" then
			gxbBenchReport("delivery push refused bench=" .. benchID .. " error=client_battle_overlay_absent")
			return false
		end
		local called, accepted = pcall(hook, backend, data)
		if not called or accepted ~= true then
			gxbBenchReport("delivery push failed bench=" .. benchID .. " error=" .. tostring(accepted))
			return false
		end
		return true
	end
	local run = gxbBenchRun
	if run == nil or run.bench_id ~= benchID then
		gxbBenchStop()
		run = { bench_id = benchID, backend = backend, queue = {}, seen = {}, reports = {}, stopped = false }
		gxbBenchRun = run
	end
	for _, job in ipairs(data.jobs) do
		local index = gxbBenchValidJob(job, benchID)
		if index ~= nil and not run.seen[index] then
			run.seen[index] = true
			job.jit = data.jit
			run.queue[#run.queue + 1] = job
		end
	end
	if gxbBenchHandle == nil then
		gxbBenchScheduleNext()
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

local gxbBenchStockWebRequest = var_0_1.webRequest_

function var_0_1.webRequest_(self, mid, params, callback, userdata, skipRetryPromptOnFailure, showLoading)
	if xyd ~= nil and xyd.mid ~= nil and mid == xyd.mid.RETRIEVE_TOKEN then
		gxbBenchStop()
	end
	return gxbBenchStockWebRequest(self, mid, params, callback, userdata, skipRetryPromptOnFailure, showLoading)
end

local function gxbBenchRegisterBackgroundListener()
	if type(cc) ~= "table" or cc.mvc == nil or cc.mvc.AppBase == nil then
		return
	end
	if xyd == nil or xyd.EventDispatcher == nil then
		return
	end
	pcall(function()
		xyd.EventDispatcher.get():addEventListener(cc.mvc.AppBase.APP_ENTER_BACKGROUND_EVENT, function()
			gxbBenchStop()
		end)
	end)
end

gxbBenchRegisterBackgroundListener()
end
