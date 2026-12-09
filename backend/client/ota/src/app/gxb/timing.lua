-- T0080 harness timing (owner request 2026-12-01): bounded
-- "GXB_TIMING <event> <ms>" lines through the client's own error-log upload
-- (client_log_rows), the same route the bench overlay's "GXB_BENCH" lines take.
-- It measures only: no request, window or battle behaviour changes, and it
-- stops after a fixed number of lines so one session stays bounded.
local timingModule = {}

local prefix = "GXB_TIMING "
local maximumLineBytes = 160
local maximumMs = 2147483647
local defaultMaxLines = 400

local function defaultNowMilliseconds()
	local loaded, socketModule = pcall(require, "socket")
	if loaded and type(socketModule) == "table" and type(socketModule.gettime) == "function" then
		return socketModule.gettime() * 1000
	end
	return os.clock() * 1000
end

local function defaultSink(line)
	local database = xyd ~= nil and xyd.db or nil
	local errorLog = database ~= nil and database.errorLog or nil
	if type(errorLog) ~= "table" or type(errorLog.add) ~= "function" then
		return
	end
	pcall(errorLog.add, errorLog, line)
end

local methods = {}
methods.__index = methods

function timingModule.new(options)
	options = options or {}
	return setmetatable({
		now = options.now or defaultNowMilliseconds,
		sink = options.sink or defaultSink,
		maxLines = options.maxLines or defaultMaxLines,
		lines = 0,
	}, methods)
end

function methods:start()
	return self.now()
end

function methods:finish(startedAt)
	return self.now() - startedAt
end

function methods:emit(event, milliseconds)
	if type(event) ~= "string" or event == "" then
		return
	end
	if self.lines >= self.maxLines then
		if self.lines == self.maxLines then
			self.lines = self.lines + 1
			self.sink(prefix .. "capped " .. tostring(self.maxLines))
		end
		return
	end
	local elapsed = tonumber(milliseconds) or 0
	if elapsed ~= elapsed or elapsed < 0 then
		elapsed = 0
	end
	if elapsed > maximumMs then
		elapsed = maximumMs
	end
	local line = prefix .. event .. " " .. string.format("%d", math.floor(elapsed + 0.5))
	if #line > maximumLineBytes then
		line = string.sub(line, 1, maximumLineBytes)
	end
	self.lines = self.lines + 1
	self.sink(line)
end

timingModule.prefix = prefix
timingModule.defaultMaxLines = defaultMaxLines

return timingModule
