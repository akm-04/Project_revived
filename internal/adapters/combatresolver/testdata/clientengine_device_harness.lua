-- T0071 device facade harness: runs app.gxb.battle_device over a fake
-- cc.FileUtils whose stock modules and data tables come from the pinned corpus
-- export, exactly where the real device's game tree supplies them. It emulates
-- the Backend hook: install the facade on the shipped runner/selftest, read the
-- capability, then run one wire job that carries prepared_input.
-- usage: luajit clientengine_device_harness.lua <engine root> <corpus root> <plan.lua> <out.json> <source|compiled>
local engineRoot, corpusRoot, planPath, outputPath, stockMode = assert(arg[1]), assert(arg[2]), assert(arg[3]), assert(arg[4]), assert(arg[5])

local open = io.open
local backslash = string.char(92)
local quoteMark = string.char(34)

local function readFile(path)
	local file = open(path, "rb")
	if not file then
		return nil
	end
	local data = file:read("*a")
	file:close()
	return data
end

local function writeFile(path, data)
	local file = assert(open(path, "wb"))
	file:write(data)
	file:close()
end

local function tokens(data)
	local position = 1
	return function()
		local colon = data:find(":", position, true)
		if not colon then
			return nil
		end
		local length = tonumber(data:sub(position, colon - 1))
		local value = data:sub(colon + 1, colon + length)
		position = colon + length + 1
		return value
	end
end

local base64Alphabet = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/"

local function base64(data)
	local out = {}
	local length = #data
	local index = 1
	while index <= length do
		local first = string.byte(data, index)
		local second = string.byte(data, index + 1)
		local third = string.byte(data, index + 2)
		local number = first * 65536 + (second or 0) * 256 + (third or 0)
		local firstIndex = math.floor(number / 262144) % 64 + 1
		local secondIndex = math.floor(number / 4096) % 64 + 1
		out[#out + 1] = string.sub(base64Alphabet, firstIndex, firstIndex)
			.. string.sub(base64Alphabet, secondIndex, secondIndex)
			.. (second ~= nil and string.sub(base64Alphabet, math.floor(number / 64) % 64 + 1, math.floor(number / 64) % 64 + 1) or "=")
			.. (third ~= nil and string.sub(base64Alphabet, number % 64 + 1, number % 64 + 1) or "=")
		index = index + 3
	end
	return table.concat(out)
end

local function luaQuote(value)
	local escaped = value:gsub("[%c" .. backslash .. quoteMark .. "]", function(character)
		if character == quoteMark then
			return backslash .. quoteMark
		end
		if character == backslash then
			return backslash .. backslash
		end
		if character == "\n" then
			return backslash .. "n"
		end
		if character == "\r" then
			return backslash .. "r"
		end
		return string.format(backslash .. "%03d", character:byte())
	end)
	return quoteMark .. escaped .. quoteMark
end

local indexedTables = { monster = true, partner = true, super_partner = true, activity_partner = true, pet = true }
local textTables = { item = true, model_points = true, battle_config = true, skill = true, buff = true }

local tableSources = {}

local function sortedFields(row)
	local fields = {}
	for field in pairs(row) do
		fields[#fields + 1] = field
	end
	table.sort(fields)
	return fields
end

-- Converts a corpus .tbl into the stock data/tables/<name>.lua form: base64 of
-- the indexed chunk, base64 of the header+TSV text, or a generated table.
local function tableSource(name)
	if tableSources[name] ~= nil then
		return tableSources[name]
	end
	local data = readFile(corpusRoot .. "/tables/" .. name .. ".tbl")
	if data == nil then
		return nil
	end
	local nextToken = tokens(data)
	local kind = nextToken()
	local keys = nil
	if kind == "INDEXED" then
		keys = {}
		for _ = 1, tonumber(nextToken()) do
			local field = nextToken()
			keys[field] = tonumber(nextToken())
		end
	end
	local rows = {}
	local headers = nil
	for _ = 1, tonumber(nextToken()) do
		local row = {}
		if kind == "INDEXED" then
			for index = 1, tonumber(nextToken()) do
				row[index] = nextToken()
			end
		else
			for _ = 1, tonumber(nextToken()) do
				local field = nextToken()
				row[field] = nextToken()
			end
		end
		rows[#rows + 1] = row
	end
	if kind ~= "INDEXED" and rows[1] ~= nil then
		headers = sortedFields(rows[1])
		-- The stock parser trims every line with xyd.trimString, so an empty
		-- first column would lose its leading tab and shift the row. Lead with
		-- a column that is non-empty in every row (id when present).
		local lead = nil
		for _, field in ipairs(headers) do
			local always = field == "id"
			if not always then
				always = true
				for _, candidate in ipairs(rows) do
					if candidate[field] == nil or candidate[field] == "" then
						always = false
						break
					end
				end
			end
			if always then
				lead = field
				break
			end
		end
		if lead ~= nil then
			for index, field in ipairs(headers) do
				if field == lead then
					table.remove(headers, index)
					table.insert(headers, 1, lead)
					break
				end
			end
		end
	end
	local source
	if indexedTables[name] then
		local parts = { "local table = {}", "table.keys = {" }
		for _, field in ipairs(sortedFields(keys)) do
			parts[#parts + 1] = string.format("%s = %d,", field, keys[field])
		end
		parts[#parts + 1] = "}"
		parts[#parts + 1] = "table.rows = {"
		for index, values in ipairs(rows) do
			parts[#parts + 1] = "[" .. index .. "] = {"
			for _, value in ipairs(values) do
				parts[#parts + 1] = luaQuote(value) .. ","
			end
			parts[#parts + 1] = "},"
		end
		parts[#parts + 1] = "}"
		parts[#parts + 1] = "return table"
		source = 'return "' .. base64(table.concat(parts, "\n")) .. '"\n'
	elseif textTables[name] then
		local lines = { "", table.concat(headers or {}, "\t") }
		for _, row in ipairs(rows) do
			local values = {}
			for index, field in ipairs(headers or {}) do
				values[index] = string.gsub(row[field] or "", "\n", "::")
			end
			lines[#lines + 1] = table.concat(values, "\t")
		end
		source = 'return "' .. base64(table.concat(lines, "\n") .. "\n") .. '"\n'
	else
		local parts = { "return {", "keys = {" }
		for _, field in ipairs(headers or {}) do
			parts[#parts + 1] = luaQuote(field) .. ","
		end
		parts[#parts + 1] = "},"
		parts[#parts + 1] = "rows = {"
		for _, row in ipairs(rows) do
			parts[#parts + 1] = "{"
			for _, field in ipairs(headers or {}) do
				parts[#parts + 1] = luaQuote(string.gsub(row[field] or "", "\n", "::")) .. ","
			end
			parts[#parts + 1] = "},"
		end
		parts[#parts + 1] = "},"
		parts[#parts + 1] = "}"
		source = table.concat(parts, "\n") .. "\n"
	end
	tableSources[name] = source
	return source
end

local function moduleSource(path)
	local name = string.gsub(string.gsub(path, "/", "."), "%.lua$", "")
	local source = readFile(corpusRoot .. "/modules/" .. name .. ".lua")
	if source == nil then
		return nil
	end
	if stockMode == "compiled" then
		return "\27LJ\2\n" .. source
	end
	return source
end

local function resolvePath(path)
	if string.sub(path, 1, 1) == "/" then
		return path
	end
	return engineRoot .. "/" .. path
end

local function relativePath(path)
	local prefix = engineRoot .. "/"
	if string.sub(path, 1, #prefix) == prefix then
		return string.sub(path, #prefix + 1)
	end
	if string.sub(path, 1, 2) == "./" then
		return string.sub(path, 3)
	end
	return path
end

local function deviceContents(path)
	local data = readFile(resolvePath(path))
	if data ~= nil then
		return data
	end
	local relative = relativePath(path)
	local tableName = string.match(relative, "^data/tables/([^/]+)%.lua$")
	if tableName ~= nil then
		return tableSource(tableName)
	end
	if string.sub(relative, 1, #"app/gxb/battle/") == "app/gxb/battle/" then
		return nil
	end
	return moduleSource(relative)
end

local fileUtils = {
	getStringFromFile = function(_, path)
		local data = deviceContents(path)
		if data == nil then
			return ""
		end
		return data
	end,
	isFileExist = function(_, path)
		return deviceContents(path) ~= nil
	end,
}

cc = {
	FileUtils = {
		getInstance = function()
			return fileUtils
		end,
	},
}

package.path = engineRoot .. "/?.lua;" .. package.path

local function jsonShape(value)
	if type(value) ~= "table" then
		return value
	end
	local count, maximum = 0, 0
	for key in pairs(value) do
		count = count + 1
		if type(key) == "number" and key > maximum then
			maximum = key
		end
	end
	local sequence = count > 0 and maximum == count
	local shaped = {}
	for key, item in pairs(value) do
		local shapedKey = key
		if not sequence and type(key) == "number" then
			shapedKey = string.format("%d", key)
		end
		shaped[shapedKey] = jsonShape(item)
	end
	return shaped
end

local function quote(value)
	return '"' .. value:gsub("[%c" .. backslash .. quoteMark .. "]", function(character)
		if character == quoteMark then
			return backslash .. quoteMark
		end
		if character == backslash then
			return backslash .. backslash
		end
		return string.format(backslash .. "u%04x", character:byte())
	end) .. '"'
end

local function encode(value, depth, out)
	if depth > 64 then
		error("harness nesting too deep")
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
		out[#out + 1] = string.format("%.17g", value)
		return
	end
	if valueType ~= "table" then
		error("harness value type " .. valueType)
	end
	local count, maximum, sequence = 0, 0, true
	for key in pairs(value) do
		count = count + 1
		if type(key) ~= "number" or key < 1 or key ~= math.floor(key) then
			sequence = false
		elseif key > maximum then
			maximum = key
		end
	end
	if sequence and count > 0 and maximum == count then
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
	out[#out + 1] = "{"
	for key, item in pairs(value) do
		local text = tostring(key)
		if seen[text] then
			error("harness key collision " .. text)
		end
		seen[text] = true
		if not first then
			out[#out + 1] = ","
		end
		first = false
		out[#out + 1] = quote(text) .. ":"
		encode(item, depth + 1, out)
	end
	out[#out + 1] = "}"
end

local function encodeJSON(value)
	local out = {}
	encode(value, 0, out)
	return table.concat(out)
end

local manifestChunk = loadfile(engineRoot .. "/app/gxb/battle/manifest.lua")
local manifest = manifestChunk and manifestChunk() or nil
local plan = assert(loadfile(planPath))()
local job = assert(plan.jobs[1], "plan has no jobs")

local selftest = require("app.gxb.battle.selftest")
local runner = require("app.gxb.battle.runner")
local device = require("app.gxb.battle_device")
device.install(runner, selftest)

local wire = {
	attempt_id = job.name,
	mode = "T0071_TEST",
	engine_abi = manifest and manifest.engine_abi or job.engine_abi,
	corpus_id = manifest and manifest.corpus_id or job.corpus_id,
	stream = job.stream,
	prepared_input = jsonShape(job.input),
}

local capability = selftest.capability == true
local called, result = pcall(runner.run, wire)
if not called then
	writeFile(outputPath, encodeJSON({ capability = capability, thrown = tostring(result) }))
	os.exit(0)
end
writeFile(outputPath, encodeJSON({ capability = capability, result = result }))
