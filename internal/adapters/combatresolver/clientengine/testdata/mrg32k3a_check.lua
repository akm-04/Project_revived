-- Known-answer harness for MRG32K3A_CLIENT_V1. Both the Go test (gopher-lua)
-- and the LuaJIT runner load this file, set the globals mrg32k3a (the module)
-- and json_text (the committed vectors), then read the returned table
-- {checks = n, failures = {...}}. It defines no globals.
local mrg = assert(mrg32k3a, "mrg32k3a module missing")
local source = assert(json_text, "json_text missing")

local function parseJson(text)
  local position = 1
  local function skipSpace()
    while true do
      local byte = text:sub(position, position)
      if byte == " " or byte == "\t" or byte == "\n" or byte == "\r" then
        position = position + 1
      else
        return
      end
    end
  end
  local parseValue
  local function parseString()
    position = position + 1
    local parts = {}
    while true do
      local byte = text:sub(position, position)
      if byte == "" then
        error("unterminated JSON string")
      end
      if byte == '"' then
        position = position + 1
        return table.concat(parts)
      end
      if byte == "\\" then
        local escape = text:sub(position + 1, position + 1)
        local simple = {['"'] = '"', ["\\"] = "\\", ["/"] = "/", b = "\b", f = "\f", n = "\n", r = "\r", t = "\t"}
        if escape == "u" then
          parts[#parts + 1] = string.char(tonumber(text:sub(position + 2, position + 5), 16) % 256)
          position = position + 6
        else
          parts[#parts + 1] = assert(simple[escape], "bad JSON escape")
          position = position + 2
        end
      else
        parts[#parts + 1] = byte
        position = position + 1
      end
    end
  end
  local function parseNumber()
    local start = position
    while true do
      local byte = text:sub(position, position)
      if byte == "-" or byte == "+" or byte == "." or byte == "e" or byte == "E" or (byte >= "0" and byte <= "9") then
        position = position + 1
      else
        break
      end
    end
    return tonumber(text:sub(start, position - 1))
  end
  local function parseArray()
    position = position + 1
    local array = {}
    skipSpace()
    if text:sub(position, position) == "]" then
      position = position + 1
      return array
    end
    while true do
      array[#array + 1] = parseValue()
      skipSpace()
      local separator = text:sub(position, position)
      position = position + 1
      if separator == "]" then
        return array
      end
      assert(separator == ",", "expected comma in array")
    end
  end
  local function parseObject()
    position = position + 1
    local object = {}
    skipSpace()
    if text:sub(position, position) == "}" then
      position = position + 1
      return object
    end
    while true do
      skipSpace()
      local key = parseString()
      skipSpace()
      assert(text:sub(position, position) == ":", "expected colon")
      position = position + 1
      object[key] = parseValue()
      skipSpace()
      local separator = text:sub(position, position)
      position = position + 1
      if separator == "}" then
        return object
      end
      assert(separator == ",", "expected comma in object")
    end
  end
  parseValue = function()
    skipSpace()
    local byte = text:sub(position, position)
    if byte == "{" then
      return parseObject()
    end
    if byte == "[" then
      return parseArray()
    end
    if byte == '"' then
      return parseString()
    end
    if text:sub(position, position + 3) == "true" then
      position = position + 4
      return true
    end
    if text:sub(position, position + 4) == "false" then
      position = position + 5
      return false
    end
    if text:sub(position, position + 3) == "null" then
      position = position + 4
      return nil
    end
    return parseNumber()
  end
  local value = parseValue()
  skipSpace()
  assert(position > #text, "trailing JSON source")
  return value
end

local document = parseJson(source)
local checks = 0
local failures = {}

local function expect(condition, name, detail)
  checks = checks + 1
  if not condition then
    failures[#failures + 1] = name .. (detail ~= nil and (": " .. tostring(detail)) or "")
  end
end

local function sameFloat(actual, encoded)
  return actual == tonumber(encoded)
end

local function runVectors()
  for _, run in ipairs(document.runs) do
    local stream = mrg.new(run.seed_words)
    local expectedByStep = {}
    for _, checkpoint in ipairs(run.checkpoints) do
      expectedByStep[checkpoint.step] = checkpoint
    end
    local million = run.million
    local sumFirst, sumSecond = 0, 0
    local lastFirst, lastSecond
    for step = 1, million.steps do
      local first, second = stream:step()
      sumFirst = sumFirst + first
      sumSecond = sumSecond + second
      local checkpoint = expectedByStep[step]
      if checkpoint ~= nil then
        expect(first == checkpoint.first, run.name .. " step " .. step .. " first", first)
        expect(second == checkpoint.second, run.name .. " step " .. step .. " second", second)
        expect(sameFloat(mrg.uniform(first, second), checkpoint.u), run.name .. " step " .. step .. " u", checkpoint.u)
      end
      lastFirst, lastSecond = first, second
    end
    expect(sumFirst == million.sum_first, run.name .. " sum_first", sumFirst)
    expect(sumSecond == million.sum_second, run.name .. " sum_second", sumSecond)
    expect(lastFirst == million.first, run.name .. " million first", lastFirst)
    expect(lastSecond == million.second, run.name .. " million second", lastSecond)
    expect(sameFloat(mrg.uniform(lastFirst, lastSecond), million.u), run.name .. " million u", million.u)
    expect(stream.draws == million.steps, run.name .. " draws", stream.draws)
  end
end

local function argumentValue(argument)
  if argument.kind == "number" then
    return argument.value
  end
  if argument.kind == "string" then
    return argument.value
  end
  if argument.kind == "nan" then
    return 0 / 0
  end
  if argument.kind == "infinity" then
    return (1 / 0) * argument.value
  end
  error("unknown argument kind " .. tostring(argument.kind))
end

local function runCases()
  for _, case in ipairs(document.cases) do
    local stream = mrg.new(case.seed_words)
    local adapter = mrg.adapter(stream)
    for index, operation in ipairs(case.operations) do
      local name = case.name .. " operation " .. index .. " " .. operation.op
      local values = {}
      local count = 0
      for _, argument in ipairs(operation.args or {}) do
        count = count + 1
        values[count] = argumentValue(argument)
      end
      local ok, result
      if operation.op == "randomseed" then
        ok, result = pcall(function() return adapter.randomseed(unpack(values, 1, count)) end)
      else
        ok, result = pcall(function() return adapter.random(unpack(values, 1, count)) end)
      end
      local wanted = operation.expect
      if wanted.error ~= nil then
        expect(not ok and tostring(result):find(wanted.error, 1, true) ~= nil, name .. " error", result)
      elseif wanted.u ~= nil then
        expect(ok and sameFloat(result, wanted.u), name .. " u", result)
      elseif wanted.value ~= nil then
        expect(ok and result == wanted.value, name .. " value", result)
      else
        expect(ok, name .. " accepted", result)
      end
      expect(stream.draws == wanted.draws, name .. " draws", stream.draws)
      expect(stream.reseeds == wanted.reseeds, name .. " reseeds", stream.reseeds)
    end
    expect(stream.draws == case.final.draws, case.name .. " final draws", stream.draws)
    expect(stream.reseeds == case.final.reseeds, case.name .. " final reseeds", stream.reseeds)
  end
end

runVectors()
runCases()
return {checks = checks, failures = failures}
