-- T0135 detmath oracle: loads the phone's detmath source under LuaJIT with
-- JIT off and prints every result with 17 significant digits, which parse
-- back to the exact double on the Go side.
-- usage: luajit -joff detmath_oracle.lua <detmath.lua> <plan.lua>
local modulePath, planPath = assert(arg[1]), assert(arg[2])
local plan = assert(loadfile(planPath))()
local detmath = assert(loadfile(modulePath))()

local function emit(name, value)
	io.write(name, "\t", string.format("%.17g", value), "\n")
end

for _, vector in ipairs(plan.pow) do
	emit("pow", detmath.pow(vector[1], vector[2]))
end
for _, value in ipairs(plan.log) do
	emit("log", detmath.log(value))
end
for _, vector in ipairs(plan.atan2) do
	emit("atan2", detmath.atan2(vector[1], vector[2]))
end
