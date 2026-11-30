package lvbu_test

import (
	"errors"
	"reflect"
	"sort"
	"testing"

	cd "gxb.local/backend/v2/internal/domain/combat"
	d "gxb.local/backend/v2/internal/domain/events/lvbu"
	"gxb.local/backend/v2/internal/domain/identity"
)

func TestTournamentStopRule(t *testing.T) {
	for _, testCase := range []struct {
		wins, losses int64
		over         bool
	}{
		{0, 0, false}, {7, 1, false}, {7, 0, false},
		{8, 0, true}, {8, 1, true}, {0, 2, true}, {6, 2, true}, {9, 0, true},
	} {
		if got := d.TournamentOver(testCase.wins, testCase.losses); got != testCase.over {
			t.Fatalf("TournamentOver(%d,%d)=%v", testCase.wins, testCase.losses, got)
		}
	}
}

func TestMatchRewardAndUpRate(t *testing.T) {
	catalog := catalog(t)
	for _, testCase := range []struct {
		wins    int64
		dollars int64
		point   int64
	}{{0, 1000, 1}, {1, 50000, 2}, {5, 300000, 6}, {7, 500000, 10}, {8, 800000, 15}} {
		row, err := d.MatchRewardFor(catalog, testCase.wins)
		if err != nil {
			t.Fatal(err)
		}
		if row.Dollars != testCase.dollars || row.Point != testCase.point {
			t.Fatalf("match %d = %+v", testCase.wins, row)
		}
	}
	if _, err := d.MatchRewardFor(catalog, 9); !errors.Is(err, d.ErrUnavailable) {
		t.Fatalf("match 9: %v", err)
	}
	for _, testCase := range []struct {
		star int64
		rate int64
	}{{0, 0}, {1, 0}, {2, 0}, {3, 5}, {4, 10}, {5, 20}, {6, 0}} {
		rate, err := d.UpRateForStar(catalog, testCase.star)
		if err != nil || rate != testCase.rate {
			t.Fatalf("star %d rate %d err %v", testCase.star, rate, err)
		}
	}
	for _, testCase := range []struct {
		base, rate, dollars int64
	}{{100000, 0, 100000}, {100000, 5, 105000}, {100000, 10, 110000}, {100000, 20, 120000}, {50000, 5, 52500}, {1000, 5, 1050}, {0, 20, 0}} {
		if got := d.RewardDollars(testCase.base, testCase.rate); got != testCase.dollars {
			t.Fatalf("RewardDollars(%d,%d)=%d", testCase.base, testCase.rate, got)
		}
	}
	hero, err := d.TournamentUpHero(catalog)
	if err != nil || hero != 10001242 {
		t.Fatalf("up hero %d err %v", hero, err)
	}
}

func TestPickOpponentOrderAndWindow(t *testing.T) {
	stream := cd.NewStream([32]byte{7, 7, 7})
	candidates := []d.Opponent{}
	for index := int64(0); index < 25; index++ {
		candidates = append(candidates, d.Opponent{PlayerID: 500 + index*10, Score: index * 100, PartnerIDs: []int64{1, 2, 3, 4, 5}})
	}
	// Own score 1200: the window is the ten rows with the smallest
	// (distance, player id) tuple; farther and higher-id tied rows never win.
	type windowRow struct {
		player   int64
		distance int64
	}
	window := make([]windowRow, 0, len(candidates))
	for _, candidate := range candidates {
		delta := candidate.Score - 1200
		if delta < 0 {
			delta = -delta
		}
		window = append(window, windowRow{player: candidate.PlayerID, distance: delta})
	}
	sort.Slice(window, func(left, right int) bool {
		if window[left].distance != window[right].distance {
			return window[left].distance < window[right].distance
		}
		return window[left].player < window[right].player
	})
	nearest := map[int64]bool{}
	for _, row := range window[:10] {
		nearest[row.player] = true
	}
	seen := map[int64]bool{}
	for seed := 0; seed < 64; seed++ {
		picked, found, err := d.PickOpponent(candidates, 1200, map[int64]bool{}, cd.NewStream([32]byte{byte(seed), 1}))
		if err != nil || !found {
			t.Fatalf("seed %d: %v %v", seed, found, err)
		}
		if !nearest[picked.PlayerID] {
			t.Fatalf("seed %d picked %d outside the nearest ten", seed, picked.PlayerID)
		}
		seen[picked.PlayerID] = true
	}
	if len(seen) < 5 {
		t.Fatalf("the window never varied: %v", seen)
	}
	// A met candidate is skipped even when it is the nearest one.
	met := map[int64]bool{700: true}
	for seed := 0; seed < 32; seed++ {
		picked, found, err := d.PickOpponent(candidates, 700, met, cd.NewStream([32]byte{byte(seed), 2}))
		if err != nil || !found || picked.PlayerID == 700 {
			t.Fatalf("met candidate picked: %d %v %v", picked.PlayerID, found, err)
		}
	}
	if _, found, err := d.PickOpponent(nil, 0, nil, stream); err != nil || found {
		t.Fatalf("empty candidates %v %v", found, err)
	}
}

func TestRobotFallback(t *testing.T) {
	catalog := catalog(t)
	pool := map[int64]bool{}
	for _, hero := range catalog.TeamHero {
		pool[hero.HeroID] = true
	}
	teams := map[string]bool{}
	for seed := 0; seed < 16; seed++ {
		team, err := d.RobotTeam(catalog, cd.NewStream([32]byte{byte(seed), 3}))
		if err != nil {
			t.Fatal(err)
		}
		if len(team) != d.TeamSize {
			t.Fatalf("robot team %v", team)
		}
		seen := map[int64]bool{}
		for _, id := range team {
			if !pool[id] || seen[id] {
				t.Fatalf("robot team %v is not five distinct pool heroes", team)
			}
			seen[id] = true
		}
		teams[string(rune(seed))] = true
	}
	if len(teams) < 2 {
		t.Fatal("the robot team never varies")
	}
}

func TestRankOrderAndTies(t *testing.T) {
	catalog := catalog(t)
	rows := []d.LadderRow{
		{Player: 90, Score: 10},
		{Player: 30, Score: 30},
		{Player: 20, Score: 30},
		{Player: 10, Score: 0},
		{Player: 40, Score: 20},
	}
	ordered := d.OrderedLadder(rows)
	want := []identity.PlayerID{20, 30, 40, 90, 10}
	for index, row := range ordered {
		if row.Player != want[index] {
			t.Fatalf("ordered ladder %+v", ordered)
		}
	}
	ranked, err := d.RankedAwards(catalog, rows)
	if err != nil {
		t.Fatal(err)
	}
	if len(ranked) != 4 {
		t.Fatalf("ranked %d rows", len(ranked))
	}
	if ranked[0].Rank != 1 || ranked[0].Player != 20 || ranked[1].Rank != 2 || ranked[1].Player != 30 {
		t.Fatalf("ties are not broken by player id: %+v", ranked)
	}
	if ranked[3].Rank != 4 || ranked[3].Award.ID != 4 {
		t.Fatalf("rank 4 award %+v", ranked[3])
	}
	for _, testCase := range []struct {
		rank int64
		id   int64
	}{{1, 1}, {10, 10}, {11, 11}, {20, 11}, {21, 12}, {70, 15}, {71, 16}, {100, 16}} {
		award, err := d.RankAwardFor(catalog, testCase.rank)
		if err != nil || award.ID != testCase.id {
			t.Fatalf("rank %d award %+v err %v", testCase.rank, award, err)
		}
	}
	if _, err := d.RankAwardFor(catalog, 101); !errors.Is(err, d.ErrInvalid) {
		t.Fatalf("rank 101: %v", err)
	}
	many := make([]d.LadderRow, 0, 120)
	for index := int64(1); index <= 120; index++ {
		many = append(many, d.LadderRow{Player: identity.PlayerID(1000 + index), Score: 1000 - index})
	}
	limited, err := d.RankedAwards(catalog, many)
	if err != nil || len(limited) != d.TournamentRankLimit {
		t.Fatalf("rank limit %d err %v", len(limited), err)
	}
}

func TestTournamentTemplateParams(t *testing.T) {
	params := d.TournamentTemplate(10001001)
	if params["player_id"] != int64(0) || params["partner_id"] != int64(10001001) || params["table_id"] != int64(10001001) {
		t.Fatalf("identity %+v", params)
	}
	if params["star"] != int64(5) || params["lev"] != int64(100) || params["color"] != int64(16) {
		t.Fatalf("level %+v", params)
	}
	if !reflect.DeepEqual(params["skills"], []any{int64(100), int64(100), int64(80), int64(60), int64(0), int64(0)}) {
		t.Fatalf("skills %+v", params["skills"])
	}
	if !reflect.DeepEqual(params["equips"], []any{int64(0), int64(1), int64(1), int64(1), int64(1), int64(1)}) {
		t.Fatalf("equips %+v", params["equips"])
	}
}

// TestClientRewardTablesAreTheServerRows pins every activity_lvbu_match and
// activity_lvbu_award row, plus both up-rate vectors, to the values the stock
// client data tables carry. A win run is 8-0 and a loss run ends at two
// losses; both select the match row of their total win count.
func TestClientRewardTablesAreTheServerRows(t *testing.T) {
	catalog := catalog(t)
	// data/tables/activity_lvbu_match.lua:9-62: id, dollars, point.
	matchRows := []struct {
		wins    int64
		dollars int64
		point   int64
	}{
		{0, 1000, 1}, {1, 50000, 2}, {2, 100000, 3}, {3, 150000, 4}, {4, 200000, 5},
		{5, 300000, 6}, {6, 400000, 8}, {7, 500000, 10}, {8, 800000, 15},
	}
	for _, row := range matchRows {
		got, err := d.MatchRewardFor(catalog, row.wins)
		if err != nil {
			t.Fatalf("match row %d: %v", row.wins, err)
		}
		if got.Dollars != row.dollars || got.Point != row.point {
			t.Fatalf("match row %d = %+v want dollars %d point %d", row.wins, got, row.dollars, row.point)
		}
	}

	// misc.lua:7552-7562: activity_lvbu_fengxian_add_rate and
	// activity_lvbu_up_add_rate are both 0.0|0.0|0.05|0.1|0.2 by star 1..5.
	rates := []int64{0, 0, 5, 10, 20}
	for star := int64(1); star <= int64(len(rates)); star++ {
		got, err := d.UpRateForStar(catalog, star)
		if err != nil || got != rates[star-1] {
			t.Fatalf("star %d rate %d want %d err %v", star, got, rates[star-1], err)
		}
	}
	// LvbuWorldCampusResultWindow.lua:90-107 prints base = dollars/(1+rate)
	// and bonus = dollars-base; the server sends the total that divides back
	// to the table dollars for every row and every star.
	for _, row := range matchRows {
		for _, rate := range rates {
			want := row.dollars + row.dollars*rate/100
			if got := d.RewardDollars(row.dollars, rate); got != want {
				t.Fatalf("row %d rate %d dollars %d want %d", row.wins, rate, got, want)
			}
			if base := want * 100 / (100 + rate); base != row.dollars {
				t.Fatalf("row %d rate %d client base %d want %d", row.wins, rate, base, row.dollars)
			}
		}
	}

	// data/tables/activity_lvbu_award.lua:10-121: id, range, diamond, item.
	type itemAmount struct{ itemID, amount int64 }
	awardRows := []struct {
		id, low, high, diamond int64
		items                  []itemAmount
	}{
		{1, 1, 1, 200, []itemAmount{{50009390, 1}, {120001205, 1}, {50009456, 1}}},
		{2, 2, 2, 150, []itemAmount{{50009390, 1}, {120001205, 1}, {50009456, 1}}},
		{3, 3, 3, 140, []itemAmount{{50009390, 1}, {120001205, 1}, {50009456, 1}}},
		{4, 4, 4, 130, []itemAmount{{50009390, 1}, {120001205, 1}, {50009456, 1}}},
		{5, 5, 5, 120, []itemAmount{{50009390, 1}, {120001205, 1}, {50009456, 1}}},
		{6, 6, 6, 100, []itemAmount{{50009390, 1}, {120001205, 1}, {50009456, 1}}},
		{7, 7, 7, 90, []itemAmount{{50009390, 1}, {120001205, 1}, {50009456, 1}}},
		{8, 8, 8, 80, []itemAmount{{50009390, 1}, {120001205, 1}, {50009456, 1}}},
		{9, 9, 9, 70, []itemAmount{{50009390, 1}, {120001205, 1}, {50009456, 1}}},
		{10, 10, 10, 60, []itemAmount{{50009390, 1}, {120001205, 1}, {50009456, 1}}},
		{11, 11, 20, 50, []itemAmount{{120001205, 1}, {50005148, 30}}},
		{12, 21, 30, 40, []itemAmount{{120001205, 1}, {50005148, 25}}},
		{13, 31, 40, 30, []itemAmount{{120001205, 1}, {50005148, 20}}},
		{14, 41, 50, 20, []itemAmount{{120001205, 1}, {50005148, 15}}},
		{15, 51, 70, 10, []itemAmount{{120001205, 1}, {50005148, 10}}},
		{16, 71, 100, 10, []itemAmount{{120001205, 1}, {50005148, 5}}},
	}
	for _, want := range awardRows {
		for _, rank := range []int64{want.low, want.high} {
			got, err := d.RankAwardFor(catalog, rank)
			if err != nil {
				t.Fatalf("rank %d: %v", rank, err)
			}
			if got.ID != want.id || got.Diamond != want.diamond || got.Range != [2]int64{want.low, want.high} {
				t.Fatalf("rank %d award %+v want id %d range %d|%d diamond %d", rank, got, want.id, want.low, want.high, want.diamond)
			}
			if len(got.Items) != len(want.items) {
				t.Fatalf("rank %d items %+v", rank, got.Items)
			}
			for index, item := range want.items {
				if got.Items[index].ItemID != item.itemID || got.Items[index].ItemNum != item.amount {
					t.Fatalf("rank %d item %d = %+v want %d x%d", rank, index, got.Items[index], item.itemID, item.amount)
				}
			}
		}
	}
	for rank := int64(1); rank <= 100; rank++ {
		want := int64(0)
		for _, row := range awardRows {
			if rank >= row.low && rank <= row.high {
				want = row.id
			}
		}
		got, err := d.RankAwardFor(catalog, rank)
		if err != nil || got.ID != want {
			t.Fatalf("rank %d award id %d want %d err %v", rank, got.ID, want, err)
		}
	}
}
