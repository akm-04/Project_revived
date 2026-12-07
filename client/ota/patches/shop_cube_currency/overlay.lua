local gxbStockUpdateAssetsContainer = var_0_0.updateAssetsContainer
local gxbStockUpdateAssetsShow = var_0_0.updateAssetsShow

local function gxbCubeItemID()
	return var_0_5:getValue("cross_arena_magic_cube_new")
end

local function gxbShowCubeCount(window)
	local cubeItemID = gxbCubeItemID()
	if not cubeItemID then
		return
	end
	local count = window.selfPlayer:getBackpack():getItemNumByID(cubeItemID)
	window:nodeByName("txt_eco_val_1"):setString(xyd.num2ThousandsStr(count))
end

function var_0_0.updateAssetsShow(arg_gxb_0, arg_gxb_1, arg_gxb_2)
	if arg_gxb_0.shopType_ == xyd.ShopType.CHAMPIONS_LEAGUE then
		gxbShowCubeCount(arg_gxb_0)
		return
	end
	gxbStockUpdateAssetsShow(arg_gxb_0, arg_gxb_1, arg_gxb_2)
end

function var_0_0.updateAssetsContainer(arg_gxb_0)
	gxbStockUpdateAssetsContainer(arg_gxb_0)
	if arg_gxb_0.shopType_ ~= xyd.ShopType.CHAMPIONS_LEAGUE then
		return
	end
	arg_gxb_0:nodeByName("pos_icon_1"):removeAllChildren()
	xyd.AssetLoader.get():loadSprite("windows/champions_league/icon_cube.png"):addTo(arg_gxb_0:nodeByName("pos_icon_1"))
	if not arg_gxb_0.gxbCubeListener then
		arg_gxb_0.gxbCubeListener = true
		cc.EventProxy.new(xyd.EventDispatcher.get(), arg_gxb_0):addEventListener(xyd.event.CHAMPIONS_ECONOMY_AFTER, function()
			if arg_gxb_0.shopType_ == xyd.ShopType.CHAMPIONS_LEAGUE then
				gxbShowCubeCount(arg_gxb_0)
			end
		end)
	end
	gxbShowCubeCount(arg_gxb_0)
end

