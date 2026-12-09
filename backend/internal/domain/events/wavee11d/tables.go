// Package wavee11d holds the pure rules of the Wave E11D activities: 1171
// Decode (activity_decode_reward.lua and the misc.lua activity_decode_* rows)
// and 1055 Lucky Scratch Card (activity_scratch.lua,
// activity_scratch_card.lua and activity_scratch_luckycoin.lua). It reads no
// clock, SQL, transaction or wire type.
package wavee11d

const (
	// Activity1171ID is event 1171 (xyd.Activities.Decode, Activity1171.lua).
	Activity1171ID int64 = 1171
	// Activity1055ID is event 1055 (xyd.Activities.ScratchCard, Activity1055.lua).
	Activity1055ID int64 = 1055

	// PolicyID is the in-force contract identity the receipts and grants record.
	PolicyID = "I11A_EVENTS_V1"

	// DecodeCells is misc.lua activity_decode_num.
	DecodeCells = 36
	// DecodeRewardRows is the activity_decode_reward.lua row count.
	DecodeRewardRows = 14
	// DecodePickCost is misc.lua activity_decode_credits_to_num.
	DecodePickCost int64 = 5
	// DecodeBuyPrice is misc.lua activity_decode_credits_price.
	DecodeBuyPrice int64 = 200
	// DecodePendantNeed is misc.lua activity_decode_num1, the distinct pendants
	// that unlock number 1.
	DecodePendantNeed int64 = 3
	// DecodePendantNeedFull is misc.lua activity_decode_num36, the distinct
	// pendants that unlock number 36.
	DecodePendantNeedFull int64 = 5

	// ScratchPositions is the eight-card board Every game of 1055 shows.
	ScratchPositions = 8
	// ScratchGroupPrice is misc.lua buy_group_cost, the crystal price of a paid
	// card-group change.
	ScratchGroupPrice int64 = 15
	// ScratchFreeCoinOption is the free daily lucky-coin row.
	ScratchFreeCoinOption int64 = 1
	// ScratchClaimPeriodPrefix prefixes each card group's scratch period; the
	// group serial keeps the same board position claimable once per group.
	ScratchClaimPeriodPrefix = "scratch:"
)

// DecodePendantIDs is misc.lua activity_decode_pandent: the five pendant item
// ids whose distinct ownership unlocks numbers 1 and 36.
var DecodePendantIDs = []int64{50001671, 50001672, 50001673, 50001674, 50001675}

// ScratchCosts is misc.lua scratch_card_cost: the lucky coins the nth scratch
// of a fresh card group costs.
var ScratchCosts = [ScratchPositions]int64{0, 1, 2, 4, 8, 16, 32, 64}

// DecodeReward is one activity_decode_reward.lua row.
type DecodeReward struct {
	ID       int64
	Required []int64
	Items    []int64
	Amounts  []int64
}

// DecodeRewards is activity_decode_reward.lua in row order.
var DecodeRewards = []DecodeReward{
	{ID: 1, Required: []int64{1, 2, 3, 4, 5, 6}, Items: []int64{60001480, 60001468}, Amounts: []int64{20, 20}},
	{ID: 2, Required: []int64{7, 8, 9, 10, 11, 12}, Items: []int64{50001476}, Amounts: []int64{5}},
	{ID: 3, Required: []int64{13, 14, 15, 16, 17, 18}, Items: []int64{50001047}, Amounts: []int64{2}},
	{ID: 4, Required: []int64{19, 20, 21, 22, 23, 24}, Items: []int64{50001174}, Amounts: []int64{2}},
	{ID: 5, Required: []int64{25, 26, 27, 28, 29, 30}, Items: []int64{50001007}, Amounts: []int64{5}},
	{ID: 6, Required: []int64{31, 32, 33, 34, 35, 36}, Items: []int64{60001480, 60001468}, Amounts: []int64{30, 30}},
	{ID: 7, Required: []int64{1, 7, 13, 19, 25, 31}, Items: []int64{60001480, 60001468}, Amounts: []int64{20, 20}},
	{ID: 8, Required: []int64{2, 8, 14, 20, 26, 32}, Items: []int64{50001016}, Amounts: []int64{5}},
	{ID: 9, Required: []int64{3, 9, 15, 21, 27, 33}, Items: []int64{50001011}, Amounts: []int64{5}},
	{ID: 10, Required: []int64{4, 10, 16, 22, 28, 34}, Items: []int64{50001005}, Amounts: []int64{15}},
	{ID: 11, Required: []int64{5, 11, 17, 23, 29, 35}, Items: []int64{50001375}, Amounts: []int64{5}},
	{ID: 12, Required: []int64{6, 12, 18, 24, 30, 36}, Items: []int64{60001480, 60001468}, Amounts: []int64{30, 30}},
	{ID: 13, Required: []int64{1, 8, 15, 22, 29, 36}, Items: []int64{50001113}, Amounts: []int64{2}},
	{ID: 14, Required: []int64{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16, 17, 18, 19, 20, 21, 22, 23, 24, 25, 26, 27, 28, 29, 30, 31, 32, 33, 34, 35, 36}, Items: []int64{90001016}, Amounts: []int64{40}},
}

// ScratchGroup is one activity_scratch.lua row: the card-group weight in tenths
// of a percent (0.2 in the table is 2 here), the eight card ids in display
// order and the minimum player level that unlocks the pool (level_limit, 0 =
// none).
// extract_mode describes the client's multi-card reveal and has no server
// consumer.
type ScratchGroup struct {
	ID         int64
	Weight     int64
	LevelLimit int64
	Cards      [ScratchPositions]int64
}

// ScratchGroups is activity_scratch.lua in row order.
var ScratchGroups = []ScratchGroup{
	{ID: 1, Weight: 40, Cards: [ScratchPositions]int64{10001, 10002, 10003, 10004, 10005, 10003, 10086, 10001}},
	{ID: 2, Weight: 20, Cards: [ScratchPositions]int64{10001, 10003, 10001, 10002, 10004, 10086, 10005, 10003}},
	{ID: 3, Weight: 40, Cards: [ScratchPositions]int64{10006, 10084, 10007, 10008, 10009, 10083, 10010, 10011}},
	{ID: 4, Weight: 10, Cards: [ScratchPositions]int64{10008, 10006, 10083, 10011, 10086, 10011, 10012, 10013}},
	{ID: 5, Weight: 40, Cards: [ScratchPositions]int64{10008, 10006, 10011, 10086, 10012, 10083, 10013, 10011}},
	{ID: 6, Weight: 40, Cards: [ScratchPositions]int64{10003, 10001, 10004, 10002, 10015, 10016, 10086, 10017}},
	{ID: 7, Weight: 40, Cards: [ScratchPositions]int64{10007, 10009, 10018, 10019, 10083, 10020, 10084, 10021}},
	{ID: 8, Weight: 20, LevelLimit: 80, Cards: [ScratchPositions]int64{10022, 10081, 10023, 10024, 10086, 10023, 10033, 10026}},
	{ID: 9, Weight: 40, LevelLimit: 80, Cards: [ScratchPositions]int64{10027, 10084, 10028, 10022, 10083, 10082, 10029, 10030}},
	{ID: 10, Weight: 30, LevelLimit: 80, Cards: [ScratchPositions]int64{10031, 10083, 10022, 10032, 10085, 10029, 10034, 10035}},
	{ID: 11, Weight: 20, LevelLimit: 80, Cards: [ScratchPositions]int64{10082, 10032, 10026, 10036, 10084, 10037, 10038, 10029}},
	{ID: 12, Weight: 40, Cards: [ScratchPositions]int64{10032, 10008, 10007, 10039, 10082, 10010, 10083, 10072}},
	{ID: 13, Weight: 40, LevelLimit: 80, Cards: [ScratchPositions]int64{10082, 10032, 10037, 10036, 10029, 10026, 10084, 10038}},
	{ID: 14, Weight: 10, LevelLimit: 60, Cards: [ScratchPositions]int64{10041, 10042, 10043, 10081, 10083, 10044, 10045, 10046}},
	{ID: 15, Weight: 40, LevelLimit: 60, Cards: [ScratchPositions]int64{10047, 10048, 10083, 10049, 10050, 10081, 10045, 10046}},
	{ID: 16, Weight: 40, Cards: [ScratchPositions]int64{10042, 10067, 10083, 10082, 10053, 10054, 10055, 10056}},
	{ID: 17, Weight: 30, Cards: [ScratchPositions]int64{10048, 10083, 10057, 10065, 10084, 10058, 10081, 10059}},
	{ID: 18, Weight: 20, Cards: [ScratchPositions]int64{10041, 10053, 10048, 10054, 10061, 10085, 10064, 10068}},
	{ID: 19, Weight: 10, Cards: [ScratchPositions]int64{10053, 10047, 10063, 10082, 10062, 10086, 10055, 10064}},
	{ID: 20, Weight: 30, Cards: [ScratchPositions]int64{10053, 10047, 10055, 10082, 10064, 10086, 10062, 10063}},
	{ID: 21, Weight: 40, Cards: [ScratchPositions]int64{10008, 10007, 10006, 10083, 10013, 10018, 10084, 10021}},
	{ID: 22, Weight: 40, Cards: [ScratchPositions]int64{10007, 10006, 10012, 10082, 10013, 10011, 10084, 10005}},
	{ID: 23, Weight: 40, Cards: [ScratchPositions]int64{10069, 10022, 10083, 10071, 10023, 10086, 10023, 10070}},
	{ID: 24, Weight: 10, Cards: [ScratchPositions]int64{10069, 10022, 10083, 10023, 10086, 10071, 10023, 10070}},
	{ID: 25, Weight: 40, Cards: [ScratchPositions]int64{10032, 10007, 10012, 10047, 10085, 10063, 10062, 10064}},
	{ID: 26, Weight: 40, Cards: [ScratchPositions]int64{10008, 10047, 10050, 10084, 10042, 10083, 10055, 10065}},
	{ID: 27, Weight: 40, Cards: [ScratchPositions]int64{10081, 10032, 10048, 10075, 10084, 10076, 10073, 10074}},
	{ID: 28, Weight: 20, Cards: [ScratchPositions]int64{10081, 10032, 10048, 10076, 10074, 10084, 10075, 10073}},
	{ID: 29, Weight: 40, Cards: [ScratchPositions]int64{10076, 10081, 10047, 10050, 10086, 10048, 10065, 10059}},
	{ID: 30, Weight: 30, Cards: [ScratchPositions]int64{10082, 10048, 10042, 10084, 10068, 10063, 10055, 10062}},
	{ID: 31, Weight: 2, Cards: [ScratchPositions]int64{10082, 10032, 10077, 10078, 10005, 10080, 10078, 10079}},
}

// ScratchCard is one activity_scratch_card.lua row. More is more_num: a value
// above one marks a boost card and carries the multiplier.
type ScratchCard struct {
	ID     int64
	GiftID int64
	More   int64
}

// ScratchCards is activity_scratch_card.lua in row order.
var ScratchCards = []ScratchCard{
	{ID: 10001, GiftID: 90010001, More: 1},
	{ID: 10002, GiftID: 90010002, More: 1},
	{ID: 10003, GiftID: 90010003, More: 1},
	{ID: 10004, GiftID: 90010004, More: 1},
	{ID: 10005, GiftID: 90010005, More: 1},
	{ID: 10006, GiftID: 90010006, More: 1},
	{ID: 10007, GiftID: 90010007, More: 1},
	{ID: 10008, GiftID: 90010008, More: 1},
	{ID: 10009, GiftID: 90010009, More: 1},
	{ID: 10010, GiftID: 90010010, More: 1},
	{ID: 10011, GiftID: 90010011, More: 1},
	{ID: 10012, GiftID: 90010012, More: 1},
	{ID: 10013, GiftID: 90010013, More: 1},
	{ID: 10014, GiftID: 90010014, More: 1},
	{ID: 10015, GiftID: 90010015, More: 1},
	{ID: 10016, GiftID: 90010016, More: 1},
	{ID: 10017, GiftID: 90010017, More: 1},
	{ID: 10018, GiftID: 90010018, More: 1},
	{ID: 10019, GiftID: 90010019, More: 1},
	{ID: 10020, GiftID: 90010020, More: 1},
	{ID: 10021, GiftID: 90010021, More: 1},
	{ID: 10022, GiftID: 90010022, More: 1},
	{ID: 10023, GiftID: 90010023, More: 1},
	{ID: 10024, GiftID: 90010024, More: 1},
	{ID: 10025, GiftID: 90010025, More: 1},
	{ID: 10026, GiftID: 90010026, More: 1},
	{ID: 10027, GiftID: 90010027, More: 1},
	{ID: 10028, GiftID: 90010028, More: 1},
	{ID: 10029, GiftID: 90010029, More: 1},
	{ID: 10030, GiftID: 90010030, More: 1},
	{ID: 10031, GiftID: 90010031, More: 1},
	{ID: 10032, GiftID: 90010032, More: 1},
	{ID: 10033, GiftID: 90010033, More: 1},
	{ID: 10034, GiftID: 90010034, More: 1},
	{ID: 10035, GiftID: 90010035, More: 1},
	{ID: 10036, GiftID: 90010036, More: 1},
	{ID: 10037, GiftID: 90010037, More: 1},
	{ID: 10038, GiftID: 90010038, More: 1},
	{ID: 10039, GiftID: 90010039, More: 1},
	{ID: 10040, GiftID: 90010040, More: 1},
	{ID: 10041, GiftID: 90010041, More: 1},
	{ID: 10042, GiftID: 90010042, More: 1},
	{ID: 10043, GiftID: 90010043, More: 1},
	{ID: 10044, GiftID: 90010044, More: 1},
	{ID: 10045, GiftID: 90010045, More: 1},
	{ID: 10046, GiftID: 90010046, More: 1},
	{ID: 10047, GiftID: 90010047, More: 1},
	{ID: 10048, GiftID: 90010048, More: 1},
	{ID: 10049, GiftID: 90010049, More: 1},
	{ID: 10050, GiftID: 90010050, More: 1},
	{ID: 10051, GiftID: 90010051, More: 1},
	{ID: 10052, GiftID: 90010052, More: 1},
	{ID: 10053, GiftID: 90010053, More: 1},
	{ID: 10054, GiftID: 90010054, More: 1},
	{ID: 10055, GiftID: 90010055, More: 1},
	{ID: 10056, GiftID: 90010056, More: 1},
	{ID: 10057, GiftID: 90010057, More: 1},
	{ID: 10058, GiftID: 90010058, More: 1},
	{ID: 10059, GiftID: 90010059, More: 1},
	{ID: 10060, GiftID: 90010060, More: 1},
	{ID: 10061, GiftID: 90010061, More: 1},
	{ID: 10062, GiftID: 90010062, More: 1},
	{ID: 10063, GiftID: 90010063, More: 1},
	{ID: 10064, GiftID: 90010064, More: 1},
	{ID: 10065, GiftID: 90010065, More: 1},
	{ID: 10066, GiftID: 90010066, More: 1},
	{ID: 10067, GiftID: 90010067, More: 1},
	{ID: 10068, GiftID: 90010068, More: 1},
	{ID: 10069, GiftID: 90010069, More: 1},
	{ID: 10070, GiftID: 90010070, More: 1},
	{ID: 10071, GiftID: 90010071, More: 1},
	{ID: 10072, GiftID: 90010072, More: 1},
	{ID: 10073, GiftID: 90010073, More: 1},
	{ID: 10074, GiftID: 90010074, More: 1},
	{ID: 10075, GiftID: 90010075, More: 1},
	{ID: 10076, GiftID: 90010076, More: 1},
	{ID: 10077, GiftID: 90010077, More: 1},
	{ID: 10078, GiftID: 90010078, More: 1},
	{ID: 10079, GiftID: 90010079, More: 1},
	{ID: 10080, GiftID: 90010080, More: 1},
	{ID: 10081, GiftID: 0, More: 2},
	{ID: 10082, GiftID: 0, More: 3},
	{ID: 10083, GiftID: 0, More: 5},
	{ID: 10084, GiftID: 0, More: 10},
	{ID: 10085, GiftID: 0, More: 15},
	{ID: 10086, GiftID: 0, More: 20},
}

// LuckyCoinOption is one activity_scratch_luckycoin.lua row.
type LuckyCoinOption struct {
	ID    int64
	Coins int64
	Price int64
}

// LuckyCoinOptions is activity_scratch_luckycoin.lua in row order.
var LuckyCoinOptions = []LuckyCoinOption{
	{ID: 1, Coins: 1, Price: 0},
	{ID: 2, Coins: 10, Price: 200},
	{ID: 3, Coins: 50, Price: 988},
	{ID: 4, Coins: 100, Price: 1888},
	{ID: 5, Coins: 200, Price: 3666},
	{ID: 6, Coins: 500, Price: 8888},
}
