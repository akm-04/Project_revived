	arg_46_0.data = {}

	local var_46_2 = var_0_5:getAllSkins()
	local var_46_9 = xyd.ModelManager.get():loadModel(xyd.ModelType.SHOP):getSkinShopOverlay()
	local var_46_10 = var_46_9 and var_46_9.visible_ids
	local var_46_11 = var_46_9 and var_46_9.discount or {}
	local var_46_12 = var_46_9 and var_46_9.price or {}
	local var_46_13 = var_46_9 and var_46_9.global_discount or 0
	local var_46_14 = {}

	if var_46_10 then
		for iter_46_9, iter_46_10 in ipairs(var_46_10) do
			var_46_14[tostring(iter_46_10)] = true
		end
	end