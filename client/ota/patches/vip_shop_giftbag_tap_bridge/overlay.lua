		if arg_42_0.gxbGiftbagPending_ then
			return
		end
		arg_42_0.gxbGiftbagPending_ = true
		local gxbGiftbagIntent = tostring(arg_42_1) .. "-" .. tostring(xyd.ServerTime.get():getServerTime()) .. "-" .. tostring(math.random(1000000, 9999999))
		xyd.Backend.get():request(32000, { charge_id = arg_42_1, intent_id = gxbGiftbagIntent }, function(arg_100_0, arg_100_1)
			arg_42_0.gxbGiftbagPending_ = nil
			if arg_100_0 == xyd.error.OK and arg_100_1 and arg_100_1.recharge_event then
				xyd.EventDispatcher.get():dispatchEvent({ name = xyd.event.RECHARGE, params = arg_100_1.recharge_event })
			end
		end)
