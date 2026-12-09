			if arg_41_0.gxbRechargePending_ then
				return
			end
			arg_41_0.gxbRechargePending_ = true
			local gxbIntent = tostring(arg_41_1) .. "-" .. tostring(xyd.ServerTime.get():getServerTime()) .. "-" .. tostring(math.random(1000000, 9999999))
			xyd.Backend.get():request(32000, { charge_id = arg_41_1, intent_id = gxbIntent }, function(arg_100_0, arg_100_1)
				arg_41_0.gxbRechargePending_ = nil
				if arg_100_0 == xyd.error.OK and arg_100_1 and arg_100_1.recharge_event then
					xyd.EventDispatcher.get():dispatchEvent({ name = xyd.event.RECHARGE, params = arg_100_1.recharge_event })
				end
			end)
