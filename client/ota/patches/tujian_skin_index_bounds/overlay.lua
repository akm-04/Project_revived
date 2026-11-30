function var_0_0.getInitSkinIndex(arg_68_0, arg_68_1)
	local var_68_0 = 1

	if #arg_68_1 < 1 then
		return var_68_0
	end

	if not arg_68_0.hero.illusionSkinId_ then
		return var_68_0
	end

	if arg_68_0.hero.illusionSkinId_ <= 1 then
		local var_68_1 = arg_68_0.hero.illusionSkinId_ + 1

		if var_68_1 < 1 or var_68_1 > #arg_68_1 then
			return var_68_0
		end

		return var_68_1
	else
		for iter_68_0 = 2, #arg_68_1 do
			local var_68_2 = arg_68_1[iter_68_0]

			if var_68_2.isHave and var_68_2.cardState == xyd.CardStatus.SKIN_CARD and arg_68_0.hero.illusionSkinId_ == var_68_2.modelID then
				return iter_68_0
			end
		end
	end

	return var_68_0
end
