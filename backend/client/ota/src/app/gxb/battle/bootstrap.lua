-- GXB_CLIENT_ENGINE_V3 sandbox bootstrap (CLIENT_BATTLE_ROUTE_V3 ruling 8).
-- It reproduces internal/adapters/combatresolver/bootstrap.lua for the
-- isClient=false server branch against the per-job environment: snapshot-only
-- adapters, a private scheduler, the frozen os.time/os.clock pair, and the
-- explicit JSON conversion of resolver.go toJSON. Deliberate differences:
--   * the table parser reads through the host's decoded stock rows instead of
--     the server corpus preload;
--   * math.random/randomseed come from the copied MRG32K3A_CLIENT_V1 module;
--   * combat_next_frame ends every driver frame at the runner's yield boundary;
--   * the sandbox has no debug/io/ffi/jit and its print is a no-op.
local runtime = ...
local input = combat_input
-- The prepared input travels as canonical JSON: sparse numeric-keyed tables
-- (players and their exclusive books) arrive with string keys, while the source
-- adapters index them with numbers. Normalize both shapes to numeric keys.
do
	local players = {}
	for key, value in pairs(input.players or {}) do
		players[tonumber(key)] = value
	end
	input.players = players
	for _, row in pairs(players) do
		local books = {}
		for key, quantity in pairs(row.books or {}) do
			books[tonumber(key)] = quantity
		end
		row.books = books
	end
end
local function deny(name)
	return function()
		error("COMBAT_ADAPTER_UNMATERIALIZED " .. name)
	end
end

-- Explicit JSON conversion, same shape rules as resolver.go toJSON: sequences
-- become arrays, other tables objects with stringified keys, and non-finite
-- numbers or unsupported values are refused.
local function quote(value)
	return '"' .. value:gsub('[%c"\\]', function(character)
		if character == '"' then return '\\"' end
		if character == "\\" then return "\\\\" end
		return string.format("\\u%04x", character:byte())
	end) .. '"'
end

-- A report number must serialize exactly as Go's encoding/json does: the
-- shortest decimal that parses back to the same float64, and fixed notation
-- outside [1e-6, 1e21). The server hashes those bytes for the canonical
-- report, so "%.17g" (160.69999999999999) would never equal the server's
-- "160.7" even though both decode to the same battle.
local function combatIncrementDigits(digits)
	local parts = {}
	for index = 1, #digits do
		parts[index] = string.sub(digits, index, index)
	end
	local position = #parts
	while position >= 1 do
		if parts[position] ~= "9" then
			parts[position] = string.char(string.byte(parts[position]) + 1)
			return table.concat(parts), false
		end
		parts[position] = "0"
		position = position - 1
	end
	return "1", true
end

-- The 31-digit expansion shows a decimal tie exactly: a tie at precision p is
-- a value with p+1 significant decimal digits ending in 5, so digits p+2..31
-- are zero. A tie rounds to the even digit, as Go does.
local function combatNumberText(value)
	if value == 0 then
		if 1 / value < 0 then
			return "-0"
		end
		return "0"
	end
	-- V6 Opt C: an exact finite integer in the float64 safe range formats
	-- identically as "%.0f" and the loop below cannot improve on it; the
	-- report corpus samples integers heavily, so this is the hot path.
	if value == math.floor(value) and value >= -9007199254740991 and value <= 9007199254740991 then
		return string.format("%.0f", value)
	end
	local negative = value < 0
	local magnitude = negative and -value or value
	local formatted, precision
	for candidate = 1, 17 do
		formatted = string.format("%." .. (candidate - 1) .. "e", magnitude)
		if tonumber(formatted) == magnitude then
			precision = candidate
			break
		end
	end
	-- A correct 17-digit expansion always round-trips; a host whose printf is
	-- broken still gets a number text instead of a RUNTIME_ERROR decline.
	if precision == nil then
		precision = 17
	end
	local leading, fraction, exponentText = string.match(formatted, "^(%d)%.?(%d*)e([%+%-]%d+)$")
	local exponent = tonumber(exponentText)
	local digits = leading .. fraction
	local expansionLeading, expansionFraction =
		string.match(string.format("%.30e", magnitude), "^(%d)%.?(%d*)e[%+%-]%d+$")
	local expansion = expansionLeading .. expansionFraction
	if string.sub(expansion, precision + 1, precision + 1) == "5" and
		string.sub(expansion, precision + 2) == string.rep("0", 30 - precision) then
		local halfEven = string.sub(expansion, 1, precision)
		if tonumber(string.sub(halfEven, -1)) % 2 == 1 then
			local carried
			halfEven, carried = combatIncrementDigits(halfEven)
			if carried then
				exponent = exponent + 1
				halfEven = "1"
			end
		end
		if tonumber(halfEven .. "e" .. tostring(exponent - #halfEven + 1)) == magnitude then
			digits = halfEven
		end
	end
	local text
	if magnitude < 1e-6 or magnitude >= 1e21 then
		local significand = string.sub(digits, 1, 1)
		local remainder = string.gsub(string.sub(digits, 2), "0+$", "")
		if remainder ~= "" then
			significand = significand .. "." .. remainder
		end
		text = significand .. "e" .. (exponent >= 0 and "+" or "-") .. tostring(math.abs(exponent))
	elseif exponent >= 0 then
		if #digits <= exponent + 1 then
			text = digits .. string.rep("0", exponent + 1 - #digits)
		else
			text = string.sub(digits, 1, exponent + 1) .. "." .. string.sub(digits, exponent + 2)
		end
	else
		text = "0." .. string.rep("0", -exponent - 1) .. digits
	end
	if string.find(text, "e", 1, true) == nil then
		local dot = string.find(text, ".", 1, true)
		if dot ~= nil then
			local whole = string.sub(text, 1, dot - 1)
			local trimmed = string.gsub(string.sub(text, dot + 1), "0+$", "")
			if trimmed == "" then
				text = whole
			else
				text = whole .. "." .. trimmed
			end
		end
	end
	if negative then
		return "-" .. text
	end
	return text
end

local function encode(value, depth, out)
	if depth > 64 then
		error("report nesting too deep")
	end
	local valueType = type(value)
	if valueType == "nil" then
		out[#out + 1] = "null"
		return
	end
	if valueType == "boolean" then
		out[#out + 1] = tostring(value)
		return
	end
	if valueType == "string" then
		out[#out + 1] = quote(value)
		return
	end
	if valueType == "number" then
		if value ~= value or value == math.huge or value == -math.huge then
			error("non-finite report number")
		end
		out[#out + 1] = combatNumberText(value)
		return
	end
	if valueType ~= "table" then
		error("report value type " .. valueType)
	end
	local count, maxIndex, sequence = 0, 0, true
	for key in pairs(value) do
		count = count + 1
		if type(key) ~= "number" or key < 1 or key ~= math.floor(key) then
			sequence = false
		elseif key > maxIndex then
			maxIndex = key
		end
	end
	if sequence and count > 0 and maxIndex == count then
		out[#out + 1] = "["
		for index = 1, count do
			if index > 1 then
				out[#out + 1] = ","
			end
			encode(value[index], depth + 1, out)
		end
		out[#out + 1] = "]"
		return
	end
	local seen, first = {}, true
	local keys = {}
	for key in pairs(value) do
		local text = tostring(key)
		if type(key) == "number" and key == math.floor(key) and math.abs(key) < 2 ^ 63 then
			text = string.format("%d", key)
		end
		if seen[text] then
			error("report key collision " .. text)
		end
		seen[text] = true
		keys[#keys + 1] = { key = key, text = text }
	end
	table.sort(keys, function(left, right) return left.text < right.text end)
	out[#out + 1] = "{"
	for _, entry in ipairs(keys) do
		if not first then
			out[#out + 1] = ","
		end
		first = false
		out[#out + 1] = quote(entry.text) .. ":"
		encode(value[entry.key], depth + 1, out)
	end
	out[#out + 1] = "}"
end

function combat_json_encode(value)
	local out = {}
	encode(value, 0, out)
	return table.concat(out)
end

local mrg = runtime.stream_module
mrg.install(math, runtime.stream)

package.path = ""
package.cpath = ""
package.loadlib = nil
dofile, loadfile, loadstring, load, debug = nil, nil, nil, nil, nil
os = combat_os
combat_os = nil
isClient = false
ngx = { ctx = { battle = {} } }
xyd = { tables = {} }
package.preload["socket"] = function()
	return { gettime = function() return input.os_time end }
end

local parser = {
	parse = function(name, callback)
		name = string.gsub(name, "%.lua$", "")
		runtime.parse_table(name, callback)
	end,
}
package.preload["lib.battle.app.common.tables.TableParser"] = function() return parser end
package.preload["app.common.tables.TableParser"] = function() return parser end

-- framework/functions.lua installs io.* helpers while loading; combat never calls them.
io = {}
require("framework.functions")
io = nil
require("app.common.enums")
require("app.common.const")
require("app.common.utils")
isClient = false
local cocos = require("lib.battle.framework.cocos")
class = cocos.class
import = cocos.import
require("app.common.tables.tables")
-- V6 Opt B2a: a warm (corpus_id, engine_abi) seeds the fresh job's xyd.tables
-- with proxies over the already-parsed class instances.
if runtime.seed_tables then
	runtime.seed_tables()
end
require("lib.battle.battleConfig"):new()
ngx.ctx.battle.battleType = xyd.BattleType.CreateReport

package.preload["lib.battle.app.model.Item"] = function() return require("app.model.Item") end
-- Reached only when a hero lacks params.spirit_item; snapshots always carry it.
package.preload["lib.spirit.spirit_item"] = function() return { new = deny("lib.spirit.spirit_item") } end
package.preload["lib.player.backpack"] = function()
	return {
		new = function(_, player_id)
			local player = input.players[tonumber(player_id)]
			if not player then
				error("COMBAT_ADAPTER_BACKPACK_UNFROZEN_PLAYER " .. tostring(player_id))
			end
			return { get_item_num = function(_, item_id) return player.books[tonumber(item_id)] or 0 end }
		end,
	}
end
package.preload["app.common.ui.SpineEffect"] = function() return require("lib.battle.BattleBaseNode") end

local scheduled, scheduled_id = nil, 0
package.preload["framework.scheduler"] = function()
	return {
		scheduleUpdateGlobal = function(fn)
			scheduled_id = scheduled_id + 1
			scheduled = { id = scheduled_id, fn = fn }
			return scheduled_id
		end,
		unscheduleGlobal = function(id)
			if scheduled and scheduled.id == id then
				scheduled = nil
			end
		end,
		scheduleGlobal = deny("framework.scheduler.scheduleGlobal"),
		performWithDelayGlobal = deny("framework.scheduler.performWithDelayGlobal"),
	}
end
function combat_next_frame()
	assert(scheduled, "COMBAT_DRIVER_NO_SCHEDULED_FRAME")
	scheduled.fn()
	runtime.frame_done()
end
package.preload["cjson"] = function()
	return { encode = combat_json_encode, decode = deny("cjson.decode") }
end

-- Recovered design viewport and list helper the engine reads from client globals.
local Node = require("lib.battle.BattleBaseNode")
xyd.list = require("app.common.list")
xyd.STAGE_WIDTH = xyd.tables.misc.designWidth
xyd.STAGE_HEIGHT = xyd.tables.misc.designHeight
xyd.UNLIMIT_STAGE_WIDTH = xyd.STAGE_WIDTH / 0.6
xyd.UNLIMIT_STAGE_HEIGHT = xyd.STAGE_HEIGHT / 0.6
-- The server-branch FighterModel never builds a header view, yet stock
-- ElementBoss.updateHpBar hides its bar unguarded and the next-wave path sets its count.
Node.headerView_ = { hpProgress_ = Node.new(), setCount = function() end }
local function node()
	local n = Node.new()
	function n:align(_, x, y)
		self:pos(x or 0, y or 0)
		return self
	end
	return n
end
display = { newNode = node, newColorLayer = function() return node() end, LEFT_BOTTOM = 0 }
cc = { c4b = function(r, g, b, a) return { r = r, g = g, b = b, a = a } end }
tolua = { isnull = function(v) return v == nil end }
transition = { stopTarget = function() end }

-- The scene player is attempt input, so it is bound when the driver begins.
local scene_player = {}
function combat_begin()
	scene_player.playerID = input.scene_player
end
-- Models a registered mode transform supplies for its engine branch (I8-2C).
combat_mode_models = {}
xyd.ModelManager = {
	get = function()
		return {
			loadModel = function(_, kind)
				if kind == xyd.ModelType.SELF_PLAYER then
					return scene_player
				end
				-- Every BattleCreateReport ctor loads it; only its result path reads it.
				if kind == xyd.ModelType.REGION_ARENA then
					return {}
				end
				local model = combat_mode_models[kind]
				if model then
					return model
				end
				error("COMBAT_ADAPTER_UNMATERIALIZED_MODEL " .. tostring(kind))
			end,
		}
	end,
}

-- C5A_COMBAT_COLLECTION_ATTR_OWNER_SCOPED_V1: the server branch leaves
-- NormalHero.selfPlayer nil; each owned hero sees its own owner's album.
local Hero = require("app.model.Hero")
local Pet = require("app.model.Pet")
-- Battle skills can clone an owned hero (Manchong's summonHeroMirror calls
-- Hero:populate with the source hero's params). The server branch has no global
-- selfPlayer, so bind the clone to its owner's album the same way model() does.
local function bindOwnerAlbum(hero)
	local player = tonumber(hero.playerID_ or 0)
	if player ~= 0 and hero.selfPlayer == nil and input.players[player] then
		hero.selfPlayer = { playerID = player, albumAttr = input.players[player].album }
	end
end
local originalPopulate = Hero.populate
function Hero.populate(hero, params)
	originalPopulate(hero, params)
	bindOwnerAlbum(hero)
	return hero
end
local function model(actor)
	if actor.kind == "PET" then
		local pet = Pet.new()
		pet:populate(actor.params)
		return pet
	end
	local hero = Hero.new()
	-- D23a: a monster or assist partner is the stock heroesB populateWithTableID(id).
	if actor.table_shaped then
		hero:populateWithTableID(actor.params.table_id)
		return hero
	end
	hero:populate(actor.params)
	if actor.player > 0 then
		hero.selfPlayer = { playerID = actor.player, albumAttr = input.players[actor.player].album }
	end
	return hero
end
function combat_models(actors)
	local out = {}
	for i, actor in ipairs(actors) do
		out[i] = model(actor)
	end
	return out
end

function combat_report_context()
	local collect, books = {}, {}
	for player, row in pairs(input.players) do
		local attrs, count = {}, 0
		for attr, value in ipairs(row.album) do
			attrs[tostring(attr)] = value
		end
		for _, quantity in pairs(row.books) do
			if quantity > 0 then
				count = count + 1
			end
		end
		collect[tostring(player)] = attrs
		books[tostring(player)] = count
	end
	return collect, books
end

function combat_evaluate_actors()
	local lists = { input.team_a, input.pets_a }
	for _, wave in ipairs(input.waves_b) do
		lists[#lists + 1] = wave
	end
	lists[#lists + 1] = input.pets_b
	local actors = {}
	for _, list in ipairs(lists) do
		for _, actor in ipairs(list) do
			actors[#actors + 1] = actor
		end
	end
	local totals = {}
	for i, m in ipairs(combat_models(actors)) do
		m:setupBattleAttrInfo()
		local row = {}
		for attr = 1, 49 do
			row[attr] = m:getBattleAttr(attr)
		end
		totals[i] = row
	end
	return totals
end
