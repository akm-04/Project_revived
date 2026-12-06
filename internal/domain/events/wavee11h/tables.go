// Package wavee11h holds the pure rules of the Wave E11H Sakura Wishes events:
// 1151 Sakura Wishes / Prayer Tree (activity_chest_us.lua) and 1198 Sakura
// Wishes 2 (activity_chest_us2.lua). It reads no clock, SQL, transaction or
// wire type.
package wavee11h

import "fmt"

const (
	// Activity1151ID is event 1151 (activity.lua "Prayer Tree",
	// xyd.Activities.SAKURA_WISHES, SakuraWishes.lua).
	Activity1151ID int64 = 1151
	// Activity1198ID is event 1198 (activity.lua re-release, SakuraWishes2.lua).
	Activity1198ID int64 = 1198

	// PolicyID is the registered contract identity the receipts and grants
	// record.
	PolicyID = "I11A_EVENTS_V1"

	// TicketItemID is misc.lua activity_chest_us_ticket and
	// activity_chest_us2_ticket; both events spend the same Pray Coupon.
	TicketItemID int64 = 50005166

	// DrawPeriod and SuperPeriod are the shared claim-ledger periods. Draw rows
	// carry the rolled rarity as their choice, so a rare draw is one lookup;
	// super rows carry the draw count at claim time as their tier.
	DrawPeriod  = "sakura-draw"
	SuperPeriod = "sakura-super"

	// OneDraw, TenDraw, OneTicketDraw and TenTicketDraw are the client's
	// award_id values (SakuraWishes.lua:24-75, SakuraWishes2.lua:20-99).
	OneDraw       int64 = 1
	TenDraw       int64 = 2
	OneTicketDraw int64 = 3
	TenTicketDraw int64 = 4
	// RarestChoice is the claim choice recorded for is_rarest (SX girl) drops,
	// distinguishing them from unflagged rarity-3 drops so pity only resets on
	// an SX drop (activity_chest_us.lua, activity_chest_us2.lua).
	RarestChoice = 4
)

// Drop is one activity_chest_us.lua or activity_chest_us2.lua row. Rarity is
// the row's rarity column; Hero is item.lua type -1 (a partner acquisition);
// IsRarest is the is_rarest column (1 for SX girls that reset the pity chest).
type Drop struct {
	Rarity   int64
	ItemID   int64
	Amount   int64
	Rate     int64
	VIPLimit int64
	Hero     bool
	IsRarest bool
}

// ClaimChoice returns the claim ledger choice value for this drop: RarestChoice
// for is_rarest rows, otherwise its 1..3 rarity.
func (drop Drop) ClaimChoice() int {
	if drop.IsRarest {
		return RarestChoice
	}
	return int(drop.Rarity)
}

// Method is one award_id request: how many draws it buys and how it pays.
type Method struct {
	Count        int64
	Ticket       bool
	CrystalPrice int64
}

// Table is one event's compiled collection and prices.
type Table struct {
	ActivityID    int64
	CrystalOne    int64
	CrystalTen    int64
	TicketItemID  int64
	PityThreshold int64
	Drops         []Drop
}

// Activity1151 is activity_chest_us.lua (26 rows) with misc.lua chest_us_price.
var Activity1151 = Table{
	ActivityID:    Activity1151ID,
	CrystalOne:    350,
	CrystalTen:    3000,
	TicketItemID:  TicketItemID,
	PityThreshold: 20,
	Drops: []Drop{
		{Rarity: 1, ItemID: 10001240, Amount: 1, Rate: 300, Hero: true},
		{Rarity: 1, ItemID: 40001214, Amount: 20, Rate: 400},
		{Rarity: 1, ItemID: 40001227, Amount: 20, Rate: 400},
		{Rarity: 1, ItemID: 40001177, Amount: 20, Rate: 400},
		{Rarity: 1, ItemID: 40001149, Amount: 20, Rate: 400},
		{Rarity: 1, ItemID: 50001671, Amount: 1, Rate: 350},
		{Rarity: 1, ItemID: 50001674, Amount: 1, Rate: 350},
		{Rarity: 1, ItemID: 50001173, Amount: 1, Rate: 400},
		{Rarity: 1, ItemID: 50002164, Amount: 1, Rate: 450},
		{Rarity: 1, ItemID: 50001174, Amount: 2, Rate: 400},
		{Rarity: 1, ItemID: 50002165, Amount: 2, Rate: 350},
		{Rarity: 1, ItemID: 50001005, Amount: 10, Rate: 700},
		{Rarity: 1, ItemID: 50001375, Amount: 3, Rate: 750},
		{Rarity: 1, ItemID: 50001181, Amount: 1, Rate: 450},
		{Rarity: 1, ItemID: 50001885, Amount: 1, Rate: 850},
		{Rarity: 1, ItemID: 50001886, Amount: 10, Rate: 900},
		{Rarity: 1, ItemID: 50005148, Amount: 5, Rate: 1000},
		{Rarity: 1, ItemID: 50005149, Amount: 1, Rate: 760},
		{Rarity: 2, ItemID: 10001126, Amount: 1, Rate: 130, Hero: true},
		{Rarity: 2, ItemID: 10001248, Amount: 1, Rate: 130, Hero: true},
		{Rarity: 2, ItemID: 10001134, Amount: 1, Rate: 130, Hero: true},
		{Rarity: 3, ItemID: 10001218, Amount: 1, Rate: 270, VIPLimit: 9, Hero: true, IsRarest: true},
		{Rarity: 3, ItemID: 10001230, Amount: 1, Rate: 260, VIPLimit: 9, Hero: true, IsRarest: true},
		{Rarity: 3, ItemID: 10001126, Amount: 1, Rate: 130, VIPLimit: 9, Hero: true},
		{Rarity: 3, ItemID: 10001248, Amount: 1, Rate: 130, VIPLimit: 9, Hero: true},
		{Rarity: 3, ItemID: 10001134, Amount: 1, Rate: 130, VIPLimit: 9, Hero: true},
	},
}

// Activity1198 is activity_chest_us2.lua (42 rows) with misc.lua
// chest_us2_price. The re-release carries no VIP-limited rows.
var Activity1198 = Table{
	ActivityID:    Activity1198ID,
	CrystalOne:    300,
	CrystalTen:    2888,
	TicketItemID:  TicketItemID,
	PityThreshold: 20,
	Drops: []Drop{
		{Rarity: 3, ItemID: 10001236, Amount: 1, Rate: 400, Hero: true, IsRarest: true},
		{Rarity: 3, ItemID: 10001216, Amount: 1, Rate: 30, Hero: true},
		{Rarity: 3, ItemID: 10001201, Amount: 1, Rate: 30, Hero: true},
		{Rarity: 3, ItemID: 10001192, Amount: 1, Rate: 30, Hero: true},
		{Rarity: 3, ItemID: 10001175, Amount: 1, Rate: 30, Hero: true},
		{Rarity: 3, ItemID: 10001159, Amount: 1, Rate: 30, Hero: true},
		{Rarity: 3, ItemID: 10001146, Amount: 1, Rate: 30, Hero: true},
		{Rarity: 3, ItemID: 10001140, Amount: 1, Rate: 30, Hero: true},
		{Rarity: 3, ItemID: 10001115, Amount: 1, Rate: 30, Hero: true},
		{Rarity: 3, ItemID: 10001066, Amount: 1, Rate: 30, Hero: true},
		{Rarity: 3, ItemID: 10001044, Amount: 1, Rate: 30, Hero: true},
		{Rarity: 3, ItemID: 10001043, Amount: 1, Rate: 30, Hero: true},
		{Rarity: 3, ItemID: 10001027, Amount: 1, Rate: 30, Hero: true},
		{Rarity: 3, ItemID: 10001015, Amount: 1, Rate: 30, Hero: true},
		{Rarity: 3, ItemID: 10001012, Amount: 1, Rate: 30, Hero: true},
		{Rarity: 2, ItemID: 40001193, Amount: 15, Rate: 305},
		{Rarity: 2, ItemID: 40001173, Amount: 15, Rate: 305},
		{Rarity: 2, ItemID: 40001163, Amount: 15, Rate: 305},
		{Rarity: 2, ItemID: 40001154, Amount: 15, Rate: 305},
		{Rarity: 2, ItemID: 40001145, Amount: 15, Rate: 305},
		{Rarity: 2, ItemID: 40001033, Amount: 15, Rate: 305},
		{Rarity: 2, ItemID: 40001127, Amount: 15, Rate: 305},
		{Rarity: 2, ItemID: 40001179, Amount: 15, Rate: 305},
		{Rarity: 2, ItemID: 40001075, Amount: 15, Rate: 305},
		{Rarity: 2, ItemID: 40001080, Amount: 15, Rate: 305},
		{Rarity: 2, ItemID: 50001174, Amount: 1, Rate: 305},
		{Rarity: 2, ItemID: 50001175, Amount: 1, Rate: 305},
		{Rarity: 2, ItemID: 90001021, Amount: 5, Rate: 305},
		{Rarity: 2, ItemID: 90001022, Amount: 5, Rate: 305},
		{Rarity: 2, ItemID: 90001015, Amount: 5, Rate: 305},
		{Rarity: 2, ItemID: 50001375, Amount: 1, Rate: 305},
		{Rarity: 2, ItemID: 50001686, Amount: 1, Rate: 300},
		{Rarity: 1, ItemID: 40001008, Amount: 5, Rate: 400},
		{Rarity: 1, ItemID: 40001020, Amount: 5, Rate: 400},
		{Rarity: 1, ItemID: 40001178, Amount: 5, Rate: 400},
		{Rarity: 1, ItemID: 40001022, Amount: 5, Rate: 400},
		{Rarity: 1, ItemID: 50001475, Amount: 1, Rate: 400},
		{Rarity: 1, ItemID: 50001016, Amount: 5, Rate: 400},
		{Rarity: 1, ItemID: 50001011, Amount: 1, Rate: 400},
		{Rarity: 1, ItemID: 20001091, Amount: 1, Rate: 400},
		{Rarity: 1, ItemID: 20001092, Amount: 1, Rate: 400},
		{Rarity: 1, ItemID: 50001004, Amount: 10, Rate: 400},
	},
}

// TableOf returns the compiled table of one event id.
func TableOf(activityID int64) (Table, bool) {
	switch activityID {
	case Activity1151ID:
		return Activity1151, true
	case Activity1198ID:
		return Activity1198, true
	default:
		return Table{}, false
	}
}

// Method returns the draw count and price of one award_id.
func (t Table) Method(awardID int64) (Method, error) {
	switch awardID {
	case OneDraw:
		return Method{Count: 1, CrystalPrice: t.CrystalOne}, nil
	case TenDraw:
		return Method{Count: 10, CrystalPrice: t.CrystalTen}, nil
	case OneTicketDraw:
		return Method{Count: 1, Ticket: true}, nil
	case TenTicketDraw:
		return Method{Count: 10, Ticket: true}, nil
	default:
		return Method{}, fmt.Errorf("%w: award_id %d", ErrInvalid, awardID)
	}
}

// SuperVIP is the lowest VIP level that can receive a rarity-3 reward (the
// client rule text's "Rate up" gate). 1198 carries no VIP-limited row, so 0.
func (t Table) SuperVIP() int64 {
	vip := int64(0)
	for _, drop := range t.Drops {
		if drop.Rarity >= 3 && drop.VIPLimit > vip {
			vip = drop.VIPLimit
		}
	}
	return vip
}

// ValidateTables proves the compiled census that the unit tests rely on.
func ValidateTables() error {
	if Activity1151.TicketItemID != TicketItemID || Activity1198.TicketItemID != TicketItemID {
		return fmt.Errorf("%w: ticket item census", ErrInvalid)
	}
	if len(Activity1151.Drops) != 26 || len(Activity1198.Drops) != 42 {
		return fmt.Errorf("%w: drop census %d/%d", ErrInvalid, len(Activity1151.Drops), len(Activity1198.Drops))
	}
	for _, table := range []Table{Activity1151, Activity1198} {
		if table.ActivityID <= 0 || table.CrystalOne <= 0 || table.CrystalTen <= 0 || table.PityThreshold <= 0 {
			return fmt.Errorf("%w: activity %d header", ErrInvalid, table.ActivityID)
		}
		supers := 0
		for _, drop := range table.Drops {
			if drop.ItemID <= 0 || drop.Amount <= 0 || drop.Rate <= 0 || drop.Rarity < 1 || drop.Rarity > 3 {
				return fmt.Errorf("%w: activity %d drop %d", ErrInvalid, table.ActivityID, drop.ItemID)
			}
			if drop.Rarity >= 3 {
				supers++
				if !drop.Hero {
					return fmt.Errorf("%w: activity %d super drop %d is not a partner", ErrInvalid, table.ActivityID, drop.ItemID)
				}
			}
		}
		if supers == 0 {
			return fmt.Errorf("%w: activity %d has no rarity-3 drop", ErrInvalid, table.ActivityID)
		}
	}
	return nil
}
