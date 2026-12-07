function var_0_0.loadSkinShopInfo(arg_3_0, arg_3_1, arg_3_2)
	xyd.Backend.get():request(xyd.mid.SKIN_SHOP_INFO, {}, function(arg_4_0, arg_4_1)
		if arg_4_0 == xyd.error.OK then
			arg_3_0.skinShopOverlay_ = arg_4_1

			arg_3_2(arg_4_0)
		end
	end)
end

function var_0_0.getSkinShopOverlay(arg_5_0)
	return arg_5_0.skinShopOverlay_
end

function var_0_0.getSkinInfo(arg_5_0)
	return arg_5_0.ownSkin_
end