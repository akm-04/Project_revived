function var_0_0.updateDatas(arg_5_0)
	arg_5_0.itemID = var_0_9:item(arg_5_0.index)
	arg_5_0.saleType = var_0_9:saletype(arg_5_0.index)
	arg_5_0.price = var_0_9:price(arg_5_0.index)
	arg_5_0.discountPrice = var_0_9:discount(arg_5_0.index)
	arg_5_0.discount = var_0_9:discount(arg_5_0.index)
	arg_5_0.discountActivity = var_0_9:discountActivity(arg_5_0.index)

	local var_5_1 = xyd.ModelManager.get():loadModel(xyd.ModelType.SHOP):getSkinShopOverlay()

	if var_5_1 then
		local var_5_2 = var_5_1.currency and var_5_1.currency[tostring(arg_5_0.index)]

		if var_5_2 == 2 then
			arg_5_0.saleType = 2
		elseif var_5_2 == 3 then
			arg_5_0.saleType = 3
		end

		local var_5_3 = var_5_1.price and var_5_1.price[tostring(arg_5_0.index)]
		local var_5_4 = var_5_1.discount and var_5_1.discount[tostring(arg_5_0.index)]

		if var_5_4 == nil then
			var_5_4 = var_5_1.global_discount or 0
		end

		local var_5_5 = var_0_9:saletype(arg_5_0.index)
		local var_5_6 = var_0_9:price(arg_5_0.index)
		local var_5_7 = var_5_6[1]

		if arg_5_0.saleType == 3 and var_5_5 == 6 then
			var_5_7 = var_5_6[2] or var_5_6[1]
		end

		local var_5_8 = function(arg_5_9, arg_5_10)
			local var_5_11 = arg_5_10

			if arg_5_9 and var_5_3 then
				var_5_11 = var_5_3
			end

			if var_5_11 and var_5_4 and var_5_4 > 0 then
				var_5_11 = math.floor(var_5_11 * (100 - var_5_4) / 100)
			end

			return var_5_11
		end

		if arg_5_0.saleType == 6 then
			arg_5_0.price = {
				var_5_8(true, var_5_7),
				var_5_8(false, var_5_6[2])
			}
		else
			arg_5_0.price = {
				var_5_8(true, var_5_7)
			}
		end

		arg_5_0.discountPrice = arg_5_0.price
		arg_5_0.discount = arg_5_0.price
		arg_5_0.discountActivity = 0
	end
