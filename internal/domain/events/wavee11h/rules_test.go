package wavee11h

import (
	"errors"
	"testing"
)

func TestTablesMatchClientChests(t *testing.T) {
	if err := ValidateTables(); err != nil {
		t.Fatal(err)
	}
	if len(Activity1151.Drops) != 26 {
		t.Fatalf("1151 rows = %d, want 26", len(Activity1151.Drops))
	}
	if len(Activity1198.Drops) != 42 {
		t.Fatalf("1198 rows = %d, want 42", len(Activity1198.Drops))
	}
	if Activity1151.CrystalOne != 350 || Activity1151.CrystalTen != 3000 {
		t.Fatalf("1151 prices = %d/%d", Activity1151.CrystalOne, Activity1151.CrystalTen)
	}
	if Activity1198.CrystalOne != 300 || Activity1198.CrystalTen != 2888 {
		t.Fatalf("1198 prices = %d/%d", Activity1198.CrystalOne, Activity1198.CrystalTen)
	}
	if Activity1151.TicketItemID != 50005166 || Activity1198.TicketItemID != 50005166 {
		t.Fatalf("ticket items = %d/%d", Activity1151.TicketItemID, Activity1198.TicketItemID)
	}
	if Activity1151.PityThreshold != 20 || Activity1198.PityThreshold != 20 {
		t.Fatalf("pity = %d/%d", Activity1151.PityThreshold, Activity1198.PityThreshold)
	}
	if Activity1151.SuperVIP() != 9 || Activity1198.SuperVIP() != 0 {
		t.Fatalf("super vip = %d/%d", Activity1151.SuperVIP(), Activity1198.SuperVIP())
	}
}

func TestRarestClaimChoiceDistinction(t *testing.T) {
	countRarest := func(drops []Drop) (rarest, unflaggedR3 int) {
		for _, drop := range drops {
			if drop.IsRarest {
				rarest++
				if drop.ClaimChoice() != RarestChoice {
					t.Fatalf("rarest drop %d choice = %d, want %d", drop.ItemID, drop.ClaimChoice(), RarestChoice)
				}
			} else if drop.Rarity == 3 {
				unflaggedR3++
				if drop.ClaimChoice() != 3 {
					t.Fatalf("unflagged rarity-3 drop %d choice = %d, want 3", drop.ItemID, drop.ClaimChoice())
				}
			}
		}
		return rarest, unflaggedR3
	}
	if r, u := countRarest(Activity1151.Drops); r != 2 || u != 3 {
		t.Fatalf("1151 rarest=%d unflaggedR3=%d, want 2/3", r, u)
	}
	if r, u := countRarest(Activity1198.Drops); r != 1 || u != 14 {
		t.Fatalf("1198 rarest=%d unflaggedR3=%d, want 1/14", r, u)
	}
}

func TestMethodCosts(t *testing.T) {
	one, err := Activity1151.Method(OneDraw)
	if err != nil || one.Count != 1 || one.Ticket || one.CrystalPrice != 350 {
		t.Fatalf("1151 one = %#v %v", one, err)
	}
	ten, err := Activity1151.Method(TenDraw)
	if err != nil || ten.Count != 10 || ten.Ticket || ten.CrystalPrice != 3000 {
		t.Fatalf("1151 ten = %#v %v", ten, err)
	}
	oneTicket, err := Activity1198.Method(OneTicketDraw)
	if err != nil || oneTicket.Count != 1 || !oneTicket.Ticket {
		t.Fatalf("1198 one ticket = %#v %v", oneTicket, err)
	}
	tenTicket, err := Activity1198.Method(TenTicketDraw)
	if err != nil || tenTicket.Count != 10 || !tenTicket.Ticket {
		t.Fatalf("1198 ten ticket = %#v %v", tenTicket, err)
	}
	if _, err := Activity1151.Method(5); !errors.Is(err, ErrInvalid) {
		t.Fatalf("award 5 err = %v", err)
	}
}

func TestPickHonoursVIPLimitAndWeights(t *testing.T) {
	cases := []struct {
		name string
		vip  int64
		drop func(Drop) bool
	}{
		{name: "vip0", vip: 0, drop: func(drop Drop) bool { return drop.VIPLimit == 0 }},
		{name: "vip9", vip: 9, drop: func(Drop) bool { return true }},
	}
	for _, testCase := range cases {
		total := int64(0)
		eligible := make(map[int]bool)
		for index, drop := range Activity1151.Drops {
			if testCase.drop(drop) {
				total += drop.Rate
				eligible[index] = true
			}
		}
		seen := make(map[int]int64)
		for value := uint64(0); value < uint64(total); value++ {
			drop, err := Pick(Activity1151.Drops, testCase.vip, value)
			if err != nil {
				t.Fatalf("%s pick %d: %v", testCase.name, value, err)
			}
			if drop.VIPLimit > testCase.vip {
				t.Fatalf("%s pick %d returned vip-limited %#v", testCase.name, value, drop)
			}
			matched := false
			for index, candidate := range Activity1151.Drops {
				if candidate == drop {
					seen[index] += 1
					matched = true
					break
				}
			}
			if !matched {
				t.Fatalf("%s pick %d returned an unknown drop %#v", testCase.name, value, drop)
			}
		}
		for index, drop := range Activity1151.Drops {
			if !eligible[index] {
				if seen[index] != 0 {
					t.Fatalf("%s saw ineligible row %d %d times", testCase.name, index, seen[index])
				}
				continue
			}
			if seen[index] != drop.Rate {
				t.Fatalf("%s row %d count = %d, want %d", testCase.name, index, seen[index], drop.Rate)
			}
		}
	}
	if _, err := Pick(nil, 9, 0); !errors.Is(err, ErrRefused) {
		t.Fatalf("empty pick err = %v", err)
	}
}

func TestProgressResetsOnRareAndChest(t *testing.T) {
	cases := []struct {
		draws, lastRare, lastSuper, want int64
	}{
		{draws: 0, want: 0},
		{draws: 19, want: 19},
		{draws: 20, want: 20},
		{draws: 25, lastRare: 5, want: 20},
		{draws: 25, lastRare: 25, want: 0},
		{draws: 25, lastSuper: 20, want: 5},
		{draws: 22, lastRare: 22, lastSuper: 20, want: 0},
		{draws: 5, lastSuper: 20, want: 0},
	}
	for _, testCase := range cases {
		if got := Progress(testCase.draws, testCase.lastRare, testCase.lastSuper); got != testCase.want {
			t.Fatalf("Progress(%d,%d,%d) = %d, want %d", testCase.draws, testCase.lastRare, testCase.lastSuper, got, testCase.want)
		}
	}
}

func TestSuperChestPoolAndGate(t *testing.T) {
	if err := SuperAllowed(Activity1151, 0, 20); !errors.Is(err, ErrRefused) {
		t.Fatalf("1151 vip0 gate err = %v", err)
	}
	if err := SuperAllowed(Activity1151, 9, 19); !errors.Is(err, ErrRefused) {
		t.Fatalf("1151 short pity err = %v", err)
	}
	if err := SuperAllowed(Activity1151, 9, 20); err != nil {
		t.Fatalf("1151 allowed err = %v", err)
	}
	if err := SuperAllowed(Activity1198, 0, 20); err != nil {
		t.Fatalf("1198 allowed err = %v", err)
	}
	if _, err := SuperDrop(Activity1151.Drops, 0, 0); !errors.Is(err, ErrRefused) {
		t.Fatalf("1151 vip0 super drop err = %v", err)
	}
	for _, table := range []Table{Activity1151, Activity1198} {
		vip := table.SuperVIP()
		total := int64(0)
		for _, drop := range table.Drops {
			if drop.Rarity >= 3 {
				total += drop.Rate
			}
		}
		seen := make(map[int64]int64)
		for value := uint64(0); value < uint64(total); value++ {
			drop, err := SuperDrop(table.Drops, vip, value)
			if err != nil {
				t.Fatalf("%d super %d: %v", table.ActivityID, value, err)
			}
			if drop.Rarity < 3 || !drop.Hero {
				t.Fatalf("%d super returned %#v", table.ActivityID, drop)
			}
			seen[drop.ItemID] += 1
		}
		for _, drop := range table.Drops {
			if drop.Rarity < 3 {
				continue
			}
			if seen[drop.ItemID] != drop.Rate {
				t.Fatalf("%d super item %d count = %d, want %d", table.ActivityID, drop.ItemID, seen[drop.ItemID], drop.Rate)
			}
		}
	}
}

func TestDrawIsDeterministic(t *testing.T) {
	values := []uint64{0, 1, 300, 301, 100000}
	draw := func(offset uint64) uint64 { return values[offset] }
	first, err := Draw(Activity1198.Drops, 0, 5, draw)
	if err != nil {
		t.Fatal(err)
	}
	second, err := Draw(Activity1198.Drops, 0, 5, draw)
	if err != nil {
		t.Fatal(err)
	}
	for index := range first {
		if first[index] != second[index] {
			t.Fatalf("draw %d differs: %#v vs %#v", index, first[index], second[index])
		}
	}
	if _, err := Draw(Activity1198.Drops, 0, 11, draw); !errors.Is(err, ErrInvalid) {
		t.Fatalf("eleven draw err = %v", err)
	}
}
