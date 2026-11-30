-- GXB_CLIENT_ENGINE_V1 MRG32K3A known-answer self-test (CLIENT_BATTLE_ROUTE_V3
-- ruling 13). It runs the committed vectors against the copied stream module in
-- a throwaway environment at engine start. A failure is a capability failure:
-- no job may run on an engine that answers the vectors wrongly.
local selftestModule = {}

local minimumChecks = 300

local function compile(source, name, environment)
	local chunk, failure = loadstring(source, name)
	if not chunk then
		error(name .. ": " .. tostring(failure), 0)
	end
	setfenv(chunk, environment)
	return chunk
end

function selftestModule.run(host)
	local environment = host.env.create({ os_time = 0 })
	environment.mrg32k3a = compile(host.read("app/gxb/battle/stream_mrg32k3a.lua"), "stream_mrg32k3a.lua", environment)()
	environment.json_text = host.read("app/gxb/battle/selftest_vectors.json")
	local check = compile(host.read("app/gxb/battle/selftest_check.lua"), "mrg32k3a_check.lua", environment)
	local ok, result = pcall(check)
	if not ok then
		return false, tostring(result)
	end
	if type(result) ~= "table" or type(result.failures) ~= "table" then
		return false, "self-test returned no failure list"
	end
	if #result.failures > 0 then
		return false, table.concat(result.failures, "; ")
	end
	if type(result.checks) ~= "number" or result.checks < minimumChecks then
		return false, "self-test ran too few checks"
	end
	return true
end

return selftestModule
