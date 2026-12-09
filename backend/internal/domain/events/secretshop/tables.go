package secretshop

import "gxb.local/backend/v2/internal/foundation/eventwavee5"

// normalPool is activity_sp_shop_normal.lua in table order; the first five
// generated slots draw from it.
var normalPool = []eventwavee5.PoolItem{
	{ItemID: 40001131, Name: "Sakura Scroll", Num: 10, Type: 2, Price: 400, Discount: 1, Rate: 100},
	{ItemID: 40001114, Name: "Sasuke Scroll", Num: 10, Type: 2, Price: 400, Discount: 1, Rate: 100},
	{ItemID: 40001101, Name: "Liah Scroll", Num: 10, Type: 2, Price: 400, Discount: 1, Rate: 100},
	{ItemID: 40001104, Name: "Jade Scroll", Num: 10, Type: 2, Price: 600, Discount: 1, Rate: 100},
	{ItemID: 40001135, Name: "Nasha Scroll", Num: 10, Type: 2, Price: 600, Discount: 1, Rate: 100},
	{ItemID: 40001110, Name: "Sailor Scroll", Num: 10, Type: 2, Price: 600, Discount: 1, Rate: 100},
	{ItemID: 40001193, Name: "Feran Scroll", Num: 10, Type: 2, Price: 600, Discount: 1, Rate: 100},
	{ItemID: 40001133, Name: "Nancy Scroll", Num: 10, Type: 2, Price: 600, Discount: 1, Rate: 100},
	{ItemID: 40001054, Name: "Xmas Elf Scroll", Num: 10, Type: 2, Price: 600, Discount: 1, Rate: 100},
	{ItemID: 40001065, Name: "Springy Scroll", Num: 10, Type: 2, Price: 600, Discount: 1, Rate: 100},
	{ItemID: 40001165, Name: "Boro Scroll", Num: 10, Type: 2, Price: 600, Discount: 1, Rate: 100},
	{ItemID: 40001078, Name: "Skarivine Scroll", Num: 30, Type: 2, Price: 1800, Discount: 4, Rate: 100},
	{ItemID: 40001090, Name: "Roselle Scroll", Num: 30, Type: 2, Price: 1800, Discount: 4, Rate: 100},
	{ItemID: 40001089, Name: "Samurai Scroll", Num: 30, Type: 2, Price: 3000, Discount: 4, Rate: 100},
	{ItemID: 40001070, Name: "Hanzo Scroll", Num: 30, Type: 2, Price: 1800, Discount: 4, Rate: 100},
	{ItemID: 40001129, Name: "Max Scroll", Num: 30, Type: 2, Price: 1800, Discount: 4, Rate: 100},
	{ItemID: 40001142, Name: "Omega Scroll", Num: 30, Type: 2, Price: 2400, Discount: 4, Rate: 100},
	{ItemID: 40001076, Name: "Hypatia Scroll", Num: 15, Type: 2, Price: 1800, Discount: 4, Rate: 100},
	{ItemID: 40001116, Name: "Annabelle Scroll", Num: 30, Type: 2, Price: 1800, Discount: 4, Rate: 100},
	{ItemID: 40001082, Name: "Silvia Scroll", Num: 30, Type: 2, Price: 2400, Discount: 4, Rate: 100},
	{ItemID: 40001105, Name: "Aegis Scroll", Num: 30, Type: 2, Price: 1800, Discount: 4, Rate: 100},
	{ItemID: 40001108, Name: "Ada Scroll", Num: 30, Type: 2, Price: 1800, Discount: 4, Rate: 100},
	{ItemID: 40001060, Name: "Phancy Scroll", Num: 30, Type: 2, Price: 1800, Discount: 4, Rate: 100},
	{ItemID: 40001083, Name: "Flash Scroll", Num: 30, Type: 2, Price: 1800, Discount: 4, Rate: 100},
	{ItemID: 40001183, Name: "Puny Scroll", Num: 30, Type: 2, Price: 2400, Discount: 4, Rate: 100},
	{ItemID: 40001048, Name: "Lin ﹒AI Scroll", Num: 30, Type: 2, Price: 1800, Discount: 4, Rate: 100},
	{ItemID: 40001098, Name: "Magician Scroll", Num: 30, Type: 2, Price: 1800, Discount: 4, Rate: 100},
	{ItemID: 40001172, Name: "Hynel Scroll", Num: 30, Type: 2, Price: 1800, Discount: 4, Rate: 100},
	{ItemID: 40001132, Name: "Dolly Scroll", Num: 30, Type: 2, Price: 1800, Discount: 4, Rate: 100},
	{ItemID: 40001073, Name: "Beary Scroll", Num: 30, Type: 2, Price: 1800, Discount: 4, Rate: 100},
	{ItemID: 40001207, Name: "Ryoma Scroll", Num: 30, Type: 2, Price: 2400, Discount: 4, Rate: 100},
	{ItemID: 40001164, Name: "Lana Scroll", Num: 30, Type: 2, Price: 1800, Discount: 4, Rate: 100},
	{ItemID: 40001094, Name: "Octagirl Scroll", Num: 30, Type: 2, Price: 1800, Discount: 4, Rate: 100},
	{ItemID: 40001194, Name: "Fear Scroll", Num: 30, Type: 2, Price: 1800, Discount: 4, Rate: 100},
	{ItemID: 40001118, Name: "Susan Scroll", Num: 30, Type: 2, Price: 3000, Discount: 4, Rate: 100},
}

// lockedPool is activity_sp_shop_locked.lua in table order; the last five
// generated slots draw from it.
var lockedPool = []eventwavee5.PoolItem{
	{ItemID: 50001015, Name: "Kanto Food", Num: 5, Type: 2, Price: 300, Discount: 2, Rate: 100},
	{ItemID: 50001090, Name: "Skill Book", Num: 100, Type: 2, Price: 600, Discount: 2, Rate: 100},
	{ItemID: 50001174, Name: "Purple Gear Dots", Num: 1, Type: 2, Price: 450, Discount: 2, Rate: 100},
	{ItemID: 50001175, Name: "Orange Gear Dots", Num: 1, Type: 2, Price: 660, Discount: 2, Rate: 100},
	{ItemID: 50001176, Name: "Orange Pet Gear Dots", Num: 1, Type: 2, Price: 660, Discount: 2, Rate: 100},
	{ItemID: 50001178, Name: "Purple Pet Gear Dots", Num: 1, Type: 2, Price: 450, Discount: 2, Rate: 100},
	{ItemID: 50001088, Name: "Med Pet Rations", Num: 10, Type: 2, Price: 100, Discount: 2, Rate: 100},
	{ItemID: 50001089, Name: "Large Pet Rations", Num: 10, Type: 2, Price: 500, Discount: 2, Rate: 100},
	{ItemID: 50001016, Name: "Tonkatsu", Num: 5, Type: 2, Price: 300, Discount: 2, Rate: 100},
	{ItemID: 50035007, Name: "European style·Sweet House", Num: 1, Type: 2, Price: 4000, Discount: 3, Rate: 100},
	{ItemID: 50035008, Name: "European style·Cute House", Num: 1, Type: 2, Price: 4000, Discount: 3, Rate: 100},
	{ItemID: 50035009, Name: "European style·Butterfly", Num: 1, Type: 2, Price: 4000, Discount: 3, Rate: 100},
	{ItemID: 50035010, Name: "European style·Blossom", Num: 1, Type: 2, Price: 4000, Discount: 3, Rate: 100},
	{ItemID: 50035011, Name: "European style·Maple", Num: 1, Type: 2, Price: 4000, Discount: 3, Rate: 100},
	{ItemID: 50035012, Name: "European style·Bridge", Num: 1, Type: 2, Price: 4000, Discount: 3, Rate: 100},
	{ItemID: 90001027, Name: "Foxay Essence", Num: 10, Type: 2, Price: 1500, Discount: 3, Rate: 100},
	{ItemID: 90001024, Name: "Blixem Essence", Num: 10, Type: 2, Price: 1500, Discount: 3, Rate: 100},
	{ItemID: 90001007, Name: "Casper Essence", Num: 10, Type: 2, Price: 1500, Discount: 3, Rate: 100},
	{ItemID: 90001025, Name: "Coco Essence", Num: 10, Type: 2, Price: 1500, Discount: 3, Rate: 100},
	{ItemID: 90001018, Name: "Merlin Essence", Num: 10, Type: 2, Price: 1500, Discount: 3, Rate: 100},
	{ItemID: 90001013, Name: "Leo Essence", Num: 5, Type: 2, Price: 1500, Discount: 3, Rate: 100},
	{ItemID: 90001011, Name: "Kulo Essence", Num: 10, Type: 2, Price: 1500, Discount: 3, Rate: 100},
	{ItemID: 90001019, Name: "Ollie Essence", Num: 10, Type: 2, Price: 1500, Discount: 3, Rate: 100},
	{ItemID: 90001020, Name: "Hiyo Essence", Num: 5, Type: 2, Price: 1500, Discount: 3, Rate: 100},
	{ItemID: 90001023, Name: "Harmon Essence", Num: 5, Type: 2, Price: 1500, Discount: 3, Rate: 100},
	{ItemID: 90001022, Name: "Crabby Essence", Num: 10, Type: 2, Price: 1500, Discount: 3, Rate: 100},
	{ItemID: 50035013, Name: "Villa·Pudding Nest", Num: 1, Type: 2, Price: 8000, Discount: 3, Rate: 100},
	{ItemID: 50035014, Name: "Villa·Paradise", Num: 1, Type: 2, Price: 8000, Discount: 3, Rate: 100},
	{ItemID: 50035015, Name: "Villa·Sakura", Num: 1, Type: 2, Price: 8000, Discount: 3, Rate: 100},
}

// discountRows is activity_sp_shop_discount.lua; rates[i] weighs discount
// level i (0..10) for a generated slot.
var discountRows = []eventwavee5.DiscountRow{
	{ID: 1, Rates: []int64{5, 5, 5, 10, 10, 15, 20, 15, 15, 0, 0}, IsNotification: 0},
	{ID: 2, Rates: []int64{5, 10, 10, 10, 10, 15, 15, 15, 10, 0, 0}, IsNotification: 0},
	{ID: 3, Rates: []int64{3, 2, 5, 10, 10, 15, 15, 20, 20, 0, 0}, IsNotification: 0},
	{ID: 4, Rates: []int64{3, 2, 5, 10, 10, 15, 15, 20, 20, 0, 0}, IsNotification: 0},
}

// missionRows is activity_sp_shop_mission.lua: the buy-count milestones and
// the gift each one grants.
var missionRows = []eventwavee5.Mission{
	{ID: 10001, Threshold: 5, GiftID: 90002109},
	{ID: 10002, Threshold: 10, GiftID: 90002110},
	{ID: 10003, Threshold: 15, GiftID: 90002111},
	{ID: 10004, Threshold: 20, GiftID: 90002112},
	{ID: 10005, Threshold: 35, GiftID: 90002113},
	{ID: 10006, Threshold: 55, GiftID: 90002114},
}

// refreshCosts is RefreshCostTable.spShopCost: the crystal price indexed by
// the refreshes already taken, capped at the last row.
var refreshCosts = []int64{
	100, 100, 150, 150, 200, 200, 250, 250, 300, 300, 350, 350, 400, 400, 450, 450,
	500, 500, 500, 500, 500, 500, 500, 500, 500, 500, 500, 500, 500, 500, 500, 500,
	500, 500, 500, 500, 500, 500, 500, 500, 500, 500, 500, 500, 500, 500, 500, 500,
	500, 500, 500, 500, 500, 500, 500, 500, 500, 500, 500, 500, 500, 500, 500, 500,
	500, 500, 500, 500, 500, 500, 500, 500, 500, 500, 500, 500, 500, 500, 500, 500,
	500, 500, 500, 500, 500, 500, 500, 500, 500, 500, 500, 500, 500, 500, 500, 500,
	500, 500, 500, 500, 500, 500, 500, 500, 500, 500, 500, 500, 500, 500, 500, 500,
	500, 500, 500, 500, 500, 500, 500, 500, 500, 500, 500, 500, 500, 500, 500, 500,
	500, 500, 500, 500, 500, 500, 500, 500, 500, 500, 500, 500, 500, 500, 500, 500,
	500, 500, 500, 500, 500, 500, 500, 500, 500, 500, 500, 500, 500, 500, 500, 500,
	500, 500, 500, 500, 500, 500, 500, 500, 500, 500, 500, 500, 500, 500, 500, 500,
	500, 500, 500, 500, 500, 500, 500, 500, 500, 500, 500, 500, 500, 500, 500, 500,
	500, 500, 500, 500, 500, 500, 500, 500, 500, 500, 500, 500, 500, 500, 500, 500,
	500, 500, 500, 500, 500, 500, 500, 500, 500, 500, 500, 500, 500, 500, 500, 500,
	500, 500, 500, 500, 500, 500, 500, 500, 500, 500, 500, 500, 500, 500, 500, 500,
	500, 500, 500, 500, 500, 500, 500, 500, 500, 500, 500, 500, 500, 500, 500, 500,
	500, 500, 500, 500, 500, 500, 500, 500, 500, 500, 500, 500, 500, 500, 500, 500,
	500, 500, 500, 500, 500, 500, 500, 500, 500, 500, 500, 500, 500, 500, 500, 500,
	500, 500, 500, 500, 500, 500, 500, 500, 500, 500, 500, 500, 500, 500, 500, 500,
	500, 500, 500, 500, 500, 500, 500, 500, 500, 500, 500, 500, 500, 500, 500, 500,
	500, 500, 500, 500, 500, 500, 500, 500, 500, 500,
}

// Catalog is the compiled event 1180 tables the rules read.
func Catalog() eventwavee5.Activity {
	return eventwavee5.Activity{
		ActivityID:   ActivityID,
		Kind:         "secret_shop",
		DefaultDays:  7,
		NormalPool:   normalPool,
		LockedPool:   lockedPool,
		Discounts:    discountRows,
		Missions:     missionRows,
		RefreshCosts: refreshCosts,
	}
}
