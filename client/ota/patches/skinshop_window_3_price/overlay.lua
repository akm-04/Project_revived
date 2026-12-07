			iter_46_3.nowprice = {}

			if var_46_9 then
				local var_46_19 = iter_46_3.saletype == 6 and 10 or iter_46_3.saletype
				local var_46_20 = function(arg_46_9, arg_46_10)
					local var_46_21 = arg_46_10

					if arg_46_9 == var_46_19 and var_46_12[tostring(iter_46_3.id)] then
						var_46_21 = var_46_12[tostring(iter_46_3.id)]
					end

					local var_46_22 = var_46_11[tostring(iter_46_3.id)]

					if var_46_22 == nil then
						var_46_22 = var_46_13
					end

					if var_46_21 and var_46_22 and var_46_22 > 0 then
						var_46_21 = math.floor(var_46_21 * (100 - var_46_22) / 100)
					end

					return var_46_21
				end

				for iter_46_4 = 1, 10 do
					if iter_46_3.price[iter_46_4] then
						iter_46_3.nowprice[iter_46_4] = var_46_20(iter_46_4, iter_46_3.price[iter_46_4])
					end
				end

				local var_46_23 = var_46_9.currency and var_46_9.currency[tostring(iter_46_3.id)]

				if var_46_23 then
					local var_46_24 = iter_46_3.price[var_46_23] or iter_46_3.price[10] or iter_46_3.price[2] or iter_46_3.price[3]
					iter_46_3.nowprice[var_46_23] = var_46_20(var_46_23, var_46_24)
				end

				iter_46_3.showDiscountTip = false
			else
				if arg_46_0.discountActivity[iter_46_3.saletype] and iter_46_3.discountActivity == 1 then
					for iter_46_4 = 1, 10 do
						if iter_46_3.discount[iter_46_4] then
							iter_46_3.nowprice[iter_46_4] = iter_46_3.discount[iter_46_4]
						end
					end

					iter_46_3.showDiscountTip = true
				else
					for iter_46_5 = 1, 10 do
						if iter_46_3.price[iter_46_5] then
							iter_46_3.nowprice[iter_46_5] = iter_46_3.price[iter_46_5]
						end
					end

					iter_46_3.showDiscountTip = false
				end
			end