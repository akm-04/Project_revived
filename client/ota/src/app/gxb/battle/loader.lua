-- GXB_CLIENT_ENGINE_V2 module loader (CLIENT_BATTLE_ROUTE_V3 ruling 8).
-- Each job compiles its own chunks: the stock battle modules come through the
-- host's open(name) as fresh functions, and the copied engine modules come
-- through read(path). There is no fallback to the live require, package.loaded
-- or package.preload: the only caches are the job environment's package table.
local loaderModule = {}

local function loadFailure(message)
	error("GXB_BATTLE_LOAD_ERROR " .. message, 0)
end

function loaderModule.new(options)
	local environment = options.environment
	local engineModules = options.engine_modules or {}
	local stockModules = options.modules or {}
	local read = options.read
	local open = options.open
	local packageTable = assert(environment.package, "job environment has no package table")

	local function compile(source, name)
		local chunk, failure = loadstring(source, name)
		if not chunk then
			loadFailure(name .. ": " .. tostring(failure))
		end
		setfenv(chunk, environment)
		return chunk
	end

	local function engineSource(path)
		local source = read(path)
		if not source then
			loadFailure("engine file " .. path)
		end
		return source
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
		local path = engineModules[name]
		if path then
			value = run(compile(engineSource(path), name), "engine module " .. name)
		elseif stockModules[name] then
			local chunk = open(name)
			if not chunk then
				loadFailure("stock module " .. name)
			end
			setfenv(chunk, environment)
			value = run(chunk, "stock module " .. name, name)
		else
			loadFailure("module " .. name .. " is not in the allowlist")
		end
		if value == nil then
			value = true
		end
		loaded[name] = value
		return value
	end

	local function loadEngine(name)
		local path = engineModules[name]
		if not path then
			loadFailure("engine module " .. name .. " is not in the manifest")
		end
		return compile(engineSource(path), name)
	end

	local function executeEngine(name, ...)
		return run(loadEngine(name), "engine module " .. name, ...)
	end

	local function executeTransform(id, source)
		local wrapper = string.format("combat_transforms[%q] = (function()\n%s\nend)()", id, source)
		return run(compile(wrapper, "transform " .. id), "transform " .. id)
	end

	return {
		require = requireModule,
		load_engine = loadEngine,
		execute_engine = executeEngine,
		execute_transform = executeTransform,
	}
end

return loaderModule
