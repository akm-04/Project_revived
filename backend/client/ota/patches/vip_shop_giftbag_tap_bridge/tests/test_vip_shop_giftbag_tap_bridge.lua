-- SIMULATED host test: applies vip_shop_giftbag_tap_bridge to the stock
-- VipRechargeWindow.lua and drives purchaseGiftBag() (the VIP window's gift-bag
-- and hero pages). The stock Android branch calls the purchase SDK; the patched
-- branch sends one private MID 32000 tap with a printable intent, holds a
-- per-window pending guard, and dispatches RECHARGE only on an OK reply that
-- carries recharge_event. iOS keeps the stock SDK path.

local STOCK_PATH = assert(os.getenv("GXB_STOCK_VIP_RECHARGE"), "GXB_STOCK_VIP_RECHARGE required")
local PATCH_DIRECTORY = assert(os.getenv("GXB_VIP_SHOP_PATCH"), "GXB_VIP_SHOP_PATCH required")
local D460_DIRECTORY = assert(os.getenv("GXB_D460_PATCH"), "GXB_D460_PATCH required")

local function readFile(path)
	local handle = assert(io.open(path, "rb"))
	local text = handle:read("*a")
	handle:close()
	if string.sub(text, 1, 3) == string.char(239, 187, 191) then
		text = string.sub(text, 4)
	end
	return (string.gsub(text, "\r\n", "\n"))
end

local function applyExact(source, directory)
	local definition = cjson.decode(readFile(directory .. "/patch.json"))
	local anchor = definition.anchor
	local first, last = string.find(source, anchor, 1, true)
	assert(first, "anchor missing in " .. directory)
	assert(string.find(source, anchor, last + 1, true) == nil, "anchor not unique in " .. directory)
	return string.sub(source, 1, first - 1) .. readFile(directory .. "/" .. definition.insert) .. string.sub(source, last + 1)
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
local iosPurchases = {}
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
		sdkPurchase = function()
			iosPurchases[#iosPurchases + 1] = true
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
			giftbag = {
				charge = function(_, id)
					return id
				end,
				chargeName = function()
					return "giftbag"
				end,
				iosProductID = function(_, id)
					return "com.example." .. tostring(id)
				end,
			},
			misc = { monthCardTime2 = 30, seasonPrivilegeCard = 30, halfyearPrivilegeCard = 30 },
		},
	}
end

device = { platform = "android" }

local function loadWindow(source)
	androidPurchases, iosPurchases, requests, dispatches = {}, {}, {}, {}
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
Window.purchaseGiftBag(self, 90002002)
assert(#androidPurchases == 1, "stock purchaseGiftBag must call xyd.androidPurchase")
assert(#requests == 0, "stock purchaseGiftBag must not send the private tap")
print("PASS stock purchaseGiftBag calls xyd.androidPurchase and sends no MID 32000 request")

local patched = applyExact(stock, PATCH_DIRECTORY)
Window, self = loadWindow(patched)
Window.purchaseGiftBag(self, 90002002)
assert(#androidPurchases == 0, "patched purchaseGiftBag must not call xyd.androidPurchase")
assert(#requests == 1 and requests[1].mid == 32000, "patched purchaseGiftBag must send one MID 32000 request")
assert(requests[1].payload.charge_id == 90002002, "the tap carries the gift-bag charge id")
local intent = requests[1].payload.intent_id
assert(type(intent) == "string" and #intent >= 1 and #intent <= 64, "intent_id must be 1..64 bytes")
for index = 1, #intent do
	local byte = string.byte(intent, index)
	assert(byte >= 33 and byte <= 126, "intent_id must be printable ASCII")
end
assert(self.gxbGiftbagPending_ == true, "the pending guard is set while the reply is outstanding")
print("PASS patched purchaseGiftBag sends one MID 32000 tap with a printable intent and holds the pending guard")

Window.purchaseGiftBag(self, 90002002)
assert(#requests == 1, "a second gift-bag tap while pending must send nothing")
print("PASS the pending guard drops the second gift-bag tap")

local rechargeEvent = { mid = 36857, params = { delta = 6000 } }
requests[1].callback(xyd.error.OK, { recharge_event = rechargeEvent, economy_ = { crystal = 6000 } })
assert(self.gxbGiftbagPending_ == nil, "the reply clears the pending guard")
assert(#dispatches == 1 and dispatches[1].name == xyd.event.RECHARGE, "the OK reply dispatches RECHARGE once")
assert(dispatches[1].params == rechargeEvent, "RECHARGE params are reply.recharge_event")
print("PASS the OK reply clears the guard and dispatches RECHARGE with reply.recharge_event")

Window, self = loadWindow(patched)
Window.purchaseGiftBag(self, 90002002)
requests[1].callback(35033, {})
assert(self.gxbGiftbagPending_ == nil, "a non-OK reply clears the pending guard")
assert(#dispatches == 0, "a non-OK reply dispatches nothing")
print("PASS a non-OK reply clears the guard and dispatches nothing")

Window, self = loadWindow(patched)
Window.purchaseGiftBag(self, 90002002)
requests[1].callback(xyd.error.OK, {})
assert(#dispatches == 0, "an OK reply without recharge_event dispatches nothing")
print("PASS an OK reply without recharge_event dispatches nothing")

device.platform = "ios"
Window, self = loadWindow(patched)
Window.purchaseGiftBag(self, 90002002)
assert(#iosPurchases == 1, "the iOS branch keeps the stock xyd.sdkPurchase call")
assert(#requests == 0 and #androidPurchases == 0, "the iOS branch sends no private tap")
print("PASS the iOS branch keeps the stock purchase SDK")

-- The two bridges stack on one file: d460 first replaces the normal recharge
-- tap, then this patch replaces the gift-bag tap. Both must keep their own
-- pending guard and dispatch RECHARGE from their own reply.
device.platform = "android"
local stacked = applyExact(applyExact(stock, D460_DIRECTORY), PATCH_DIRECTORY)
Window, self = loadWindow(stacked)
Window.purchase(self, 80001007)
assert(#androidPurchases == 0 and #requests == 1 and requests[1].mid == 32000, "stacked normal recharge must send one MID 32000 tap")
assert(requests[1].payload.charge_id == 80001007, "stacked normal tap carries the diamond charge id")
assert(self.gxbRechargePending_ == true and self.gxbGiftbagPending_ == nil, "the normal tap holds only its own guard")
requests[1].callback(xyd.error.OK, { recharge_event = { mid = 36857, params = { delta = 100 } } })
assert(self.gxbRechargePending_ == nil and #dispatches == 1 and dispatches[1].params.mid == 36857, "the normal tap clears its guard and dispatches its event")
Window.purchaseGiftBag(self, 90002002)
assert(#requests == 2 and requests[2].mid == 32000, "stacked gift-bag tap is still one MID 32000 request")
assert(requests[2].payload.charge_id == 90002002, "stacked gift-bag tap carries the gift-bag charge id")
assert(self.gxbGiftbagPending_ == true and self.gxbRechargePending_ == nil, "the gift-bag tap holds only its own guard")
Window.purchaseGiftBag(self, 90002002)
assert(#requests == 2, "the stacked gift-bag guard drops a second tap")
requests[2].callback(xyd.error.OK, { recharge_event = { mid = 36858, params = { delta = 60 } } })
assert(self.gxbGiftbagPending_ == nil and #dispatches == 2 and dispatches[2].params.mid == 36858, "the gift-bag tap clears its guard and dispatches its event")
print("PASS d460 then vip_shop stack: both taps keep independent guards and dispatch their own RECHARGE")
