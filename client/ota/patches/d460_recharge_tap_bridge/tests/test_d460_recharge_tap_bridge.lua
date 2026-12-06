-- SIMULATED host test: applies d460_recharge_tap_bridge to the stock VipRechargeWindow.lua and drives
-- purchase() for a normal diamond product. The stock file calls the Android SDK; the patched file sends one
-- private MID 32000 tap with a printable intent, holds a per-window pending guard, and only the OK reply with
-- recharge_event dispatches xyd.event.RECHARGE (Backend.lua dispatches economy_ itself).

local STOCK_PATH = assert(os.getenv("GXB_STOCK_VIP_RECHARGE"), "GXB_STOCK_VIP_RECHARGE required")
local PATCH_DIRECTORY = assert(os.getenv("GXB_D460_PATCH"), "GXB_D460_PATCH required")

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
	assert(first, "anchor missing in stock VipRechargeWindow.lua")
	assert(string.find(source, anchor, last + 1, true) == nil, "anchor not unique in stock VipRechargeWindow.lua")
	return string.sub(source, 1, first - 1) .. readFile(PATCH_DIRECTORY .. "/" .. definition.insert) .. string.sub(source, last + 1)
end

class = function(name, super)
	local created = setmetatable({}, { __index = super })
	created.__index = created
	return created
end
import = function()
	return {}
end

local androidPurchases = {}
local requests = {}
local dispatches = {}

local function newXyd()
	return {
		WindowName = { vipRecharge = "vip_recharge" },
		ChargeState = { diamond = 1, giftbag = 2, hero = 3, monthlyPrivilege = 4 },
		event = { RECHARGE = "__event_recharge__" },
		error = { OK = 0 },
		ServerTime = { get = function()
			return { getServerTime = function()
				return 1700000000
			end }
		end },
		CommonAlertWindow = { open = function()
			error("the normal diamond product must not open a buy-limit alert")
		end },
		CommonAlertType = { ONE_BTN = 1 },
		androidPurchase = function()
			androidPurchases[#androidPurchases + 1] = true
		end,
		Backend = { get = function()
			return { request = function(_, mid, payload, callback)
				requests[#requests + 1] = { mid = mid, payload = payload, callback = callback }
			end }
		end },
		EventDispatcher = { get = function()
			return { dispatchEvent = function(_, event)
				dispatches[#dispatches + 1] = event
			end }
		end },
		tables = {
			translation = { translation = function(_, key)
				return key
			end },
			charge = {
				buyLimit = function()
					return 0
				end,
				charge = function(_, id)
					return id
				end,
				diamond = function(_, id)
					return id
				end,
				chargeName = function()
					return "diamond"
				end,
				chargeDoubleName = function()
					return "double diamond"
				end,
			},
			giftbag = {},
			misc = { monthCardTime2 = 30, seasonPrivilegeCard = 30, halfyearPrivilegeCard = 30 },
		},
	}
end

device = { platform = "android" }

local function loadWindow(source)
	androidPurchases, requests, dispatches = {}, {}, {}
	xyd = newXyd()
	local Window = assert(loadstring(source, "VipRechargeWindow.lua"))()
	local self = setmetatable({
		vipChargeData = {},
		selfPlayer = { lastbuyTimes = {}, leftEnergyMonthCardDay = 0 },
	}, { __index = Window })
	return Window, self
end

local stock = readFile(STOCK_PATH)

local Window, self = loadWindow(stock)
Window.purchase(self, 80001007)
assert(#androidPurchases == 1, "stock purchase must call xyd.androidPurchase")
assert(#requests == 0, "stock purchase must not send the private tap")
print("PASS stock purchase calls xyd.androidPurchase and sends no MID 32000 request")

local patched = applyExact(stock)
Window, self = loadWindow(patched)
Window.purchase(self, 80001007)
assert(#androidPurchases == 0, "patched purchase must not call xyd.androidPurchase")
assert(#requests == 1 and requests[1].mid == 32000, "patched purchase must send one MID 32000 request")
assert(requests[1].payload.charge_id == 80001007, "the tap carries the charge id")
local intent = requests[1].payload.intent_id
assert(type(intent) == "string" and #intent >= 1 and #intent <= 64, "intent_id must be 1..64 bytes")
for index = 1, #intent do
	local byte = string.byte(intent, index)
	assert(byte >= 33 and byte <= 126, "intent_id must be printable ASCII")
end
assert(self.gxbRechargePending_ == true, "the pending guard is set while the reply is outstanding")
print("PASS patched purchase sends one MID 32000 tap with a printable intent and holds the pending guard")

Window.purchase(self, 80001007)
assert(#requests == 1, "a second tap while pending must send nothing")
print("PASS the pending guard drops the second tap")

local rechargeEvent = { mid = 36857, params = { delta = 100 } }
requests[1].callback(xyd.error.OK, { recharge_event = rechargeEvent, economy_ = { diamond = 100 } })
assert(self.gxbRechargePending_ == nil, "the reply clears the pending guard")
assert(#dispatches == 1 and dispatches[1].name == xyd.event.RECHARGE, "the OK reply dispatches RECHARGE once")
assert(dispatches[1].params == rechargeEvent, "RECHARGE params are reply.recharge_event")
assert(dispatches[1].params.params.delta == 100, "SelfPlayer.onRecharge_ reads event.params.params.delta")
print("PASS the OK reply clears the guard and dispatches RECHARGE with reply.recharge_event")

Window, self = loadWindow(patched)
Window.purchase(self, 80001007)
requests[1].callback(35033, {})
assert(self.gxbRechargePending_ == nil, "a non-OK reply clears the pending guard")
assert(#dispatches == 0, "a non-OK reply dispatches nothing")
print("PASS a non-OK reply clears the guard and dispatches nothing")

Window, self = loadWindow(patched)
Window.purchase(self, 80001007)
requests[1].callback(xyd.error.OK, {})
assert(#dispatches == 0, "an OK reply without recharge_event dispatches nothing")
print("PASS an OK reply without recharge_event dispatches nothing")
