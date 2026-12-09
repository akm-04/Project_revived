						local var_5_0 = xyd.WindowManager.get():getWindow("walfare_activities")

						if var_5_0 and not tolua.isnull(var_5_0) then
							var_5_0:updateActivitiesShow()
						end

						arg_3_0.state = nil
						local var_5_1 = arg_3_0.container:getChildByName("btn")

						var_5_1:setTouchEnabled(false)
						var_5_1:setBright(false)
						var_5_1:getChildByName("txt_btn"):setString(var_0_1:translation("ACTIVITY_TOMORROW_BTNLABEL_1"))
