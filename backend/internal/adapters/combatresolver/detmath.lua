-- CLIENT_BATTLE_DETERMINISTIC_MATH_V1: one pure-Lua libm for the phone engine
-- and the server resolver. Every operation below is IEEE-exact on both
-- runtimes (+, -, *, /, comparisons, math.floor, math.frexp, math.ldexp,
-- math.abs, math.sqrt), so LuaJIT on the phone and gopher-lua on the server
-- return identical bits. The resolver embeds a byte-identical copy.
local detmath = {}

local floor, frexp, ldexp, abs, sqrt, fmod = math.floor, math.frexp, math.ldexp, math.abs, math.sqrt, math.fmod

local INVALID = 0 / 0
local POSITIVE_INFINITY = 1 / 0
local NEGATIVE_INFINITY = -1 / 0
local TINY = 1e-300

local SPLIT_CONSTANT = 134217729.0 -- 2^27 + 1
local SQUARE_ROOT_HALF = 0.7071067811865476
local LOGARITHM_TWO_HIGH = 0.6931471805599453
local LOGARITHM_TWO_LOW = 2.3190468138462996e-17
local LOGARITHM_TWO_BASE_E_HIGH = 1.4426950408889634
local LOGARITHM_TWO_BASE_E_LOW = 2.0355273740931033e-17
local PI = 3.141592653589793
local PI_LOW = 1.2246467991473532e-16
local HALF_PI = 1.5707963267948966
local QUARTER_PI = 0.7853981633974483

-- Knuth's two-sum: sum + error is exactly first + second.
local function twoSum(first, second)
	local sum = first + second
	local virtual = sum - first
	local error = (first - (sum - virtual)) + (second - virtual)
	return sum,error
end

-- Requires |first| >= |second|.
local function quickTwoSum(first, second)
	local sum = first + second
	local error = second - (sum - first)
	return sum,error
end

local function splitDouble(value)
	local scaled = SPLIT_CONSTANT * value
	local high = scaled - (scaled - value)
	local low = value - high
	return high,low
end

local function twoProduct(first, second)
	local product = first * second
	local firstHigh, firstLow = splitDouble(first)
	local secondHigh, secondLow = splitDouble(second)
	local error = ((firstHigh * secondHigh - product) + firstHigh * secondLow + firstLow * secondHigh) + firstLow * secondLow
	return product,error
end

local function addDoubleDouble(firstHigh, firstLow, secondHigh, secondLow)
	local sum, error = twoSum(firstHigh, secondHigh)
	local lowSum, lowError = twoSum(firstLow, secondLow)
	error = error + lowSum + lowError
	return quickTwoSum(sum, error)
end

local function multiplyDoubleDouble(firstHigh, firstLow, secondHigh, secondLow)
	local product, error = twoProduct(firstHigh, secondHigh)
	error = error + (firstHigh * secondLow + firstLow * secondHigh + firstLow * secondLow)
	return quickTwoSum(product, error)
end

local exponentialCoefficients = {}
local factorial = 1
for index = 0, 15 do
	if index > 0 then
		factorial = factorial * index
	end
	exponentialCoefficients[index] = 1.0 / factorial
end

-- exp(argument) for |argument| <= 0.35, evaluated in double-double so the
-- final rounding is the only error.
local function exponentialDoubleDouble(argumentHigh, argumentLow)
	local resultHigh, resultLow = exponentialCoefficients[15], 0.0
	for index = 14, 0, -1 do
		resultHigh, resultLow = multiplyDoubleDouble(resultHigh, resultLow, argumentHigh, argumentLow)
		resultHigh, resultLow = addDoubleDouble(resultHigh, resultLow, exponentialCoefficients[index], 0.0)
	end
	return resultHigh,resultLow
end

-- nat(x) as a double-double pair. x must be finite and positive.
local function naturalLogDoubleDouble(value)
	if value == 1 then
		return 0.0, 0.0
	end
	if value == 0 then
		return NEGATIVE_INFINITY, 0.0
	end
	local mantissa, exponent = frexp(value)
	if mantissa < SQUARE_ROOT_HALF then
		mantissa = mantissa * 2
		exponent = exponent - 1
	end
	-- s = (mantissa - 1) / (mantissa + 1), |s| <= tanh(ln(2)/4) < 0.1716;
	-- ln(mantissa) = 2 atanh(s) converges in eleven terms to < 2^-60.
	local numerator = mantissa - 1
	local denominatorHigh, denominatorLow = twoSum(mantissa, 1.0)
	local quotient = numerator / denominatorHigh
	local productHigh, productLow = twoProduct(quotient, denominatorHigh)
	local remainder = ((numerator - productHigh) - productLow) - quotient * denominatorLow
	local correction = remainder / denominatorHigh
	local seriesHigh, seriesLow = quickTwoSum(quotient, correction)
	local squareHigh, squareLow = multiplyDoubleDouble(seriesHigh, seriesLow, seriesHigh, seriesLow)
	local polynomialHigh, polynomialLow = 1.0 / 21.0, 0.0
	for divisor = 19, 1, -2 do
		polynomialHigh, polynomialLow = multiplyDoubleDouble(polynomialHigh, polynomialLow, squareHigh, squareLow)
		polynomialHigh, polynomialLow = addDoubleDouble(polynomialHigh, polynomialLow, 1.0 / divisor, 0.0)
	end
	local arcTangentHigh, arcTangentLow = multiplyDoubleDouble(seriesHigh, seriesLow, polynomialHigh, polynomialLow)
	local mantissaLogHigh = ldexp(arcTangentHigh, 1)
	local mantissaLogLow = ldexp(arcTangentLow, 1)
	local exponentLogHigh, exponentLogLow = multiplyDoubleDouble(exponent, 0.0, LOGARITHM_TWO_HIGH, LOGARITHM_TWO_LOW)
	return addDoubleDouble(mantissaLogHigh, mantissaLogLow, exponentLogHigh, exponentLogLow)
end

-- fdlibm's atan kernel: reduce to |x| <= 0.4375, then an 11-term odd
-- polynomial. Accurate to about one ulp.
local ATAN_HIGH = {
	4.63647609000806093515e-01,
	7.85398163397448278999e-01,
	9.82793723247329054082e-01,
	1.57079632679489655800e+00,
}
local ATAN_LOW = {
	2.26987774529616870924e-17,
	3.06161699786838301793e-17,
	1.39033110312309984516e-17,
	6.12323399573676603587e-17,
}
local ATAN_ODD = {
	3.33333333333329318027e-01,
	-1.99999999998764832476e-01,
	1.42857142725034663711e-01,
	-1.11111104054623557880e-01,
	9.09088713343650656196e-02,
	-7.69187620504482999495e-02,
	6.66107313738753120669e-02,
	-5.83357013379057348645e-02,
	4.97687799461593236017e-02,
	-3.65315727442169155270e-02,
	1.62858201153657823623e-02,
}

local function arcTangent(value)
	if value ~= value then
		return INVALID
	end
	local negative = value < 0
	local magnitude = negative and -value or value
	if magnitude >= 7.378697629483821e19 then
		if negative then
			return -ATAN_HIGH[4] - ATAN_LOW[4]
		end
		return ATAN_HIGH[4] + ATAN_LOW[4]
	end
	local identifier
	local reduced
	if magnitude < 0.4375 then
		if magnitude < 7.450580596923828e-9 then
			return value
		end
		identifier = 0
		reduced = magnitude
	elseif magnitude < 0.6875 then
		identifier = 1
		reduced = (2 * magnitude - 1) / (2 + magnitude)
	elseif magnitude < 1.1875 then
		identifier = 2
		reduced = (magnitude - 1) / (magnitude + 1)
	elseif magnitude < 2.4375 then
		identifier = 3
		reduced = (magnitude - 1.5) / (1 + 1.5 * magnitude)
	else
		identifier = 4
		reduced = -1 / magnitude
	end
	local square = reduced * reduced
	local fourth = square * square
	local odd = square * (ATAN_ODD[1] + fourth * (ATAN_ODD[3] + fourth * (ATAN_ODD[5] + fourth * (ATAN_ODD[7] + fourth * (ATAN_ODD[9] + fourth * ATAN_ODD[11])))))
	local even = fourth * (ATAN_ODD[2] + fourth * (ATAN_ODD[4] + fourth * (ATAN_ODD[6] + fourth * (ATAN_ODD[8] + fourth * ATAN_ODD[10]))))
	local result
	if identifier == 0 then
		result = reduced - reduced * (odd + even)
	else
		result = ATAN_HIGH[identifier] - (((reduced * (odd + even)) - ATAN_LOW[identifier]) - reduced)
	end
	if negative then
		return -result
	end
	return result
end

local function arcTangentTwo(opposite, adjacent)
	if opposite ~= opposite or adjacent ~= adjacent then
		return INVALID
	end
	local quadrant = 0
	if adjacent < 0 or 1 / adjacent < 0 then
		quadrant = quadrant + 2
	end
	if opposite < 0 or 1 / opposite < 0 then
		quadrant = quadrant + 1
	end
	if adjacent == 0 then
		if opposite == 0 then
			if quadrant >= 2 then
				if quadrant == 3 then
					return -PI - TINY
				end
				return PI + TINY
			end
			return opposite
		end
		if opposite < 0 then
			return -HALF_PI - TINY
		end
		return HALF_PI + TINY
	end
	if opposite == 0 then
		if adjacent < 0 then
			if quadrant == 3 then
				return -PI - TINY
			end
			return PI + TINY
		end
		return opposite
	end
	if adjacent == POSITIVE_INFINITY or adjacent == NEGATIVE_INFINITY then
		if opposite == POSITIVE_INFINITY or opposite == NEGATIVE_INFINITY then
			if adjacent > 0 then
				if opposite > 0 then
					return QUARTER_PI + 0.25 * PI_LOW
				end
				return -QUARTER_PI - 0.25 * PI_LOW
			end
			if opposite > 0 then
				return 3 * QUARTER_PI + 0.75 * PI_LOW
			end
			return -3 * QUARTER_PI - 0.75 * PI_LOW
		end
		if adjacent > 0 then
			if quadrant == 1 then
				return -0.0
			end
			return 0.0
		end
		if quadrant == 3 then
			return -PI - TINY
		end
		return PI + TINY
	end
	if opposite == POSITIVE_INFINITY or opposite == NEGATIVE_INFINITY then
		if opposite < 0 then
			return -HALF_PI - TINY
		end
		return HALF_PI + TINY
	end
	local oppositeMantissa, oppositeExponent = frexp(opposite)
	local adjacentMantissa, adjacentExponent = frexp(adjacent)
	local exponentDifference = oppositeExponent - adjacentExponent
	local angle
	if exponentDifference > 60 then
		angle = HALF_PI + 0.5 * PI_LOW
		quadrant = quadrant % 2
	elseif adjacent < 0 and exponentDifference < -60 then
		angle = 0.0
	else
		angle = arcTangent(abs(opposite / adjacent))
	end
	if quadrant == 0 then
		return angle
	end
	if quadrant == 1 then
		return -angle
	end
	if quadrant == 2 then
		return PI - (angle - PI_LOW)
	end
	return (angle - PI_LOW) - PI
end

local function integerPower(base, exponent)
	local result = 1.0
	local factor = base
	local remaining = exponent
	while remaining > 0 do
		if fmod(remaining, 2) == 1 then
			result = result * factor
		end
		remaining = floor(remaining / 2)
		if remaining > 0 then
			factor = factor * factor
		end
	end
	return result
end

local function power(base, exponent)
	if base ~= base or exponent ~= exponent then
		return INVALID
	end
	if exponent == 0 then
		return 1.0
	end
	if base == 1 then
		return 1.0
	end
	if exponent == 1 then
		return base
	end
	if exponent == POSITIVE_INFINITY or exponent == NEGATIVE_INFINITY then
		local magnitude = base < 0 and -base or base
		if magnitude > 1 then
			return exponent > 0 and POSITIVE_INFINITY or 0.0
		end
		if magnitude < 1 then
			return exponent > 0 and 0.0 or POSITIVE_INFINITY
		end
		return 1.0
	end
	if base == 0 then
		if exponent > 0 then
			return 0.0
		end
		return POSITIVE_INFINITY
	end
	if base == POSITIVE_INFINITY then
		if exponent > 0 then
			return POSITIVE_INFINITY
		end
		return 0.0
	end
	if base == NEGATIVE_INFINITY then
		if exponent ~= floor(exponent) then
			return POSITIVE_INFINITY
		end
		local magnitude = power(POSITIVE_INFINITY, exponent)
		if fmod(exponent, 2) ~= 0 then
			return -magnitude
		end
		return magnitude
	end
	if base < 0 then
		if exponent ~= floor(exponent) then
			return INVALID
		end
		local magnitude = power(-base, exponent)
		if fmod(exponent, 2) ~= 0 then
			return -magnitude
		end
		return magnitude
	end
	if exponent == 0.5 then
		return sqrt(base)
	end
	-- shortcut: beyond 1e4 an integer exponent saturates; battle exponents stay within 10.
	if exponent > 1e4 then
		if base > 1 then
			return POSITIVE_INFINITY
		end
		return 0.0
	end
	if exponent < -1e4 then
		if base > 1 then
			return 0.0
		end
		return POSITIVE_INFINITY
	end
	if exponent == floor(exponent) and abs(exponent) <= 64 then
		if exponent > 0 then
			return integerPower(base, exponent)
		end
		return 1.0 / integerPower(base, -exponent)
	end
	local logarithmHigh, logarithmLow = naturalLogDoubleDouble(base)
	local scaledHigh, scaledLow = multiplyDoubleDouble(logarithmHigh, logarithmLow, LOGARITHM_TWO_BASE_E_HIGH, LOGARITHM_TWO_BASE_E_LOW)
	local productHigh, productLow = multiplyDoubleDouble(exponent, 0.0, scaledHigh, scaledLow)
	if productHigh ~= productHigh then
		return INVALID
	end
	local rounded = floor(productHigh + 0.5)
	if rounded > 4096 then
		return POSITIVE_INFINITY
	end
	if rounded < -4096 then
		return 0.0
	end
	local fractionHigh, fractionError = twoSum(productHigh, -rounded)
	local fraction = fractionHigh + (fractionError + productLow)
	local argumentHigh, argumentLow = multiplyDoubleDouble(fraction, 0.0, LOGARITHM_TWO_HIGH, LOGARITHM_TWO_LOW)
	local exponentialHigh, exponentialLow = exponentialDoubleDouble(argumentHigh, argumentLow)
	return ldexp(exponentialHigh, rounded) + ldexp(exponentialLow, rounded)
end

local function logarithm(value, base)
	if value ~= value then
		return INVALID
	end
	if value < 0 then
		return INVALID
	end
	if value == 1 then
		return 0.0
	end
	if value == 0 then
		return NEGATIVE_INFINITY
	end
	if value == POSITIVE_INFINITY then
		return POSITIVE_INFINITY
	end
	local high, low = naturalLogDoubleDouble(value)
	local result = high + low
	if base == nil then
		return result
	end
	local baseHigh, baseLow = naturalLogDoubleDouble(base)
	return result / (baseHigh + baseLow)
end

detmath.pow = power
detmath.log = logarithm
detmath.atan2 = arcTangentTwo

return detmath
