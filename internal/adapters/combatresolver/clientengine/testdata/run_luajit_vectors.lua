-- LuaJIT runner for the shared MRG32K3A_V1 known-answer harness.
-- usage: luajit [-joff] run_luajit_vectors.lua <module.lua> <vectors.json> <check.lua> <jit-on|jit-off>
local modulePath, jsonPath, harnessPath, mode = assert(arg[1]), assert(arg[2]), assert(arg[3]), assert(arg[4])
local wanted = mode == "jit-on"
assert(jit and jit.status, "this runner requires LuaJIT")
assert(jit.status() == wanted, "JIT state is not " .. tostring(wanted))

local jsonFile = assert(io.open(jsonPath, "rb"))
local source = jsonFile:read("*a")
jsonFile:close()
json_text = source
local before = {}
for key in pairs(_G) do before[key] = true end
local module = assert(loadfile(modulePath))()
for key in pairs(_G) do
  assert(before[key], "stream_mrg32k3a.lua defined global " .. tostring(key))
end
mrg32k3a = module
local result = assert(loadfile(harnessPath))()
if #result.failures > 0 then
  for _, failure in ipairs(result.failures) do
    io.stderr:write("FAIL ", failure, "\n")
  end
  os.exit(1)
end
print(string.format("MRG32K3A LuaJIT PASS: %d checks (%s)", result.checks, mode))
