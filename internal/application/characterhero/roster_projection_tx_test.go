package characterhero

import (
	"context"
	"errors"
	"testing"
	"time"

	"gxb.local/backend/v2/internal/application/characterasset"
	"gxb.local/backend/v2/internal/domain/character"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/tx"
)

type d01Content struct {
	kinds      map[string]map[int64]character.HeroKind
	kindCalls  int
	singleKind int
}

func (c *d01Content) HeroExpPolicyTx(context.Context, tx.Queryer, string, int64) ([]character.HeroExpThreshold, error) {
	return []character.HeroExpThreshold{{Level: 1, TotalExp: 25}, {Level: 2, TotalExp: 55}}, nil
}
func (c *d01Content) HeroKindTx(context.Context, tx.Queryer, string, int64) (character.HeroKind, error) {
	c.singleKind++
	return character.HeroKind(""), errors.New("unexpected single kind read")
}
func (c *d01Content) HeroEquipmentPositionTx(context.Context, tx.Queryer, string, int64, int64, int64) (character.HeroEquipmentPosition, error) {
	return character.HeroEquipmentPosition{}, errors.New("unexpected position read")
}
func (c *d01Content) HeroFumoTargetTx(context.Context, tx.Queryer, string, character.EquipmentTemplateID) (character.HeroFumoTarget, error) {
	return character.HeroFumoTarget{}, errors.New("unexpected Fumo target read")
}
func (c *d01Content) AppearanceSkinTx(context.Context, tx.Queryer, string, int64) (characterasset.AppearanceSkinDefinition, bool, error) {
	return characterasset.AppearanceSkinDefinition{}, false, errors.New("unexpected skin read")
}
func (c *d01Content) AppearanceLIVETx(context.Context, tx.Queryer, string, int64) (characterasset.AppearanceLIVEDefinition, bool, error) {
	return characterasset.AppearanceLIVEDefinition{}, false, errors.New("unexpected LIVE read")
}
func (c *d01Content) AppearancePetStyleTx(context.Context, tx.Queryer, string, int64) (characterasset.AppearancePetStyleDefinition, bool, error) {
	return characterasset.AppearancePetStyleDefinition{}, false, errors.New("unexpected Pet style read")
}

func (c *d01Content) HeroKindsForRevisionsTx(_ context.Context, _ tx.Queryer, revisions map[string][]int64) (map[string]map[int64]character.HeroKind, error) {
	c.kindCalls++
	if len(revisions) != 2 {
		return nil, errors.New("kind batch did not group both creation revisions")
	}
	return c.kinds, nil
}
func (*d01Content) HeroEquipmentPositionsTx(context.Context, tx.Queryer, string, [][2]int64) (map[[2]int64][]character.HeroEquipmentPosition, error) {
	return map[[2]int64][]character.HeroEquipmentPosition{}, nil
}
func (*d01Content) HeroFumoTargetsTx(context.Context, tx.Queryer, string, []int64) (map[int64]character.HeroFumoTarget, error) {
	return map[int64]character.HeroFumoTarget{}, nil
}
func (*d01Content) AppearanceSkinsTx(context.Context, tx.Queryer, string, []int64) (map[int64]characterasset.AppearanceSkinDefinition, error) {
	return map[int64]characterasset.AppearanceSkinDefinition{}, nil
}
func (*d01Content) AppearanceLIVEsTx(context.Context, tx.Queryer, string, []int64) (map[int64]characterasset.AppearanceLIVEDefinition, error) {
	return map[int64]characterasset.AppearanceLIVEDefinition{}, nil
}

type d01Store struct{}

func (d01Store) ListHeroSkinEntitlementsTx(context.Context, tx.Queryer, identity.PlayerID, int64) ([]character.HeroSkinEntitlement, error) {
	return nil, errors.New("unexpected per-Hero skin read")
}
func (d01Store) ListHeroLIVEEntitlementsTx(context.Context, tx.Queryer, identity.PlayerID, int64) ([]character.HeroLIVEEntitlement, error) {
	return nil, errors.New("unexpected per-Hero LIVE read")
}
func (d01Store) ListHeroSkinEntitlementsForPlayerTx(context.Context, tx.Queryer, identity.PlayerID) (map[int64][]character.HeroSkinEntitlement, error) {
	return map[int64][]character.HeroSkinEntitlement{}, nil
}
func (d01Store) ListHeroLIVEEntitlementsForPlayerTx(context.Context, tx.Queryer, identity.PlayerID) (map[int64][]character.HeroLIVEEntitlement, error) {
	return map[int64][]character.HeroLIVEEntitlement{}, nil
}

// TestBuildRosterViewsBatchesKindsAcrossCreationRevisions proves the roster
// projection reads kinds once for every (creation revision, table) pair instead
// of once per Hero.
func TestBuildRosterViewsBatchesKindsAcrossCreationRevisions(t *testing.T) {
	now := time.Unix(1_700_000_000, 0).UTC()
	first := heroAt(1, 1001, 1001, 1, 1, 0, now)
	first.CreationContentRevision = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	second := heroAt(2, 2002, 2002, 1, 1, 0, now)
	second.CreationContentRevision = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	content := &d01Content{kinds: map[string]map[int64]character.HeroKind{
		first.CreationContentRevision:  {1001: character.NormalHero},
		second.CreationContentRevision: {2002: character.SuperHero},
	}}
	views, err := BuildRosterViewsTx(context.Background(), &fakeTx{}, "cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc", []character.Hero{first, second}, now, d01Store{}, content, nil)
	if err != nil {
		t.Fatal(err)
	}
	if content.kindCalls != 1 || content.singleKind != 0 {
		t.Fatalf("kind reads: batch=%d single=%d, want 1/0", content.kindCalls, content.singleKind)
	}
	if len(views) != 2 || views[0].Hero.Kind != character.NormalHero || views[1].Hero.Kind != character.SuperHero {
		t.Fatalf("views = %+v", views)
	}
}
