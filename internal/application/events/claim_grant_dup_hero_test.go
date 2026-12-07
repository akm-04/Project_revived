package events

import (
	"context"
	"testing"

	"gxb.local/backend/v2/internal/domain/character"
	domainevents "gxb.local/backend/v2/internal/domain/events"
	"gxb.local/backend/v2/internal/domain/grant"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/tx"
)

type dupHeroContent struct{}

func (dupHeroContent) HeroNormalSummonTx(_ context.Context, _ tx.Queryer, _ string, itemID int64) (character.HeroNormalSummonPolicy, error) {
	var p character.HeroNormalSummonPolicy
	p.Template.OriginTableID = itemID
	return p, nil
}

type dupHeroFragments struct{}

func (dupHeroFragments) HeroFragmentsTx(_ context.Context, _ tx.Queryer, _ string, origin int64) ([2]int64, error) {
	return [2]int64{origin + 50000000, 30}, nil
}

type dupHeroOwner struct {
	owned map[int64]bool
	calls int
}

func (o *dupHeroOwner) LockStoryRosterTx(context.Context, tx.Tx, identity.PlayerID) error {
	return nil
}

func (o *dupHeroOwner) OwnsOriginTx(_ context.Context, _ tx.Tx, _ identity.PlayerID, origin int64) (bool, error) {
	return o.owned[origin], nil
}

func (o *dupHeroOwner) AwardStoryPartnerTx(_ context.Context, _ tx.Tx, _ identity.PlayerID, itemID int64, _ string, _ operation.Context) (character.Hero, *character.CollectionAdmissionProof, error) {
	o.calls++
	if o.owned[itemID] {
		return character.Hero{}, nil, nil
	}
	o.owned[itemID] = true
	return character.Hero{OriginTableID: itemID}, &character.CollectionAdmissionProof{}, nil
}

func TestResolveLinesConvertsIntraBatchDuplicateHeroToFragments(t *testing.T) {
	owner := &dupHeroOwner{owned: map[int64]bool{}}
	g := ChoiceGrant{
		HeroContent: dupHeroContent{},
		Heroes:      owner,
		Fragments:   dupHeroFragments{},
		HeroWire: func(h character.Hero) (map[string]any, error) {
			return map[string]any{"table_id": h.OriginTableID}, nil
		},
	}
	lines := []domainevents.RewardLine{
		{Kind: domainevents.RewardKindHero, ItemID: 10001271, Amount: 1},
		{Kind: domainevents.RewardKindHero, ItemID: 10001271, Amount: 1},
	}
	awards, fungible, err := g.ResolveLinesTx(context.Background(), stubTx{}, identity.ActorContext{PlayerID: 1}, operation.Context{}, lines, "rev-1")
	if err != nil {
		t.Fatalf("ResolveLinesTx duplicate unowned hero failed: %v", err)
	}
	if owner.calls != 1 {
		t.Fatalf("AwardStoryPartnerTx calls = %d, want 1", owner.calls)
	}
	if len(awards) != 2 {
		t.Fatalf("awards len = %d, want 2", len(awards))
	}
	if awards[0]["is_partner"] != true || awards[0]["to_stone"] != false {
		t.Fatalf("first copy = %+v, want is_partner=true to_stone=false", awards[0])
	}
	if awards[1]["to_stone"] != true || awards[1]["table_id"] != int64(60001271) || awards[1]["item_num"] != int64(30) {
		t.Fatalf("second copy = %+v, want stone conversion", awards[1])
	}
	if len(fungible) != 1 || fungible[0].Kind != grant.StackItem || fungible[0].ItemID != 60001271 || fungible[0].Amount != 30 {
		t.Fatalf("fungible = %+v, want 1 fragment stack line", fungible)
	}
}
