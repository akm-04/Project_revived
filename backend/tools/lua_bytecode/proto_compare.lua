-- Prototype-level comparison of two Lua chunks with order-insensitive
-- classification of constant sets and opcode sequences.
-- stdin: "relpath<TAB>textpath<TAB>dumppath". Output TSV per file.
local jutil = require("jit.util")
local band = require("bit").band
local funcinfo, funcbc, funck = jutil.funcinfo, jutil.funcbc, jutil.funck

local file = nil

local function numberKey(value)
  if value ~= value then return "nan" end
  if value == math.huge then return "inf" end
  if value == -math.huge then return "-inf" end
  if value == 0 then return 1 / value < 0 and "-0" or "0" end
  return string.format("%.17g", value)
end

local function tableKey(value, depth)
  if depth > 8 then return "<deep>" end
  local parts = {}
  for key, item in pairs(value) do
    parts[#parts + 1] = type(key) .. ":" .. valueKey(key, depth + 1) .. "=" .. valueKey(item, depth + 1)
  end
  table.sort(parts)
  return "{" .. table.concat(parts, "|") .. "}"
end

function valueKey(value, depth)
  local kind = type(value)
  if kind == "string" then return "s:" .. value end
  if kind == "number" then return "n:" .. numberKey(value) end
  if kind == "boolean" then return "b:" .. tostring(value) end
  if kind == "nil" then return "nil" end
  if kind == "table" then return "t:" .. tableKey(value, depth or 0) end
  if kind == "proto" then return "proto" end
  return kind .. ":" .. tostring(value)
end

-- funcinfo.bytecodes counts one slot past the last readable instruction.
local function instructionCount(fn)
  local count = 0
  for pc = 1, 1000000000 do
    local ins = funcbc(fn, pc)
    if not ins then break end
    count = count + 1
  end
  return count
end

local function opcodeSequence(fn, count)
  local pieces = {}
  for pc = 1, count do
    local ins = funcbc(fn, pc)
    pieces[pc] = string.char(band(ins, 0xff))
  end
  return table.concat(pieces)
end

local function constantKeys(fn, info)
  local keys = {}
  for gcIndex = 1, info.gcconsts do
    local value = funck(fn, -gcIndex)
    keys[#keys + 1] = valueKey(value)
  end
  table.sort(keys)
  return table.concat(keys, "\1")
end

local function numberKeys(fn, info)
  local keys = {}
  for index = 0, info.nconsts - 1 do
    keys[#keys + 1] = numberKey(funck(fn, index))
  end
  table.sort(keys)
  return table.concat(keys, "\1")
end

local function compareProto(left, right, path)
  file.protos = file.protos + 1
  local li, ri = funcinfo(left), funcinfo(right)
  local shapeDiffer = false
  if li.params ~= ri.params then shapeDiffer = true; file.paramDiff = file.paramDiff + 1 end
  if (li.isvararg and true or false) ~= (ri.isvararg and true or false) then
    shapeDiffer = true
    file.varargDiff = file.varargDiff + 1
  end
  if li.upvalues ~= ri.upvalues then shapeDiffer = true; file.uvDiff = file.uvDiff + 1 end
  if li.stackslots ~= ri.stackslots then
    shapeDiffer = true
    file.slotDiff = file.slotDiff + 1
    local delta = ri.stackslots - li.stackslots
    file.slotDelta[delta] = (file.slotDelta[delta] or 0) + 1
  end
  local ln, rn = instructionCount(left), instructionCount(right)
  if ln ~= rn then shapeDiffer = true; file.nbcDiff = file.nbcDiff + 1 end

  local instructionDiffer = false
  local opcodeDiffer = false
  local common = math.min(ln, rn)
  file.insCompared = file.insCompared + common
  for pc = 1, common do
    local lins, lm = funcbc(left, pc)
    local rins, rm = funcbc(right, pc)
    if lins ~= rins or lm ~= rm then
      file.insDiff = file.insDiff + 1
      instructionDiffer = true
      if lm ~= rm or band(lins, 0xff) ~= band(rins, 0xff) then opcodeDiffer = true end
      if not file.first and file.firstOrdered then
        file.first = string.format("%s|instruction|pc %d %08x/%04x vs %08x/%04x", path, pc,
          lins, lm, rins, rm)
      end
    end
  end
  file.opcodeDiffer = file.opcodeDiffer or opcodeDiffer
  local opcodeEqual = false
  if ln == rn then
    opcodeEqual = opcodeSequence(left, ln) == opcodeSequence(right, rn)
  end
  if not opcodeEqual then file.opcodeSequenceDiffer = true end

  local constantDiffer = false
  local commonNumbers = math.min(li.nconsts, ri.nconsts)
  for index = 0, commonNumbers - 1 do
    if numberKey(funck(left, index)) ~= numberKey(funck(right, index)) then
      file.numDiff = file.numDiff + 1
      constantDiffer = true
    end
  end
  if li.nconsts ~= ri.nconsts then
    constantDiffer = true
    shapeDiffer = true
    file.knumCountDiff = file.knumCountDiff + 1
  end
  local numbersEqual = li.nconsts == ri.nconsts and numberKeys(left, li) == numberKeys(right, ri)
  if not numbersEqual then file.numberSetDiffer = true end

  local commonGc = math.min(li.gcconsts, ri.gcconsts)
  for gcIndex = 1, commonGc do
    local lv, rv = funck(left, -gcIndex), funck(right, -gcIndex)
    local lt, rt = type(lv), type(rv)
    if lt ~= rt or valueKey(lv) ~= valueKey(rv) then
      file.gcDiff = file.gcDiff + 1
      constantDiffer = true
    end
    if lt == "proto" and rt == "proto" then
      compareProto(lv, rv, path .. "." .. gcIndex)
    end
  end
  if li.gcconsts ~= ri.gcconsts then
    shapeDiffer = true
    file.kgcCountDiff = file.kgcCountDiff + 1
    constantDiffer = true
  end
  local constantsEqual = li.gcconsts == ri.gcconsts and constantKeys(left, li) == constantKeys(right, ri)
  if not constantsEqual then file.constantSetDiffer = true end

  if constantDiffer then file.protosGcDiff = file.protosGcDiff + 1 end
  if shapeDiffer then file.protosShapeDiff = file.protosShapeDiff + 1 end
  if instructionDiffer then file.protosInsDiff = file.protosInsDiff + 1 end
  if shapeDiffer or instructionDiffer or constantDiffer then file.protosDiffer = file.protosDiffer + 1 end
end

for line in io.lines() do
  local rel, textpath, dumppath = line:match("^(.-)\t(.-)\t(.*)$")
  if rel then
    file = {
      protos = 0, protosDiffer = 0, protosShapeDiff = 0, protosInsDiff = 0, protosGcDiff = 0,
      insCompared = 0, insDiff = 0, paramDiff = 0, varargDiff = 0, uvDiff = 0, slotDiff = 0,
      nbcDiff = 0, numDiff = 0, knumCountDiff = 0, kgcCountDiff = 0, gcDiff = 0,
      slotDelta = {}, first = nil, firstOrdered = true,
      opcodeDiffer = false, opcodeSequenceDiffer = false, numberSetDiffer = false,
      constantSetDiffer = false,
    }
    local textChunk = loadfile(textpath)
    local dumpChunk = loadfile(dumppath)
    local status = "ok"
    if not textChunk then
      status = "text_load_fail"
    elseif not dumpChunk then
      status = "dump_load_fail"
    else
      compareProto(textChunk, dumpChunk, "root")
    end
    local deltas = {}
    local deltaKeys = {}
    for delta in pairs(file.slotDelta) do deltaKeys[#deltaKeys + 1] = delta end
    table.sort(deltaKeys)
    for _, delta in ipairs(deltaKeys) do
      deltas[#deltas + 1] = delta .. ":" .. file.slotDelta[delta]
    end
    local row = {
      rel, status, file.protos, file.protosDiffer, file.protosShapeDiff, file.protosInsDiff,
      file.protosGcDiff, file.insCompared, file.insDiff, file.paramDiff, file.varargDiff,
      file.uvDiff, file.slotDiff, file.nbcDiff, file.numDiff, file.knumCountDiff,
      file.kgcCountDiff, file.gcDiff, file.opcodeDiffer and "opcode_differ" or "operand_only",
      file.opcodeSequenceDiffer and "opcode_seq_differ" or "opcode_seq_equal",
      file.constantSetDiffer and "const_set_differ" or "const_set_equal",
      file.numberSetDiffer and "num_set_differ" or "num_set_equal",
      table.concat(deltas, ","),
    }
    io.write(table.concat(row, "\t"), "\n")
  end
end
