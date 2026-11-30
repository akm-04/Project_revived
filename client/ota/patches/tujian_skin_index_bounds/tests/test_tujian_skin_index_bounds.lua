-- SIMULATED host test: applies the tujian_skin_index_bounds patch to the stock
-- TuJianHeroDetailWindow.lua and drives getInitSkinIndex/setHeroCardBaseOnCardState.
-- The stock selector is illusionSkinId_ + 1: -1 reads skinDatas[0] and 1 reads
-- skinDatas[2], which does not exist for a hero whose client partner row cannot
-- awaken. setHeroCardBaseOnCardState then indexes the nil entry (bug #154).

local STOCK_PATH = assert(os.getenv("GXB_STOCK_TUJIAN_DETAIL"), "GXB_STOCK_TUJIAN_DETAIL required")
local PATCH_DIRECTORY = assert(os.getenv("GXB_TUJIAN_SKIN_PATCH"), "GXB_TUJIAN_SKIN_PATCH required")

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
	assert(first, "anchor missing in stock TuJianHeroDetailWindow.lua")
	assert(string.find(source, anchor, last + 1, true) == nil, "anchor not unique in stock TuJianHeroDetailWindow.lua")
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

local schedulerStub = {
	unscheduleGlobal = function() end,
	scheduleGlobal = function() return 0 end,
	performWithDelayGlobal = function() return 0 end,
}
local stockRequire = require

require = function(name)
	if name == "framework.scheduler" then
		return schedulerStub
	end
	return stockRequire(name)
end

local nodeStub = {}
nodeStub.__index = nodeStub
function nodeStub:addChild() end
function nodeStub:removeAllChildren() end
function nodeStub:setPosition() end
function nodeStub:setAnchorPoint() end
function nodeStub:setTouchEnabled() end
function nodeStub:setVisible() end
function nodeStub:getContentSize()
	return { width = 800, height = 600 }
end

local function newNode()
	return setmetatable({}, nodeStub)
end

local spriteMissing = false

cc = {
	p = function(x, y)
		return { x = x, y = y }
	end,
	ui = { UIListView = {} },
	Director = { getInstance = function()
		return { getVisibleSize = function() return { width = 1280, height = 720 } end }
	end },
}

tolua = { isnull = function() return false end }

xyd = {
	CardStatus = { NORMAL_CARD = 1, AWAKE_CARD = 2, SKIN_CARD = 3 },
	SkinDynamicPosType = { LIBRARY = 1 },
	isLive2dCanUse = function() return false end,
	tables = {
		translation = {},
		libraryHomeCard = {
			x = function() return 0 end,
			y = function() return 0 end,
			live2dx = function() return 0 end,
			live2dy = function() return 0 end,
		},
		model = { live2d = function() return "" end },
		hero = { isSX = function() return 0 end },
	},
	getTransparentCard = function()
		return newNode()
	end,
	AssetLoader = { get = function()
		return { loadSprite = function(_, path)
			if spriteMissing then
				return nil
			end
			return newNode()
		end }
	end },
}

local function loadWindow(patched)
	local source = normalize(readFile(STOCK_PATH))
	if patched then
		source = applyExact(source)
	end
	local chunk, loadError = loadstring(source, "@" .. (patched and "patched" or "stock") .. "-TuJianHeroDetailWindow.lua")
	assert(chunk, tostring(loadError))
	local loaded, Window = pcall(chunk)
	assert(loaded, tostring(Window))
	Window.super = { ctor = function() end }
	return Window
end

local function newHero(illusion)
	local hero = { illusionSkinId_ = illusion, tableID_ = 10001001 }
	function hero:getTableID()
		return self.tableID_
	end
	function hero:getFirstTableID()
		return self.tableID_
	end
	function hero:isAwaken()
		return false
	end
	return hero
end

local function card(modelID, cardState, isHave)
	return { modelID = modelID, cardState = cardState, isHave = isHave }
end

local function baseCards()
	return { card(10001001, xyd.CardStatus.NORMAL_CARD, true) }
end

local function awakenedCards()
	return { card(10001001, xyd.CardStatus.NORMAL_CARD, true), card(11001001, xyd.CardStatus.AWAKE_CARD, true) }
end

local function newWindow(Window, hero, skinDatas)
	local window = setmetatable({
		hero = hero,
		skinDatas = skinDatas,
		library = {},
		cardContainer = newNode(),
		addDialog = function() end,
	}, { __index = Window })
	window.skinIndex = Window.getInitSkinIndex(window, skinDatas)
	return window
end

local function renderError(Window, hero, skinDatas)
	local window = newWindow(Window, hero, skinDatas)
	local loaded, result = pcall(Window.setHeroCardBaseOnCardState, window, hero)
	if loaded then
		return nil, window
	end
	return tostring(result), window
end

local patchedWindow = loadWindow(true)
local stockWindow = loadWindow(false)

-- The stock selector reads out of range for the two states the server can send.
local stockIndex = stockWindow.getInitSkinIndex(setmetatable({ hero = newHero(-1) }, { __index = stockWindow }), baseCards())
ok(stockIndex == 0, "stock maps illusion -1 to skinDatas[0]")
ok(baseCards()[stockIndex] == nil, "skinDatas[0] is nil")

stockIndex = stockWindow.getInitSkinIndex(setmetatable({ hero = newHero(1) }, { __index = stockWindow }), baseCards())
ok(stockIndex == 2, "stock maps illusion 1 to skinDatas[2]")
ok(baseCards()[stockIndex] == nil, "skinDatas[2] is nil for a hero without the awakening card")

local message = renderError(stockWindow, newHero(-1), baseCards())
ok(message ~= nil and string.find(message, "attempt to index", 1, true), "stock setHeroCardBaseOnCardState crashes for illusion -1: " .. tostring(message))

message = renderError(stockWindow, newHero(1), baseCards())
ok(message ~= nil and string.find(message, "attempt to index", 1, true), "stock setHeroCardBaseOnCardState crashes for illusion 1 without the awakening card: " .. tostring(message))

-- The patch keeps every renderable index and falls back to the base card.
local patchedIndex = patchedWindow.getInitSkinIndex(setmetatable({ hero = newHero(-1) }, { __index = patchedWindow }), baseCards())
ok(patchedIndex == 1, "patched illusion -1 falls back to the base card")
ok(baseCards()[patchedIndex] ~= nil, "patched index addresses a real card")

patchedIndex = patchedWindow.getInitSkinIndex(setmetatable({ hero = newHero(1) }, { __index = patchedWindow }), baseCards())
ok(patchedIndex == 1, "patched illusion 1 without the awakening card falls back to the base card")

patchedIndex = patchedWindow.getInitSkinIndex(setmetatable({ hero = newHero(1) }, { __index = patchedWindow }), awakenedCards())
ok(patchedIndex == 2, "patched illusion 1 keeps the awakening card when the hero has it")

patchedIndex = patchedWindow.getInitSkinIndex(setmetatable({ hero = newHero(0) }, { __index = patchedWindow }), awakenedCards())
ok(patchedIndex == 1, "patched illusion 0 keeps the base card")

patchedIndex = patchedWindow.getInitSkinIndex(setmetatable({ hero = newHero(40001005) }, { __index = patchedWindow }), {
	card(10001001, xyd.CardStatus.NORMAL_CARD, true),
	card(11001001, xyd.CardStatus.AWAKE_CARD, true),
	card(40001005, xyd.CardStatus.SKIN_CARD, true),
})
ok(patchedIndex == 3, "patched explicit illusion skin keeps its own card")

patchedIndex = patchedWindow.getInitSkinIndex(setmetatable({ hero = newHero(40001099) }, { __index = patchedWindow }), awakenedCards())
ok(patchedIndex == 1, "patched unknown illusion model falls back to the base card")

message = renderError(patchedWindow, newHero(-1), baseCards())
ok(message == nil, "patched setHeroCardBaseOnCardState survives illusion -1: " .. tostring(message))

message = renderError(patchedWindow, newHero(1), baseCards())
ok(message == nil, "patched setHeroCardBaseOnCardState survives illusion 1 without the awakening card: " .. tostring(message))

message = renderError(patchedWindow, newHero(1), awakenedCards())
ok(message == nil, "patched setHeroCardBaseOnCardState renders the awakening card")

-- A missing title/card sprite elsewhere must not change this result.
spriteMissing = true
message = renderError(patchedWindow, newHero(1), awakenedCards())
ok(message == nil, "patched window survives a missing icon sprite too: " .. tostring(message))
spriteMissing = false

print(string.format("%d assertions", counter.assertions))
