package lvbu_test

import (
	"errors"
	"testing"

	cd "gxb.local/backend/v2/internal/domain/combat"
	d "gxb.local/backend/v2/internal/domain/events/lvbu"
)

func TestSummonFreeSingleAndFive(t *testing.T) {
	catalog := catalog(t)
	state := initial(t, 1)
	free, err := d.Summon(state, catalog, 21, 1, cd.NewStream([32]byte{1, 2, 3}))
	if err != nil {
		t.Fatal(err)
	}
	if free.Cost.Crystal != 0 || free.State.FreeSummonTimes != 0 || free.State.SummonTimes != 1 {
		t.Fatalf("free draw %+v cost %+v", free.State, free.Cost)
	}
	if free.Reply["free_summon_times"] != int64(0) || free.Reply["summon_times"] != int64(1) {
		t.Fatalf("free reply %#v", free.Reply)
	}
	awards, _ := free.Reply["awards"].([]any)
	if len(awards) != 1 || len(free.Grants) != 1 || free.Grants[0].ItemID == 0 {
		t.Fatalf("free awards %#v grants %#v", awards, free.Grants)
	}
	if _, err := d.Summon(free.State, catalog, 21, 1, cd.NewStream([32]byte{1, 2, 3})); !errors.Is(err, d.ErrRefused) {
		t.Fatalf("second free draw: %v", err)
	}

	paidState := initial(t, 1)
	paidState.FreeSummonTimes = 0
	var five d.Result
	for seed := 0; seed < 256; seed++ {
		candidate, drawErr := d.Summon(paidState, catalog, 21, 3, cd.NewStream([32]byte{byte(seed), 9, 9}))
		if drawErr != nil {
			t.Fatal(drawErr)
		}
		if candidate.State.LuckyStar == 0 {
			five = candidate
			break
		}
	}
	if five.State.SummonTimes != 5 {
		t.Fatal("no five-draw without a star hit")
	}
	if five.Cost.Crystal != 950 || five.State.SummonTimes != 5 || five.State.Normal != 750 || five.State.Luck != 750 {
		t.Fatalf("five draw %+v cost %+v", five.State, five.Cost)
	}
	fiveAwards, _ := five.Reply["awards"].([]any)
	if len(fiveAwards) != 5 || len(five.Grants) != 5 {
		t.Fatalf("five awards %d grants %d", len(fiveAwards), len(five.Grants))
	}
	for _, grant := range five.Grants {
		if grant.ItemID <= 0 || grant.Amount <= 0 {
			t.Fatalf("dropbox grant %+v", grant)
		}
	}
}

func TestSummonRefusesVIPType(t *testing.T) {
	if _, err := d.Summon(initial(t, 1), catalog(t), 22, 1, cd.NewStream([32]byte{1})); !errors.Is(err, d.ErrRefused) {
		t.Fatalf("type 22: %v", err)
	}
	if _, err := d.Summon(initial(t, 1), catalog(t), 21, 4, cd.NewStream([32]byte{1})); !errors.Is(err, d.ErrInvalid) {
		t.Fatalf("index 4: %v", err)
	}
	state := initial(t, 1)
	state.FreeSummonTimes = 0
	if _, err := d.Summon(state, catalog(t), 21, 1, cd.NewStream([32]byte{1})); !errors.Is(err, d.ErrRefused) {
		t.Fatalf("spent free draw: %v", err)
	}
}

func TestSummonLuckyStarResetsLuck(t *testing.T) {
	state := initial(t, 1)
	state.FreeSummonTimes = 0
	state.Luck = d.LuckCertain - 150
	state.Normal = d.LuckCertain - 150
	result, err := d.Summon(state, catalog(t), 21, 2, cd.NewStream([32]byte{7, 7, 7}))
	if err != nil {
		t.Fatal(err)
	}
	if result.State.LuckyStar != 1 || result.State.Luck != 0 || result.State.Normal != 0 {
		t.Fatalf("star hit %+v", result.State)
	}
	if len(result.Grants) != 0 {
		t.Fatalf("a star hit granted items %#v", result.Grants)
	}
	awards, _ := result.Reply["awards"].([]any)
	if len(awards) != 1 {
		t.Fatalf("star awards %#v", awards)
	}
	row, _ := awards[0].(map[string]any)
	if row["table_id"] != int64(-1) || row["lucky_star"] != int64(1) || row["item_num"] != int64(1) {
		t.Fatalf("star row %#v", row)
	}
}

func TestClaimMilestone(t *testing.T) {
	catalog := catalog(t)
	state := initial(t, 1)
	state.SummonTimes = 10
	claim, err := d.ClaimMilestone(state, catalog, 1, nil)
	if err != nil {
		t.Fatal(err)
	}
	if claim.State.IsAwards[0] != 1 {
		t.Fatalf("award flag %+v", claim.State.IsAwards)
	}
	if len(claim.Grants) != 1 || claim.Grants[0].ItemID != 50001317 || claim.Grants[0].Amount != 2 {
		t.Fatalf("milestone grant %#v", claim.Grants)
	}
	awards, _ := claim.Reply["awards"].([]any)
	if len(awards) != 1 {
		t.Fatalf("milestone awards %#v", awards)
	}
	if _, err := d.ClaimMilestone(claim.State, catalog, 1, nil); !errors.Is(err, d.ErrRefused) {
		t.Fatalf("second claim: %v", err)
	}
	if _, err := d.ClaimMilestone(state, catalog, 2, nil); !errors.Is(err, d.ErrRefused) {
		t.Fatalf("threshold: %v", err)
	}
	if _, err := d.ClaimMilestone(state, catalog, 6, nil); !errors.Is(err, d.ErrInvalid) {
		t.Fatalf("award 6: %v", err)
	}
}

func TestShopExchangeStarCostVIPAndLimit(t *testing.T) {
	catalog := catalog(t)
	state := initial(t, 1)
	state.LuckyStar = 3
	first, err := d.ShopExchange(state, catalog, 1, 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	if first.State.LuckyStar != 1 || first.State.ExchangeTimes[0] != 1 {
		t.Fatalf("exchange state %+v", first.State)
	}
	if len(first.Grants) != 1 || first.Grants[0].ItemID != 120001084 {
		t.Fatalf("exchange grant %#v", first.Grants)
	}
	if _, err := d.ShopExchange(state, catalog, 7, 8, nil); !errors.Is(err, d.ErrRefused) {
		t.Fatalf("vip gate: %v", err)
	}
	vip := initial(t, 1)
	vip.LuckyStar = 12
	row, err := d.ShopExchange(vip, catalog, 7, 9, nil)
	if err != nil {
		t.Fatal(err)
	}
	if row.State.LuckyStar != 6 || row.State.ExchangeTimes[6] != 1 {
		t.Fatalf("vip row %+v", row.State)
	}
	if _, err := d.ShopExchange(row.State, catalog, 7, 9, nil); !errors.Is(err, d.ErrRefused) {
		t.Fatalf("per-id limit: %v", err)
	}
	poor := initial(t, 1)
	poor.LuckyStar = 1
	if _, err := d.ShopExchange(poor, catalog, 1, 0, nil); !errors.Is(err, d.ErrRefused) {
		t.Fatalf("short stars: %v", err)
	}
}

func TestShopExchangeHeroLine(t *testing.T) {
	catalog := catalog(t)
	state := initial(t, 1)
	state.LuckyStar = 6
	result, err := d.ShopExchange(state, catalog, 8, 9, map[int64]bool{10001181: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Grants) != 0 {
		t.Fatalf("hero gift settled items %#v", result.Grants)
	}
	if len(result.HeroAwards) != 1 || result.HeroAwards[0].TableID != 10001181 || result.HeroAwards[0].AwardIndex != 0 {
		t.Fatalf("hero awards %#v", result.HeroAwards)
	}
}

func TestCardGrantOnce(t *testing.T) {
	state := initial(t, 1)
	grant, err := d.CardGrant(state, catalog(t), d.CardFacts{})
	if err != nil {
		t.Fatal(err)
	}
	if !grant.State.CardClaimed || len(grant.Grants) != 1 || grant.Grants[0].ItemID != 50001316 || grant.Grants[0].Amount != 1 {
		t.Fatalf("card grant %+v %#v", grant.State, grant.Grants)
	}
	if grant.Reply["fengxian_times"] != int64(0) {
		t.Fatalf("card reply %#v", grant.Reply)
	}
	if _, err := d.CardGrant(grant.State, catalog(t), d.CardFacts{}); !errors.Is(err, d.ErrRefused) {
		t.Fatalf("second card: %v", err)
	}
	if _, err := d.CardGrant(state, catalog(t), d.CardFacts{HeroOwned: true}); !errors.Is(err, d.ErrRefused) {
		t.Fatalf("owned hero: %v", err)
	}
	if _, err := d.CardGrant(state, catalog(t), d.CardFacts{CardCount: 1}); !errors.Is(err, d.ErrRefused) {
		t.Fatalf("held card: %v", err)
	}
}

func TestRepairCostsAndHeroAward(t *testing.T) {
	result, err := d.Repair(initial(t, 1), catalog(t))
	if err != nil {
		t.Fatal(err)
	}
	if result.Cost.LvbuCoin != 10000000 || len(result.Cost.Items) != 1 || result.Cost.Items[0].ItemID != 50001316 {
		t.Fatalf("repair cost %+v", result.Cost)
	}
	if len(result.HeroAwards) != 1 || result.HeroAwards[0].TableID != 10001041 || !result.HeroAwards[0].RefuseWhenOwned || result.HeroAwards[0].ReplyKey != "partner_info" {
		t.Fatalf("repair hero %#v", result.HeroAwards)
	}
}

func TestShopBuyPriceGatesAndLimits(t *testing.T) {
	catalog := catalog(t)
	state := initial(t, 1)
	buy, err := d.ShopBuy(state, catalog, 3, 2, d.ShopFacts{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if buy.Cost.LvbuCoin != 160000 {
		t.Fatalf("price %+v", buy.Cost)
	}
	if len(buy.Grants) != 1 || buy.Grants[0].ItemID != 60001472 || buy.Grants[0].Amount != 2 {
		t.Fatalf("gift grant %#v", buy.Grants)
	}
	awards, _ := buy.Reply["awards"].([]any)
	row, _ := awards[0].(map[string]any)
	if row["item_num"] != int64(2) {
		t.Fatalf("award row %#v", row)
	}
	if _, err := d.ShopBuy(state, catalog, 4, 1, d.ShopFacts{}, nil); !errors.Is(err, d.ErrRefused) {
		t.Fatalf("locked row: %v", err)
	}
	if _, err := d.ShopBuy(state, catalog, 4, 1, d.ShopFacts{KratosStar: 5}, nil); err != nil {
		t.Fatalf("star gate: %v", err)
	}
	if _, err := d.ShopBuy(state, catalog, 10, 1, d.ShopFacts{}, nil); !errors.Is(err, d.ErrRefused) {
		t.Fatalf("memoir gate: %v", err)
	}
	if _, err := d.ShopBuy(state, catalog, 10, 1, d.ShopFacts{MemoirOwned: true}, nil); err != nil {
		t.Fatalf("memoir owned: %v", err)
	}
	if _, err := d.ShopBuy(state, catalog, 15, 1, d.ShopFacts{RaisingChildOwned: true}, nil); err != nil {
		t.Fatalf("raising child owned: %v", err)
	}
	if _, err := d.ShopBuy(state, catalog, 3, 11, d.ShopFacts{}, nil); !errors.Is(err, d.ErrRefused) {
		t.Fatalf("num 11: %v", err)
	}
	if _, err := d.ShopBuy(state, catalog, 3, 0, d.ShopFacts{}, nil); !errors.Is(err, d.ErrInvalid) {
		t.Fatalf("num 0: %v", err)
	}
	if _, err := d.ShopBuy(state, catalog, 2, 1, d.ShopFacts{}, nil); !errors.Is(err, d.ErrRefused) {
		t.Fatalf("SP row through 1430: %v", err)
	}
}

func TestShopBuyFengxianStageLimit(t *testing.T) {
	catalog := catalog(t)
	state := initial(t, 1)
	state.FengxianTimes = 79
	facts := d.ShopFacts{KratosStar: 5, KratosFengxianTier: 0}
	if stage := d.FengxianStage(catalog, state.FengxianTimes, facts.KratosStar, facts.KratosFengxianTier); stage != 1 {
		t.Fatalf("stage %d", stage)
	}
	if _, err := d.ShopBuy(state, catalog, 12, 2, facts, nil); !errors.Is(err, d.ErrRefused) {
		t.Fatalf("stage 1 limit: %v", err)
	}
	buy, err := d.ShopBuy(state, catalog, 12, 1, facts, nil)
	if err != nil {
		t.Fatal(err)
	}
	if buy.State.FengxianTimes != 80 {
		t.Fatalf("fengxian counter %d", buy.State.FengxianTimes)
	}
	noHero := initial(t, 1)
	if _, err := d.ShopBuy(noHero, catalog, 12, 1, d.ShopFacts{}, nil); !errors.Is(err, d.ErrRefused) {
		t.Fatalf("stage 0: %v", err)
	}
	unlimited := initial(t, 1)
	unlimited.FengxianTimes = 330
	if stage := d.FengxianStage(catalog, unlimited.FengxianTimes, 5, 2); stage != 4 {
		t.Fatalf("stage 4 selection %d", stage)
	}
	buy, err = d.ShopBuy(unlimited, catalog, 12, 10, d.ShopFacts{KratosStar: 5, KratosFengxianTier: 2}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if buy.State.FengxianTimes != 340 {
		t.Fatalf("stage 4 counter %d", buy.State.FengxianTimes)
	}
}

func TestExchangeLvbuSPStagePriceAndLimit(t *testing.T) {
	catalog := catalog(t)
	state := initial(t, 1)
	buy, err := d.ExchangeLvbuSP(state, catalog, 1, 2, nil)
	if err != nil {
		t.Fatal(err)
	}
	if buy.Cost.LvbuCoin != 560000 || buy.State.LvbuSPTimes != 2 {
		t.Fatalf("SP buy %+v %+v", buy.State, buy.Cost)
	}
	if len(buy.Grants) != 1 || buy.Grants[0].ItemID != 40001276 || buy.Grants[0].Amount != 2 {
		t.Fatalf("SP grant %#v", buy.Grants)
	}
	full := initial(t, 1)
	full.LvbuSPTimes = 179
	if _, err := d.ExchangeLvbuSP(full, catalog, 1, 2, nil); !errors.Is(err, d.ErrRefused) {
		t.Fatalf("stage 1 limit: %v", err)
	}
	unlimited := initial(t, 1)
	unlimited.LvbuSPTimes = 180
	if _, err := d.ExchangeLvbuSP(unlimited, catalog, 2, 500, nil); err != nil {
		t.Fatalf("stage 2 unlimited: %v", err)
	}
	if _, err := d.ExchangeLvbuSP(unlimited, catalog, 2, 1000, nil); !errors.Is(err, d.ErrInvalid) {
		t.Fatalf("stack cap: %v", err)
	}
	if d.LvbuspStage(catalog, 4, 0) != 1 || d.LvbuspStage(catalog, 5, 0) != 2 || d.LvbuspStage(catalog, 3, 0) != 0 {
		t.Fatalf("SP stage selection 4/5/3: %d %d %d", d.LvbuspStage(catalog, 4, 0), d.LvbuspStage(catalog, 5, 0), d.LvbuspStage(catalog, 3, 0))
	}
	if _, err := d.ExchangeLvbuSP(state, catalog, 3, 1, nil); !errors.Is(err, d.ErrInvalid) {
		t.Fatalf("stage 3: %v", err)
	}
}

func TestGoForwardLossClampsToShortBalance(t *testing.T) {
	catalog := catalog(t)
	state := initial(t, 1)
	state.CampaignID = 4
	state.EventID = 10001
	state.Walk = 1
	var loss int64
	var stream *cd.Stream
	for seed := 0; seed < 512; seed++ {
		candidate := cd.NewStream([32]byte{byte(seed), 4, 2})
		result, err := d.GoForward(state, catalog, 4, 10001, 1, 1000000, candidate)
		if err != nil {
			t.Fatal(err)
		}
		if result.Cost.LvbuCoin > 0 {
			loss = result.Cost.LvbuCoin
			stream = cd.NewStream([32]byte{byte(seed), 4, 2})
			break
		}
	}
	if stream == nil {
		t.Fatal("no negative-dollar event row rolled")
	}
	short, err := d.GoForward(state, catalog, 4, 10001, 1, 400, stream)
	if err != nil {
		t.Fatalf("short balance refused the move: %v", err)
	}
	if short.Cost.LvbuCoin != 400 {
		t.Fatalf("clamped cost %d want 400 (loss %d)", short.Cost.LvbuCoin, loss)
	}
	if short.State.CampaignID != 5 || short.State.Walk != 0 {
		t.Fatalf("move did not advance %+v", short.State)
	}
	empty, err := d.GoForward(state, catalog, 4, 10001, 1, 0, stream)
	if err != nil {
		t.Fatalf("zero balance refused the move: %v", err)
	}
	if empty.Cost.LvbuCoin != 0 || empty.State.CampaignID != 5 {
		t.Fatalf("zero balance cost %d state %+v", empty.Cost.LvbuCoin, empty.State)
	}
}
