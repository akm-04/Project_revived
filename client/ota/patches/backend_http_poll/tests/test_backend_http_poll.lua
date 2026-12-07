-- SIMULATED host test: loads stock Backend.lua with the HTTP polling overlay and
-- drives its room entry, login, heartbeat, messages, ack/resend and close
-- callbacks. One transport must serve every stock socket through one held poll.

local STOCK_PATH = assert(os.getenv("GXB_STOCK_BACKEND"), "GXB_STOCK_BACKEND required")
local OVERLAY_PATH = assert(os.getenv("GXB_HTTP_POLL_OVERLAY"), "GXB_HTTP_POLL_OVERLAY required")

local assertions = 0
local function ok(condition, message)
	if not condition then
		error("FAIL: " .. message, 2)
	end
	assertions = assertions + 1
	print("PASS " .. message)
end

local function readFile(path)
	local handle = assert(io.open(path, "rb"))
	local text = handle:read("*a")
	handle:close()
	if string.sub(text, 1, 3) == string.char(239, 187, 191) then
		text = string.sub(text, 4)
	end
	return text
end

local function newScheduler()
	local scheduler = { now = 0, nextId = 1, tasks = {} }
	local function add(delay, callback, repeating)
		local id = scheduler.nextId
		scheduler.nextId = id + 1
		scheduler.tasks[id] = { at = scheduler.now + delay, every = repeating and delay or nil, callback = callback, id = id }
		return id
	end
	function scheduler.performWithDelayGlobal(callback, delay)
		return add(delay, callback, false)
	end
	function scheduler.scheduleGlobal(callback, interval)
		return add(interval, callback, true)
	end
	function scheduler.unscheduleGlobal(id)
		scheduler.tasks[id] = nil
	end
	function scheduler.advance(seconds)
		local target = scheduler.now + seconds
		while true do
			local chosen = nil
			for id, task in pairs(scheduler.tasks) do
				if task.at <= target and (chosen == nil or task.at < chosen.at or (task.at == chosen.at and id < chosen.id)) then
					chosen = { id = id, at = task.at }
				end
			end
			if chosen == nil then
				break
			end
			local task = scheduler.tasks[chosen.id]
			scheduler.now = task.at
			if task.every ~= nil then
				task.at = task.at + task.every
			else
				scheduler.tasks[chosen.id] = nil
			end
			task.callback()
		end
		scheduler.now = target
	end
function scheduler.fireRepeating(interval)
		for _, task in pairs(scheduler.tasks) do
			if task.every == interval then
				task.callback()
				return true
			end
		end
	return false
end
function scheduler.taskCount()
	local count = 0
	for _ in pairs(scheduler.tasks) do
		count = count + 1
	end
	return count
end
return scheduler
end

local scheduler = newScheduler()
import = function()
	return scheduler
end

class = function(name)
	local created = { __cname = name }
	created.__index = created
	function created.new(...)
		local instance = setmetatable({}, created)
		if instance.ctor then
			instance:ctor(...)
		end
		return instance
	end
	return created
end

handler = function(target, callback)
	return function(...)
		return callback(target, ...)
	end
end

local calledEvents = {}
local eventDispatcher = {
	dispatchEvent = function(_, event)
		calledEvents[#calledEvents + 1] = event
	end,
}

local midValues = { LOAD_CHAT_ROOM_INFO = 192, TCP_LOGIN = 32771, CHAT_ROOM_ENTERED = 32779, SOCKET_HEARTBEAT = 32797,
	CHAT_MESSAGE = 32783, SEND_CHAT_MESSAGE = 32782, CHAT_FROM_PLAYER = 514, CHAT_FROM_FRIEND = 516 }
local nextMid = 90000
xyd = {
	tables = { translation = {}, misc = { webAPIURL = "http://fallback.example:1234/engine" } },
	mid = setmetatable(midValues, { __index = function(table, key)
		nextMid = nextMid + 1
		rawset(table, key, nextMid)
		return nextMid
	end }),
	event = setmetatable({}, { __index = function(table, key)
		local value = "EVENT:" .. tostring(key)
		rawset(table, key, value)
		return value
	end }),
	error = { OK = 0 },
	EventDispatcher = { get = function() return eventDispatcher end },
	serverUrl = "https://engine.example/s/0000-000000-abcd/engine",
	getVersionName = function() return "1.631.0" end,
	version = function() return "1.631.0" end,
	isChatRoomMessage = function(mid) return mid >= 32768 and mid < 36864 end,
	isGMOperation = function(mid) return mid >= 36864 and mid < 49152 end,
}
local loadingProxy = {
	addLoading = function() end,
	removeLoading = function() end,
	reset = function() end,
}
xyd.LoadingProxy = { get = function() return loadingProxy end }
xyd.ModelType = { TASK = "TASK" }
xyd.ModelManager = { get = function()
	return { loadModel = function()
		return { onTaskBackendEvent = function() end }
	end }
end }
local toastCalls = {}
xyd.tables.translation.translation = function(_, key)
	if key == "NET_WORK_ERROR_TEXT" then
		return "Network error!"
	end
	return key
end
local windowManager = {
	openWindow = function(_, windowName, parameters)
		toastCalls[#toastCalls + 1] = { name = windowName, parameters = parameters }
	end,
}
xyd.WindowManager = { get = function() return windowManager end }
local alertCalls = {}
xyd.CommonAlertType = { ONE_BTN = 1, TWO_BTN = 2 }
xyd.CommonAlertWindow = { open = function(alertType, message, callback)
	alertCalls[#alertCalls + 1] = { alertType = alertType, message = message, callback = callback }
end }
-- Globals, not locals: the cjson runner's VM loses main-chunk upvalue writes in this long chunk.
restartCalls = 0
exitProgramCalls = 0
restart_game = function()
	restartCalls = restartCalls + 1
end
xyd.exitProgram = function()
	exitProgramCalls = exitProgramCalls + 1
end
json = { encode = cjson.encode, decode = cjson.decode }
device = { platform = "android" }
string.urlencode = function(value)
	return value
end

local httpRequests = {}
local tcpCreated = {}
local function newRequest(callback, url, method)
	local request = { callback = callback, url = url, method = method, postValues = {}, retainCalls = 0, releaseCalls = 0, done = false }
	function request:retain()
		self.retainCalls = self.retainCalls + 1
	end
	function request:release()
		self.releaseCalls = self.releaseCalls + 1
	end
	function request:addPOSTValue(name, value)
		self.postValues[name] = value
	end
	function request:setTimeout(seconds)
		self.timeout = seconds
	end
	function request:setAcceptEncoding(encoding)
		self.acceptEncoding = encoding
	end
	function request:start()
		self.started = true
	end
	function request:cancel()
		self.cancelled = true
	end
	function request:getResponseStatusCode()
		return self.status
	end
	function request:getResponseString()
		return self.response
	end
	function request:complete(response, status)
		self.response = response
		self.status = status or 200
		self.done = true
		self.callback({ name = "completed", request = self })
	end
	function request:fail()
		self.done = true
		self.callback({ name = "failed", request = self })
	end
	httpRequests[#httpRequests + 1] = request
	return request
end
network = {
	createHTTPRequest = function(callback, url, method)
		return newRequest(callback, url, method)
	end,
}
cc = {
	Application = { getInstance = function() return { getTargetPlatform = function() return 0 end } end },
}
xyd.TCPSocket = { create = function(_, ...)
	local socket = { args = { ... } }
	tcpCreated[#tcpCreated + 1] = socket
	return socket
end }

local stock = readFile(STOCK_PATH)
local overlay = readFile(OVERLAY_PATH)

local function buildChunk(httpPollMode)
	local mode = httpPollMode and "true" or "false"
	local injected = string.gsub(overlay, "__GXB_HTTP_POLL__", mode)
	local prefix, suffix = string.match(stock, "^(.*)\nreturn var_0_1(.-)$")
	assert(prefix, "stock Backend.lua final return anchor missing")
	local source = prefix .. "\n" .. injected .. "\n\nreturn var_0_1" .. suffix
	local chunk, loadError = loadstring(source, "@patched-Backend.lua")
	assert(chunk, tostring(loadError))
	local result, module = pcall(chunk)
	assert(result, tostring(module))
	assert(type(module) == "table", "Backend module did not return its class")
	return module
end

local function trackRoomRequestCalls(BackendClass)
	local stockRequest = BackendClass.request
	function BackendClass.request(self, mid, parameters, callback, ...)
		if mid == xyd.mid.LOAD_CHAT_ROOM_INFO then
			self.roomRequestCalls = (self.roomRequestCalls or 0) + 1
		end
		return stockRequest(self, mid, parameters, callback, ...)
	end
end

local function findEvent(name)
	for _, event in ipairs(calledEvents) do
		if event.name == name then
			return event
		end
	end
	return nil
end

local function requestPayload(request)
	return cjson.decode(request.postValues.payload)
end

local function isPollRequest(request)
	return string.match(request.url, "/realtime/poll$") ~= nil
end

local function reply(sessionID, frames)
	return cjson.encode({ session_id = sessionID or "opaque-session", frames = frames or {} })
end

local function complete(request, frames)
	request:complete(reply("opaque-session", frames))
end

local function completeRoomDiscovery(request)
	assert(requestPayload(request).mid == xyd.mid.LOAD_CHAT_ROOM_INFO, "expected stock room discovery request")
	request:complete(cjson.encode({ host = "10.0.0.1", port = 18954, room_id = 7 }))
end

local function createdSessionCount()
	local count = 0
	for _, request in ipairs(httpRequests) do
		local payload = requestPayload(request)
		if isPollRequest(request) and payload.session_id == nil and payload.frames == nil and payload.hold ~= true then
			count = count + 1
		end
	end
	return count
end

local function outstandingPolls()
	local count = 0
	for _, request in ipairs(httpRequests) do
		local payload = requestPayload(request)
		if isPollRequest(request) and payload.hold == true and not request.done then
			count = count + 1
		end
	end
	return count
end

local function lastRequest()
	return httpRequests[#httpRequests]
end

local function pendingPoll()
	for index = #httpRequests, 1, -1 do
		local request = httpRequests[index]
		if isPollRequest(request) and requestPayload(request).hold == true and not request.done then
			return request
		end
	end
	return nil
end

local function totalHeldPolls()
	local count = 0
	for _, request in ipairs(httpRequests) do
		if isPollRequest(request) and requestPayload(request).hold == true then
			count = count + 1
		end
	end
	return count
end

local Backend = buildChunk(true)
trackRoomRequestCalls(Backend)
local backend = Backend.get()
backend.token_ = "session-token"
backend.region_ = 1
local enterCalls = 0
local stockEnterRoom = Backend.enterChatRoom
Backend.enterChatRoom = function(self, ...)
	enterCalls = enterCalls + 1
	return stockEnterRoom(self, ...)
end

backend:enterChatRoom(7)
ok(backend.roomRequestCalls == 1, "stock enterChatRoom used the real Backend:request path")
ok(#httpRequests == 1 and requestPayload(lastRequest()).mid == xyd.mid.LOAD_CHAT_ROOM_INFO,
	"stock room discovery issued its HTTP request")
completeRoomDiscovery(lastRequest())
ok(#httpRequests == 2, "room discovery opened one poll session request")
local createRequest = lastRequest()
local createPayload = requestPayload(createRequest)
ok(createRequest.url == "https://engine.example/realtime/poll", "poll URL derived from stock server origin")
ok(createRequest.method == "POST" and createRequest.started, "session request used a started POST")
ok(createRequest.timeout == 30, "session request uses the long-poll timeout")
ok(createPayload.hold == false and createPayload.session_id == nil and createPayload.frames == nil, "session request holds no poll and carries no frames")

complete(createRequest)
ok(#httpRequests == 4, "session creation sent the stock login and opened the held poll")
local loginRequest = httpRequests[#httpRequests - 1]
local loginPayload = requestPayload(loginRequest)
ok(loginPayload.session_id == "opaque-session" and loginPayload.client_sequence == 1, "login send reuses the session and starts the client sequence")
ok(loginPayload.frames[1].socket == "socket1", "login frame is tagged with its socket")
ok(loginPayload.frames[1].frame.mid == 32771, "TCP_LOGIN mid")
ok(loginPayload.frames[1].frame.data.token == "session-token" and loginPayload.frames[1].frame.data.region == 1 and loginPayload.frames[1].frame.data.room_id == 7,
	"TCP_LOGIN token/region/room_id")
ok(loginRequest.timeout == 10, "send request keeps the short request timeout")
local pollRequest = lastRequest()
local pollPayload = requestPayload(pollRequest)
ok(pollPayload.session_id == "opaque-session" and pollPayload.hold == true and pollPayload.ack == 0, "held poll carries the session and ack")
ok(pollRequest.timeout == 30, "held poll uses a timeout above the hold")
ok(outstandingPolls() == 1, "exactly one held poll is open")

complete(loginRequest)
complete(pollRequest, { { socket = "socket1", sequence = 1, frame = { mid = 32779, data = { room_id = 7 } } } })
ok(findEvent("EVENT:CHAT_SESSION_OPENED") ~= nil, "CHAT_ROOM_ENTERED dispatched CHAT_SESSION_OPENED")
local nextPoll = lastRequest()
ok(requestPayload(nextPoll).hold == true and requestPayload(nextPoll).ack == 1, "next poll acknowledges the delivered sequence")
ok(outstandingPolls() == 1, "the next held poll replaced the completed one")

backend:sendChatMessage("hello")
local chatRequest = lastRequest()
local chatPayload = requestPayload(chatRequest)
ok(chatPayload.hold == false and chatPayload.frames[1].frame.mid == 32782 and chatPayload.frames[1].frame.data.message == "hello",
	"stock chat message starts a short tagged send")
ok(chatPayload.client_sequence == 2, "chat send advanced the client sequence")
complete(chatRequest)

complete(nextPoll, {
	{ socket = "socket1", sequence = 2, frame = { mid = 32783, data = { message = "hello", gone = cjson.null } } },
	{ socket = "socket1", sequence = 3, frame = { mid = 514, data = { friend_id = 7 } } },
})
local chatEvent = findEvent("EVENT:CHAT_ROOM_MESSAGE")
ok(chatEvent ~= nil and chatEvent.params.message == "hello", "CHAT_MESSAGE reached the stock callback")
ok(chatEvent.params.gone == nil, "JSON null reached Lua as nil")
ok(findEvent("EVENT:PERSONAL_CHAT_MESSAGE") ~= nil, "push frame reached the stock callback in order")
ok(requestPayload(lastRequest()).ack == 3, "ack advanced across all delivered sequences")

ok(scheduler.fireRepeating(600), "stock heartbeat timer installed after room entry")
local heartbeatRequest = lastRequest()
ok(requestPayload(heartbeatRequest).frames[1].frame.mid == 32797 and next(requestPayload(heartbeatRequest).frames[1].frame.data) == nil,
	"SOCKET_HEARTBEAT payload preserved")
complete(heartbeatRequest)

backend:sendChatMessage("retry")
local retrySend = lastRequest()
local retryPayload = requestPayload(retrySend)
local retrySequence = retryPayload.client_sequence
ok(type(retrySequence) == "number" and retrySequence > 2, "retry candidate carries an advanced client sequence")
local requestsBeforeRetry = #httpRequests
retrySend:fail()
ok(#httpRequests == requestsBeforeRetry, "failed send did not issue a request immediately")
scheduler.advance(0.5)
local retriedSend = lastRequest()
ok(retriedSend ~= retrySend and requestPayload(retriedSend).client_sequence == retrySequence
	and requestPayload(retriedSend).frames[1].frame.data.message == "retry", "failed send retried with the same client sequence")
complete(retriedSend)

local function countClosed()
	local count = 0
	for _, event in ipairs(calledEvents) do
		if event.name == "EVENT:CHAT_SESSION_CLOSED" then
			count = count + 1
		end
	end
	return count
end
local reconnectBefore = enterCalls
for _ = 1, 10 do
	if countClosed() > 0 then
		break
	end
	local failedPoll = pendingPoll()
	assert(failedPoll ~= nil, "expected an outstanding held poll")
	failedPoll:fail()
	scheduler.advance(8)
end
ok(countClosed() > 0, "repeated poll failures ran the stock disconnect path")
ok(enterCalls > reconnectBefore, "stock reconnect re-entered the chat room after disconnect")

local reconnectDiscovery = lastRequest()
completeRoomDiscovery(reconnectDiscovery)
local reconnectCreate = lastRequest()
ok(requestPayload(reconnectCreate).session_id == nil and requestPayload(reconnectCreate).frames == nil, "reconnect created a fresh session")
complete(reconnectCreate)
local reconnectLogin = httpRequests[#httpRequests - 1]
local reconnectPoll = lastRequest()
ok(requestPayload(reconnectLogin).frames ~= nil and requestPayload(reconnectPoll).hold == true, "reconnect logged in through a fresh held poll")
complete(reconnectLogin)
complete(reconnectPoll)

local sessionsBeforeSockets = createdSessionCount()
backend:enterLeagueRoom(7)
ok(createdSessionCount() == sessionsBeforeSockets, "the league socket reused the existing client session")
completeRoomDiscovery(lastRequest())
local leagueLogin = lastRequest()
local leaguePayload = requestPayload(leagueLogin)
ok(leaguePayload.frames ~= nil and leaguePayload.frames[1].socket ~= "socket1", "league login is tagged with its own socket")
complete(leagueLogin)
local leaguePoll = pendingPoll()
ok(leaguePoll ~= nil and requestPayload(leaguePoll).hold == true, "league socket shares the one held poll")
local leagueSequence = 1
complete(leaguePoll, { { socket = leaguePayload.frames[1].socket, sequence = leagueSequence, frame = { mid = 32779, data = { room_id = 7 } } } })
ok(findEvent("EVENT:LEAGUE_CHAT_SESSION_OPENED") ~= nil, "league frame reached the league stock callback")
ok(createdSessionCount() == sessionsBeforeSockets, "league socket logged in without another session")

backend:enterServiceChatRoom(99999)
ok(createdSessionCount() == sessionsBeforeSockets, "the service socket reused the existing client session")
completeRoomDiscovery(lastRequest())
local serviceLogin = lastRequest()
local servicePayload = requestPayload(serviceLogin)
ok(servicePayload.frames ~= nil and servicePayload.frames[1].socket ~= "socket1" and servicePayload.frames[1].socket ~= leaguePayload.frames[1].socket,
	"service login is tagged with its own socket")
complete(serviceLogin)
local servicePoll = pendingPoll()
ok(servicePoll ~= nil and requestPayload(servicePoll).hold == true, "service socket shares the one held poll")
complete(servicePoll, { { socket = servicePayload.frames[1].socket, sequence = leagueSequence + 1, frame = { mid = 32779, data = { room_id = 7 } } } })
ok(findEvent("EVENT:SERVICE_CHAT_SESSION_OPENED") ~= nil, "service frame reached the service stock callback")
ok(createdSessionCount() == sessionsBeforeSockets, "service socket logged in without another session")
ok(outstandingPolls() <= 1, "never more than one held poll is open")

local beforeClose = enterCalls
local closedBeforeClose = countClosed()
local adapter = backend.socket_
backend:closeChatRoom()
ok(adapter.state == "closed" and backend.socket_ == nil, "stock explicit close closed and cleared the adapter")
scheduler.advance(0)
ok(enterCalls == beforeClose and countClosed() == closedBeforeClose, "explicit close did not invoke the stock disconnect callback")

local closeRequest = nil
local closeRequests = 0
for index = 1, #httpRequests do
	local payload = requestPayload(httpRequests[index])
	if payload.closes ~= nil then
		closeRequests = closeRequests + 1
		closeRequest = { request = httpRequests[index], payload = payload }
	end
end
ok(closeRequests == 1 and closeRequest.payload.closes[1] == adapter.tag and closeRequest.payload.hold == false,
	"closing an open socket tells the poll server to end its tag")
complete(closeRequest.request)
adapter:close()
adapter:release()
local repeatedCloseRequests = 0
for index = 1, #httpRequests do
	if requestPayload(httpRequests[index]).closes ~= nil then
		repeatedCloseRequests = repeatedCloseRequests + 1
	end
end
ok(repeatedCloseRequests == 1, "a closed socket never repeats its close")

xyd.serverUrl = "http://10.0.2.2:18853/engine"
local plain = backend:createTCPSocket("10.0.0.1", 18954)
ok(plain.transport.url == "http://10.0.2.2:18853/realtime/poll", "http origin derives the polling URL")
xyd.serverUrl = "https://engine.example/engine"

local originalNetwork = network
local originalTCPCount = #tcpCreated
network = nil
xyd.serverUrl = nil
xyd.tables.misc.webAPIURL = nil
local missingHTTPDisconnect = false
local missingHTTPAdapter = buildChunk(true).get():createTCPSocket("10.0.0.1", 18954)
missingHTTPAdapter:setDisconnectHandler(function()
	missingHTTPDisconnect = true
end)
missingHTTPAdapter:retain()
missingHTTPAdapter:connect()
scheduler.advance(0)
ok(missingHTTPDisconnect and missingHTTPAdapter.state == "closed" and #tcpCreated == originalTCPCount,
	"HTTP mode disconnects rather than falling back to TCP when its origin is unavailable")
network = originalNetwork
xyd.serverUrl = "https://engine.example/engine"
xyd.tables.misc.webAPIURL = "http://fallback.example:1234/engine"

local TcpBackend = buildChunk(false)
local tcpBackend = TcpBackend.get()
local stockTcp = tcpBackend:createTCPSocket("10.0.0.1", 18954)
ok(stockTcp ~= nil and stockTcp.url == nil, "TCP mode returns the stock socket")
ok(#tcpCreated >= 1, "stock TCP socket creator was used in TCP mode")

-- A fresh backend that has completed its stock login and holds one poll.
local function freshPollingBackend()
	local FreshBackend = buildChunk(true)
	trackRoomRequestCalls(FreshBackend)
	local fresh = FreshBackend.get()
	fresh.token_ = "session-token"
	fresh.region_ = 1
	fresh:enterChatRoom(7)
	completeRoomDiscovery(lastRequest())
	complete(lastRequest())
	local login = httpRequests[#httpRequests - 1]
	local loginPayload = requestPayload(login)
	complete(login)
	local poll = pendingPoll()
	assert(poll ~= nil, "fresh backend did not open a held poll")
	complete(poll, { { socket = loginPayload.frames[1].socket, sequence = 1, frame = { mid = 32779, data = { room_id = 7 } } } })
	poll = pendingPoll()
	assert(poll ~= nil, "fresh backend did not continue its held poll")
	return poll, fresh
end

local alertsBefore = #alertCalls
local reloginPoll, reloginBackend = freshPollingBackend()
local pollsAfterReloginSetup = totalHeldPolls()
reloginPoll:complete(cjson.encode({ error_code = 20003, error_msg = "Unstable network,try to relogin!" }), 401)
ok(#alertCalls == alertsBefore + 1, "401 with message.lua 20003 opened one stock alert")
ok(reloginBackend.socket_.state == "closed", "terminal relogin closed the attached adapter")
local reloginAlert = alertCalls[#alertCalls]
ok(reloginAlert.alertType == 1 and reloginAlert.message == "Unstable network,try to relogin!",
	"relogin alert is the stock one-button alert with the server error message")
ok(type(reloginAlert.callback) == "function", "relogin alert carries a callback")
reloginAlert.callback()
ok(restartCalls == 1 and exitProgramCalls == 0, "relogin alert callback restarted the game")
scheduler.advance(10)
ok(totalHeldPolls() == pollsAfterReloginSetup, "relogin stopped polling without a retry")

-- Account session revoked: the held poll and a concurrent chat send both get the
-- 401 + 20003 relogin signal. The player sees one alert, no request retries, and a
-- stock reconnect cannot open a new session.
local restartedSession = cjson.encode({ error_code = 20003, error_msg = "Unstable network,try to relogin!" })

local pendingRetryPoll, pendingRetryBackend = freshPollingBackend()
pendingRetryBackend:enterServiceChatRoom(99999)
completeRoomDiscovery(lastRequest())
complete(lastRequest())
pendingRetryBackend.serviceSocket_:fail()
scheduler.advance(0)
local pendingRetryCalls = pendingRetryBackend.roomRequestCalls
local pendingRetryAlerts = #alertCalls
pendingRetryPoll:complete(restartedSession, 401)
local pendingRetryHTTPRequests = #httpRequests
local pendingRetryTasks = scheduler.taskCount()
scheduler.advance(6)
ok(pendingRetryBackend.roomRequestCalls == pendingRetryCalls and #httpRequests == pendingRetryHTTPRequests,
	"a scheduled service-room retry made no request after another role became terminal")
ok(#alertCalls == pendingRetryAlerts + 1 and scheduler.taskCount() < pendingRetryTasks,
	"the pending room retry added no timer or second relogin alert")

local inFlightDiscoveryPoll, inFlightDiscoveryBackend = freshPollingBackend()
inFlightDiscoveryBackend:enterLeagueRoom(7)
local inFlightDiscovery = lastRequest()
local inFlightDiscoveryCalls = inFlightDiscoveryBackend.roomRequestCalls
local inFlightAlerts = #alertCalls
inFlightDiscoveryPoll:complete(restartedSession, 401)
local tasksBeforeLateDiscovery = scheduler.taskCount()
inFlightDiscovery:complete(restartedSession, 401)
ok(inFlightDiscoveryBackend.leagueSocket_ == nil and inFlightDiscoveryBackend.roomRequestCalls == inFlightDiscoveryCalls,
	"an in-flight room-discovery callback stayed inert after another role became terminal")
ok(#alertCalls == inFlightAlerts + 1 and scheduler.taskCount() == tasksBeforeLateDiscovery,
	"a late discovery refusal showed no second alert and scheduled no retry")

local restartAlertsBefore = #alertCalls
local restartPoll, restartBackend = freshPollingBackend()
local restartTransport = restartBackend.socket_.transport
local secondRestartAdapter = restartBackend:createTCPSocket("10.0.0.1", 18954)
ok(secondRestartAdapter:connect(), "a second logical socket attached before relogin")
restartBackend:sendChatMessage("after restart")
local restartSend = lastRequest()
ok(requestPayload(restartSend).hold == false and requestPayload(restartSend).frames[1].frame.data.message == "after restart",
	"server-restart case holds a chat send beside the poll")
restartSend:complete(restartedSession, 401)

local adaptersClosedByRelogin = 0
for _, attachedAdapter in ipairs({ restartBackend.socket_, secondRestartAdapter }) do
	adaptersClosedByRelogin = adaptersClosedByRelogin + 1
	ok(attachedAdapter.state == "closed" and #attachedAdapter.pending == 0,
		"terminal relogin closed an attached adapter and cleared its pending sends")
end
ok(adaptersClosedByRelogin == 2, "terminal relogin closed every attached adapter")
ok(next(restartTransport.adapters) == nil, "terminal relogin detached every closed adapter")
local requestsBeforeTerminalCalls = #httpRequests
local sessionsBeforeTerminalCalls = createdSessionCount()
ok(restartBackend.socket_:sendMessage(32782, { message = "ignored" }) == false,
	"a terminal adapter rejected a later send")
ok(restartBackend.socket_:connect() == false and secondRestartAdapter:connect() == false,
	"terminal adapters rejected reconnect calls")
ok(secondRestartAdapter:sendMessage(32782, { message = "ignored" }) == false,
	"the second terminal adapter rejected a later send")
restartBackend.socket_:close()
secondRestartAdapter:close()
restartBackend.socket_:release()
secondRestartAdapter:release()
local newRestartAdapter = restartBackend:createTCPSocket("10.0.0.1", 18954)
ok(newRestartAdapter:connect() == false and newRestartAdapter:sendMessage(32782, { message = "ignored" }) == false,
	"an adapter created after terminal relogin stayed inert")
restartPoll:complete(restartedSession, 401)
restartBackend.socket_:fail()
scheduler.advance(6)
ok(#alertCalls == restartAlertsBefore + 1, "a late old poll reply did not open a second relogin alert")
ok(createdSessionCount() == sessionsBeforeTerminalCalls and #httpRequests == requestsBeforeTerminalCalls,
	"send, reconnect, close, release and a late poll reply issued no terminal-session request")

local closeAlertsBefore = #alertCalls
local closeSessionPoll, closeBackend = freshPollingBackend()
closeBackend:closeChatRoom()
local restartClose = lastRequest()
ok(requestPayload(restartClose).closes ~= nil, "server-restart case has a close request in flight")
restartClose:complete(restartedSession, 401)
ok(#alertCalls == closeAlertsBefore + 1, "an unknown session on a close opened one relogin alert")
local requestsBeforeCloseReply = #httpRequests
scheduler.advance(10)
ok(#httpRequests == requestsBeforeCloseReply, "the close relogin cancelled its retry")

local fallbackAlertsBefore = #alertCalls
local fallbackRestartsBefore = restartCalls
local fallbackPoll, fallbackBackend = freshPollingBackend()
local originalAlertService = xyd.CommonAlertWindow
xyd.CommonAlertWindow = nil
fallbackPoll:complete(restartedSession, 401)
xyd.CommonAlertWindow = originalAlertService
ok(#alertCalls == fallbackAlertsBefore, "missing alert service did not create a replacement alert")
ok(restartCalls == fallbackRestartsBefore + 1 and exitProgramCalls == 0,
	"missing alert service used the stock restart fallback")
local requestsAfterFallback = #httpRequests
scheduler.advance(6)
ok(fallbackBackend.socket_.state == "closed" and #httpRequests == requestsAfterFallback,
	"alert fallback left the transport terminal without reconnecting")

local throwingAlertPoll, throwingAlertBackend = freshPollingBackend()
local throwingAlertCallsBefore = #alertCalls
local throwingAlertRestartsBefore = restartCalls
local originalAlertOpen = xyd.CommonAlertWindow.open
xyd.CommonAlertWindow.open = function() error("alert service failed") end
throwingAlertBackend.socket_.transport:stopForRelogin("Unstable network,try to relogin!")
xyd.CommonAlertWindow.open = originalAlertOpen
ok(#alertCalls == throwingAlertCallsBefore and restartCalls == throwingAlertRestartsBefore + 1,
	string.format("a throwing alert service used the stock restart fallback (alerts %d/%d, restarts %d/%d)",
		#alertCalls, throwingAlertCallsBefore, restartCalls, throwingAlertRestartsBefore))

local exitFallbackPoll, exitFallbackBackend = freshPollingBackend()
local exitFallbackAlertsBefore = #alertCalls
local exitFallbackCallsBefore = exitProgramCalls
local originalAlertWindow = xyd.CommonAlertWindow
local originalRestartGame = restart_game
xyd.CommonAlertWindow = nil
restart_game = nil
exitFallbackBackend.socket_.transport:stopForRelogin("Unstable network,try to relogin!")
xyd.CommonAlertWindow = originalAlertWindow
restart_game = originalRestartGame
ok(#alertCalls == exitFallbackAlertsBefore and exitProgramCalls == exitFallbackCallsBefore + 1,
	"missing alert service and restart_game exited the program")

-- The poll session expired while the app sat in the background (or the process
-- restarted) but the account session is live: 410 reopens the sockets on a new
-- poll session without an alert.
local goneBody = cjson.encode({ error_code = 410 })
for _, goneCase in ipairs({ "poll", "send", "close" }) do
	local goneAlertsBefore = #alertCalls
	local toastsBeforeGone = #toastCalls
	local gonePoll, goneBackend = freshPollingBackend()
	local goneRequest = gonePoll
	if goneCase == "send" then
		goneBackend:sendChatMessage("after background")
		goneRequest = lastRequest()
	elseif goneCase == "close" then
		goneBackend:closeChatRoom()
		goneRequest = lastRequest()
	end
	local sessionsBeforeGone = createdSessionCount()
	goneRequest:complete(goneBody, 410)
	scheduler.advance(6)
	ok(#alertCalls == goneAlertsBefore, "410 on a " .. goneCase .. " did not alert")
	if goneCase == "send" then
		ok(#toastCalls == toastsBeforeGone + 1 and toastCalls[#toastCalls].name == "toast"
			and toastCalls[#toastCalls].parameters.message == "Network error!",
			"410 on a dropped send showed one existing network-error toast window")
	else
		ok(#toastCalls == toastsBeforeGone, "410 without a dropped send showed no send-failure toast")
	end
	if goneCase ~= "close" then
		completeRoomDiscovery(lastRequest())
		ok(createdSessionCount() == sessionsBeforeGone + 1, "410 on a " .. goneCase .. " reopened on a new poll session")
	end
end

for _, raceWinner in ipairs({ "send", "poll", "close" }) do
	local raceAlertsBefore = #alertCalls
	local racePoll, raceBackend = freshPollingBackend()
	local raceTransport = raceBackend.socket_.transport
	local raceGeneration = raceTransport.generation
	local raceSessionsBefore = createdSessionCount()
	local raceToastsBefore = #toastCalls
	raceBackend:sendChatMessage("in flight")
	local raceSend = lastRequest()
	raceBackend:sendChatMessage("queued")
	ok(#requestPayload(raceSend).frames == 1, raceWinner .. " race has one send in flight and one queued")
	raceBackend.socket_:closeOnServer()
	local raceClose = lastRequest()
	ok(requestPayload(raceClose).closes[1] == raceBackend.socket_.tag, raceWinner .. " race also has a close request in flight")
	local requestsBeforeGoneReplies = #httpRequests
	local winningRequest = raceSend
	if raceWinner == "poll" then
		winningRequest = racePoll
	elseif raceWinner == "close" then
		winningRequest = raceClose
	end
	winningRequest:complete(goneBody, 410)
	ok(raceTransport.generation == raceGeneration + 1, raceWinner .. " 410 reset the transport once")
	ok(#toastCalls == raceToastsBefore + 1 and toastCalls[#toastCalls].name == "toast"
		and toastCalls[#toastCalls].parameters.message == "Network error!",
		raceWinner .. " 410 showed one network-error toast window for dropped chat")
	ok(#raceTransport.outgoing == 0 and #raceBackend.socket_.pending == 0,
		raceWinner .. " 410 dropped queued and in-flight chat messages")
	local requestsBeforeLateGoneReply = #httpRequests
	for _, oldRequest in ipairs({ racePoll, raceSend, raceClose }) do
		if oldRequest ~= winningRequest then
			oldRequest:complete(goneBody, 410)
		end
	end
	ok(raceTransport.generation == raceGeneration + 1 and #toastCalls == raceToastsBefore + 1,
		"late " .. raceWinner .. " race 410 replies did not reset or repeat the toast")
	ok(#httpRequests == requestsBeforeLateGoneReply and createdSessionCount() == raceSessionsBefore,
		"late " .. raceWinner .. " race replies issued no request")
	ok(#alertCalls == raceAlertsBefore, raceWinner .. " race 410 replies did not open an alert")
	scheduler.advance(0)
	scheduler.advance(5)
	completeRoomDiscovery(lastRequest())
	ok(createdSessionCount() == raceSessionsBefore + 1,
		raceWinner .. " 410 opened exactly one new poll session")
	local raceCreate = lastRequest()
	ok(requestPayload(raceCreate).session_id == nil and requestPayload(raceCreate).hold == false,
		raceWinner .. " recovery created a session instead of reusing the expired one")
	raceCreate:complete(reply("race-replacement-session"))
	local raceLogin = httpRequests[#httpRequests - 1]
	ok(requestPayload(raceLogin).frames[1].frame.mid == 32771,
		raceWinner .. " recovery logged in without replaying dropped chat")
	ok(#httpRequests > requestsBeforeGoneReplies, raceWinner .. " reconnect began only after its single 410 reset")
end

local refusedAlertsBefore = #alertCalls
local refusedPoll = freshPollingBackend()
local pollsBeforeRefusal = totalHeldPolls()
refusedPoll:complete(cjson.encode({ error_code = 40002, error_msg = "" }), 401)
ok(#alertCalls == refusedAlertsBefore, "401 without 20003 did not alert")
scheduler.advance(0.5)
ok(totalHeldPolls() == pollsBeforeRefusal + 1 and pendingPoll() ~= nil, "401 without 20003 retried the poll")

local errorAlertsBefore = #alertCalls
local serverErrorPoll = freshPollingBackend()
local pollsBeforeServerError = totalHeldPolls()
serverErrorPoll:complete("server error", 500)
ok(#alertCalls == errorAlertsBefore, "HTTP 500 did not alert")
scheduler.advance(0.5)
ok(totalHeldPolls() == pollsBeforeServerError + 1 and pendingPoll() ~= nil, "HTTP 500 retried the poll")

for _, retryCase in ipairs({ "409", "503", "malformed", "network" }) do
	local retryPoll = freshPollingBackend()
	local sessionID = requestPayload(retryPoll).session_id
	local sessionsBeforeRetry = createdSessionCount()
	local pollsBeforeRetry = totalHeldPolls()
	if retryCase == "409" then
		retryPoll:complete(cjson.encode({ error_code = 409 }), 409)
	elseif retryCase == "503" then
		retryPoll:complete(cjson.encode({ error_code = 35033 }), 503)
	elseif retryCase == "malformed" then
		retryPoll:complete("{", 200)
	else
		retryPoll:fail()
	end
	scheduler.advance(0.5)
	local retriedPoll = pendingPoll()
	ok(retriedPoll ~= nil and retriedPoll ~= retryPoll and totalHeldPolls() == pollsBeforeRetry + 1,
		"poll " .. retryCase .. " failure retried")
	ok(requestPayload(retriedPoll).session_id == sessionID and createdSessionCount() == sessionsBeforeRetry,
		"poll " .. retryCase .. " failure reused the same session instead of 410 recovery")
end

local okAlertsBefore = #alertCalls
local acceptedPoll = freshPollingBackend()
complete(acceptedPoll)
ok(#alertCalls == okAlertsBefore, "HTTP 200 did not alert")
local continuedPoll = pendingPoll()
ok(continuedPoll ~= nil and continuedPoll ~= acceptedPoll and requestPayload(continuedPoll).hold == true,
	"HTTP 200 continued the held poll")

-- Conquer promotion: stock fightResult re-enters the chat rooms. When an earlier
-- promotion closed every room socket, the held poll stopped and the server dropped
-- the unpolled session, so the re-entry must open a new session, not reuse it.
local idleAlertsBefore = #alertCalls
local idlePoll, idleBackend = freshPollingBackend()
idleBackend:closeChatRoom()
complete(lastRequest())
local heldBeforeIdle = totalHeldPolls()
complete(idlePoll)
ok(totalHeldPolls() == heldBeforeIdle, "the held poll stopped once every socket closed")
scheduler.advance(31)
local sessionsBeforeReentry = createdSessionCount()
idleBackend:enterChatRoom(7)
completeRoomDiscovery(lastRequest())
local reentryCreate = lastRequest()
ok(createdSessionCount() == sessionsBeforeReentry + 1 and requestPayload(reentryCreate).session_id == nil,
	"a room re-entry after the poll stopped opened a new session")
reentryCreate:complete(reply("renewed-session"))
local reentryLogin = nil
for index = #httpRequests, 1, -1 do
	if requestPayload(httpRequests[index]).frames ~= nil then
		reentryLogin = httpRequests[index]
		break
	end
end
ok(requestPayload(reentryLogin).session_id == "renewed-session" and requestPayload(reentryLogin).frames ~= nil,
	"the re-entered room logs in on the new session")
ok(#alertCalls == idleAlertsBefore, "a room re-entry after the poll stopped did not alert")

print(string.format("SIMULATED HTTP_POLL_BACKEND PASS: %d assertions", assertions))
