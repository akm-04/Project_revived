-- Canonical client Lua -> LuaJIT bytecode compile driver.
--
-- Usage: luajit compile_tree.lua <expect_flags_hex> <input_root> <output_root> [chunk_prefix] [strip]
--
-- The caller writes one relative path per line on stdin and creates the output
-- directories; every path is compiled to a LuaJIT 2.1.0-beta3 dump with chunk
-- name "<chunk_prefix><relative path>" so error logs read exactly as the
-- client's text loader reports them. The OTA and APK path keeps debug info
-- (strip is empty); "1" in the last argument strips it for a stock-format
-- comparison. The probe refuses a compiler whose dump version or flags differ
-- from what the caller expects (unstripped: 0x00 src_32, 0x08 src_64; stripped:
-- 0x02 and 0x0a). The written bytes are loaded back before the path counts.

local expectFlags = tonumber(arg[1] or "", 16)
local inputRoot = arg[2]
local outputRoot = arg[3]
local chunkPrefix = arg[4] or ""
local strip = arg[5] == "1"

local function fail(message)
	io.stderr:write("COMPILE_FAIL\t" .. message .. "\n")
	os.exit(1)
end

if expectFlags == nil or inputRoot == nil or outputRoot == nil then
	fail("usage: compile_tree.lua <expect_flags_hex> <input_root> <output_root> [chunk_prefix]")
end

local probe = string.dump(function() end)
if string.byte(probe, 4) ~= 2 then
	io.stderr:write("COMPILER_MISMATCH\tversion " .. tostring(string.byte(probe, 4)) .. ", the client loads 2\n")
	os.exit(2)
end
local flags = string.byte(probe, 5)
if flags ~= expectFlags then
	io.stderr:write(string.format("COMPILER_MISMATCH\tflags 0x%02x, expected 0x%02x\n", flags, expectFlags))
	os.exit(2)
end

local total, compiled, failed = 0, 0, 0

local function compilePath(relative)
	local sourcePath = inputRoot .. "/" .. relative
	local sourceFile, readError = io.open(sourcePath, "rb")
	if not sourceFile then
		failed = failed + 1
		io.write("FAILED\t" .. relative .. "\t" .. tostring(readError) .. "\n")
		return
	end
	local source = sourceFile:read("*a")
	sourceFile:close()
	local chunkName = "@" .. chunkPrefix .. relative
	local chunk, loadError = loadstring(source, chunkName)
	if not chunk then
		failed = failed + 1
		io.write("FAILED\t" .. relative .. "\t" .. tostring(loadError) .. "\n")
		return
	end
	local dumped = string.dump(chunk, strip)
	local outputPath = outputRoot .. "/" .. relative
	local outputFile, writeError = io.open(outputPath, "wb")
	if not outputFile then
		failed = failed + 1
		io.write("FAILED\t" .. relative .. "\t" .. tostring(writeError) .. "\n")
		return
	end
	outputFile:write(dumped)
	outputFile:close()
	local writtenFile = assert(io.open(outputPath, "rb"))
	local written = writtenFile:read("*a")
	writtenFile:close()
	local loaded, loadBackError = loadstring(written, chunkName)
	if not loaded then
		failed = failed + 1
		io.write("FAILED\t" .. relative .. "\tload-back " .. tostring(loadBackError) .. "\n")
		return
	end
	compiled = compiled + 1
	io.write("COMPILED\t" .. relative .. "\n")
end

-- A path is used byte-for-byte: the caller already refused edge whitespace
-- and control characters, and trimming here once turned a literal "\n.." into
-- "../..". Refuse such a line, an absolute path or a ".." component anyway, so
-- a caller that skips the check cannot rewrite a path or open another file.
local function pathRefusal(relative)
	if relative == "" then
		return "empty path"
	end
	if relative:match("^%s") or relative:match("%s$") then
		return "leading or trailing whitespace"
	end
	for index = 1, #relative do
		local value = relative:byte(index)
		if value < 0x20 or value == 0x7f then
			return "control character"
		end
	end
	if relative:sub(1, 1) == "/" or relative:sub(1, 1) == "\\" then
		return "absolute path"
	end
	for component in relative:gmatch("[^/]+") do
		if component == ".." then
			return "parent path component"
		end
	end
	return nil
end

for line in io.lines() do
	total = total + 1
	local refusal = pathRefusal(line)
	if refusal then
		failed = failed + 1
		io.write("FAILED\t" .. string.format("%q", line) .. "\t" .. refusal .. "\n")
	else
		compilePath(line)
	end
end

io.write("TOTAL " .. total .. " COMPILED " .. compiled .. " FAILED " .. failed .. "\n")
if failed > 0 then
	os.exit(1)
end
