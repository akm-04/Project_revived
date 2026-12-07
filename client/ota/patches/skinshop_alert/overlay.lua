	if arg_1_0.isDiscount then
		arg_1_0.price = arg_1_2.discount
	else
		arg_1_0.price = arg_1_2.price
	end

	if not arg_1_0.price or not arg_1_0.price[1] then
		arg_1_0.price = var_0_5:price(arg_1_0.index)
	end