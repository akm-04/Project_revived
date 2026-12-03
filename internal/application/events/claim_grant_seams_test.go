package events

import (
	"context"
	"errors"
	"testing"

	domainevents "gxb.local/backend/v2/internal/domain/events"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/operation"
)

func TestChoiceGrantLinesRefusesAMissingHeroSeam(t *testing.T) {
	hero := []domainevents.RewardLine{{Kind: domainevents.RewardKindHero, ItemID: 4001, Amount: 1}}
	cases := []struct {
		name string
		drop func(*ChoiceGrant)
	}{
		{"nil hero owner", func(granting *ChoiceGrant) { granting.Heroes = nil }},
		{"nil hero content", func(granting *ChoiceGrant) { granting.HeroContent = nil }},
		{"nil hero fragments", func(granting *ChoiceGrant) { granting.Fragments = nil }},
		{"nil hero wire", func(granting *ChoiceGrant) { granting.HeroWire = nil }},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			granting := grantLinesFixture(&foundationSettler{})
			test.drop(&granting)
			_, err := granting.GrantLines(context.Background(), stubTx{}, identity.ActorContext{PlayerID: 7}, operation.Context{}, &domainevents.Occurrence{ID: 9}, hero, "rev-1", "key")
			if !errors.Is(err, ErrUnavailable) {
				t.Fatalf("err = %v, want ErrUnavailable", err)
			}
		})
	}
}

func TestChoiceGrantLinesDoesNotRequireHeroSeamsForFungibleLines(t *testing.T) {
	setter := &foundationSettler{}
	granting := ChoiceGrant{Grants: setter}
	lines := []domainevents.RewardLine{
		{Kind: domainevents.RewardKindItem, ItemID: 50001003, Amount: 2},
		{Kind: domainevents.RewardKindCurrency, ResourceKey: "mana", Amount: 30},
	}
	awards, err := granting.GrantLines(context.Background(), stubTx{}, identity.ActorContext{PlayerID: 7}, operation.Context{}, &domainevents.Occurrence{ID: 9}, lines, "rev-1", "key")
	if err != nil {
		t.Fatalf("err = %v, want the fungible grant", err)
	}
	if len(awards) != 2 || len(setter.plans) != 1 || len(setter.plans[0].Lines) != 2 {
		t.Fatalf("awards = %+v plans = %+v", awards, setter.plans)
	}
}
