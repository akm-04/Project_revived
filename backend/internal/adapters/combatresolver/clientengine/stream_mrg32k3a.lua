-- MRG32K3A_CLIENT_V1 generator and math.random adapter for the OTA client
-- battle engine (CLIENT_BATTLE_ROUTE_V3 ruling 13). The per-job seed is the six
-- words the server froze in the job; H = HMAC-SHA256(root, domain) is derived
-- server-side. Everything here is a local: loading this file defines no globals.
local mrg = {}

local firstModulus = 4294967087
local secondModulus = 4294944443
local multiplier12 = 1403580
local multiplier13 = -810728
local multiplier21 = 527612
local multiplier23 = -1370589
local maximumExactInteger = 9007199254740991
local maximumRandom = 2147483648
local maximumWidth = 2147483648
local highestWord = 4294967295

local streamMethods = {}
streamMethods.__index = streamMethods

local function fail()
  error("COMBAT_STREAM_ARGUMENT", 0)
end

local function toNumber(value)
  if type(value) == "number" then
    return value
  end
  if type(value) == "string" then
    return tonumber(value)
  end
  return nil
end

local function exactInteger(value)
  local number = toNumber(value)
  if number == nil or number ~= number then
    return nil
  end
  if number == math.huge or number == -math.huge then
    return nil
  end
  if math.floor(number) ~= number or math.abs(number) > maximumExactInteger then
    return nil
  end
  return number
end

-- uniform is the standard L'Ecuyer output in (0,1).
function mrg.uniform(first, second)
  local numerator = first - second
  if numerator <= 0 then
    numerator = numerator + firstModulus
  end
  return numerator / (firstModulus + 1)
end

-- new(seed) takes the six frozen uint32 words, oldest to newest per recurrence,
-- applies the modulus reduction and repairs an all-zero triple.
function mrg.new(seed)
  if type(seed) ~= "table" then
    fail()
  end
  local state = {}
  for index = 1, 6 do
    local word = seed[index]
    if type(word) ~= "number" or word ~= word or word < 0 or word > highestWord or math.floor(word) ~= word then
      fail()
    end
    state[index] = word
  end
  for index = 1, 3 do
    state[index] = state[index] % firstModulus
  end
  for index = 4, 6 do
    state[index] = state[index] % secondModulus
  end
  if state[1] == 0 and state[2] == 0 and state[3] == 0 then
    state[1], state[2], state[3] = 1, 1, 1
  end
  if state[4] == 0 and state[5] == 0 and state[6] == 0 then
    state[4], state[5], state[6] = 1, 1, 1
  end
  return setmetatable({seed = seed, state = state, draws = 0, reseeds = 0}, streamMethods)
end

-- step advances one draw and returns the two recurrence outputs.
function streamMethods:step()
  local state = self.state
  local first = (multiplier12 * state[2] + multiplier13 * state[1]) % firstModulus
  local second = (multiplier21 * state[6] + multiplier23 * state[4]) % secondModulus
  state[1], state[2], state[3] = state[2], state[3], first
  state[4], state[5], state[6] = state[5], state[6], second
  self.draws = self.draws + 1
  return first, second
end

-- next is math.random() without arguments.
function streamMethods:next()
  local first, second = self:step()
  return mrg.uniform(first, second)
end

-- adapter returns the math.random/randomseed pair bound to one stream. All
-- validation happens before the draw, so a refused call consumes nothing.
function mrg.adapter(stream)
  local adapter = {}
  function adapter.random(...)
    local count = select("#", ...)
    if count == 0 then
      return stream:next()
    end
    if count == 1 then
      local high = exactInteger((...))
      if high == nil or high < 1 or high > maximumRandom then
        fail()
      end
      return 1 + math.floor(stream:next() * high)
    end
    if count == 2 then
      local low, high = ...
      local lowInteger = exactInteger(low)
      local highInteger = exactInteger(high)
      if lowInteger == nil or highInteger == nil or highInteger < lowInteger or highInteger - lowInteger >= maximumWidth then
        fail()
      end
      return lowInteger + math.floor(stream:next() * (highInteger - lowInteger + 1))
    end
    fail()
  end
  function adapter.randomseed(seed)
    if exactInteger(seed) == nil then
      fail()
    end
    stream.reseeds = stream.reseeds + 1
  end
  return adapter
end

-- install replaces math.random and math.randomseed on the per-job math copy.
function mrg.install(mathTable, stream)
  local adapter = mrg.adapter(stream)
  mathTable.random = adapter.random
  mathTable.randomseed = adapter.randomseed
  return adapter
end

return mrg
