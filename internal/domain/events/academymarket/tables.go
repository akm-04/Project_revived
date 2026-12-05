package academymarket

import "gxb.local/backend/v2/internal/foundation/eventwavee5"

// itemRows is activity_market_item.lua in slot order. A negative personal or
// all-server limit is unlimited; Hero marks the type -1 item rows.
var itemRows = []eventwavee5.MarketItem{
	{ID: 1, ItemID: 50005021, Name: "Snow Shoveler", Num: 1, Price: 4388, PersonalLimit: 1, AllserverLimit: -1, Hero: false},
	{ID: 2, ItemID: 10001035, Name: "Sonya", Num: 1, Price: 4388, PersonalLimit: 1, AllserverLimit: -1, Hero: true},
	{ID: 3, ItemID: 50001472, Name: "Sweet Devil", Num: 1, Price: 4268, PersonalLimit: 1, AllserverLimit: -1, Hero: false},
	{ID: 4, ItemID: 10001039, Name: "Succuba", Num: 1, Price: 2188, PersonalLimit: 1, AllserverLimit: -1, Hero: true},
	{ID: 5, ItemID: 50001662, Name: "Freehand Girl", Num: 1, Price: 4288, PersonalLimit: 1, AllserverLimit: -1, Hero: false},
	{ID: 6, ItemID: 10001183, Name: "Puny", Num: 1, Price: 3388, PersonalLimit: 1, AllserverLimit: -1, Hero: true},
	{ID: 7, ItemID: 50001802, Name: "Mech Shield", Num: 1, Price: 4188, PersonalLimit: 1, AllserverLimit: -1, Hero: false},
	{ID: 8, ItemID: 10001138, Name: "Yasuna", Num: 1, Price: 2288, PersonalLimit: 1, AllserverLimit: -1, Hero: true},
	{ID: 9, ItemID: 50001608, Name: "Mercury Pilot", Num: 1, Price: 2688, PersonalLimit: 1, AllserverLimit: -1, Hero: false},
	{ID: 10, ItemID: 40001023, Name: "Fanny", Num: 40, Price: 1888, PersonalLimit: 1, AllserverLimit: -1, Hero: false},
	{ID: 11, ItemID: 50001894, Name: "Night Dragon", Num: 1, Price: 6388, PersonalLimit: 1, AllserverLimit: -1, Hero: false},
	{ID: 12, ItemID: 40001169, Name: "Yonky", Num: 40, Price: 3488, PersonalLimit: 1, AllserverLimit: -1, Hero: false},
	{ID: 13, ItemID: 50002164, Name: "Def Horcrux Pack", Num: 1, Price: 700, PersonalLimit: 30, AllserverLimit: 1000, Hero: false},
	{ID: 14, ItemID: 50002165, Name: "Atk Horcrux Pack", Num: 1, Price: 600, PersonalLimit: 30, AllserverLimit: 1000, Hero: false},
	{ID: 15, ItemID: 50001016, Name: "Tonkatsu", Num: 5, Price: 1300, PersonalLimit: 10, AllserverLimit: -1, Hero: false},
	{ID: 16, ItemID: 50035016, Name: "Dorm Key", Num: 1, Price: 2300, PersonalLimit: 1, AllserverLimit: -1, Hero: false},
	{ID: 17, ItemID: 50005163, Name: "Extend Permit I", Num: 1, Price: 6888, PersonalLimit: 1, AllserverLimit: -1, Hero: false},
	{ID: 18, ItemID: 50005164, Name: "Extend Permit II", Num: 1, Price: 8888, PersonalLimit: 1, AllserverLimit: -1, Hero: false},
	{ID: 19, ItemID: 50005165, Name: "Extend Permit III", Num: 1, Price: 10888, PersonalLimit: 1, AllserverLimit: -1, Hero: false},
	{ID: 20, ItemID: 50009128, Name: "Frame Bag", Num: 1, Price: 2888, PersonalLimit: 1, AllserverLimit: -1, Hero: false},
	{ID: 21, ItemID: 50009148, Name: "Frame Bag Ⅱ", Num: 1, Price: 2888, PersonalLimit: 1, AllserverLimit: -1, Hero: false},
	{ID: 22, ItemID: 50009160, Name: "Frame Bag Ⅲ", Num: 1, Price: 2888, PersonalLimit: 1, AllserverLimit: -1, Hero: false},
	{ID: 23, ItemID: 50001407, Name: "Random Application", Num: 1, Price: 888, PersonalLimit: 10, AllserverLimit: -1, Hero: false},
}

// discountRows is activity_market_discount.lua: the gross-basket tiers,
// lowest first.
var discountRows = []eventwavee5.MarketDiscount{
	{ID: 1, Limit: 1000, Num: 100},
	{ID: 2, Limit: 5000, Num: 800},
	{ID: 3, Limit: 10000, Num: 2500},
	{ID: 4, Limit: 20000, Num: 3000},
}

// Catalog is the compiled event 1185 tables the rules read.
func Catalog() eventwavee5.Activity {
	return eventwavee5.Activity{
		ActivityID:      ActivityID,
		Kind:            "academy_market",
		DefaultDays:     7,
		Items:           itemRows,
		MarketDiscounts: discountRows,
	}
}
