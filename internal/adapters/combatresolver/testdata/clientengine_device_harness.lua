-- T0072 device facade harness: runs app.gxb.battle_device over a fake
-- cc.FileUtils whose tree is the materialized OTA release: the engine files and
-- the exact corpus bytes under app/gxb/battle_corpus. It emulates the Backend
-- hook: install the facade on the shipped runner/selftest, read the capability,
-- then run one wire job that carries prepared_input. A "compiled" tree serves
-- the corpus modules as LuaJIT bytecode, as the stock APK would.
-- usage: luajit clientengine_device_harness.lua <engine root> <plan.lua> <out.json> <source|compiled>
local engineRoot, planPath, outputPath, stockMode = assert(arg[1]), assert(arg[2]), assert(arg[3]), assert(arg[4])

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
	if data == nil then
		return nil
	end
	local relative = relativePath(path)
	local corpusModules = "app/gxb/battle_corpus/modules/"
	if stockMode == "compiled" and string.sub(relative, 1, #corpusModules) == corpusModules then
		return "\27LJ\2\n" .. data
	end
	return data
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

-- T0080: the capability probe must not decode the corpus tables on the stock
-- request path. Count the table loads the probe performs; the job run below
-- still loads every table it needs.
local tableLoads = 0
local deviceTables = device.tables
device.tables = function(name)
	tableLoads = tableLoads + 1
	return deviceTables(name)
end

local wire = {
	attempt_id = job.name,
	mode = "T0072_TEST",
	engine_abi = manifest and manifest.engine_abi or job.engine_abi,
	corpus_id = manifest and manifest.corpus_id or job.corpus_id,
	stream = job.stream,
	prepared_input = jsonShape(job.input),
}

local capability = selftest.capability == true
local capabilityTableLoads = tableLoads
local called, result = pcall(runner.run, wire)
if not called then
	writeFile(outputPath, encodeJSON({ capability = capability, capability_table_loads = capabilityTableLoads, thrown = tostring(result) }))
	os.exit(0)
end
writeFile(outputPath, encodeJSON({ capability = capability, capability_table_loads = capabilityTableLoads, result = result }))
