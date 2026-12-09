package summon

import "testing"

func TestTradingCardSmallCarry(t *testing.T) {
	c := load(t)
	var carry, paid int64
	for pull := int64(1); pull <= 20; pull++ {
		var tokens int64
		tokens, carry = c.TradingCard(Small, 1, carry)
		paid += tokens
		want := int64(0)
		if pull == 20 {
			want = 1
		}
		if tokens != want || carry != pull%20 {
			t.Fatalf("single pull %d paid %d carry %d", pull, tokens, carry)
		}
	}
	if paid != 1 {
		t.Fatalf("twenty single Small pulls paid %d, want 1", paid)
	}
	tokens, carry := c.TradingCard(Small, 10, 0)
	if tokens != 0 || carry != 10 {
		t.Fatalf("ten-pull paid %d carry %d", tokens, carry)
	}
	tokens, carry = c.TradingCard(Small, 100, 0)
	if tokens != 5 || carry != 0 {
		t.Fatalf("hundred-pull paid %d carry %d", tokens, carry)
	}
	tokens, carry = c.TradingCard(Small, 10, 14)
	if tokens != 1 || carry != 4 {
		t.Fatalf("carried fourteen plus ten paid %d carry %d", tokens, carry)
	}
	tokens, carry = c.TradingCard(Small, 1, 19)
	if tokens != 1 || carry != 0 {
		t.Fatalf("carried nineteen plus one paid %d carry %d", tokens, carry)
	}
}

func TestTradingCardFamilyRates(t *testing.T) {
	c := load(t)
	for _, want := range []struct {
		family string
		pulls  int64
		tokens int64
	}{
		{MediumPaid, 1, 1},
		{MediumPaid, 10, 10},
		{Ticket, 1, 1},
		{Ticket, 10, 10},
		{MediumFree, 1, 1},
		{SX, 1, 5},
		{Magic, 1, 2},
		{Magic, 10, 20},
	} {
		tokens, carry := c.TradingCard(want.family, want.pulls, 0)
		if tokens != want.tokens || carry != 0 {
			t.Fatalf("%s x%d paid %d carry %d, want %d", want.family, want.pulls, tokens, carry, want.tokens)
		}
	}
	if tokens, carry := c.TradingCard("unknown", 10, 3); tokens != 0 || carry != 3 {
		t.Fatalf("unknown family paid %d carry %d", tokens, carry)
	}
}

func TestTradingCardTuningOverlay(t *testing.T) {
	c := load(t)
	disabled := int64(0)
	tuned, err := c.Tune(Tuning{Version: 1, TradingCardMediumPaidPerPull: &disabled})
	if err != nil {
		t.Fatal(err)
	}
	if tokens, _ := tuned.TradingCard(MediumPaid, 10, 0); tokens != 0 {
		t.Fatalf("disabled rate paid %d", tokens)
	}
	if tokens, _ := c.TradingCard(MediumPaid, 10, 0); tokens != 10 {
		t.Fatalf("tuning leaked into the source catalog: paid %d", tokens)
	}
	unchanged, err := c.Tune(Tuning{Version: 1})
	if err != nil || unchanged.Policy.TradingCard != c.Policy.TradingCard {
		t.Fatalf("nil rates changed the source: %+v %v", unchanged.Policy.TradingCard, err)
	}
	five := int64(5)
	tuned, err = c.Tune(Tuning{Version: 1, TradingCardSXPerPull: &five, TradingCardMagicPerPull: &five, TradingCardSmallPerTwentyPulls: &five, TradingCardTicketPerPull: &five, TradingCardMediumFreePerPull: &five, TradingCardMediumPaidPerPull: &five})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []struct {
		family string
		pulls  int64
		tokens int64
	}{{Small, 20, 5}, {SX, 1, 5}, {Magic, 1, 5}, {Ticket, 1, 5}, {MediumFree, 1, 5}, {MediumPaid, 1, 5}} {
		if tokens, _ := tuned.TradingCard(want.family, want.pulls, 0); tokens != want.tokens {
			t.Fatalf("%s overlay paid %d, want %d", want.family, tokens, want.tokens)
		}
	}
	if c.Policy.TradingCard.GachaponPerPull != 1 {
		t.Fatalf("source gachapon rate %d, want 1", c.Policy.TradingCard.GachaponPerPull)
	}
	if tuned, err = c.Tune(Tuning{Version: 1, TradingCardGachaponPerPull: &disabled}); err != nil || tuned.Policy.TradingCard.GachaponPerPull != 0 {
		t.Fatalf("gachapon overlay: %d %v", tuned.Policy.TradingCard.GachaponPerPull, err)
	}
	flood := int64(MaxTradingCardPerPull + 1)
	for _, rate := range []*int64{&flood} {
		if _, err = c.Tune(Tuning{Version: 1, TradingCardSmallPerTwentyPulls: rate}); err == nil {
			t.Fatal("over the bound accepted")
		}
	}
	if err = ValidateTuningDocument(Tuning{Version: 1, TradingCardMagicPerPull: &flood}); err == nil {
		t.Fatal("operator writer accepted over the bound")
	}
	if err = ValidateTuningDocument(Tuning{Version: 1, TradingCardMagicPerPull: &disabled}); err != nil {
		t.Fatalf("operator writer refused a disabled rate: %v", err)
	}
}
