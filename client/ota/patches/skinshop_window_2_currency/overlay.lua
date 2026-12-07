			local var_46_6 = false
			if iter_46_3._gxb_stock_saletype == nil then
				iter_46_3._gxb_stock_saletype = iter_46_3.saletype
			else
				iter_46_3.saletype = iter_46_3._gxb_stock_saletype
			end
			local var_46_18 = var_46_9 and var_46_9.currency and var_46_9.currency[tostring(iter_46_3.id)]

			if var_46_18 == 2 then
				iter_46_3.saletype = 2
			elseif var_46_18 == 3 then
				iter_46_3.saletype = 3
			end