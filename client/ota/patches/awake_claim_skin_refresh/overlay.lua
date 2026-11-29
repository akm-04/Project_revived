				var_39_2:setTableID(var_0_6:afterAwakenID(var_37_1))

				-- GXB T0035: the awakening claim equips the awakening card on the server,
				-- but the MID 161 reply carries no hero. Apply the selector locally, as
				-- the skin tab does when the player picks the awakening card
				-- (HeroMainWindow.lua:4277-4289), so the model and tab show it now.
				if var_39_2.illusionSkinId_ ~= nil and var_39_2.illusionSkinId_ <= 1 then
					var_39_2.illusionSkinId_ = 1
				end