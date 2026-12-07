				arg_14_0.activitiesModel:getActivityReward(xyd.Activities.FirstStoreAward, var_19_0, function(arg_20_0, arg_20_1)
					if arg_20_0 == xyd.error.OK then
						arg_14_0.selfPlayer:handleRewards(arg_20_1.awards)

						arg_14_0.params.details.is_awarded = 1

						if arg_14_0.params.hasUnlimitGift == 0 then
							arg_14_0.page = 1
						end

						arg_14_0:updatePageShow()
						arg_14_0:refreshActivityMain()
					end
				end)
