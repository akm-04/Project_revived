-- GXB_CLIENT_ENGINE_V3 module loader (CLIENT_BATTLE_ROUTE_V3 ruling 8).
-- The stock battle modules and the copied engine modules are compiled once per
-- process and (corpus_id, engine_abi, module): the live VM keeps each chunk's
-- string.dump bytecode outside every job environment, and each job loads that
-- bytecode into a fresh function with setfenv, so the parser runs once per
-- module and every job still gets fresh globals, classes and tables. A
-- different corpus_id or engine_abi drops the whole cache, so one corpus is
-- resident at a time. There is no fallback to the live require, package.loaded
-- or package.preload: the only caches are the job environment's package table
-- and this compiled-chunk table.
local loaderModule = {}

local byteOrderMark = string.char(239, 187, 191)
local compiledChunkByte = string.char(27)
local transformRoot = "app/gxb/battle/transforms/"

local compiledCache = { corpus_id = nil, engine_abi = nil, modules = {} }

local function cacheFor(corpusID, engineABI)
	if compiledCache.corpus_id ~= corpusID or compiledCache.engine_abi ~= engineABI then
		compiledCache = { corpus_id = corpusID, engine_abi = engineABI, modules = {} }
	end
	return compiledCache
end

local function loadFailure(message)
	error("GXB_BATTLE_LOAD_ERROR " .. message, 0)
end

-- A stock chunk or an engine file that arrives as LuaJIT bytecode cannot be
-- the corpus source the manifest's corpus_id pins (the device facade refuses
-- it before sending a header); a BOM is stripped as the phone's files carry.
local function preparedSource(source, label)
	if string.sub(source, 1, #byteOrderMark) == byteOrderMark then
		source = string.sub(source, #byteOrderMark + 1)
	end
	if string.sub(source, 1, 1) == compiledChunkByte then
		loadFailure("compiled chunk " .. label)
	end
	return source
end

-- compileCached returns a fresh function for this job: bytecode for a module
-- already compiled for this corpus and ABI, or one parse of source() on a
-- miss. The source provider is not called on a hit, so a warm job does not
-- re-read the release tree.
local function compileCached(cache, key, label, source)
	local bytecode = cache.modules[key]
	if bytecode ~= nil then
		local chunk, failure = loadstring(bytecode, label)
		if not chunk then
			loadFailure(label .. ": " .. tostring(failure))
		end
		return chunk
	end
	local text = source()
	if text == nil then
		loadFailure(label .. " is not available")
	end
	local chunk, failure = loadstring(preparedSource(text, label), label)
	if not chunk then
		loadFailure(label .. ": " .. tostring(failure))
	end
	cache.modules[key] = string.dump(chunk)
	return chunk
end

function loaderModule.new(options)
	local environment = options.environment
	local engineModules = options.engine_modules or {}
	local stockModules = options.modules or {}
	local read = options.read
	local readStock = options.read_stock
	local packageTable = assert(environment.package, "job environment has no package table")
	local cache = cacheFor(options.corpus_id, options.engine_abi)

	local function attach(chunk)
		setfenv(chunk, environment)
		return chunk
	end

	local function compileEngine(name)
		local path = engineModules[name]
		if not path then
			loadFailure("engine module " .. name .. " is not in the manifest")
		end
		return attach(compileCached(cache, "engine:" .. name, name, function() return read(path) end))
	end

	local function compileStock(name)
		return attach(compileCached(cache, "stock:" .. name, name, function() return readStock(name) end))
	end

	local function run(chunk, name, ...)
		local results = { pcall(chunk, ...) }
		if not results[1] then
			loadFailure(name .. ": " .. tostring(results[2]))
		end
		return unpack(results, 2)
	end

	local function requireModule(name)
		local loaded = packageTable.loaded
		if loaded[name] ~= nil then
			return loaded[name]
		end
		local preloaded = packageTable.preload[name]
		if preloaded then
			local value = run(preloaded, "preload " .. name, name)
			if value == nil then
				value = true
			end
			loaded[name] = value
			return value
		end
		local value
		if engineModules[name] then
			value = run(compileEngine(name), "engine module " .. name)
		elseif stockModules[name] then
			value = run(compileStock(name), "stock module " .. name, name)
		else
			loadFailure("module " .. name .. " is not in the allowlist")
		end
		if value == nil then
			value = true
		end
		loaded[name] = value
		return value
	end

	local function executeEngine(name, ...)
		return run(compileEngine(name), "engine module " .. name, ...)
	end

	local function executeTransform(id)
		local label = "transform " .. id
		local chunk = attach(compileCached(cache, "transform:" .. id, label, function()
			local source = read(transformRoot .. id .. ".lua")
			if not source then
				loadFailure(label .. ": engine file " .. transformRoot .. id .. ".lua")
			end
			return string.format("combat_transforms[%q] = (function()\n%s\nend)()", id, source)
		end))
		return run(chunk, label)
	end

	return {
		require = requireModule,
		load_engine = compileEngine,
		execute_engine = executeEngine,
		execute_transform = executeTransform,
	}
end

return loaderModule
