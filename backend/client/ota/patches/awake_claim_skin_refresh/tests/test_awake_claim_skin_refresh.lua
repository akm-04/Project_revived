-- SIMULATED host test: applies the awake_claim_skin_refresh patch to stock
-- TaskAwakeCell.lua and drives finishHeroAwake's MID 161 success callback. The
-- patched callback must select the awakening card (illusion selector 1) when
-- the claim moves the hero to the awakened table, keep an explicit illusion
-- card, and change nothing for a refused or stage-1 claim.

local STOCK_PATH = assert(os.getenv("GXB_STOCK_TASK_AWAKE_CELL"), "GXB_STOCK_TASK_AWAKE_CELL required")
local PATCH_DIRECTORY = assert(os.getenv("GXB_AWAKE_SKIN_PATCH"), "GXB_AWAKE_SKIN_PATCH required")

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

local function normalize(text)
	return (string.gsub(string.gsub(text, "\r\n", "\n"), "\r", "\n"))
end

local function applyExact(source)
	local definition = cjson.decode(readFile(PATCH_DIRECTORY .. "/patch.json"))
	assert(definition.kind == "replace_exact", "unexpected patch kind " .. tostring(definition.kind))
	local anchor = normalize(definition.anchor)
	local replacement = normalize(readFile(PATCH_DIRECTORY .. "/" .. definition.insert))
	local first, last = string.find(source, anchor, 1, true)
	assert(first, "anchor missing in stock TaskAwakeCell.lua")
	assert(string.find(source, anchor, last + 1, true) == nil, "anchor not unique in stock TaskAwakeCell.lua")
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

local world = { heros = {}, claimed = nil, code = 0, openedWindows = {} }

local missionRows = {}
local mission = {}

function mission:sufMissionID(id)
	return (missionRows[id] or {}).suf or 0
end

function mission:beforeAwakenID(id)
	return (missionRows[id] or {}).before or 0
end

function mission:afterAwakenID(id)
	return (missionRows[id] or {}).after or 0
end

local selfPlayer = {}

function selfPlayer:getHeroByTableID(tableID)
	for _, hero in ipairs(world.heros) do
		if hero:getTableID() == tableID then
			return hero
		end
	end
	return nil
end

local taskModel = {}

function taskModel:getTaskReward(tableID, taskType, callback)
	world.claimed = { tableID = tableID, taskType = taskType }
	if callback then
		callback(world.code, nil)
	end
end

local windowManager = {}

function windowManager:getWindow(name)
	return nil
end

function windowManager:openWindow(name, parameters)
	world.openedWindows[#world.openedWindows + 1] = { name = name, parameters = parameters }
end

xyd = {
	error = { OK = 0 },
	TaskType = { AWAKE = 7 },
	SKILL_INDEX = { Awake = 5 },
	SKILL_EXTRA = { [5] = 1 },
	ModelType = { SELF_PLAYER = 1, TASK = 2 },
	AwakeType = { HERO = 1, HERO_TWICE = 2, PET = 3 },
	DefaultImageType = { AWAKE_HERO_ICON = 1, BLOODLINE = 2, AWAKE_PET_ICON = 3 },
	tables = { translation = {}, mission = mission },
	ModelManager = {
		get = function()
			return {
				loadModel = function(_, modelType)
					if modelType == xyd.ModelType.SELF_PLAYER then
						return selfPlayer
					end
					return taskModel
				end,
			}
		end,
	},
	WindowManager = { get = function() return windowManager end },
}

local function loadCell(patched)
	local source = normalize(readFile(STOCK_PATH))
	if patched then
		source = applyExact(source)
	end
	local chunk, loadError = loadstring(source, "@" .. (patched and "patched" or "stock") .. "-TaskAwakeCell.lua")
	assert(chunk, tostring(loadError))
	local loaded, Cell = pcall(chunk)
	assert(loaded, tostring(Cell))
	Cell.super = { ctor = function() end }
	return Cell
end

local function newHero(tableID, illusionSkinID)
	local hero = { tableID_ = tableID, illusionSkinId_ = illusionSkinID, skillLev_ = {}, zhandouli_ = 12345 }

	function hero:getTableID()
		return self.tableID_
	end

	function hero:setTableID(value)
		self.tableID_ = value
	end

	function hero:getZhandouli()
		return self.zhandouli_
	end

	return hero
end

local function runClaim(Cell, options)
	missionRows[options.missionID] = { suf = options.suf or 0, before = options.before, after = options.after }
	local hero = newHero(options.before, options.illusion)
	world.heros = { hero }
	world.claimed = nil
	world.code = options.code or 0
	world.openedWindows = {}
	local cell = setmetatable({
		tableID = options.missionID,
		task = taskModel,
		generateEffect = function()
			return {
				play = function(_, callback)
					if callback then
						callback()
					end
				end,
			}
		end,
	}, { __index = Cell })
	cell:finishHeroAwake()
	return hero
end

local MISSION = 1001003
local BEFORE = 10001001
local AFTER = 11001001
local AWAKEN_CARD = 1
local EXPLICIT_ILLUSION = 40001005

local patchedCell = loadCell(true)
local stockCell = loadCell(false)

local hero = runClaim(stockCell, { missionID = MISSION, before = BEFORE, after = AFTER, illusion = 0 })
ok(hero:getTableID() == AFTER, "stock keeps the awakened table")
ok(hero.illusionSkinId_ == 0, "stock leaves the pre-claim selector, so the awakening card waits for a relog")

hero = runClaim(patchedCell, { missionID = MISSION, before = BEFORE, after = AFTER, illusion = 0 })
ok(hero:getTableID() == AFTER, "the patched callback keeps the awakening table update")
ok(hero.illusionSkinId_ == AWAKEN_CARD, "the patched callback selects the awakening card")
ok(hero.skillLev_[xyd.SKILL_INDEX.Awake] == 2, "the patched callback keeps the awakening skill level update")
ok(world.claimed and world.claimed.tableID == MISSION and world.claimed.taskType == xyd.TaskType.AWAKE, "the patched callback still claims the awakening mission")
ok(#world.openedWindows == 1 and world.openedWindows[1].name == "awake_hero_wnd", "the patched callback still opens the awakening result window")
ok(world.openedWindows[1].parameters.oldHeroID == BEFORE and world.openedWindows[1].parameters.newHeroID == AFTER, "the result window receives the old and new hero tables")

hero = runClaim(patchedCell, { missionID = MISSION, before = BEFORE, after = AFTER, illusion = -1 })
ok(hero.illusionSkinId_ == AWAKEN_CARD, "the default selector also becomes the awakening card")

hero = runClaim(patchedCell, { missionID = MISSION, before = BEFORE, after = AFTER, illusion = AWAKEN_CARD })
ok(hero.illusionSkinId_ == AWAKEN_CARD, "an already selected awakening card is unchanged")

hero = runClaim(patchedCell, { missionID = MISSION, before = BEFORE, after = AFTER, illusion = EXPLICIT_ILLUSION })
ok(hero.illusionSkinId_ == EXPLICIT_ILLUSION, "an explicit illusion card is kept")
ok(hero:getTableID() == AFTER, "an explicit illusion card still awakens the table")

hero = runClaim(patchedCell, { missionID = MISSION, before = BEFORE, after = AFTER, illusion = 0, code = 1 })
ok(hero:getTableID() == BEFORE and hero.illusionSkinId_ == 0, "a refused claim changes neither the table nor the selector")
ok(#world.openedWindows == 0, "a refused claim opens no result window")

hero = runClaim(patchedCell, { missionID = MISSION, before = BEFORE, after = AFTER, illusion = 0, suf = 1001004 })
ok(hero:getTableID() == BEFORE and hero.illusionSkinId_ == 0, "a stage-1 claim changes neither the table nor the selector")
ok(world.claimed and world.claimed.tableID == MISSION, "a stage-1 claim still takes its mission reward")

print(string.format("%d assertions", assertions))
