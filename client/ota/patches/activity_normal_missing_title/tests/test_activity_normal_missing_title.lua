-- SIMULATED host test: applies the activity_normal_missing_title patch to the
-- stock ActivityNormal.lua and drives normalActivitiesLayout with the title
-- picture absent, as it was on the phone when the asset release removed
-- res/windows/activities/title/1002_title.png and 1021_title.png and the 1.631
-- APK ships no title folder at all. The stock code indexes the nil sprite
-- (bug #155); the patch skips it and keeps the page.

local STOCK_PATH = assert(os.getenv("GXB_STOCK_ACTIVITY_NORMAL"), "GXB_STOCK_ACTIVITY_NORMAL required")
local PATCH_DIRECTORY = assert(os.getenv("GXB_ACTIVITY_NORMAL_PATCH"), "GXB_ACTIVITY_NORMAL_PATCH required")

local counter = { assertions = 0 }
local function ok(condition, message)
	if not condition then
		error("FAIL: " .. message, 2)
	end
	counter.assertions = counter.assertions + 1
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

local function normalize(text)
	return (string.gsub(string.gsub(text, "\r\n", "\n"), "\r", "\n"))
end

local function applyExact(source)
	local definition = cjson.decode(readFile(PATCH_DIRECTORY .. "/patch.json"))
	assert(definition.kind == "replace_exact", "unexpected patch kind " .. tostring(definition.kind))
	local anchor = normalize(definition.anchor)
	local replacement = normalize(readFile(PATCH_DIRECTORY .. "/" .. definition.insert))
	local first, last = string.find(source, anchor, 1, true)
	assert(first, "anchor missing in stock ActivityNormal.lua")
	assert(string.find(source, anchor, last + 1, true) == nil, "anchor not unique in stock ActivityNormal.lua")
	return string.sub(source, 1, first - 1) .. replacement .. string.sub(source, last + 1)
end

class = function(name)
	local created = { __cname = name }
	created.__index = created
	return created
end

import = function(name)
	local created = class(name)
	created.super = { ctor = function() end }
	return created
end

local world = { titleMissing = false, titleAdded = 0, items = 0, labels = 0 }

local nodeStub = {}
nodeStub.__index = nodeStub
function nodeStub:addTo() end
function nodeStub:addChild() end
function nodeStub:removeAllChildren() end
function nodeStub:setPosition() end
function nodeStub:setAnchorPoint() end
function nodeStub:setTouchEnabled() end
function nodeStub:setTouchSwallowEnabled() end
function nodeStub:setVisible() end
function nodeStub:setContentSize() end
function nodeStub:setName() end
function nodeStub:getPosition()
	return 0, 0
end
function nodeStub:getContentSize()
	return { width = 665, height = 40 }
end

local function newNode()
	return setmetatable({}, nodeStub)
end

local labelStub = {}
labelStub.__index = labelStub
function labelStub:setMaxLineWidth() end
function labelStub:setString() end
function labelStub:addTo() end
function labelStub:setAnchorPoint() end
function labelStub:setPosition() end
function labelStub:getContentSize()
	return { width = 580, height = 24 }
end

local function newLabel()
	world.labels = world.labels + 1
	return setmetatable({}, labelStub)
end

local titleNode = newNode()
titleNode.addTo = function()
	world.titleAdded = world.titleAdded + 1
end

local function normalActivityNode()
	local titlePos = newNode()
	local list = newNode()
	local container = newNode()
	container.getChildByName = function(_, name)
		if name == "title_pos" then
			return titlePos
		end
		if name == "list" then
			return list
		end
		return nil
	end
	local root = newNode()
	root.getChildByName = function(_, name)
		if name == "container" then
			return container
		end
		return nil
	end
	return root
end

local function detailNode()
	local timeText = newLabel()
	local activityTime = newLabel()
	local container = newNode()
	container.getChildByName = function(_, name)
		if name == "time_txt" then
			return timeText
		end
		if name == "activity_time_txt" then
			return activityTime
		end
		return nil
	end
	local root = newNode()
	root.getChildByName = function(_, name)
		if name == "container" then
			return container
		end
		return nil
	end
	return root
end

local listItem = {}
listItem.__index = listItem
function listItem:addContent() end
function listItem:setItemSize() end

local listView = {}
listView.__index = listView
function listView:addTo()
	return self
end
function listView:onScroll()
	return self
end
function listView:newItem()
	return setmetatable({}, listItem)
end
function listView:addItem()
	world.items = world.items + 1
end
function listView:reload() end
function listView:removeAllItems() end

local function newListView()
	return setmetatable({}, listView)
end

handler = function(target, method)
	return function(...)
		return method(target, ...)
	end
end

display = { newNode = newNode }

cc = {
	p = function(x, y)
		return { x = x, y = y }
	end,
	c3b = function(r, g, b)
		return { r = r, g = g, b = b }
	end,
	rect = function(x, y, width, height)
		return { x = x, y = y, width = width, height = height }
	end,
	ui = {
		UIListView = { new = newListView },
		UIScrollView = { DIRECTION_VERTICAL = 1 },
	},
}

xyd = {
	tables = {
		translation = { translation = function(_, key)
			return key
		end },
		activities = {
			title = function(_, id)
				return "windows/activities/title/" .. tostring(id) .. "_title.png"
			end,
			desc = function(_, id)
				return "description of " .. tostring(id)
			end,
			tableName = function()
				return ""
			end,
		},
	},
	AssetLoader = { get = function()
		return {
			loadNodeFromJson = function(_, path)
				if string.find(path, "normal_item_detail", 1, true) then
					return detailNode()
				end
				return normalActivityNode()
			end,
			loadSprite = function(_, path)
				if world.titleMissing and string.find(path, "title/", 1, true) then
					return nil
				end
				return titleNode
			end,
			loadLabel = function()
				return newLabel()
			end,
		}
	end },
}

local function loadWindow(patched)
	local source = normalize(readFile(STOCK_PATH))
	if patched then
		source = applyExact(source)
	end
	local chunk, loadError = loadstring(source, "@" .. (patched and "patched" or "stock") .. "-ActivityNormal.lua")
	assert(chunk, tostring(loadError))
	local loaded, Window = pcall(chunk)
	assert(loaded, tostring(Window))
	Window.super = { ctor = function() end }
	return Window
end

local activity = { table_id = 1002, start_time = 1764000000, end_time = 1765209600, days = 3 }

local function newWindow(Window)
	return setmetatable({
		parent = newNode(),
		activity = {},
		scrollListener = function() end,
		addChargeLabel = function() end,
		addActivityAwardList = function() end,
	}, { __index = Window })
end

local function run(Window)
	world.items = 0
	world.titleAdded = 0
	world.labels = 0
	local window = newWindow(Window)
	local loaded, result = pcall(Window.normalActivitiesLayout, window, activity, 1)
	if loaded then
		return nil, window
	end
	return tostring(result), window
end

local patchedWindow = loadWindow(true)
local stockWindow = loadWindow(false)

world.titleMissing = false
local message = run(stockWindow)
ok(message == nil, "stock renders the page when the title picture is present: " .. tostring(message))
ok(world.titleAdded == 1, "stock adds the title picture when it is present")

world.titleMissing = true
message = run(stockWindow)
ok(message ~= nil and string.find(message, "attempt to index", 1, true), "stock crashes when the title picture is missing: " .. tostring(message))

message = run(patchedWindow)
ok(message == nil, "patched page survives a missing title picture: " .. tostring(message))
ok(world.items >= 2, "patched page still builds the description and time rows")
ok(world.labels >= 3, "patched page still builds its labels")

world.titleMissing = false
message = run(patchedWindow)
ok(message == nil, "patched page renders with the title picture present")
ok(world.titleAdded == 1, "patched page adds the title picture when it is present")

print(string.format("%d assertions", counter.assertions))
