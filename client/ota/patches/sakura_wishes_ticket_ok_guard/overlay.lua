				arg_10_0.sakuraWishesModel:summonOneTicket(function(arg_23_0, arg_23_1)
					if arg_23_0 == xyd.error.OK then
						arg_10_0.selfPlayer:getBackpack():addItemsByID(xyd.tables.misc.activityChestUSTicket, -1)

						if arg_10_0.selfPlayer:getBackpack():getItemNumByID(xyd.tables.misc.activityChestUSTicket) <= 0 then
							local var_23_0 = {}

							var_23_0.itemNum = 0
							var_23_0.itemID = xyd.tables.misc.activityChestUSTicket

							arg_10_0.selfPlayer:getBackpack():removeItem(var_23_0)
						end

						arg_10_0:updateBtnShow()
						arg_10_0:summonCallBack(arg_23_0, arg_23_1)
					end
				end)
