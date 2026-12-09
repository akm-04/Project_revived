		arg_1_0.changeCount = 0

		local stampKey = "__lazy_marker_reconcile__"
		local lazyPrefix = "__lazy__"
		local defaults = cc.UserDefault:getInstance()
		local appliedVersion = defaults:getStringForKey(xyd.USER_DEFAULTS_VERSION_KEY) or ""
		local timing = xyd.__gxbTiming
		local timingStarted = nil

		if type(timing) == "table" and type(timing.start) == "function" then
			timingStarted = timing:start()
		end

		if appliedVersion ~= "" and defaults:getStringForKey(stampKey) ~= appliedVersion then
			local lazyPrefixLength = string.len(lazyPrefix)
			-- OA-8 A2: the code release flags catalogue rows nobody serves; their device-seeded
			-- markers would make the window preload retry a 404 forever.
			local unserved = {}
			local catalogPath = xyd.versionUpdatePath .. "version.json"

			if arg_1_0.fileUtilsIns:isFileExist(catalogPath) then
				local readOk, rows = pcall(arg_1_0.readFromFile, arg_1_0, catalogPath)

				if readOk and type(rows) == "table" then
					for _, row in pairs(rows) do
						if type(row) == "table" and row.gxb_unserved == 1 and row.path then
							unserved[row.path] = true
						end
					end
				end
			end

			for key, payload in pairs(arg_1_0.maps) do
				if type(key) == "string" and string.sub(key, 1, lazyPrefixLength) == lazyPrefix then
					local decodeOk, marker = pcall(var_0_0.decode, payload)

					if decodeOk and type(marker) == "table" and marker.path and marker.md5 then
						local filePath = xyd.versionUpdatePath .. string.gsub(marker.path, "/web/", "/")

						if unserved[marker.path] then
							arg_1_0.maps[key] = nil
						elseif arg_1_0.fileUtilsIns:isFileExist(filePath) and cc.Crypto:MD5File(filePath) == marker.md5 then
							arg_1_0.maps[key] = nil
						end
					end
				end
			end

			arg_1_0:flush()
			defaults:setStringForKey(stampKey, appliedVersion)

			if timingStarted ~= nil then
				timing:emit("hook lazy_marker", timing:finish(timingStarted))
			end
		end
	end,
