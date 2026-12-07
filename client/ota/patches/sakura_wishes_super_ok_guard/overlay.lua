					arg_27_0.sakuraWishesModel:summonSuperRare(function(arg_29_0, arg_29_1)
						if arg_29_0 == xyd.error.OK then
							if arg_27_0.boxV9Effect then
								arg_27_0.boxV9Effect:stop()
								arg_27_0.boxV9Effect:removeFromParent()

								arg_27_0.boxV9Effect = nil
							end

							arg_27_0.tempResponse = arg_29_1

							local var_29_0 = arg_29_1.awards[1]

							if var_29_0.is_partner then
								arg_27_0.newCard = arg_27_0:getCard(var_29_0.table_id)
							elseif var_29_0.to_stone then
								arg_27_0.newCard = arg_27_0:getCard(xyd.tables.item:heroID(var_29_0.table_id))
							else
								arg_27_0.newCard = arg_27_0:getCard(xyd.tables.item:skinPartner(var_29_0.table_id), xyd.tables.item:skinModel(var_29_0.table_id))
							end

							arg_27_0:playSuperEffect(arg_29_1)
						end
					end)
